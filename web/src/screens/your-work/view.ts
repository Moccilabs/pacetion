import type { YourWorkGroup, YourWorkItem } from "../../api/client";
import type { LatestFilter, Period, YourWorkFilters } from "../../api/queries";
import { latestFilters } from "../home/activity";
import { type HomeSearch, parseHomeSearch } from "../home/period";

export const tabs = { summary: "Summary", assigned: "Assigned", created: "Created", subscribed: "Subscribed", activity: "Activity" };
export type Tab = keyof typeof tabs;
/** The tabs with work items. */
export type ListTab = "assigned" | "created" | "subscribed";

type Category = YourWorkItem["status"]["category"];
/** What statuses mean, whatever a project calls them. */
export const categories: Record<Category, string> = { open: "Not started", in_progress: "In progress", done: "Completed" };

/** In the order in which they come. */
export const dues: Record<YourWorkGroup["due"], string> = {
  overdue: "Overdue",
  today: "Today",
  this_week: "This week",
  later: "Later",
  none: "No due date",
  completed: "Completed",
};

type Within = Exclude<Period | "today" | "this_week", "all_time">;
export const withins: Record<Within, string> = { today: "today", this_week: "this week", last_7_days: "in the last 7 days", last_30_days: "in the last 30 days", last_90_days: "in the last 90 days" };

/** What a list leaves out, as it stands in the URL. */
export type ListSearch = {
  within?: Within;
  due?: YourWorkGroup["due"];
  category?: Category;
  /** Completed work items only show up when the URL asks for them. */
  completed?: true;
};

/** What the page shows, as it stands in the URL. Everything that is missing is as usual. */
export type WorkSearch =
  | ({ tab?: Exclude<ListTab, "assigned"> } & ListSearch)
  | ({ tab: "summary" } & HomeSearch)
  | { tab: "activity"; show?: Exclude<LatestFilter, "all"> };

const isKey = <T extends object>(object: T, key: unknown): key is keyof T => typeof key === "string" && Object.hasOwn(object, key);

/** Reads the URL. What nobody could have chosen on the page is ignored. */
export function parseWorkSearch(search: Record<string, unknown>): WorkSearch {
  const { tab, show, within, due, category, completed } = search;
  if (tab === "summary") return { tab, ...parseHomeSearch(search) };
  if (tab === "activity") return { tab, ...(isKey(latestFilters, show) && show !== "all" && { show }) };
  return {
    ...((tab === "created" || tab === "subscribed") && { tab }),
    ...(isKey(withins, within) && { within }),
    ...(isKey(dues, due) && { due }),
    ...(isKey(categories, category) && { category }),
    ...(completed === true && { completed }),
  };
}

/** The filters for the server. Whoever asks for completed work items by name gets them. */
export const filtersOf = (list: ListTab, { within, due, category, completed }: ListSearch): YourWorkFilters => ({
  list,
  ...(within && { within }),
  ...(due && { due }),
  ...(category && { category }),
  completed: completed === true || category === "done" || due === "completed",
});
