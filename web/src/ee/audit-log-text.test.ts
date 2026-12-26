import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
import { type AuditEntry, detailsOf, groupOf, titleOf } from "./audit-log-text";

type Sentence = AuditEntry & { group: string | null; title: string; details: string };

// The same file as in ee/audit/audit_test.go: the page and the CSV file say the same.
const sentences = JSON.parse(readFileSync("../ee/audit/testdata/sentences.json", "utf8")) as Sentence[];

test.each(sentences.map((sentence) => [sentence.event, sentence.details, sentence] as const))("%s: %s", (event, details, sentence) => {
  expect(titleOf(event)).toBe(sentence.title);
  expect(groupOf(event) ?? null).toBe(sentence.group);
  expect(detailsOf(sentence)).toBe(details);
});

test("an event with the name of something in JavaScript is only unknown", () => {
  expect(titleOf("constructor")).toBe("constructor");
});
