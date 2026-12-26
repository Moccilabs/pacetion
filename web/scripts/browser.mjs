// A browser without pages, for the Go tests in cmd/pacetion/pages_test.go: it has the class that the
// web app opens texts with, and does what one line of JSON after the other says. The answers are
// lines, too. Everything that its tabs keep is in memory and lasts as long as the process.
import { createInterface } from "node:readline";
import * as Y from "yjs";
import { SharedText } from "../src/collab/shared-text.ts";

const events = new EventTarget();
globalThis.addEventListener = events.addEventListener.bind(events);
globalThis.removeEventListener = events.removeEventListener.bind(events);

/** Node sends no cookies by itself. The address of a tab names it, which the server ignores. */
const cookies = new Map();
globalThis.WebSocket = class extends WebSocket {
  constructor(url) {
    super(url, { headers: { cookie: cookies.get(new URL(url).searchParams.get("tab")) } });
  }
};

let isOffline = false;
const records = new Map();
const store = {
  load: async (person, key) => [...records.values()].filter((kept) => kept.person === person && kept.key === key),
  save: async (kept) => void records.set(kept.id, kept),
  remove: async (some) => some.forEach(({ id, update }) => (!update || records.get(id)?.update === update) && records.delete(id)),
  has: async (person) => [...records.values()].some((kept) => kept.person === person),
  forget: async (person) => records.forEach((kept, id) => kept.person === person && records.delete(id)),
};

const tabs = new Map();

const fragmentOf = (tab) => tabs.get(tab).document.getXmlFragment("blocks");
const textOf = (tab) => fragmentOf(tab).toString().replaceAll("</blockcontainer>", "\n").replace(/<[^>]*>/g, "").trimEnd();
const stateOf = (tab) => ({ ...tabs.get(tab).snapshot, text: textOf(tab), names: [...tabs.get(tab).awareness.getStates().values()].map(({ user }) => user?.name).toSorted() });

/** The text of the first block that has one. */
function lineOf(tab) {
  const container = fragmentOf(tab).get(0)?.get(0);
  const block = container?.get(0);
  if (!block) throw new Error(`no line to write in: ${fragmentOf(tab)}`);
  if (block.length === 0) block.insert(0, [new Y.XmlText()]);
  return block.get(0);
}

/** Numbers that are the same for the same seed (mulberry32). */
function randomFrom(seed) {
  let state = seed;
  return (below) => {
    state = (state + 0x6d2b79f5) | 0;
    let mixed = Math.imul(state ^ (state >>> 15), 1 | state);
    mixed = (mixed + Math.imul(mixed ^ (mixed >>> 7), 61 | mixed)) ^ mixed;
    return ((mixed ^ (mixed >>> 14)) >>> 0) % below;
  };
}

const sleep = (time) => new Promise((resolve) => setTimeout(resolve, time));

const commands = {
  open({ tab, url, path, cookie, person, schema }) {
    cookies.set(tab, cookie);
    const text = new SharedText({
      person: { id: person, name: "I choose my name", color: "#7c3aed" },
      key: path,
      url: `${url.replace("http", "ws")}/api/v1/collaboration?tab=${tab}`,
      store,
      retryAfter: 100,
      open: async () => {
        if (isOffline) throw Object.assign(new Error("offline"), { status: 0, code: "network_error" });
        const response = await fetch(`${url}${path}/open`, { method: "POST", headers: { cookie, "content-type": "application/json" }, body: JSON.stringify({ schema_version: schema }) });
        const body = await response.json();
        if (!response.ok) throw Object.assign(new Error(body.detail), { status: response.status, code: body.code });
        return body;
      },
    });
    tabs.set(tab, text);
  },
  /** Waits until all of the wanted fields of the state are as they should be, or answers how they are. */
  async wait({ tab, want, within = 20_000 }) {
    const end = Date.now() + within;
    const isThere = () => Object.entries(want).every(([name, value]) => JSON.stringify(stateOf(tab)[name]) === JSON.stringify(value));
    while (!isThere() && Date.now() < end) await sleep(10);
    return { ...stateOf(tab), isThere: isThere() };
  },
  type({ tab, text, at }) {
    const line = lineOf(tab);
    line.insert(at ?? line.length, text);
  },
  /** Closes the tab like a browser that crashes. */
  close({ tab }) {
    tabs.get(tab).destroy();
    tabs.delete(tab);
  },
  leave({ tab }) {
    tabs.get(tab).release();
  },
  offline({ on }) {
    isOffline = on;
    events.dispatchEvent(new Event(on ? "offline" : "online"));
  },
  kept: async ({ person }) => ({ isKept: await store.has(person) }),
  /** Inserts characters that nobody else inserts and removes some, at random places. Answers what should be left of its own, and what it removed. */
  async random({ tab, seed, count, first }) {
    const random = randomFrom(seed);
    const typed = [];
    const removed = new Set();
    for (let n = 0; n < count; n++) {
      const line = lineOf(tab);
      if (line.length > 0 && random(5) === 0) {
        const at = random(line.length);
        removed.add(line.toString()[at]);
        line.delete(at, 1);
      } else {
        const character = String.fromCharCode(first + typed.length);
        typed.push(character);
        line.insert(random(line.length + 1), character);
      }
      await sleep(random(30)); // oxlint-disable-line no-await-in-loop
    }
    return { typed: typed.join(""), removed: [...removed].join("") };
  },
};

for await (const line of createInterface({ input: process.stdin })) {
  const { id, do: name, ...rest } = JSON.parse(line);
  // The next command does not wait for this one.
  void (async () => {
    try {
      const answer = await commands[name](rest);
      process.stdout.write(`${JSON.stringify({ id, ...answer })}\n`);
    } catch (error) {
      process.stdout.write(`${JSON.stringify({ id, error: error.stack })}\n`);
    }
  })();
}
process.exit(0);
