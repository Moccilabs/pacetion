import type { ViewSettings } from "../../api/client";
import { type Filters, type FilterSearch, filterNames, type Grouping, groupings, isKey, parseFilters, readFilters, writeFilters } from "../work-items/view";

export const sorts = {
  number: "ID",
  title: "Title",
  status: "Status",
  priority: "Priority",
  assignee: "Assignee",
  estimate: "Estimate",
  due_date: "Due date",
  cycle: "Cycle",
  created: "Created",
  updated: "Last updated",
  manual: "Manual",
};
export type Sort = keyof typeof sorts;
export type Direction = "asc" | "desc";

export type ColumnName = ViewSettings["columns"][number];

/** What a table can show next to the ID and the title, in the order of the menu. `heading` is for the narrow ones. */
export const columns: Record<ColumnName, { name: string; heading?: string; width: number; sort?: Sort }> = {
  status: { name: "Status", width: 130, sort: "status" },
  priority: { name: "Priority", width: 100, sort: "priority" },
  assignee: { name: "Assignee", width: 140, sort: "assignee" },
  labels: { name: "Labels", width: 130 },
  estimate: { name: "Estimate", heading: "Est.", width: 56, sort: "estimate" },
  due_date: { name: "Due date", heading: "Due", width: 86, sort: "due_date" },
  cycle: { name: "Cycle", width: 140, sort: "cycle" },
  created: { name: "Created", width: 100, sort: "created" },
  updated: { name: "Last updated", heading: "Updated", width: 110, sort: "updated" },
};

/** Everything that a view keeps, with all values. */
export type Sheet = Filters & { group: Grouping | "none"; sort: Sort; order: Direction; columns: ColumnName[] };

/** The most urgent and the newest come first, as the server sorts without a direction. */
export const usualOrder = (sort: Sort): Direction => (sort === "priority" || sort === "created" || sort === "updated" ? "desc" : "asc");

const usual: Sheet = {
  ...readFilters({}),
  group: "none",
  sort: "due_date",
  order: "asc",
  columns: ["status", "priority", "assignee", "labels", "estimate", "due_date"],
};

export type BuiltIn = "all-work" | "my-open" | "high-priority" | "due-this-week";

/** The views that every project has. Nobody can change them. */
export const builtIn: Record<BuiltIn, { name: string; sheet: Sheet }> = {
  "all-work": { name: "All work", sheet: usual },
  "my-open": { name: "My open", sheet: { ...usual, assignee: ["me"], completed: false } },
  "high-priority": { name: "High priority", sheet: { ...usual, priority: ["urgent", "high"], completed: false } },
  "due-this-week": { name: "Due this week", sheet: { ...usual, due: ["this_week"], completed: false } },
};

export const isBuiltIn = (view: string): view is BuiltIn => isKey(builtIn, view);

export const sheetOf = (settings: ViewSettings): Sheet => ({
  title: settings.title ?? "",
  completed: settings.completed,
  scope: settings.scope ?? "",
  status: settings.status ?? [],
  priority: settings.priority ?? [],
  assignee: settings.assignee ?? [],
  label: settings.label ?? [],
  cycle: settings.cycle ?? [],
  due: settings.due ?? [],
  group: settings.group_by,
  sort: settings.sort,
  order: settings.order ?? usualOrder(settings.sort),
  columns: settings.columns,
});

export function settingsOf({ title, completed, scope, group, sort, order, columns: shown, ...filters }: Sheet): ViewSettings {
  const chosen = Object.fromEntries(filterNames.filter((name) => filters[name].length > 0).map((name) => [name, filters[name]])) as Pick<ViewSettings, (typeof filterNames)[number]>;
  return { format: 1, ...chosen, completed, ...(title && { title }), ...(scope && { scope }), group_by: group, sort, order, columns: shown };
}

/** The order in which filters were chosen means nothing, unlike the one of the columns. */
const canonical = (sheet: Sheet) => JSON.stringify([...filterNames.map((name) => sheet[name].toSorted()), sheet.title, sheet.completed, sheet.scope, sheet.group, sheet.sort, sheet.order, sheet.columns]);
export const isSame = (a: Sheet, b: Sheet) => canonical(a) === canonical(b);

/**
 * What somebody changed and has not saved, as it stands in the URL: all settings, because the view
 * can change meanwhile. `from` is the version that they started with, or 0 for a view that is
 * always the same.
 */
export type ViewSearch = FilterSearch & { from?: number; group?: Grouping; sort?: Sort; order?: Direction; columns?: string };

/** Reads the URL. What nobody could have chosen on the page is ignored. */
export function parseViewSearch(search: Record<string, unknown>): ViewSearch {
  const from = search.from;
  if (typeof from !== "number" || !Number.isSafeInteger(from) || from < 0) return {};
  const parsed: ViewSearch = { from, ...parseFilters(search) };
  if (isKey(groupings, search.group)) parsed.group = search.group;
  if (isKey(sorts, search.sort) && search.sort !== usual.sort) parsed.sort = search.sort;
  if ((search.order === "asc" || search.order === "desc") && search.order !== usualOrder(parsed.sort ?? usual.sort)) parsed.order = search.order;
  if (typeof search.columns === "string") {
    const shown = [...new Set(search.columns.split(","))].filter((name) => isKey(columns, name));
    if (shown.join() !== usual.columns.join() && (shown.length > 0 || search.columns === "none")) parsed.columns = shown.join() || "none";
  }
  return parsed;
}

/** The changed settings in the URL, or nothing if it has none. */
export function changedSheet(search: ViewSearch): Sheet | undefined {
  if (search.from === undefined) return undefined;
  const sort = search.sort ?? usual.sort;
  const shown = search.columns === "none" ? [] : search.columns?.split(",");
  return { ...readFilters(search), group: search.group ?? "none", sort, order: search.order ?? usualOrder(sort), columns: (shown as ColumnName[] | undefined) ?? usual.columns };
}

export const searchOfSheet = (sheet: Sheet, from: number): ViewSearch =>
  parseViewSearch({ ...writeFilters(sheet), from, group: sheet.group, sort: sheet.sort, order: sheet.order, columns: sheet.columns.join(",") || "none" });
