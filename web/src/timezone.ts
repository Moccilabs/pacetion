/** The timezone of this device, for a new workspace. Nothing when the browser keeps it to itself. */
export function browserTimezone(): { timezone?: string } {
  const { timeZone } = new Intl.DateTimeFormat().resolvedOptions();
  return timeZone && timeZone !== "Etc/Unknown" ? { timezone: timeZone } : {};
}

/** "Asia/Jakarta" is in Jakarta. */
export const cityOf = (timezone: string) => timezone.split("/").at(-1)!.replaceAll("_", " ");

function labelOf(timezone: string): string {
  if (timezone === "UTC") return timezone;
  try {
    const parts = new Intl.DateTimeFormat("en", { timeZone: timezone, timeZoneName: "shortOffset" }).formatToParts();
    const offset = parts.find((part) => part.type === "timeZoneName")?.value;
    return offset ? `${timezone} (${offset})` : timezone;
  } catch {
    return timezone; // the server knows more names than this browser
  }
}

let known: { value: string; label: string }[] | undefined;

/** Every timezone the browser knows, and the current value even if the browser does not know it. */
export function timezoneOptions(current: string) {
  known ??= [...new Set(["UTC", ...Intl.supportedValuesOf("timeZone")])].map((value) => ({ value, label: labelOf(value) }));
  if (current === "" || known.some(({ value }) => value === current)) return known;
  return [{ value: current, label: labelOf(current) }, ...known];
}

/** What clocks show at a moment, "2026-12-25T17:00", in a timezone or where this browser is. */
export function wallTime(at: Date, timezone: string): string {
  const format = (timeZone?: string) =>
    new Intl.DateTimeFormat("en-CA", { timeZone, hourCycle: "h23", year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }).formatToParts(at);
  let parts: Intl.DateTimeFormatPart[];
  try {
    parts = format(timezone || undefined);
  } catch {
    parts = format(); // the server knows more timezones than this browser
  }
  const part = (type: Intl.DateTimeFormatPartTypes) => parts.find((found) => found.type === type)!.value;
  return `${part("year")}-${part("month")}-${part("day")}T${part("hour")}:${part("minute")}`;
}

/** The moment at which clocks in a timezone show this. When they are put forward or back, one close to it. */
export function momentOf(wall: string, timezone: string): Date {
  const wanted = Date.parse(`${wall}Z`);
  const aheadAt = (moment: number) => Date.parse(`${wallTime(new Date(moment), timezone)}Z`) - moment;
  // The first guess can be on the other side of a change of the clocks.
  const guess = wanted - aheadAt(wanted);
  return new Date(wanted - aheadAt(guess));
}
