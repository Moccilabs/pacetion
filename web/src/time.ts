const minute = 60_000;
const hour = 60 * minute;
const day = 24 * hour;

/** The server writes a user's activity at most once in this time. */
const onlineFor = 5 * minute;

export const isOnline = (lastActiveAt: string | undefined, now = Date.now()) =>
  lastActiveAt !== undefined && now - Date.parse(lastActiveAt) < onlineFor;

export function lastActive(at: string | undefined, now = Date.now()): string {
  if (at === undefined) return "Never";
  if (isOnline(at, now)) return "Online";
  const ago = shortTimeAgo(at, now);
  return ago === "yesterday" ? "Yesterday" : ago;
}

/** For narrow places, and after another word: "2h ago". */
export function shortTimeAgo(at: string, now = Date.now()): string {
  const ago = now - Date.parse(at);
  if (ago < minute) return "just now";
  if (ago < hour) return `${Math.floor(ago / minute)}m ago`;
  if (ago < day) return `${Math.floor(ago / hour)}h ago`;
  if (ago < 2 * day) return "yesterday";
  if (ago < 7 * day) return `${Math.floor(ago / day)}d ago`;
  return `${Math.floor(ago / (7 * day))}w ago`;
}

/** For a time in the past: "2 hours ago". */
export function timeAgo(at: string, now = Date.now()): string {
  const ago = now - Date.parse(at);
  if (ago < minute) return "just now";
  if (ago < hour) return `${count(Math.floor(ago / minute), "minute")} ago`;
  if (ago < day) return `${count(Math.floor(ago / hour), "hour")} ago`;
  if (ago < 30 * day) return `${count(Math.floor(ago / day), "day")} ago`;
  if (ago < 365 * day) return `${count(Math.floor(ago / (30 * day)), "month")} ago`;
  return `${count(Math.floor(ago / (365 * day)), "year")} ago`;
}

export const isPast = (at: string, now = Date.now()) => Date.parse(at) <= now;

/** For a time in the future: "in 6 days". */
export function timeLeft(at: string, now = Date.now()): string {
  const left = Date.parse(at) - now;
  if (left >= 23.5 * hour) return `in ${count(Math.round(left / day), "day")}`;
  if (left >= hour) return `in ${count(Math.round(left / hour), "hour")}`;
  return "in less than an hour";
}

export const count = (n: number, noun: string) => `${n.toLocaleString("en")} ${noun}${n === 1 ? "" : "s"}`;
