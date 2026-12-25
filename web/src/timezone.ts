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
