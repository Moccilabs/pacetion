import { expect, test } from "vitest";
import { cityOf, timezoneOptions } from "./timezone";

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
