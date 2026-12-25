import { expect, test } from "vitest";
import { slugFromName } from "./slug";

test.each([
  ["Acme", "acme"],
  ["Café Rafi & Co.", "cafe-rafi-co"],
  ["  --Hello--  ", "hello"],
  ["日本", ""],
  [`${"a".repeat(47)} b`, "a".repeat(47)],
])("%s becomes %s", (name, slug) => {
  expect(slugFromName(name)).toBe(slug);
});
