import { createHash, timingSafeEqual } from "node:crypto";
import type { IncomingMessage, ServerResponse } from "node:http";
import { type Connection, type Document, type onStoreDocumentPayload, Server } from "@hocuspocus/server";
import { schemaVersion } from "@pacetion/editor-schema";
import { closeCode, maxMessageBytes, maxStateBytes, reasons, sayStored } from "@pacetion/editor-schema/live";
import * as Y from "yjs";
import { type App, type DocumentPath, type OpenConnection, Refusal, type StoredText } from "./app";
import { log } from "./log";
import { adds, blocksOf, firstState, isSame, replaced, Unreadable } from "./text";

/** Who is at the other end of a connection. */
type Context = { userId: string; name: string; sessionId: string; admittedAt: number };

/** What is known about a text while it is open. */
type Open = {
  path: DocumentPath;
  version: number;
  /** What the server has stored. */
  stored: Y.Snapshot;
  /** How large the text is at most. */
  size: number;
  /** Who has typed since the last state, the latest at the end. */
  writers: Set<string>;
  /** When a large text may be stored again, so that it does not take all the time of this process. */
  restUntil: number;
  /** Ends such a rest early. */
  wake: () => void;
  /** Set once the text is gone. */
  gone: boolean;
};

export type Options = {
  app: App;
  secret: string;
  /** Milliseconds from a change to storing it, and at most while people go on typing. */
  storeAfter?: number;
  storeWithin?: number;
  /** Milliseconds between two checks of who may still see what. */
  checkEvery?: number;
  /** Milliseconds before another try when storing or checking has failed. */
  retryAfter?: number;
  /** Milliseconds without a successful check after which nobody stays connected. */
  trustFor?: number;
  /** Milliseconds that a new connection has to show a valid token. It can take twice as long until one is closed. */
  authenticateWithin?: number;
};

export type Service = {
  /** Returns the port. */
  listen: (address: { host?: string; port: number }) => Promise<number>;
  /** Stores everything and closes all connections. */
  stop: () => Promise<void>;
};

const uuid = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;
const color = /^#[0-9a-f]{6}$/i;
/** How long the app has to say who may still see what. */
const checkTimeout = 2000;
/** How long replacing a text may take before it is stored. The app waits longer than this and storing take together (replaceTimeout in internal/document/collab.go). */
const replaceWithin = 10_000;
/** The blocks of one text as JSON, and some room. */
const maxBodyBytes = 16 * 1024 * 1024;

const sleep = (time: number) => new Promise((resolve) => setTimeout(resolve, time));

/** Hocuspocus sends the reason to the browser. It only logs what has a message. */
const refuse = (reason: string) => ({ code: closeCode, reason });

const pathOf = (name: string): DocumentPath => {
  const [workspaceId = "", documentId = "", more] = name.split("/");
  if (!uuid.test(workspaceId) || !uuid.test(documentId) || more !== undefined) throw refuse(reasons.ended);
  return { workspaceId, documentId };
};

/** What to tell a browser when the app did not do what it was asked for. */
const refusalOf = (error: unknown) => {
  if (error instanceof Unreadable) return refuse(reasons.unreadable);
  if (error instanceof Refusal && (error.status === 403 || error.status === 404)) return refuse(reasons.ended);
  log("WARN", "the app does not answer as it should", { error });
  return refuse(reasons.unavailable);
};

const close = (connection: Connection, reason: string) => {
  connection.close(refuse(reason));
  // One text has one WebSocket, and Hocuspocus would leave that open.
  connection.webSocket.close(closeCode, reason);
};

/** What people typed counts more than the copy for reading, so a text that cannot be read is stored all the same. */
const readable = (document: Y.Doc, name: string) => {
  try {
    return blocksOf(document);
  } catch (error) {
    log("ERROR", "a text cannot be turned into blocks", { document: name, error });
    return null;
  }
};

/** The copy for reading stays as it is, and is all that people get, when the text has something that no editor can show. */
const firstOf = ({ documentId }: DocumentPath, seed: unknown[]) => {
  try {
    return firstState(seed);
  } catch (error) {
    log("ERROR", "a text cannot be opened for editing, so it can only be read", { document: documentId, error });
    throw error;
  }
};

export function createService({ app, secret, storeAfter = 1000, storeWithin = 2000, checkEvery = 5000, retryAfter = 1000, trustFor = 8000, authenticateWithin = 5000 }: Options): Service {
  const texts = new WeakMap<Y.Doc, Open>();
  const stopping = new AbortController();

  /** Whoever asks has to be the Go server. */
  const expected = createHash("sha256").update(`Bearer ${secret}`).digest();
  const isApp = (request: IncomingMessage) => timingSafeEqual(createHash("sha256").update(request.headers.authorization ?? "").digest(), expected);

  /** Returns the state that everyone starts from. Of two services that make the first one, only one can store it (AD-6). */
  const loadState = async (path: DocumentPath): Promise<StoredText & { state: Uint8Array }> => {
    for (let attempt = 0; attempt < 3; attempt++) {
      const found = await app.load(path);
      if (found.schemaVersion > schemaVersion) throw new Error(`the text has schema ${found.schemaVersion}, and this service knows ${schemaVersion}`);
      if (found.state) return { ...found, state: found.state };
      const state = firstOf(path, found.seed);
      try {
        const version = await app.store(path, { version: found.version, schemaVersion, state, first: true });
        return { ...found, state, version };
      } catch (error) {
        if (!(error instanceof Refusal && error.status === 409)) throw error;
      }
    }
    throw new Error("the first state cannot be stored");
  };

  /** The server has stored the text as it was in this snapshot, which everyone who has it open waits for. */
  const setStored = (document: Document, open: Open, snapshot: Y.Snapshot) => {
    open.stored = snapshot;
    document.broadcastStateless(sayStored(Y.encodeSnapshot(snapshot)));
  };

  /** Adds what something else has stored, such as this very service when the answer got lost. Nothing of it may be overwritten. */
  const catchUp = async (document: Document, open: Open): Promise<void> => {
    const { state, version } = await loadState(open.path);
    const stored = new Y.Doc();
    Y.applyUpdate(stored, state);
    open.version = version;
    Y.applyUpdate(document, state, { source: "local", skipStoreHooks: true });
    setStored(document, open, Y.snapshot(stored));
  };

  const rest = (open: Open) =>
    new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, Math.max(0, open.restUntil - Date.now()));
      open.wake = () => {
        clearTimeout(timer);
        resolve();
      };
    });

  /** Stores a text, unless the server has all of it already. */
  const store = async (document: Document, isUrgent = stopping.signal.aborted): Promise<void> => {
    const open = texts.get(document);
    if (!open || open.gone || Y.equalSnapshots(Y.snapshot(document), open.stored)) return;
    if (!isUrgent) await rest(open);
    const start = Date.now();
    const writers = [...open.writers];
    open.writers.clear();
    try {
      await put(document, open, writers);
    } catch (error) {
      open.writers = new Set([...writers, ...open.writers]);
      throw error;
    }
    open.restUntil = Date.now() + Math.min(5 * (Date.now() - start), 10_000);
  };

  const put = async (document: Document, open: Open, userIds: string[]): Promise<void> => {
    for (let attempt = 0; attempt < 3; attempt++) {
      const state = Y.encodeStateAsUpdate(document);
      const snapshot = Y.snapshot(document);
      open.size = state.length;
      try {
        open.version = await app.store(open.path, { version: open.version, schemaVersion, state, content: readable(document, document.name), userIds });
        setStored(document, open, snapshot);
        return;
      } catch (error) {
        if (!(error instanceof Refusal)) throw error;
        if (error.status === 404) {
          open.gone = true;
          document.getConnections().forEach((connection) => close(connection, reasons.ended));
          return;
        }
        if (error.status !== 409) throw error;
      }
      await catchUp(document, open);
    }
    throw new Error("the text changes on the server all the time");
  };

  const server = new Server<Context>({
    quiet: true,
    stopOnSignals: false,
    debounce: storeAfter,
    maxDebounce: storeWithin,
    websocketOptions: { maxPayload: maxMessageBytes },
    maxUnauthenticatedQueueSize: maxMessageBytes,
    authenticationTimeout: authenticateWithin,

    async onUpgrade({ request, socket }) {
      if (isApp(request)) return;
      socket.end("HTTP/1.1 401 Unauthorized\r\nConnection: close\r\nContent-Length: 0\r\n\r\n");
      throw undefined; // oxlint-disable-line no-throw-literal -- how a hook says that it has given the answer
    },

    async onRequest({ request, response }) {
      await answer(request, response);
      throw undefined; // oxlint-disable-line no-throw-literal
    },

    async onAuthenticate({ documentName, token, connectionConfig }): Promise<Context> {
      const path = pathOf(documentName);
      const visitor = await app.connect(path, token).catch((error: unknown) => {
        throw refusalOf(error);
      });
      if (visitor.schema_version !== schemaVersion) throw refuse(reasons.unavailable); // half of an update
      connectionConfig.readOnly = !visitor.write;
      return { userId: visitor.user_id, name: visitor.name, sessionId: visitor.session_id, admittedAt: Date.now() };
    },

    async onLoadDocument({ document, documentName }) {
      const path = pathOf(documentName);
      const { state, version } = await loadState(path).catch((error: unknown) => {
        throw refusalOf(error);
      });
      Y.applyUpdate(document, state);
      texts.set(document, { path, version, stored: Y.snapshot(document), size: state.length, writers: new Set(), restUntil: 0, wake: () => {}, gone: false });
    },

    async connected({ connection }) {
      const open = texts.get(connection.document);
      if (open) connection.sendStateless(sayStored(Y.encodeSnapshot(open.stored)));
    },

    async beforeHandleAwareness({ states, context }) {
      // Everyone chooses their color, and nobody their name.
      for (const state of states.values()) {
        const chosen = (state.user as { color?: unknown } | undefined)?.color;
        state.user = { id: context?.userId, name: context?.name, ...(typeof chosen === "string" && color.test(chosen) && { color: chosen }) };
      }
    },

    async beforeSync({ type, payload, connection, document }) {
      if (!document.hasConnection(connection)) throw refuse(reasons.ended); // what is still in the queue of a closed connection
      const open = texts.get(document);
      if (type === 0 || connection.readOnly || !open || open.size + payload.length <= maxStateBytes) return;
      const state = Y.encodeStateAsUpdate(document);
      open.size = state.length;
      if (state.length + payload.length <= maxStateBytes || !adds(payload)) return;
      if (Y.mergeUpdates([state, payload]).length > Math.max(maxStateBytes, state.length)) {
        close(connection, reasons.tooLarge);
        throw refuse(reasons.tooLarge);
      }
    },

    async onChange({ document, update, context }) {
      const open = texts.get(document);
      if (!open) return;
      open.size += update.length;
      if (!context.userId) return;
      open.writers.delete(context.userId);
      open.writers.add(context.userId);
    },

    onStoreDocument: ({ document }) => store(document),
  });
  const { hocuspocus } = server;

  // Hocuspocus keeps a text that could not be stored, and only tries again after the next change.
  const retry = setInterval(() => {
    hocuspocus.failedStores.forEach((payload: onStoreDocumentPayload, name) => {
      const document = hocuspocus.documents.get(name);
      if (document) void hocuspocus.storeDocumentHooks(document, { ...payload, document }, true);
    });
  }, retryAfter);

  // Whoever loses access loses the connection: at once when the app says so, and with the next regular check otherwise.
  let checkedAt = Date.now();
  let isAnswered = true;
  let nextCheck: NodeJS.Timeout | undefined;
  let isChecking = false;
  let isAskedAgain = false;
  const check = async () => {
    if (isChecking) {
      isAskedAgain = true;
      return;
    }
    isChecking = true;
    clearTimeout(nextCheck);
    let isDone = false;
    while (!isDone && !stopping.signal.aborted) {
      isAskedAgain = false;
      isDone = await checkOnce(); // oxlint-disable-line no-await-in-loop
      if (isDone && isAskedAgain) isDone = false;
      else if (!isDone) await sleep(retryAfter); // oxlint-disable-line no-await-in-loop
    }
    isChecking = false;
    if (!stopping.signal.aborted) nextCheck = setTimeout(() => void check(), checkEvery);
  };
  const checkOnce = async (): Promise<boolean> => {
    const connections = [...hocuspocus.documents.values()].flatMap((document) => document.getConnections());
    const start = Date.now();
    try {
      const list = connections.map((connection): OpenConnection => {
        const { userId, sessionId } = connection.context as Context;
        return { ...pathOf(connection.document.name), userId, sessionId, write: !connection.readOnly };
      });
      const ended = list.length > 0 ? await app.ended(list, checkTimeout) : [];
      ended.forEach((place) => connections[place] && close(connections[place], reasons.ended));
      checkedAt = start;
      isAnswered = true;
      return true;
    } catch (error) {
      if (isAnswered) log("WARN", "cannot check who may still see what", { error });
      isAnswered = false;
      connections.filter(({ context }) => Date.now() - Math.max(checkedAt, (context as Context).admittedAt) > trustFor).forEach((connection) => close(connection, reasons.unavailable));
      return false;
    }
  };

  const answer = async (request: IncomingMessage, response: ServerResponse) => {
    const reply = (status: number) => response.writeHead(status).end();
    const path = new URL(request.url ?? "/", "http://collab").pathname;
    try {
      // The health check of the container has no secret. The app has one, and wants to know if it is the same.
      if (!isApp(request) && (path !== "/healthz" || request.headers.authorization !== undefined)) return reply(401);
      if (request.method === "GET" && path === "/healthz") return reply(stopping.signal.aborted ? 503 : 200);
      if (request.method === "POST" && path === "/recheck") {
        void check();
        return reply(202);
      }
      const [, workspaceId, documentId] = /^\/workspaces\/([^/]+)\/documents\/([^/]+)$/.exec(path) ?? [];
      if (request.method === "PUT" && workspaceId && documentId) return reply(await replace(`${workspaceId}/${documentId}`, await read(request)));
      return reply(404);
    } catch (error) {
      log("WARN", "cannot answer", { path, error });
      return reply(503);
    }
  };

  /**
   * Gives a text new blocks, unless it is not the version that they were made from. Everyone who has
   * it open sees that, but only once it is stored: an answer that it did not work has to be true.
   * With 422 it is the stored text that no editor can show, and with 400 it is the new one.
   */
  const replace = async (name: string, body: string): Promise<number> => {
    const giveUpAt = Date.now() + replaceWithin;
    const { version, content, user_id: userId } = JSON.parse(body) as { version: number; content: unknown[]; user_id: string };
    const opened = await hocuspocus.openDirectConnection(name, { userId, name: "", sessionId: "", admittedAt: 0 }).catch((error: unknown) => {
      if ((error as { reason?: unknown }).reason === reasons.unreadable) return null;
      throw error;
    });
    if (!opened) return 422;
    try {
      const document = opened.document as Document;
      const open = texts.get(document)!;
      open.wake(); // the app and somebody behind it wait for this
      return await document.saveMutex.runExclusive(async () => {
        await store(document, true); // whatever somebody typed counts as another version
        if (open.gone) return 404;
        const stored = readable(document, name);
        if (stored && isSame(stored, content)) return 204; // nothing changes, so it does not matter what it was made from
        if (version > open.version) await catchUp(document, open);
        if (open.version !== version || !Y.equalSnapshots(Y.snapshot(document), open.stored)) return 409;
        let next: Y.Doc;
        try {
          next = replaced(document, content);
        } catch (error) {
          if (error instanceof Unreadable) return 400;
          throw error;
        }
        const state = Y.encodeStateAsUpdate(next);
        if (state.length > maxStateBytes) return 413;
        if (Date.now() > giveUpAt) throw new Error("replacing the text took too long");
        try {
          open.version = await app.store(open.path, { version, schemaVersion, state, content: readable(next, name), userIds: [userId] });
        } catch (error) {
          if (error instanceof Refusal && (error.status === 404 || error.status === 409)) return error.status;
          throw error;
        }
        // What somebody has typed in the meantime stays, and is stored as usual.
        Y.applyUpdate(document, state, { source: "local", skipStoreHooks: true });
        setStored(document, open, Y.snapshot(next));
        return 204;
      });
    } finally {
      void opened.disconnect(); // it stores what else there is, and nobody has to wait for that
    }
  };

  return {
    async listen({ host, port }) {
      server.configuration.port = port;
      server.configuration.address = host as string;
      await new Promise<void>((resolve, reject) => {
        server.httpServer.once("error", reject);
        server.listen().then(() => resolve(), reject);
      });
      void check();
      return server.address.port;
    },
    async stop() {
      stopping.abort();
      clearInterval(retry);
      clearTimeout(nextCheck);
      await server.destroy();
    },
  };
}

async function read(request: IncomingMessage): Promise<string> {
  const parts: Buffer[] = [];
  let size = 0;
  for await (const part of request as AsyncIterable<Buffer>) {
    size += part.length;
    if (size > maxBodyBytes) throw new Error("the body is too large");
    parts.push(part);
  }
  return Buffer.concat(parts).toString("utf8");
}
