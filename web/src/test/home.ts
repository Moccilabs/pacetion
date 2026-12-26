import type { Home, LatestActivity, YourWorkGroup, YourWorkItem } from "../api/client";
import type { ListTab } from "../screens/your-work/view";
import { jon } from "./inbox";
import type { State as Projects } from "./projects";
import { type Answer, problem } from "./server";
import type { FakeWorkItem } from "./work-items";
import { withCounts } from "./work-item-page";

const day = 86_400_000;
/** A day before or after today, in UTC. */
export const inDays = (n: number) => new Date(Date.now() + n * day).toISOString().slice(0, 10);

/** Jon commented on WEB-1. */
export const latest = (id: string, change: Partial<LatestActivity> = {}): LatestActivity => ({
  id,
  type: "comment",
  at: new Date(Date.now() - 5 * 60_000).toISOString(),
  actor: jon,
  work_item: { id: "item-WEB-1", code: "WEB-1", title: "Fix the header" },
  project: { id: "project-WEB", identifier: "WEB", name: "Website" },
  excerpt: "Looks good",
  ...change,
});

type State = Projects & { following: Record<string, boolean>; latest: LatestActivity[] };

const dues: YourWorkGroup["due"][] = ["overdue", "today", "this_week", "later", "none", "completed"];
const daysOf: Record<string, number> = { today: 1, this_week: 5, last_7_days: 7, last_30_days: 30, last_90_days: 90, all_time: 100_000 };

/** The week always ends in three days. */
function dueOf(item: FakeWorkItem, category: string): YourWorkGroup["due"] {
  if (category === "done") return "completed";
  if (!item.due_date) return "none";
  if (item.due_date < inDays(0)) return "overdue";
  if (item.due_date === inDays(0)) return "today";
  return item.due_date <= inDays(3) ? "this_week" : "later";
}

function yourWork(state: State, query: URLSearchParams): YourWorkItem[] {
  const list = (query.get("list") ?? "assigned") as ListTab;
  const me = state.user!.id;
  return state.workItems
    .filter((item) => !item.archived)
    .filter((item) => {
      const [has, created] = [item.assignee?.user_id === me, item.created_by?.user_id === me];
      return { assigned: has, created, subscribed: state.following[item.id] ?? (has || created) }[list];
    })
    .filter((item) => Date.parse(item.created_at) > Date.now() - daysOf[query.get("within") ?? "all_time"]! * day)
    .map((item) => {
      const { id, identifier, name, statuses } = state.projects.find((p) => p.id === item.project)!;
      const { version: _, ...status } = statuses.find((s) => s.id === item.status_id)!;
      return { ...withCounts(state, item), project: { id, identifier, name }, status, due: dueOf(item, status.category) };
    })
    .filter(({ due, status }) => (!query.has("due") || query.get("due") === due) && (!query.has("category") || query.get("category") === status.category) && (query.get("completed") !== "false" || status.category !== "done"))
    .toSorted((a, b) => dues.indexOf(a.due) - dues.indexOf(b.due) || (a.due_date ?? "").localeCompare(b.due_date ?? ""));
}

function home(state: State, within: string): Home {
  const count = (query: Record<string, string>) => yourWork(state, new URLSearchParams(query)).length;
  const parts = (["open", "in_progress", "done"] as const).map((category) => {
    const items = yourWork(state, new URLSearchParams({ category }));
    const due = category === "done" ? undefined : items.flatMap((item) => item.due_date ?? []).toSorted()[0];
    const creators = items.flatMap((item) => item.created_by ?? []);
    return { category, count: items.length, creators: [...new Map(creators.map((person) => [person.user_id, person])).values()].slice(0, 2), ...(due && { next_due: due }) };
  });
  const mine = new Set(yourWork(state, new URLSearchParams()).map((item) => item.cycle_id));
  return {
    joined_at: "2026-08-20T07:00:00Z",
    empty: ["assigned", "created", "subscribed"].every((list) => count({ list }) === 0),
    created: { count: count({ list: "created", within }), this_week: count({ list: "created", within: "this_week" }) },
    assigned: { count: count({ list: "assigned", within }), due_today: count({ list: "assigned", within, due: "today" }) },
    subscribed: { count: count({ list: "subscribed", within }), today: count({ list: "subscribed", within: "today" }) },
    workload: { open: parts[0]!.count + parts[1]!.count, parts },
    cycles: state.cycles
      .filter(({ id, state: now }) => now === "active" && mine.has(id))
      .map(({ id, name, ends_on }) => {
        const items = state.workItems.filter((item) => item.cycle_id === id);
        const { identifier, name: called, id: of, statuses } = state.projects.find((p) => p.id === items[0]!.project)!;
        const done = items.filter((item) => statuses.find((s) => s.id === item.status_id)?.category === "done").length;
        return { id, name, ends_on, project: { id: of, identifier, name: called }, total: items.length, completed: { count: done, percent: Math.floor((100 * done) / items.length) } };
      }),
  };
}

function team(state: State, ref: string | null): Answer {
  const found = ref ? state.projects.find((p) => p.identifier === ref && !p.archived) : state.projects.find((p) => !p.archived);
  if (!found) return ref ? problem(404, "not_found", "Not found.") : { body: { people: [], total: 0 } };
  const items = state.workItems.filter((item) => item.project === found.id && item.assignee && !item.archived);
  const people = [...new Map(items.map(({ assignee }) => [assignee!.user_id, assignee!])).values()].map((person) => {
    const theirs = items.filter((item) => item.assignee!.user_id === person.user_id);
    const done = theirs.filter((item) => found.statuses.find((s) => s.id === item.status_id)?.category === "done").length;
    return { person, assigned: theirs.length, completed: { count: done, percent: Math.floor((100 * done) / theirs.length) } };
  });
  return { body: { project: { id: found.id, identifier: found.identifier, name: found.name }, people, total: people.length } };
}

/** Answers what covers all projects: the home page and the lists of the user. */
export function answerHome(state: State, operation: string, url: URL): Answer | undefined {
  const query = url.searchParams;
  const page = <T>(items: T[]) => {
    const from = Number(query.get("cursor") ?? 0);
    const to = from + Number(query.get("limit") ?? 50);
    return { body: { items: items.slice(from, to), ...(to < items.length && { next_cursor: String(to) }) } };
  };
  switch (operation) {
    case "GET /home":
      return { body: home(state, query.get("within") ?? "last_7_days") };
    case "GET /home/team":
      return team(state, query.get("project"));
    case "GET /home/activity": {
      const show = query.get("show");
      return page(state.latest.filter((entry) => show === "all" || (entry.type === "comment" && (show === "comments" || entry.excerpt?.includes(`@${state.user!.name}`)))));
    }
    case "GET /your-work":
      return page(yourWork(state, query));
    case "GET /your-work/groups": {
      const items = yourWork(state, query);
      const groups = dues.map((due) => ({ due, count: items.filter((item) => item.due === due).length })).filter(({ count }) => count > 0);
      return { body: { groups, total: items.length } };
    }
    default:
      return undefined;
  }
}
