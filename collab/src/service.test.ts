import { randomUUID } from "node:crypto";
import { HocuspocusProvider, HocuspocusProviderWebsocket } from "@hocuspocus/provider";
import { schemaVersion } from "@pacetion/editor-schema";
import { closeCode, maxStateBytes, readStored, reasons } from "@pacetion/editor-schema/live";
import { afterEach, expect, test, vi } from "vitest";
import * as Y from "yjs";
import { type App, type Change, type DocumentPath, type OpenConnection, Refusal } from "./app";
import { createService, type Options, type Service } from "./service";
import { firstState } from "./text";

vi.mock("./log");

const secret = "a secret that is long enough for this test";
const path: DocumentPath = { workspaceId: randomUUID(), documentId: randomUUID() };
const name = `${path.workspaceId}/${path.documentId}`;
const paragraph = (text: string) => ({ id: randomUUID(), type: "paragraph", props: { textColor: "default", backgroundColor: "default", textAlignment: "left" }, content: [{ type: "text", text, styles: {} }], children: [] });

/** The Go server, with one text and tokens such as "maya" and "maya:read". */
class FakeApp implements App {
  state: Uint8Array | null = null;
  seed: unknown[] = [];
  version = 1;
  schemaVersion = schemaVersion;
  content: unknown[] | null = null;
  changes: Change[] = [];
  refused = new Set<string>();
  isDown = false;
  /** Fails after it has stored something. */
  losesAnswers = false;
  checks = 0;
  /** Runs before something is stored. */
  beforeStore: () => Promise<unknown> = async () => {};

  async connect({ documentId }: DocumentPath, token: string) {
    this.answer();
    const [user = "", mode] = token.split(":");
    if (documentId !== path.documentId || this.refused.has(user)) throw new Refusal(403, "token_refused");
    return { user_id: user, name: user.toUpperCase(), session_id: `session of ${user}`, write: mode !== "read", schema_version: schemaVersion };
  }
  async load() {
    this.answer();
    return { state: this.state, seed: this.seed, version: this.version, schemaVersion: this.schemaVersion };
  }
  async store(_: DocumentPath, change: Change) {
    await this.beforeStore();
    this.answer();
    if (change.first ? this.state !== null : change.version !== this.version || !this.state) throw new Refusal(409, "state_conflict");
    this.state = change.state;
    if (!change.first) {
      this.version++;
      this.content = change.content ?? this.content;
      this.changes.push(change);
    }
    if (this.losesAnswers) {
      this.losesAnswers = false;
      throw new Error("the connection broke");
    }
    return this.version;
  }
  async ended(connections: OpenConnection[]) {
    this.checks++;
    this.answer();
    return connections.flatMap(({ userId }, at) => (this.refused.has(userId) ? [at] : []));
  }
  private answer() {
    if (this.isDown) throw new Error("connection refused");
  }

  get text() {
    const document = new Y.Doc();
    if (this.state) Y.applyUpdate(document, this.state);
    return textOf(document);
  }
}

const textOf = (document: Y.Doc) => document.getXmlFragment("blocks").toString().replace(/<[^>]*>/g, "");

const cleanup: (() => unknown)[] = [];
afterEach(async () => {
  for (const end of cleanup.splice(0).toReversed()) await end(); // oxlint-disable-line no-await-in-loop
});

async function start(app: App, options: Partial<Options> = {}): Promise<{ port: number; service: Service }> {
  const service = createService({ app, secret, storeAfter: 20, storeWithin: 50, retryAfter: 50, ...options });
  cleanup.push(service.stop);
  return { port: await service.listen({ host: "127.0.0.1", port: 0 }), service };
}

/** Node lets a WebSocket have headers, which the proxy in the Go server adds. */
const socketWith = (authorization: string) =>
  class extends WebSocket {
    constructor(url: string) {
      super(url, { headers: { authorization } } as unknown as string[]);
    }
  };

function join(port: number, token: string, document = new Y.Doc(), as = name) {
  const events: string[] = [];
  let stored: Uint8Array | undefined;
  const socket: HocuspocusProviderWebsocket = new HocuspocusProviderWebsocket({
    url: `ws://127.0.0.1:${port}`,
    WebSocketPolyfill: socketWith(`Bearer ${secret}`),
    delay: 50,
    minDelay: 50,
    onClose: ({ event }) => {
      events.push(`closed ${event.code} ${event.reason}`);
      if (event.code === closeCode) socket.shouldConnect = false; // before it connects again by itself
    },
  });
  const provider = new HocuspocusProvider({
    websocketProvider: socket,
    name: as,
    document,
    token,
    onAuthenticationFailed: ({ reason }) => void events.push(`refused ${reason}`),
    onStateless: ({ payload }) => (stored = readStored(payload)),
  });
  provider.attach();
  cleanup.push(() => {
    provider.destroy();
    socket.destroy();
  });
  const line = () => {
    const container = (document.getXmlFragment("blocks").get(0) as Y.XmlElement).get(0) as Y.XmlElement;
    const block = container.get(0) as Y.XmlElement;
    if (block.length === 0) block.insert(0, [new Y.XmlText()]);
    return block.get(0) as Y.XmlText;
  };
  return {
    document,
    provider,
    events,
    synced: () => vi.waitFor(() => expect(provider.synced).toBe(true)),
    text: () => textOf(document),
    type: (text: string) => line().insert(line().length, text),
    line,
    isStored: () => stored !== undefined && Y.snapshotContainsUpdate(Y.decodeSnapshot(stored), Y.encodeStateAsUpdate(document)),
  };
}

test("two people who open a text for the first time get the same first state, and only that is stored", async () => {
  const app = new FakeApp();
  app.seed = [paragraph("Goals")];
  const { port } = await start(app);
  const [maya, jon] = [join(port, "maya"), join(port, "jon")];
  await Promise.all([maya.synced(), jon.synced()]);
  expect([maya.text(), jon.text(), app.text]).toEqual(["Goals", "Goals", "Goals"]);
  expect(app.changes).toEqual([]);
  expect(maya.isStored()).toBe(true);
});

test("a first state that somebody else stored in the meantime wins", async () => {
  const app = new FakeApp();
  app.seed = [paragraph("Seed")];
  const load = vi.spyOn(app, "load");
  load.mockImplementationOnce(async () => {
    app.state = firstState([paragraph("Theirs")]);
    return { state: null, seed: app.seed, version: 1, schemaVersion };
  });
  const { port } = await start(app);
  const maya = join(port, "maya");
  await maya.synced();
  expect(maya.text()).toBe("Theirs");
  expect(app.text).toBe("Theirs");
});

test("what people type reaches the others and the server, with the blocks and who it was", async () => {
  const app = new FakeApp();
  app.seed = [paragraph("Notes")];
  const { port } = await start(app);
  const [maya, jon] = [join(port, "maya"), join(port, "jon")];
  await Promise.all([maya.synced(), jon.synced()]);
  maya.type(" from Maya");
  jon.type(" from Jon");
  await vi.waitFor(() => expect(maya.isStored() && jon.isStored() && maya.text() === jon.text()).toBe(true));
  expect(maya.text()).toMatch(/^Notes( from Maya from Jon| from Jon from Maya)$/);
  expect(app.text).toBe(maya.text());
  expect(app.content).toMatchObject([{ type: "paragraph", content: [{ text: maya.text() }] }]);
  expect(new Set(app.changes.flatMap(({ userIds }) => userIds))).toEqual(new Set(["maya", "jon"]));

  maya.provider.awareness!.setLocalStateField("user", { name: "The boss", color: "#7c3aed", more: 1 });
  await vi.waitFor(() => expect(jon.provider.awareness!.getStates().get(maya.document.clientID)?.user).toEqual({ id: "maya", name: "MAYA", color: "#7c3aed" }));
});

test("nothing that a reader changes is taken", async () => {
  const app = new FakeApp();
  app.seed = [paragraph("Notes")];
  const { port } = await start(app);
  const [reader, jon] = [join(port, "maya:read"), join(port, "jon")];
  await Promise.all([reader.synced(), jon.synced()]);
  reader.type("!!!");
  jon.type(".");
  await vi.waitFor(() => expect(app.text).toBe("Notes."));
  expect(jon.text()).toBe("Notes.");
});

test("a token for something else opens nothing, and neither does another caller than the app", async () => {
  const app = new FakeApp();
  app.refused.add("eve");
  const { port } = await start(app);
  const [eve, other, odd] = [join(port, "eve"), join(port, "maya", undefined, `${path.workspaceId}/${randomUUID()}`), join(port, "maya", undefined, "x")];
  await vi.waitFor(() => expect([eve.events[0], other.events[0], odd.events[0]]).toEqual(Array(3).fill(`refused ${reasons.ended}`)));

  const outside = new WebSocket(`ws://127.0.0.1:${port}`);
  await new Promise((resolve) => outside.addEventListener("error", resolve));
  const call = (method: string, to: string, headers = {}) => fetch(`http://127.0.0.1:${port}${to}`, { method, headers }).then(({ status }) => status);
  expect(await call("GET", "/healthz")).toBe(200);
  expect(await call("GET", "/healthz", { authorization: "Bearer another secret" })).toBe(401);
  expect(await call("POST", "/recheck")).toBe(401);
  expect(await call("PUT", `/workspaces/${path.workspaceId}/documents/${path.documentId}`)).toBe(401);
});

test("a change is not called stored until it is, and the next try stores it", async () => {
  const app = new FakeApp();
  const { port } = await start(app, { trustFor: 60_000 });
  const maya = join(port, "maya");
  await maya.synced();
  app.isDown = true;
  maya.type("Kept");
  await new Promise((resolve) => setTimeout(resolve, 300));
  expect(maya.isStored()).toBe(false);
  app.isDown = false;
  await vi.waitFor(() => expect(maya.isStored()).toBe(true));
  expect(app.text).toBe("Kept");
});

test("a state that was stored by something else is merged and not overwritten", async () => {
  const app = new FakeApp();
  const { port } = await start(app);
  const maya = join(port, "maya");
  await maya.synced();
  app.losesAnswers = true; // it is stored, but the service does not know
  maya.type("One");
  await vi.waitFor(() => expect(maya.isStored()).toBe(true));

  const other = new Y.Doc();
  Y.applyUpdate(other, app.state!);
  join(port, "x", other).line().insert(0, "Zero ");
  app.state = Y.encodeStateAsUpdate(other);
  app.version += 5;
  maya.type(" two");
  await vi.waitFor(() => expect(app.text).toBe("Zero One two"));
  await vi.waitFor(() => expect(maya.text()).toBe("Zero One two"));
});

test("whoever loses access loses the connection, at once or with the next check", async () => {
  const app = new FakeApp();
  const { port } = await start(app, { checkEvery: 400 });
  const [maya, jon, kim] = [join(port, "maya"), join(port, "jon"), join(port, "kim")];
  await Promise.all([maya.synced(), jon.synced(), kim.synced()]);
  app.refused.add("maya");
  await fetch(`http://127.0.0.1:${port}/recheck`, { method: "POST", headers: { authorization: `Bearer ${secret}` } });
  await vi.waitFor(() => expect(maya.events).toContain(`closed ${closeCode} ${reasons.ended}`), { timeout: 350 });
  maya.type("Too late");
  app.refused.add("jon");
  await vi.waitFor(() => expect(jon.events).toContain(`closed ${closeCode} ${reasons.ended}`), { timeout: 2000 });
  kim.type("Still here");
  await vi.waitFor(() => expect(app.text).toBe("Still here"));
});

test("without an answer about who may see what, nobody stays", async () => {
  const app = new FakeApp();
  const { port } = await start(app, { checkEvery: 100, trustFor: 300 });
  const maya = join(port, "maya");
  await maya.synced();
  app.isDown = true;
  await vi.waitFor(() => expect(maya.events).toContain(`closed ${closeCode} ${reasons.unavailable}`), { timeout: 3000 });
});

test("a text cannot get too large, and others are not disturbed", async () => {
  const slow = { timeout: 15_000 }; // megabytes, on a machine that may be busy
  const app = new FakeApp();
  const { port } = await start(app);
  const [maya, jon] = [join(port, "maya"), join(port, "jon")];
  await Promise.all([maya.synced(), jon.synced()]);
  const part = "x".repeat(4 * 1024 * 1024);
  jon.type(part);
  jon.type(part);
  await vi.waitFor(() => expect(maya.text().length).toBe(2 * part.length), slow);
  maya.type(part);
  await vi.waitFor(() => expect(maya.events).toContain(`closed ${closeCode} ${reasons.tooLarge}`), slow);
  jon.type("fine");
  await vi.waitFor(() => expect(app.text.length).toBe(2 * part.length + 4), slow);
  expect(app.state!.length).toBeLessThan(maxStateBytes);
  // Making it smaller is always possible, and one message has a limit of its own.
  jon.line().delete(0, part.length);
  // A large text rests a while after it was stored.
  await vi.waitFor(() => expect(app.text.length).toBe(part.length + 4), slow);
  jon.type("x".repeat(6 * 1024 * 1024));
  await vi.waitFor(() => expect(jon.events.some((event) => event.startsWith("closed 1009"))).toBe(true), slow);
});

/** What the Go server does when somebody gives a text a new content through the API. */
const put = (port: number, version: number, content: unknown[]) =>
  fetch(`http://127.0.0.1:${port}/workspaces/${path.workspaceId}/documents/${path.documentId}`, {
    method: "PUT",
    headers: { authorization: `Bearer ${secret}` },
    body: JSON.stringify({ version, content, user_id: "bot" }),
  }).then(({ status }) => status);
const replaceAt = (port: number) => (version: number, text: string) => put(port, version, [paragraph(text)]);

test("a new content that cannot be stored changes nothing", async () => {
  const app = new FakeApp();
  app.seed = [paragraph("Before")];
  const { port } = await start(app, { trustFor: 60_000 });
  const replace = replaceAt(port);
  const maya = join(port, "maya");
  await maya.synced();
  app.isDown = true;
  expect(await replace(1, "After")).toBe(503);
  app.isDown = false;
  maya.type("!");
  await vi.waitFor(() => expect(maya.isStored()).toBe(true));
  expect([maya.text(), app.text]).toEqual(["Before!", "Before!"]);

  // The answer got lost: the next try gets the text that is there, and the page does, too.
  app.losesAnswers = true;
  expect(await replace(app.version, "After")).toBe(503);
  expect(await replace(app.version, "Later")).toBe(204);
  await vi.waitFor(() => expect(maya.text()).toBe("Later"));
  expect(app.text).toBe("Later");
});

test("what somebody types while a new content is stored stays", async () => {
  const app = new FakeApp();
  app.seed = [paragraph("Before")];
  const { port } = await start(app);
  const [maya, jon] = [join(port, "maya"), join(port, "jon")];
  await Promise.all([maya.synced(), jon.synced()]);
  const { version } = app;
  app.beforeStore = async () => {
    app.beforeStore = async () => {};
    maya.document.getMap("typed").set("by", "Maya");
    await vi.waitFor(() => expect(jon.document.getMap("typed").get("by")).toBe("Maya"));
    expect([maya.text(), jon.text()]).toEqual(["Before", "Before"]); // nobody sees what is not stored
  };
  expect(await replaceAt(port)(version, "After")).toBe(204);
  await vi.waitFor(() => expect(maya.isStored() && jon.isStored()).toBe(true));
  expect([maya.text(), jon.text(), app.text]).toEqual(["After", "After", "After"]);
  expect(app.changes.map(({ version: from, userIds }) => [from, userIds])).toEqual([
    [version, ["bot"]],
    [version + 1, ["maya"]],
  ]);
  const stored = new Y.Doc();
  Y.applyUpdate(stored, app.state!);
  expect(stored.getMap("typed").get("by")).toBe("Maya");
});

test("a new content does not wait for a large text that rests", async () => {
  const app = new FakeApp();
  const { port } = await start(app);
  const maya = join(port, "maya");
  await maya.synced();
  app.beforeStore = () => new Promise((resolve) => setTimeout(resolve, 800)); // it rests 4 seconds then
  maya.type("One");
  await vi.waitFor(() => expect(maya.isStored()).toBe(true), { timeout: 3000 });
  app.beforeStore = async () => {};
  maya.type(" two");
  await new Promise((resolve) => setTimeout(resolve, 200)); // storing that waits already
  const asked = Date.now();
  expect(await replaceAt(port)(app.version, "Late")).toBe(409);
  expect(await replaceAt(port)(app.version, "Now")).toBe(204);
  expect(Date.now() - asked).toBeLessThan(2000);
  expect(app.text).toBe("Now");
});

test("a connection that shows no token ends soon", async () => {
  const { port } = await start(new FakeApp(), { authenticateWithin: 100 });
  const maya = join(port, "maya");
  await maya.synced();
  const socket = new (socketWith(`Bearer ${secret}`))(`ws://127.0.0.1:${port}`);
  await new Promise((resolve) => socket.addEventListener("close", resolve));
  maya.type("Still here");
  await vi.waitFor(() => expect(maya.isStored()).toBe(true));
  expect(maya.events).toEqual([]);
});

test("the app can replace a text for everyone who has it open", async () => {
  const app = new FakeApp();
  app.seed = [paragraph("Before")];
  const { port } = await start(app);
  const maya = join(port, "maya");
  await maya.synced();
  const replace = replaceAt(port);
  expect(await replace(1, "After")).toBe(204);
  expect(app.text).toBe("After");
  expect(app.changes.at(-1)?.userIds).toEqual(["bot"]);
  await vi.waitFor(() => expect(maya.text()).toBe("After"));
  expect(await replace(1, "Late")).toBe(409);

  // What somebody has typed and nobody has stored yet counts, too.
  const { version } = app;
  maya.type("!");
  await vi.waitFor(() => expect(maya.provider.hasUnsyncedChanges).toBe(false));
  expect(await replace(version, "Late")).toBe(409);
  expect(app.text).toBe("After!");
});

test("the service stores everything before it stops", async () => {
  const app = new FakeApp();
  const { port, service } = await start(app, { storeAfter: 60_000, storeWithin: 60_000 });
  const maya = join(port, "maya");
  await maya.synced();
  maya.type("Last words");
  await vi.waitFor(() => expect(maya.provider.hasUnsyncedChanges).toBe(false));
  await service.stop();
  expect(app.text).toBe("Last words");
});

test("a text from a newer server stays closed", async () => {
  const app = new FakeApp();
  app.schemaVersion = schemaVersion + 1;
  const { port } = await start(app);
  const maya = join(port, "maya");
  await vi.waitFor(() => expect(maya.events[0]).toBe(`refused ${reasons.unavailable}`));
  expect(app.state).toBeNull();
});

test("a text that no editor can show is refused, and stays as it is", async () => {
  const app = new FakeApp();
  const cell = { type: "tableCell", content: [], props: { textColor: "default", backgroundColor: "default", textAlignment: "left", colspan: 1, rowspan: 5 } };
  app.seed = [{ id: "t", type: "table", props: { textColor: "default" }, content: { type: "tableContent", columnWidths: [], rows: [{ cells: [cell] }] }, children: [] }];
  const { port } = await start(app);
  const maya = join(port, "maya");
  await vi.waitFor(() => expect(maya.events).toContain(`refused ${reasons.unreadable}`));
  expect(await put(port, 1, [paragraph("New")])).toBe(422);
  expect(app.state).toBeNull();
  expect(app.changes).toEqual([]);
});

/** A table whose cells are this wide and this tall. */
const tableOf = (...rows: [colspan: number, rowspan: number][][]) => ({
  id: "t",
  type: "table",
  props: { textColor: "default" },
  content: {
    type: "tableContent",
    columnWidths: [],
    rows: rows.map((cells) => ({ cells: cells.map(([colspan, rowspan]) => ({ type: "tableCell", content: [], props: { textColor: "default", backgroundColor: "default", textAlignment: "left", colspan, rowspan } })) })),
  },
  children: [],
});

test.each([
  ["cells that overlap", tableOf([[1, 1], [1, 2]], [[2, 1]])],
  ["a cell that is taller than the table", tableOf([[1, 3]])],
])("a new content with %s is refused, and changes nothing", async (_, table) => {
  const app = new FakeApp();
  app.seed = [paragraph("Before")];
  const { port } = await start(app);
  const maya = join(port, "maya");
  await maya.synced();
  const { state, version, content } = app;
  expect(await put(port, version, [paragraph("After"), table])).toBe(400);
  expect([app.state, app.version, app.content, app.changes]).toEqual([state, version, content, []]);
  expect(maya.text()).toBe("Before");
  expect(await put(port, version, [paragraph("After")])).toBe(204);
});

test("the same blocks again are no change, whatever version they come from", async () => {
  const app = new FakeApp();
  const blocks = [paragraph("Notes")];
  app.seed = blocks;
  const { port } = await start(app);
  expect(await put(port, 7, blocks)).toBe(204);
  expect(app.changes).toEqual([]);
  expect(await put(port, 1, [paragraph("Other")])).toBe(204);
  expect(app.changes).toHaveLength(1);
});
