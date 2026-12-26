import { useMemo } from "react";
import type { Priority } from "../../api/client";

export const layouts = { list: "List", board: "Board" };
export type Layout = keyof typeof layouts;

/** The most urgent first, as the server sorts them. */
export const priorities: Record<Priority, string> = { urgent: "Urgent", high: "High", medium: "Medium", low: "Low", none: "No priority" };

export const groupings = { status: "Status", priority: "Priority", assignee: "Assignee", cycle: "Cycle" };
export type Grouping = keyof typeof groupings;

export const orders = { due_date: "Due date", priority: "Priority", created: "Created", updated: "Last updated", manual: "Manual" };
export type Order = keyof typeof orders;

/** Stands for work items without an assignee, for the server too. */
export const nobody = "none";

/** Stands for whoever looks, for the server too. */
export const me = "me";

/** Stand for work items without a cycle, and in one that is active, for the server too. */
export const noCycle = "none";
export const activeCycle = "active";

/** The scope of the work items that came into a cycle after its first day. Any other scope is the earlier cycle that they come from. */
export const addedLater = "added";

/** What the due date can be, for the server too. The workspace decides when a week starts. */
export const dueDates = { overdue: "Overdue", this_week: "This week", none: "No due date" };

export const filterNames = ["status", "priority", "assignee", "label", "cycle", "due"] as const;
export type FilterName = (typeof filterNames)[number];

/** Which work items there are. A list, a board and a saved view have the same filters, but only a view filters by due date. */
export type Filters = { title: string; completed: boolean; scope: string } & Record<FilterName, string[]>;

/** What the page shows, as it stands in the URL. Everything that is missing is as usual. */
export type ListSearch = { layout?: Layout; group?: Grouping; sort?: Order } & Omit<FilterSearch, "due">;
export type FilterSearch = { title?: string; completed?: false; /** Only together with one cycle. */ scope?: string } & Partial<Record<FilterName, string>>;

/** The same with all values, for the page. A board always has statuses as columns, in the order that people choose. */
export type View = { layout: Layout; group: Grouping; sort: Order } & Filters;

export const maxTitle = 255;

/** The most points that a work item can have. */
export const maxEstimate = 100;

export const isKey = <T extends object>(object: T, key: unknown): key is keyof T => typeof key === "string" && Object.hasOwn(object, key);

const isId = /^[\w-]{1,64}$/;

/** Only a single cycle has changes of its scope. */
const hasScope = (cycle: string | undefined) => cycle !== undefined && !cycle.includes(",") && cycle !== noCycle && cycle !== activeCycle;

/** Reads the URL. What nobody could have chosen on the page is ignored. */
export function parseSearch(search: Record<string, unknown>): ListSearch {
  const parsed: ListSearch = {};
  if (isKey(layouts, search.layout) && search.layout !== "list") parsed.layout = search.layout;
  if (isKey(groupings, search.group) && search.group !== "status") parsed.group = search.group;
  if (isKey(orders, search.sort) && search.sort !== "due_date") parsed.sort = search.sort;
  const { due: _, ...filters } = parseFilters(search);
  return { ...parsed, ...filters };
}

/** The part of the URL that says which work items there are. */
export function parseFilters(search: Record<string, unknown>): FilterSearch {
  const parsed: FilterSearch = {};
  for (const name of filterNames) {
    const values = typeof search[name] === "string" ? search[name].split(",") : [];
    const known = values.filter((value) => (name === "priority" ? isKey(priorities, value) : name === "due" ? isKey(dueDates, value) : isId.test(value)));
    if (known.length > 0) parsed[name] = [...new Set(known)].join(",");
  }
  if (hasScope(parsed.cycle) && typeof search.scope === "string" && isId.test(search.scope)) parsed.scope = search.scope;
  // The router reads a title of digits as a number.
  const title = String(search.title ?? "").trim().slice(0, maxTitle);
  if (title) parsed.title = title;
  if (search.completed === false) parsed.completed = false;
  return parsed;
}

export const viewOf = (search: ListSearch): View => ({
  layout: search.layout ?? "list",
  group: search.group ?? "status",
  sort: search.sort ?? "due_date",
  ...readFilters(search),
});

export const readFilters = (search: FilterSearch): Filters => ({
  title: search.title ?? "",
  completed: search.completed ?? true,
  status: search.status?.split(",") ?? [],
  priority: search.priority?.split(",") ?? [],
  assignee: search.assignee?.split(",") ?? [],
  label: search.label?.split(",") ?? [],
  cycle: search.cycle?.split(",") ?? [],
  due: search.due?.split(",") ?? [],
  scope: search.scope ?? "",
});

/** The parameters of the URL for a view, without those that are as usual. */
export const searchOf = (view: View): ListSearch =>
  parseSearch({ ...view, ...writeFilters(view) });

export const writeFilters = (filters: Filters): Record<string, unknown> => ({
  title: filters.title,
  completed: filters.completed,
  scope: filters.scope,
  ...Object.fromEntries(filterNames.map((name) => [name, filters[name].join(",")])),
});

/** What the page of a work item has to know about the list that it was opened from. The same view is the same object. */
export const useListOf = (view: View): ListSearch => {
  const list = JSON.stringify(searchOf(view));
  return useMemo(() => JSON.parse(list) as ListSearch, [list]);
};

/** The filters for the server. */
export const filtersOf = (view: Filters) => ({
  ...(view.status.length > 0 && { status: view.status }),
  ...(view.priority.length > 0 && { priority: view.priority as Priority[] }),
  ...(view.assignee.length > 0 && { assignee: view.assignee }),
  ...(view.label.length > 0 && { label: view.label }),
  ...(view.cycle.length > 0 && { cycle: view.cycle }),
  ...(view.due.length > 0 && { due: view.due as (keyof typeof dueDates)[] }),
  ...(view.scope && { scope: view.scope }),
  ...(view.title && { title: view.title }),
  ...(!view.completed && { completed: false }),
});

/** Today where the user is, or where the browser is for someone who has not chosen a timezone. */
export function today(timezone: string, now = new Date()): string {
  const format = (timeZone?: string) => new Intl.DateTimeFormat("en-CA", { timeZone, year: "numeric", month: "2-digit", day: "2-digit" }).format(now);
  try {
    return format(timezone || undefined);
  } catch {
    return format(); // the server knows more timezones than this browser
  }
}

/** The day of a moment where the user is. */
export const dayOf = (at: string, timezone: string) => today(timezone, new Date(at));

/** "4 Nov 2026" */
export const fullDate = (date: string) => new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" }).format(new Date(`${date}T00:00:00Z`));

/** "4 Nov", or "4 Nov 2025" when the year is another one than in `now`. */
export const plainDate = (date: string, now: string) => (date.slice(0, 4) === now.slice(0, 4) ? fullDate(date).slice(0, -5) : fullDate(date));

/** "12 Nov", or "12 Nov ’27" when the year is another one than in `now`. A due date is the same day everywhere. */
export function shortDate(date: string, now: string): string {
  const day = new Intl.DateTimeFormat("en-GB", { day: "2-digit", month: "short", timeZone: "UTC" }).format(new Date(`${date}T00:00:00Z`));
  return date.slice(0, 4) === now.slice(0, 4) ? day : `${day} ’${date.slice(2, 4)}`;
}
