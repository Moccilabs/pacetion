import type { Cycle } from "../../api/client";
import { count } from "../../time";
import { fullDate } from "../work-items/view";

const day = 86_400_000;

/** How many days `to` is after `from`. */
export const daysBetween = (from: string, to: string) => Math.round((Date.parse(to) - Date.parse(from)) / day);

export const addDays = (date: string, days: number) => new Date(Date.parse(date) + days * day).toISOString().slice(0, 10);

/** What follows the last cycle, but not in the past. `more` is how many days come after the first one. */
export function nextDays(cycles: Days[], today: string, more = 13): Days {
  const first = cycles.reduce((free, { ends_on: last }) => (last >= free ? addDays(last, 1) : free), today);
  return { starts_on: first, ends_on: addDays(first, more) };
}

type Days = Pick<Cycle, "starts_on" | "ends_on">;

/** "4 Nov – 17 Nov 2026", with both years if they are not the same. */
export function daysOf({ starts_on: first, ends_on: last }: Days): string {
  if (first === last) return fullDate(first);
  return `${first.slice(0, 4) === last.slice(0, 4) ? fullDate(first).slice(0, -5) : fullDate(first)} – ${fullDate(last)}`;
}

/** Where today is in a cycle that nobody has completed: "6 days left". */
export function timeOf({ starts_on: first, ends_on: last }: Days, today: string): string {
  if (today < first) return `Starts in ${count(daysBetween(today, first), "day")}`;
  if (today > last) return `Ended ${count(daysBetween(last, today), "day")} ago`;
  return today === last ? "Last day" : `${count(daysBetween(today, last), "day")} left`;
}
