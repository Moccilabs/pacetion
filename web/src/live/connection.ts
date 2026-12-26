import { inboxChanged, type Signal } from "./signals";

/**
 * What the tabs of one browser tell each other. "reload" means that signals may be missing, and
 * "refused" that the server does not let the user follow the workspace, at least right now.
 */
export type Message = { signal: Signal } | "reload" | "refused";

/** The server says something every 25 seconds. After this long the connection only looks alive. */
const maxSilence = 60_000;
const checkEvery = 10_000;
const minRetry = 1000;
const maxRetry = 10_000;
/** Allows for changes that began before a page was loaded and were saved after. The server does the same. */
const overlap = 2000;

/**
 * How a new tab finds out whether it has missed something: it says how many milliseconds ago it
 * was loaded, and the connected tab names it if so. This has a channel of its own, because the
 * other tabs have nothing to do with it, and those with an older version do not know it.
 */
type Joining = { tab: string; loadedAgo: number } | { missed: string };

/**
 * Follows a workspace until `stopped`. However many tabs of a browser do this under the same
 * name, only one of them is connected and passes everything on. When it closes, another one
 * takes over.
 */
export function follow(name: string, url: string, onMessage: (message: Message) => void, stopped: AbortSignal) {
  const tabs = new BroadcastChannel(name);
  tabs.addEventListener("message", (event: MessageEvent<Message>) => onMessage(event.data));
  let toldAt = -Infinity;
  const tell = (message: Message) => {
    if (stopped.aborted) return;
    // A tab that joins after the stream was opened loads its inbox later than that anyway.
    if (typeof message === "string" || message.signal !== inboxChanged) toldAt = performance.now();
    onMessage(message);
    // The rule means windows. A channel has no origin to name.
    // oxlint-disable-next-line unicorn/require-post-message-target-origin
    tabs.postMessage(message);
  };
  stopped.addEventListener("abort", () => tabs.close());

  // Browsers only have locks on https and localhost.
  if (!(navigator.locks as LockManager | undefined)) {
    followWhileVisible(url, onMessage, stopped);
    return;
  }
  let isLeader = false;
  const self = crypto.randomUUID();
  const joining = new BroadcastChannel(`${name} joining`);
  joining.addEventListener("message", ({ data }: MessageEvent<Joining>) => {
    if ("missed" in data) {
      if (data.missed === self) onMessage("reload");
      return;
    }
    // This tab has told everyone what changed since it was loaded itself, because the server
    // looks back that far. It knows nothing of what a tab that is older has missed before.
    const now = performance.now();
    // oxlint-disable-next-line unicorn/require-post-message-target-origin
    if (isLeader && (data.loadedAgo > now || now - toldAt <= data.loadedAgo + overlap)) joining.postMessage({ missed: data.tab } satisfies Joining);
  });
  // oxlint-disable-next-line unicorn/require-post-message-target-origin
  joining.postMessage({ tab: self, loadedAgo: performance.now() } satisfies Joining);
  stopped.addEventListener("abort", () => joining.close());

  navigator.locks
    .request(name, { signal: stopped }, () => {
      isLeader = true;
      const disconnect = connect(url, tell);
      return new Promise<void>((release) => {
        stopped.addEventListener("abort", () => {
          disconnect();
          release();
        });
      });
    })
    .catch(() => {}); // stopped while it was another tab's turn
}

/** Without locks every tab is on its own. Only visible ones connect, because a browser has few connections. */
function followWhileVisible(url: string, onMessage: (message: Message) => void, stopped: AbortSignal) {
  let disconnect: (() => void) | undefined;
  const update = () => {
    if (document.visibilityState === "visible" && !stopped.aborted) disconnect ??= connect(url, onMessage);
    else {
      disconnect?.();
      disconnect = undefined;
    }
  };
  document.addEventListener("visibilitychange", update, { signal: stopped });
  stopped.addEventListener("abort", update);
  update();
}

/**
 * Keeps a stream open, and returns how to end it. The server knows what has changed since the
 * page was loaded, but not of changes to the inbox, so that one loads again whenever a stream was
 * opened. After every interruption the whole page has to.
 */
function connect(url: string, tell: (message: Message) => void): () => void {
  let source: EventSource;
  let retry = minRetry;
  let again: ReturnType<typeof setTimeout> | undefined;
  let heard = Date.now();
  let missed = false;

  const open = () => {
    clearTimeout(again);
    again = undefined;
    heard = Date.now();
    source = new EventSource(`${url}?loaded_ago=${Math.round(performance.now())}`);
    source.addEventListener("open", () => {
      heard = Date.now();
      retry = minRetry;
      tell(missed ? "reload" : { signal: inboxChanged });
      missed = false;
    });
    source.addEventListener("heartbeat", () => {
      heard = Date.now();
    });
    source.addEventListener("reset", () => {
      heard = Date.now();
      tell("reload");
    });
    source.addEventListener("signal", (event) => {
      heard = Date.now();
      tell({ signal: JSON.parse(event.data as string) as Signal });
    });
    source.addEventListener("error", () => {
      missed = true;
      // While the server is out of reach, the browser tries again by itself. After any other
      // answer than a stream it gives up: from a proxy, or because the access has ended.
      if (source.readyState !== EventSource.CLOSED || again) return;
      again = setTimeout(open, retry);
      retry = Math.min(retry * 2, maxRetry);
      tell("refused");
    });
  };
  const reopen = () => {
    source.close();
    missed = true;
    open();
  };
  open();

  // A laptop that wakes up in another network never hears that the old connection is gone.
  const watch = setInterval(() => {
    if (!again && Date.now() - heard > maxSilence) reopen();
  }, checkEvery);
  window.addEventListener("online", reopen);
  return () => {
    clearInterval(watch);
    clearTimeout(again);
    window.removeEventListener("online", reopen);
    source.close();
  };
}
