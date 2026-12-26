import { sayStored } from "@pacetion/editor-schema/live";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import * as Y from "yjs";
import type { Kept, LocalStore } from "./local-store";
import { type Opened, SharedText } from "./shared-text";

/** The connection of Hocuspocus, which only does what a test tells it. */
type Provider = { document: Y.Doc; onSynced: (event: { state: boolean }) => void; onStateless: (event: { payload: string }) => void };
let provider: Provider | undefined;
vi.mock("@hocuspocus/provider", () => ({
  HocuspocusProviderWebsocket: class {
    connect() {}
    disconnect() {}
    emit() {}
    destroy() {}
  },
  HocuspocusProvider: class {
    constructor(options: Provider) {
      provider = Object.assign(this, options);
    }
    attach() {}
    destroy() {}
  },
}));

const person = "u1";
const key = "page:p1";

/** What this browser keeps, and everything that happened to it. */
let records: Map<string, Kept>;
let log: string[];
const store: LocalStore = {
  load: async () => [...records.values()],
  save: async (kept) => {
    log.push("save");
    records.set(kept.id, kept);
  },
  remove: async (some) => {
    for (const { id } of some) if (records.delete(id)) log.push(`remove ${id}`);
  },
  has: async () => records.size > 0,
  forget: async () => records.clear(),
};

/** What the server has stored, and a text that somebody typed after that and nobody has sent. */
let server: Y.Doc;
const textOf = (document: Y.Doc) => document.getText("t").toString();
const typed = (text: string, since = Y.encodeStateVector(server)) => {
  const tab = new Y.Doc();
  Y.applyUpdate(tab, Y.encodeStateAsUpdate(server));
  tab.getText("t").insert(tab.getText("t").length, text);
  return Y.encodeStateAsUpdate(tab, since);
};
const leave = (id: string, update: Uint8Array) => records.set(id, { id, person, key, update });

const opened: SharedText[] = [];
beforeEach(() => {
  provider = undefined;
  records = new Map();
  log = [];
  server = new Y.Doc();
  server.getText("t").insert(0, "Base.");
});
afterEach(() => opened.splice(0).forEach((text) => text.destroy()));

function openText(open: () => Promise<Opened> = async () => ({ token: "t", name: "n", mode: "write" })) {
  const text = new SharedText({ person: { id: person, name: "Maya", color: "#7c3aed" }, key, url: "ws://localhost", store, retryAfter: 60_000, open });
  opened.push(text);
  return text;
}
/** The server sends what it has, and then says what it has stored. */
async function connect() {
  await vi.waitFor(() => expect(provider).toBeDefined());
  Y.applyUpdate(provider!.document, Y.encodeStateAsUpdate(server), provider);
  provider!.onSynced({ state: true });
  sayWhatIsStored();
}
const sayWhatIsStored = () => provider!.onStateless({ payload: sayStored(Y.encodeSnapshot(Y.snapshot(server))) });
/** Everything that this browser keeps, on top of what the server has. */
const recovered = () => {
  const document = new Y.Doc();
  Y.applyUpdate(document, Y.encodeStateAsUpdate(server));
  records.forEach(({ update }) => Y.applyUpdate(document, update));
  return textOf(document);
};
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

test("what a closed tab has left is not saved while the service is down", async () => {
  leave("old", typed(" Offline."));
  const text = openText(() => Promise.reject(Object.assign(new Error("paused"), { status: 503, code: "collaboration_unavailable" })));
  await vi.waitFor(() => expect(text.snapshot.status).toBe("paused"));
  expect(text.snapshot).toMatchObject({ isSaved: false, isKept: true });
  await settle();
  expect(recovered()).toBe("Base. Offline.");
});

test("what a closed tab has left stays in the browser until the server has stored it", async () => {
  leave("old", typed(" Offline."));
  const text = openText();
  await connect();
  await settle();
  expect(textOf(text.document)).toBe("Base. Offline.");
  expect(text.snapshot).toMatchObject({ status: "online", isSaved: false });
  expect(recovered()).toBe("Base. Offline.");

  Y.applyUpdate(server, Y.encodeStateAsUpdate(text.document));
  sayWhatIsStored();
  expect(text.snapshot.isSaved).toBe(true);
  await vi.waitFor(() => expect(records.size).toBe(0));
});

test("what the server refuses can be seen, and discarded", async () => {
  leave("old", typed(" Offline."));
  const text = openText(async () => ({ token: "t", name: "n", mode: "read" }));
  await connect();
  sayWhatIsStored(); // others go on, and this is never in it
  await settle();
  expect(textOf(text.document)).toBe("Base. Offline.");
  expect(text.snapshot).toMatchObject({ canWrite: false, isSaved: false });
  expect(recovered()).toBe("Base. Offline.");
  await text.discard();
  expect(records.size).toBe(0);
});

test.each(["without", "with"])("the records of several tabs %s the text before them become one before any of them goes", async (kind) => {
  const since = kind === "with" ? Y.encodeStateVector(new Y.Doc()) : undefined;
  leave("one", typed(" One.", since));
  leave("two", typed(" Two.", since));
  const text = openText(() => Promise.reject(Object.assign(new Error("offline"), { status: 0, code: "network_error" })));
  await vi.waitFor(() => expect(records.has("one") || records.has("two")).toBe(false));
  expect(log).toEqual(["save", "remove one", "remove two"]);
  const both = /^Base\.( One\. Two\.| Two\. One\.)$/;
  // Nothing of it shows without the text of the server, and all of it is there.
  expect(textOf(text.document)).toMatch(since ? both : /^$/);
  expect(recovered()).toMatch(both);

  // Typing goes on, and what is kept then still has them.
  text.document.getMap("more").set("typed", true);
  await vi.waitFor(() => expect(log.filter((entry) => entry === "save")).toHaveLength(2));
  expect(recovered()).toMatch(both);
});

test("a record that cannot be saved again leaves the old ones", async () => {
  leave("one", typed(" One."));
  leave("two", typed(" Two."));
  vi.spyOn(store, "save").mockRejectedValueOnce(new Error("the disk is full"));
  const text = openText();
  await vi.waitFor(() => expect(text.snapshot.isKept).toBe(false));
  expect([...records.keys()]).toEqual(["one", "two"]);
});
