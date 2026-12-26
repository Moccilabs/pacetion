import type { Notification } from "../../api/client";
import type { InboxTab } from "../../api/queries";
import { momentOf, wallTime } from "../../timezone";
import { actorName } from "../../integrations";
import { count } from "../../time";
import { dayOf, plainDate, priorities, shortDate, today } from "../work-items/view";

export const tabs: Record<InboxTab, string> = { all: "All", mentions: "Mentions", assigned: "Assigned", unread: "Unread" };

/** What the page shows, as it stands in the URL. */
export type InboxSearch = { tab?: Exclude<InboxTab, "all">; notification?: string };

/** Reads the URL. What nobody could have chosen on the page is ignored. */
export function parseInboxSearch({ tab, notification }: Record<string, unknown>): InboxSearch {
  return {
    ...((tab === "mentions" || tab === "assigned" || tab === "unread") && { tab }),
    ...(typeof notification === "string" && /^[\w-]{1,64}$/.test(notification) && { notification }),
  };
}

export const inboxSearch = (tab: InboxTab, notification?: string): InboxSearch => ({ ...(tab !== "all" && { tab }), ...(notification && { notification }) });

/** What the notification begins with: who did it, or for a reminder when something is due. */
export function lead(item: Notification, timezone: string, now = new Date()): string {
  const { reason, due_date: due } = item;
  const day = today(timezone, now);
  if (reason === "cycle") return due ? `Cycle ${due < day ? "ended" : "ends"} ${due === day ? "today" : due === plusDays(day, 1) ? "tomorrow" : shortDate(due, day)}` : "Cycle ends soon";
  if (reason !== "due_date") return actorName(item);
  if (!due) return "Due soon";
  return due === day ? "Due today" : due === plusDays(day, 1) ? "Due tomorrow" : `Due ${shortDate(due, day)}`;
}

/** What somebody did, after their name. */
export function verb({ reason, status }: Notification): string {
  if (reason === "status") return status?.completed ? "completed" : "changed status";
  return { due_date: "", cycle: "", mention: "mentioned you", comment: "commented", assignment: "assigned you" }[reason];
}

/** The same before the code of the work item, or the name of the cycle. */
export function subject({ reason, status }: Notification): string {
  if (reason === "status") return status?.completed ? "Completed" : "Changed the status of";
  return { due_date: "Reminder for", cycle: "Reminder for", mention: "Mentioned you in", comment: "Commented on", assignment: "Assigned you" }[reason];
}

/** What the user still has to do in a cycle. */
function openIn({ state, open_count: open }: NonNullable<Notification["cycle"]>): string {
  if (state === "deleted") return "It was deleted.";
  if (state === "completed") return "It is completed.";
  return open === 0 ? "All your work items in it are done." : `You have ${count(open, "open work item")} in it.`;
}

/** The title, which is missing when somebody has deleted the page. */
export const nameOfPage = ({ title, state }: NonNullable<Notification["page"]>) => title || (state === "deleted" ? "Deleted page" : "Untitled");

/** What became of a page, if it is not there any more. */
export const pageLeft = { open: "", archived: "It was archived.", deleted: "It was deleted for good." };

/** One line about it, below the title of the work item. */
export function detail({ reason, comment, status, due_date: due, work_item: item, cycle, page, in_description: isInDescription }: Notification, timezone: string): string {
  if (cycle) return openIn(cycle);
  if (page) return pageLeft[page.state] || `Page in ${page.project}`;
  if (!item) return ""; // from a newer version
  if (item.state === "deleted") return "It was deleted for good.";
  switch (reason) {
    case "mention":
    case "comment":
      if (isInDescription) return "In the description";
      return comment?.excerpt ?? "This comment has been deleted.";
    case "assignment": {
      const parts = [item.due_date && `Due ${shortDate(item.due_date, today(timezone))}`, item.priority && item.priority !== "none" && `${priorities[item.priority]} priority`];
      return parts.filter(Boolean).join(" · ") || "No due date";
    }
    case "due_date": {
      const parts = [due && shortDate(due, today(timezone)), item.priority && item.priority !== "none" && `${priorities[item.priority]} priority`];
      return parts.filter(Boolean).join(" · ");
    }
    case "status":
      if (!status) return "";
      if (status.completed) return "Marked as done";
      return status.from === status.to ? `Back to ${status.to}` : `${status.from} → ${status.to}`;
    case "cycle":
      return "";
  }
}

/** The notifications of each day that has any, where the user is. */
export function byDay(items: Notification[], timezone: string, now = new Date()): { name: string; items: Notification[] }[] {
  const day = today(timezone, now);
  const yesterday = plusDays(day, -1);
  const nameOf = ({ at }: Notification) => {
    const its = dayOf(at, timezone);
    return its >= day ? "Today" : its === yesterday ? "Yesterday" : "Earlier";
  };
  return ["Today", "Yesterday", "Earlier"].map((name) => ({ name, items: items.filter((item) => nameOf(item) === name) })).filter((group) => group.items.length > 0);
}

/** `days` later in the calendar. */
const plusDays = (date: string, days: number) => new Date(Date.parse(`${date}T00:00:00Z`) + days * 86_400_000).toISOString().slice(0, 10);
const weekday = (date: string) => new Date(`${date}T00:00:00Z`).getUTCDay();

export type SnoozeChoice = { name: string; at: Date };

/** The times that a snooze offers, by the clocks of the user. Late in the evening nothing is left of today. */
export function snoozeChoices(timezone: string, now = new Date()): SnoozeChoice[] {
  const wall = wallTime(now, timezone);
  const day = wall.slice(0, 10);
  const hour = Number(wall.slice(11, 13));
  const later = hour < 16 ? 17 : hour + 3;
  const tomorrow = plusDays(day, 1);
  // The Monday after tomorrow, or on a Sunday it would be the same time twice.
  const monday = plusDays(tomorrow, (8 - weekday(tomorrow)) % 7 || 7);
  return [
    ...(later < 24 ? [{ name: "Later today", at: momentOf(`${day}T${later}:00`, timezone) }] : []),
    { name: "Tomorrow", at: momentOf(`${tomorrow}T09:00`, timezone) },
    { name: "Next week", at: momentOf(`${monday}T09:00`, timezone) },
  ];
}

/** "17:00" today, "Sat 09:00" in the next days, and "4 Jan 09:00" later on. */
export function clockTime(at: Date, timezone: string, now = new Date()): string {
  const [date, time] = wallTime(at, timezone).split("T") as [string, string];
  const day = today(timezone, now);
  if (date === day) return time;
  if (date > day && date < plusDays(day, 7)) return `${new Intl.DateTimeFormat("en-GB", { weekday: "short", timeZone: "UTC" }).format(new Date(`${date}T00:00:00Z`))} ${time}`;
  return `${plainDate(date, day)} ${time}`;
}

/** The proposal for a time of one's own: tomorrow morning. */
export const tomorrowMorning = (timezone: string, now = new Date()) => `${plusDays(today(timezone, now), 1)}T09:00`;
