import { describe, expect, test } from "vitest";
import { cityOf, momentOf, timezoneOptions, wallTime } from "./timezone";

const labels = (current: string) => timezoneOptions(current).map(({ label }) => label);

test("the options have the offset, and include a name that the browser does not know", () => {
  expect(labels("")).toContain("Asia/Jakarta (GMT+7)");
  expect(labels("").filter((label) => label === "UTC")).toHaveLength(1);
  expect(labels("Mars/Olympus_Mons")[0]).toBe("Mars/Olympus_Mons");
  expect(labels("Asia/Jakarta")).toHaveLength(labels("").length);
});

test("a timezone names a city", () => {
  expect(cityOf("America/Argentina/Buenos_Aires")).toBe("Buenos Aires");
  expect(cityOf("UTC")).toBe("UTC");
});

describe("wall times", () => {
  test.each([
    ["2026-12-25T17:00", "Asia/Jakarta", "2026-12-25T10:00:00.000Z"],
    ["2026-12-25T00:30", "America/New_York", "2026-12-25T05:30:00.000Z"],
    ["2026-07-01T09:00", "Europe/Berlin", "2026-07-01T07:00:00.000Z"],
    // The morning after the clocks were put forward, and after they were put back.
    ["2026-03-29T09:00", "Europe/Berlin", "2026-03-29T07:00:00.000Z"],
    ["2026-10-25T09:00", "Europe/Berlin", "2026-10-25T08:00:00.000Z"],
  ])("%s in %s", (wall, timezone, moment) => {
    expect(momentOf(wall, timezone).toISOString()).toBe(moment);
    expect(wallTime(new Date(moment), timezone)).toBe(wall);
  });

  test("are those of the browser in a timezone that it does not know", () => {
    const now = new Date("2026-12-25T10:00:00Z");
    expect(wallTime(now, "Mars/Olympus")).toBe(wallTime(now, ""));
  });
});
