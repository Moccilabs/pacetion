import { expect, test } from "vitest";
import { lastActive, timeAgo, timeLeft } from "./time";

const now = Date.parse("2026-12-25T12:00:00Z");
const minutes = (n: number) => new Date(now + n * 60_000).toISOString();

test.each([
  [undefined, "Never"],
  [minutes(1), "Online"], // the clocks of browser and server differ a little
  [minutes(-4), "Online"],
  [minutes(-5), "5m ago"],
  [minutes(-61), "1h ago"],
  [minutes(-25 * 60), "Yesterday"],
  [minutes(-3 * 24 * 60), "3d ago"],
  [minutes(-15 * 24 * 60), "2w ago"],
])("last active at %s is %s", (at, text) => {
  expect(lastActive(at, now)).toBe(text);
});

test.each([
  [7 * 24 * 60 - 1, "in 7 days"],
  [24 * 60 - 1, "in 1 day"],
  [5 * 60, "in 5 hours"],
  [60, "in 1 hour"],
  [59, "in less than an hour"],
])("%i minutes from now is %s", (left, text) => {
  expect(timeLeft(minutes(left), now)).toBe(text);
});

test.each([
  [1, "just now"], // the clocks of browser and server differ a little
  [-1, "1 minute ago"],
  [-125, "2 hours ago"],
  [-12 * 24 * 60, "12 days ago"],
  [-95 * 24 * 60, "3 months ago"],
  [-800 * 24 * 60, "2 years ago"],
])("%i minutes from now was %s", (ago, text) => {
  expect(timeAgo(minutes(ago), now)).toBe(text);
});
