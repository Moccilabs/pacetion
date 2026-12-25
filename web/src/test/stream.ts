import type { Signal } from "../live/signals";

/** jsdom has no EventSource. Tests decide what this one hears; `streams` are the ones that are open. */
export const streams: FakeEventSource[] = [];

export class FakeEventSource extends EventTarget {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  readonly url: string;
  readyState = 0;
  constructor(url: string) {
    super();
    this.url = url;
    streams.push(this);
  }
  close() {
    this.readyState = 2;
    if (streams.includes(this)) streams.splice(streams.indexOf(this), 1);
  }
  /** The server answers. */
  connect() {
    this.readyState = 1;
    this.dispatchEvent(new Event("open"));
  }
  /** The connection breaks, and the browser tries again by itself. */
  drop() {
    this.readyState = 0;
    this.dispatchEvent(new Event("error"));
  }
  /** The server answers with something else than a stream. */
  refuse() {
    this.close();
    this.dispatchEvent(new Event("error"));
  }
  send(name: string, data: unknown = {}) {
    this.dispatchEvent(new MessageEvent(name, { data: JSON.stringify(data) }));
  }
  signal(type: string, project = "project-WEB") {
    const signal: Signal = { id: crypto.randomUUID(), type, project_id: project, subject_id: "x" };
    this.send("signal", signal);
  }
}

/** The tabs of one browser wait for each other. Here they are all in one window. */
const queues = new Map<string, Promise<unknown>>();
export const fakeLocks = {
  request(name: string, { signal }: { signal: AbortSignal }, task: () => Promise<unknown>) {
    const turn = (queues.get(name) ?? Promise.resolve()).then(() => (signal.aborted ? Promise.reject(signal.reason as Error) : task()));
    queues.set(name, turn.catch(() => {}));
    return turn;
  },
};
