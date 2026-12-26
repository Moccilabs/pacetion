import type { InboxCounts, Notification, NotificationSettings } from "../api/client";
import type { InboxTab } from "../api/queries";
import { type Answer, problem } from "./server";

/** Two people whose names the inbox shows. */
export const jon = { user_id: "u2", name: "Jon Dimas" };
export const maya = { user_id: "u3", name: "Maya Arif" };

export const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();

/** Jon mentioned the user in a comment on WEB-1. */
export const notification = (id: string, change: Partial<Notification> = {}): Notification => ({
  id,
  reason: "mention",
  at: ago(10),
  actor: jon,
  work_item: { id: "item-WEB-1", code: "WEB-1", title: "Fix the header", state: "open", priority: "none" },
  comment: { id: "c1", excerpt: "@Rafi Pratama can you look at this?" },
  read: false,
  done: false,
  ...change,
});

/** What applies to somebody who has not chosen anything. Without an address the installation sends no email. */
export const settings = (address: string | undefined): NotificationSettings => {
  const kind = (name: NotificationSettings["kinds"][number]["kind"], email: boolean) => ({ kind: name, in_app: true, ...(address && { email }) });
  return { ...(address && { email: { address, enabled: true } }), kinds: [kind("mention", true), kind("assignment", true), kind("status", false), kind("comment", false), kind("due_date", true), kind("cycle", true)] };
};

/** The settings after a request that changes some of them, or none. */
export function changed(before: NotificationSettings, body: unknown): NotificationSettings {
  const { email_enabled: email, slack_enabled: slack, kinds = [] } = (body ?? {}) as { email_enabled?: boolean; slack_enabled?: boolean; kinds?: NotificationSettings["kinds"] };
  return {
    ...(before.email && { email: { ...before.email, enabled: email ?? before.email.enabled } }),
    ...(before.slack && { slack: { ...before.slack, enabled: slack ?? before.slack.enabled } }),
    kinds: before.kinds.map((its) => ({ ...its, ...kinds.find(({ kind }) => kind === its.kind) })),
  };
}

type State = { inbox: Notification[]; following: Record<string, boolean> };

const inTab: Record<InboxTab, (item: Notification) => boolean> = {
  all: () => true,
  mentions: ({ reason }) => reason === "mention",
  assigned: ({ reason }) => reason === "assignment",
  unread: ({ read }) => !read,
};

const shown = ({ inbox }: State) => inbox.filter((item) => !item.done && !item.snoozed_until).toSorted((a, b) => Date.parse(b.at) - Date.parse(a.at));

export function countsOf(state: State): InboxCounts {
  const items = shown(state);
  const count = (tab: InboxTab) => items.filter(inTab[tab]).length;
  return { all: count("all"), mentions: count("mentions"), assigned: count("assigned"), unread: count("unread"), ...(items[0] && { newest_at: items[0].at }) };
}

/** Answers what is about the inbox, and about following a work item. `parts` is the path below the workspace. */
export function answerInbox(state: State, method: string, parts: string[], url: URL, body: unknown): Answer | undefined {
  const [area, id = "", part] = parts;
  if (area === "work-items" && part === "subscription") {
    if (method === "PUT") state.following[id] = (body as { following: boolean }).following;
    return { body: { following: state.following[id] ?? false } };
  }
  if (area !== "inbox") return undefined;
  switch (`${method} ${id}`) {
    case "GET ": {
      const items = shown(state).filter(inTab[(url.searchParams.get("tab") ?? "all") as InboxTab]);
      const from = Number(url.searchParams.get("cursor") ?? 0);
      return { body: { items: items.slice(from, from + 30), ...(items.length > from + 30 && { next_cursor: String(from + 30) }) } };
    }
    case "GET counts":
      return { body: countsOf(state) };
    case "POST read": {
      const { until } = body as { until: string };
      state.inbox = state.inbox.map((item) => (item.at <= until ? { ...item, read: true } : item));
      return { status: 204 };
    }
  }
  const found = state.inbox.find((item) => item.id === id);
  if (!found) return problem(404, "not_found", "Not found.");
  if (method === "GET") return { body: found };
  const change = body as { read?: boolean; done?: boolean; snoozed_until?: string };
  if (change.snoozed_until && Date.parse(change.snoozed_until) <= Date.now()) {
    return problem(422, "validation_failed", "Check the highlighted fields.", { errors: [{ location: "body.snoozed_until", message: "choose a time in the future" }] });
  }
  const { snoozed_until: _, ...rest } = found;
  const next = { ...rest, ...(change.done && { read: true }), ...change, ...(change.snoozed_until && { read: false }) };
  state.inbox = state.inbox.map((item) => (item === found ? next : item));
  return { status: 204 };
}
