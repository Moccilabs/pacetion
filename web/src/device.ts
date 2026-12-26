export type Device = { name: string; phone: boolean };

// The first match counts: most browsers also name the ones they descend from.
const browsers: [RegExp, string][] = [
  [/\bEdg(e|A|iOS)?\//, "Edge"],
  [/\b(OPR|Opera|OPiOS)\//, "Opera"],
  [/\bSamsungBrowser\//, "Samsung Internet"],
  [/\b(Firefox|FxiOS)\//, "Firefox"],
  [/\b(Chrome|Chromium|CriOS|HeadlessChrome)\//, "Chrome"],
  [/\bVersion\/.*\bSafari\//, "Safari"],
];
const systems: [RegExp, string][] = [
  [/\biPhone\b/, "iPhone"],
  [/\biPad\b/, "iPad"],
  [/\bAndroid\b/, "Android"],
  [/\bCrOS\b/, "ChromeOS"],
  [/\bWindows\b/, "Windows"],
  [/\bMac(intosh| OS X)\b/, "macOS"],
  [/\bLinux\b/, "Linux"],
];

/** The key that keyboards call shortcuts with. */
export const modifierKey = /\b(Mac|iPhone|iPad)/.test(navigator.userAgent) ? "⌘" : "Ctrl";

/** A name for the browser that a user agent header describes, such as "Chrome on macOS". */
export function deviceOf(userAgent: string): Device {
  const find = (list: [RegExp, string][]) => list.find(([pattern]) => pattern.test(userAgent))?.[1];
  const system = find(systems);
  const name = [find(browsers), system].filter(Boolean).join(" on ");
  return { name: name || "Unknown device", phone: system === "iPhone" || (system === "Android" && /\bMobile\b/.test(userAgent)) };
}
