import { HocuspocusProvider, HocuspocusProviderWebsocket } from "@hocuspocus/provider";
import { maxMessageBytes, readStored, reasons } from "@pacetion/editor-schema/live";
import { Awareness } from "y-protocols/awareness";
import * as Y from "yjs";
import type { Kept, LocalStore } from "./local-store";

/** What the server gives to somebody who opens a text. */
export type Opened = { token: string; name: string; mode: "read" | "write" };

export type Status =
  /** The first try is on its way. */
  | "connecting"
  | "online"
  /** The browser does not reach the server. Writing goes on, and the changes stay here until it does. */
  | "offline"
  /** The server is there, but not the service for editing together. */
  | "paused"
  /** This page is older than the server. */
  | "outdated"
  /** The text was written with a newer server. */
  | "newer"
  /** The installation has no such service. */
  | "missing"
  /** The text cannot be made ready for editing without changing it. */
  | "unreadable"
  /** The user may not see the text, or it is gone. */
  | "ended"
  /** The last changes make the text larger than it may be. */
  | "too_large";

export type Snapshot = {
  status: Status;
  /** Whether the text is here. It stays when the connection is gone. */
  isLoaded: boolean;
  /** What the server allowed the last time. */
  canWrite: boolean;
  /** Whether the server has stored everything that was typed here. */
  isSaved: boolean;
  /** Whether this browser keeps what the server does not have yet. */
  isKept: boolean;
};

export type Person = { id: string; name: string; color: string };

type Options = {
  person: Person;
  /** Names the text in this browser. */
  key: string;
  /** Asks the server to open the text. It fails with an error that has `status` and `code`, like ApiError. */
  open: () => Promise<Opened>;
  /** The address of the WebSocket. */
  url: string;
  store: LocalStore;
  /** Milliseconds before the second try. Later ones wait longer. */
  retryAfter?: number;
};

const maxRetryAfter = 10_000;
/** Milliseconds that a text which nobody looks at anymore waits for the server to store it. */
const lastWait = 10_000;
/** Tries without a connection after which it is time to say so. */
const patience = 2;
const final: Status[] = ["outdated", "newer", "missing", "unreadable", "ended", "too_large"];

/** Changes that come from this browser's own store and not from the keyboard. */
const restored = Symbol("restored");

class Socket extends HocuspocusProviderWebsocket {
  /** Closes the connection for this side at once. Without a network, a WebSocket takes long to notice that it is closed. */
  drop(): void {
    this.disconnect();
    this.emit("close", { event: { code: 1000, reason: "" } });
  }
}

/**
 * A text that people edit together, as one tab has it. It connects again and again until it is
 * destroyed. What the server has not stored yet is also in the store of the browser, for this
 * person alone, so that it survives a closed tab.
 */
export class SharedText {
  readonly document = new Y.Doc();
  readonly awareness = new Awareness(this.document);

  readonly #options: Options;
  readonly #tab = crypto.randomUUID();
  readonly #listeners = new Set<() => void>();
  #snapshot: Snapshot = { status: "connecting", isLoaded: false, canWrite: false, isSaved: true, isKept: true };

  #socket: Socket | undefined;
  #provider: HocuspocusProvider | undefined;
  #token = "";
  #timer: ReturnType<typeof setTimeout> | undefined;
  #failures = 0;
  #isTrying = false;
  #isReleased = false;
  #isDestroyed = false;

  /** What the server has stored, as far as this tab knows. */
  #stored: Y.Snapshot | undefined;
  /** What was typed here, now or in a tab that was closed since, and is not known to be stored. */
  #unsaved: Uint8Array[] = [];
  /** What closed tabs have left in the browser. */
  #found: Kept[] = [];
  #hasRecord = false;
  #isWriting = false;
  #isRecordOld = false;

  constructor(options: Options) {
    this.#options = options;
    this.awareness.setLocalStateField("user", options.person);
    this.document.on("update", this.#onUpdate);
    globalThis.addEventListener?.("online", this.retry);
    globalThis.addEventListener?.("offline", this.#onOffline);
    void this.#start();
  }

  get snapshot(): Snapshot {
    return this.#snapshot;
  }

  readonly subscribe = (listener: () => void) => {
    this.#listeners.add(listener);
    return () => void this.#listeners.delete(listener);
  };

  /** Tries to connect now instead of later. */
  readonly retry = () => {
    if (this.#isDestroyed || this.#isTrying || final.includes(this.#snapshot.status) || this.#snapshot.status === "online") return;
    clearTimeout(this.#timer);
    void this.#connect();
  };

  /**
   * Ends it once the server has stored what was typed, which takes a moment. If that does not work,
   * the changes wait in the store of the browser until the text is opened again.
   */
  release(): void {
    if (this.#isDestroyed) return;
    if (this.#snapshot.isSaved || this.#snapshot.status !== "online") {
      this.destroy();
      return;
    }
    this.awareness.setLocalState(null); // the others see that nobody is here anymore
    this.#isReleased = true;
    setTimeout(() => this.destroy(), lastWait);
  }

  /** Forgets what the server has not stored. After that, this object is of no use anymore. */
  async discard(): Promise<void> {
    this.#unsaved = [];
    this.destroy();
    await this.#options.store.remove([{ id: this.#tab }, ...this.#found]).catch(() => {});
  }

  destroy(): void {
    if (this.#isDestroyed) return;
    this.#isDestroyed = true;
    clearTimeout(this.#timer);
    globalThis.removeEventListener?.("online", this.retry);
    globalThis.removeEventListener?.("offline", this.#onOffline);
    this.#listeners.clear();
    if (this.#provider) this.#provider.destroy();
    else this.awareness.destroy();
    this.#socket?.destroy();
    this.document.off("update", this.#onUpdate);
    // The document itself stays: a record of it may still be on its way into the store.
  }

  #set(change: Partial<Snapshot>): void {
    const next = { ...this.#snapshot, ...change };
    if ((Object.keys(next) as (keyof Snapshot)[]).every((name) => next[name] === this.#snapshot[name])) return;
    this.#snapshot = next;
    this.#listeners.forEach((listener) => listener());
  }

  async #start(): Promise<void> {
    try {
      this.#found = await this.#options.store.load(this.#options.person.id, this.#options.key);
    } catch {
      this.#set({ isKept: false }); // such as in a private window
    }
    if (this.#isDestroyed) return;
    if (this.#found.length > 0) {
      // A record may continue something that only the server has. Yjs keeps it aside until that comes,
      // and says nothing about it. So it counts from now on, and not when it shows.
      this.#unsaved = this.#found.map(({ update }) => update);
      this.#set({ isSaved: false });
      Y.applyUpdate(this.document, Y.mergeUpdates(this.#unsaved), restored);
      void this.#keep(); // as one record of this tab
    }
    await this.#connect();
  }

  async #connect(): Promise<void> {
    if (this.#isTrying) return;
    this.#isTrying = true;
    try {
      const { token, name, mode } = await this.#options.open();
      if (this.#isDestroyed) return;
      this.#token = token;
      this.#set({ canWrite: mode === "write" });
      this.#dial(name);
    } catch (error) {
      if (!this.#isDestroyed) this.#onRefused(error as { status?: number; code?: string });
    } finally {
      this.#isTrying = false;
    }
  }

  /** The app does not open the text. */
  #onRefused({ status = 0, code = "" }: { status?: number; code?: string }): void {
    const known: Record<string, Status> = { editor_outdated: "outdated", document_newer: "newer", collaboration_missing: "missing" };
    if (known[code]) this.#end(known[code]);
    else if (status === 401 || status === 403 || status === 404) this.#end("ended");
    else this.#tryLater(status === 0 ? "offline" : "paused");
  }

  #end(status: Status): void {
    clearTimeout(this.#timer);
    this.#set({ status });
    this.#hangUp();
  }

  #tryLater(status: Status): void {
    this.#set({ status });
    const { retryAfter = 1000 } = this.#options;
    const wait = Math.min(retryAfter * 2 ** this.#failures, maxRetryAfter);
    this.#failures++;
    clearTimeout(this.#timer);
    this.#timer = setTimeout(() => void this.#connect(), wait * (0.75 + Math.random() / 2));
  }

  /** Opens the WebSocket. It has one provider for its whole life, because that would take the awareness with it. */
  #dial(name: string): void {
    if (!this.#socket) {
      this.#socket = new Socket({ url: this.#options.url, autoConnect: false, onClose: ({ event }) => this.#onClosed(event.code, event.reason) });
      this.#provider = new HocuspocusProvider({
        websocketProvider: this.#socket,
        name,
        document: this.document,
        awareness: this.awareness,
        token: () => this.#token,
        onSynced: ({ state }) => state && this.#onSynced(),
        onStateless: ({ payload }) => this.#onStored(readStored(payload)),
        // The service says why in its own words. The app knows more, so the next try asks that. Only what is
        // wrong with the text itself is something that the app never finds out.
        onAuthenticationFailed: ({ reason }) => (reason === reasons.unreadable ? this.#end("unreadable") : this.#hangUp()),
      });
      this.#provider.attach();
    }
    void this.#socket.connect();
  }

  /** Ends the connection, and says whether there was one. */
  #hangUp(): boolean {
    if (!this.#socket?.webSocket) return false;
    this.#socket.drop();
    return true;
  }

  #onClosed(code: number, reason: string): void {
    if (this.#isDestroyed || !this.#socket) return;
    this.#socket.shouldConnect = false; // it would use a token that is too old
    const { status } = this.#snapshot;
    if (final.includes(status)) return;
    if (reason === reasons.tooLarge || code === 1009) {
      this.#end("too_large");
      return;
    }
    // A short break is not worth a word. The app says at once whether there is more to it.
    const isShort = status === "online" || status === "connecting";
    this.#tryLater(isShort && this.#failures >= patience ? "paused" : status);
  }

  readonly #onOffline = () => {
    if (this.#isDestroyed || final.includes(this.#snapshot.status)) return;
    this.#set({ status: "offline" });
    if (!this.#hangUp()) this.#tryLater("offline");
  };

  #onSynced(): void {
    this.#failures = 0;
    this.#set({ status: "online", isLoaded: true });
  }

  readonly #onUpdate = (update: Uint8Array, origin: unknown) => {
    if (origin === this.#provider || origin === restored) return;
    this.#unsaved.push(update);
    if (update.length > maxMessageBytes) {
      // The service would only end the connection.
      this.#end("too_large");
    }
    this.#set({ isSaved: false });
    void this.#keep();
  };

  /** The server has stored the text as it was in this snapshot. */
  #onStored(encoded: Uint8Array | undefined): void {
    if (!encoded) return;
    const stored = Y.decodeSnapshot(encoded);
    this.#stored = stored;
    this.#unsaved = this.#unsaved.filter((update) => !Y.snapshotContainsUpdate(stored, update));
    if (this.#unsaved.length > 0) return;
    this.#set({ isSaved: true });
    void this.#keep();
  }

  /** Writes what the server does not have into the store of the browser, or removes it from there. The last state wins. */
  async #keep(): Promise<void> {
    this.#isRecordOld = true;
    if (this.#isWriting) return;
    this.#isWriting = true;
    const { store, person, key } = this.#options;
    try {
      while (this.#isRecordOld) {
        this.#isRecordOld = false;
        const found = this.#found;
        // One after the other, because the last one has to win.
        if (this.#unsaved.length > 0) {
          // With what others have typed and the server has not stored either: this may continue it.
          // Yjs adds what it still keeps aside.
          const update = Y.encodeStateAsUpdate(this.document, this.#stored && Y.encodeStateVector(vectorOf(this.#stored)));
          await store.save({ id: this.#tab, person: person.id, key, update }); // oxlint-disable-line no-await-in-loop
          this.#hasRecord = true;
          await store.remove(found); // oxlint-disable-line no-await-in-loop
        } else if (this.#hasRecord || found.length > 0) {
          await store.remove([{ id: this.#tab }, ...found]); // oxlint-disable-line no-await-in-loop
          this.#hasRecord = false;
        }
        this.#found = [];
        this.#set({ isKept: true });
      }
      if (this.#isReleased && this.#unsaved.length === 0) this.destroy();
    } catch {
      this.#set({ isKept: false });
    } finally {
      this.#isWriting = false;
    }
  }
}

/** Yjs only encodes the state vector of a document, or one as a map. */
const vectorOf = (snapshot: Y.Snapshot) => snapshot.sv as unknown as Y.Doc;
