import type { NewWorkItem, Priority, WorkItem } from "../api/client";
import { today } from "../screens/work-items/view";
import type { FakeProject, State } from "./projects";
import { type Answer, problem } from "./server";
import { missingIn } from "./views";
import { withCounts } from "./work-item-page";

/** `project` is its ID. */
export type FakeWorkItem = WorkItem & { project: string; archived: boolean };

/** WEB-1 belongs to the project with the identifier WEB. */
export const workItem = (code: string, title: string, fields: Partial<FakeWorkItem> = {}): FakeWorkItem => ({
  id: `item-${code}`,
  code,
  title,
  status_id: "backlog",
  priority: "none",
  label_ids: [],
  comment_count: 0,
  sub_task_count: 0,
  done_sub_task_count: 0,
  version: 1,
  created_at: "2026-12-25T00:00:00Z",
  updated_at: "2026-12-25T00:00:00Z",
  can_archive: true,
  project: `project-${code.split("-")[0]}`,
  archived: false,
  ...fields,
});

const priorities: Priority[] = ["urgent", "high", "medium", "low", "none"];

type Fields = Partial<Pick<WorkItem, "title" | "status_id" | "priority" | "label_ids">> & { [Name in "assignee_id" | "due_date" | "parent_id" | "cycle_id"]?: string | null } & { estimate?: number | null };

/** Changes the item if nobody else did before, and counts the change. */
function change(state: State, item: FakeWorkItem, { assignee_id: assignee, due_date: due, estimate, parent_id: parent, cycle_id: cycleId, ...fields }: Fields) {
  Object.assign(item, fields, { version: item.version + 1 });
  if (assignee !== undefined) {
    const person = state.members.find((m) => m.user_id === assignee);
    delete item.assignee;
    delete item.assignee_text;
    if (person) item.assignee = { user_id: person.user_id, name: person.name };
  }
  if (due !== undefined) {
    delete item.due_date;
    if (due) item.due_date = due;
  }
  if (estimate !== undefined) {
    delete item.estimate;
    if (estimate !== null) item.estimate = estimate;
  }
  if (parent !== undefined) {
    delete item.parent_id;
    if (parent) item.parent_id = parent;
  }
  if (cycleId !== undefined) {
    delete item.cycle_id;
    if (cycleId) item.cycle_id = cycleId;
  }
}

const conflictWith = (current: unknown) => problem(409, "version_conflict", "Someone else changed the same field in the meantime.", { current });

/** Puts the item somewhere else. The order of `state.workItems` is the one that people choose. */
function move(state: State, item: FakeWorkItem, { version, status_id: statusId, after, before }: { version: number; status_id: string; after?: string; before?: string }): Answer {
  if (version !== item.version) return conflictWith(item);
  const next = state.workItems.find(({ id }) => id === (after ?? before));
  if ((after ?? before) && (!next || next.archived || next.status_id !== statusId)) return problem(409, "place_gone", "Someone else has moved the one next to it.", { current: item });
  const others = state.workItems.filter((other) => other !== item);
  others.splice(next ? others.indexOf(next) + (after ? 1 : 0) : others.length, 0, item);
  state.workItems = others;
  change(state, item, { status_id: statusId });
  return { body: item };
}

/** Answers the operations about work items. `part` is the part of the path after the project, or the item. */
export function answerWorkItems(state: State, method: string, part: string | undefined, project: FakeProject | undefined, url: URL, body: unknown, action?: string): Answer | undefined {
  if (project) {
    if (part === "people") return { body: { items: state.members.map(({ user_id, name }) => ({ user_id, name })) } };
    if (method === "POST") {
      const { title, status_id: statusId, priority, ...fields } = body as NewWorkItem;
      const number = state.workItems.filter((item) => item.project === project.id).length + 1;
      const item = workItem(`${project.identifier}-${number}`, title, { priority, status_id: statusId ?? project.statuses[0]!.id, project: project.id });
      change(state, item, fields);
      item.version = 1;
      state.workItems.push(item);
      return { status: 201, body: item };
    }
    return part === "work-items" ? list(state, project, url) : groups(state, project, url);
  }
  const find = (id: string) => state.workItems.find((item) => item.id === id);
  switch (`${method} ${part ?? ""}`) {
    case "PATCH ": {
      const { items, ...fields } = body as Fields & { items: { id: string; version: number }[] };
      const found = items.map(({ id }) => find(id)!);
      const changed = found.filter((item, n) => item.version !== items[n]!.version);
      if (changed.length > 0) return conflictWith(changed);
      for (const item of found) change(state, item, fields);
      return { body: { items: found } };
    }
    case "POST archive":
    case "POST restore":
      for (const id of (body as { ids: string[] }).ids) find(id)!.archived = part === "archive";
      return { status: 204 };
    default: {
      const item = find(part ?? "");
      if (item && action === "move") return move(state, item, body as Parameters<typeof move>[2]);
      if (method !== "PATCH" || !item) return undefined;
      const { version, ...fields } = body as Fields & { version: number };
      if (version !== item.version) return conflictWith(item);
      change(state, item, fields);
      return { body: item };
    }
  }
}

function filtered(state: State, project: FakeProject, { searchParams }: URL): FakeWorkItem[] {
  const some = (name: string, ...values: string[]) => {
    const wanted = searchParams.get(name)?.split(",");
    return !wanted || values.some((value) => wanted.includes(value));
  };
  const done = (item: WorkItem) => project.statuses.find((s) => s.id === item.status_id)?.category === "done";
  return state.workItems.filter(
    (item) =>
      item.project === project.id &&
      !item.archived &&
      (!searchParams.has("parent") || item.parent_id === searchParams.get("parent")) &&
      some("status", item.status_id) &&
      some("priority", item.priority) &&
      some("assignee", item.assignee?.user_id ?? "none", ...(item.assignee && item.assignee.user_id === state.user?.id ? ["me"] : [])) &&
      some("due", ...dueOf(state, item, done(item))) &&
      some("label", ...item.label_ids) &&
      some("cycle", item.cycle_id ?? "none", ...state.cycles.filter((c) => c.id === item.cycle_id && c.state === "active").map(() => "active")) &&
      item.title.toLowerCase().includes((searchParams.get("title") ?? "").toLowerCase()) &&
      (searchParams.get("completed") !== "false" || !done(item)),
  );
}

/** The week of the fake server begins on Monday. */
function dueOf({ user }: State, { due_date: due }: WorkItem, done: boolean): string[] {
  if (!due) return ["none"];
  const now = today(user?.timezone ?? "");
  const monday = new Date(`${now}T00:00:00Z`);
  monday.setUTCDate(monday.getUTCDate() - ((monday.getUTCDay() + 6) % 7));
  const sunday = new Date(monday);
  sunday.setUTCDate(monday.getUTCDate() + 6);
  const [first, last] = [monday, sunday].map((day) => day.toISOString().slice(0, 10)) as [string, string];
  return [...(due < now && !done ? ["overdue"] : []), ...(due >= first && due <= last ? ["this_week"] : [])];
}

const keysOf = (item: WorkItem, by: string | null): string[] =>
  by === "label" ? item.label_ids : by === "cycle" ? [item.cycle_id ?? "none"] : [by === "priority" ? item.priority : by === "assignee" ? (item.assignee?.user_id ?? "none") : item.status_id];

function list(state: State, project: FakeProject, url: URL): Answer {
  const group = url.searchParams.get("group");
  const found = filtered(state, project, url).filter((item) => !group || keysOf(item, url.searchParams.get("group_by")).includes(group));
  const sorted = found.toSorted((a, b) => {
    if (url.searchParams.get("sort") === "manual") return 0;
    if (url.searchParams.get("sort") === "created") return state.workItems.indexOf(b) - state.workItems.indexOf(a);
    if (url.searchParams.get("sort") === "priority") return priorities.indexOf(a.priority) - priorities.indexOf(b.priority);
    const back = url.searchParams.get("order") === "desc" ? -1 : 1;
    if (url.searchParams.get("sort") === "title") return back * a.title.localeCompare(b.title);
    if (url.searchParams.get("sort") === "number") return back * (Number(a.code.split("-")[1]) - Number(b.code.split("-")[1]));
    return back * (a.due_date ?? "9999").localeCompare(b.due_date ?? "9999");
  });
  const from = Number(url.searchParams.get("cursor") ?? 0);
  const to = from + Number(url.searchParams.get("limit") ?? 50);
  return { body: { items: sorted.slice(from, to).map((item) => withCounts(state, item)), ...(to < sorted.length && { next_cursor: String(to) }) } };
}

function groups(state: State, project: FakeProject, url: URL): Answer {
  const by = url.searchParams.get("group_by");
  const items = filtered(state, project, url);
  const keys = [...new Set(items.flatMap((item) => keysOf(item, by)))];
  const order = by === "status" ? project.statuses.map((s) => s.id) : by === "priority" ? priorities : keys;
  const nameOf = (key: string) => state.members.find((m) => m.user_id === key)?.name ?? state.cycles.find((c) => c.id === key)?.name ?? key;
  const found = order
    .filter((key) => keys.includes(key))
    .map((key) => {
      const its = items.filter((item) => keysOf(item, by).includes(key));
      return { key, name: nameOf(key), count: its.length, estimate: its.reduce((sum, item) => sum + (item.estimate ?? 0), 0) };
    });
  const missing = missingIn(state, project, (filter) => url.searchParams.get(filter)?.split(",") ?? []);
  return { body: { groups: found, missing, total: state.workItems.filter((item) => item.project === project.id && !item.archived).length } };
}
