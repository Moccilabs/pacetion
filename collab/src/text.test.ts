import { readdirSync, readFileSync } from "node:fs";
import type { Block, TableContent } from "@pacetion/editor-schema";
import { sameForm } from "@pacetion/editor-schema/convert";
import { expect, test } from "vitest";
import * as Y from "yjs";
import { description } from "../../packages/editor-schema/samples/random";
import { adds, blocksOf, firstState, isSame, replaced, Unreadable } from "./text";

const samples = new URL("../../packages/editor-schema/samples/accepted/", import.meta.url);

const open = (state: Uint8Array) => {
  const document = new Y.Doc();
  Y.applyUpdate(document, state);
  return document;
};

const line = (id: string, text: string) => ({ id, type: "paragraph", props: { textColor: "default", backgroundColor: "default", textAlignment: "left" }, content: [{ type: "text", text, styles: {} }], children: [] });

test.each(readdirSync(samples))("the blocks of %s stay the same", (file) => {
  const blocks = JSON.parse(readFileSync(new URL(file, samples), "utf8")) as Block[];
  const once = blocksOf(open(firstState(blocks)));
  expect(blocksOf(open(firstState(once)))).toEqual(once);
  expect(once.map(({ id, type }) => [id, type])).toEqual(blocks.slice(0, once.length).map(({ id, type }) => [id, type]));
});

test("an empty text has one line for everyone, and no blocks to read", () => {
  const document = open(firstState([]));
  expect(document.getXmlFragment("blocks").toString()).toMatch(/<paragraph/i);
  expect(blocksOf(document)).toEqual([]);
});

test("replacing changes what is different, and nothing else", () => {
  const document = open(firstState([line("a", "One"), line("b", "Two")]));
  const first = ((document.getXmlFragment("blocks").get(0) as Y.XmlElement).get(0) as Y.XmlElement).get(0);
  const copy = replaced(document, [line("a", "One"), line("b", "Three"), line("c", "Four")]);
  const update = Y.encodeStateAsUpdate(copy, Y.encodeStateVector(document));
  expect(adds(update)).toBe(true);
  Y.applyUpdate(document, update);
  expect(blocksOf(document)).toMatchObject([{ id: "a" }, { id: "b", content: [{ text: "Three" }] }, { id: "c", content: [{ text: "Four" }] }]);
  expect(((document.getXmlFragment("blocks").get(0) as Y.XmlElement).get(0) as Y.XmlElement).get(0)).toBe(first);
});

/** What the editor needs, and may lose, is written at `sameForm`. */
test("1,000 descriptions from before say the same after they were opened", () => {
  for (let number = 0; number < 1000; number++) {
    const before = description(number);
    const after = blocksOf(open(firstState(before)));
    expect(sameForm(after), `description ${number}`).toEqual(sameForm(before));
    // What the server gets with the next change is allowed there.
    expect(blocksOf(open(firstState(after))), `description ${number}`).toEqual(after);
  }
}, 120_000);

const cell = (text: string, spans: { colspan?: number; rowspan?: number } = {}) => ({
  type: "tableCell",
  content: text ? [{ type: "text", text, styles: {} }] : [],
  props: { textColor: "default", backgroundColor: "default", textAlignment: "left", colspan: 1, rowspan: 1, ...spans },
});
const table = (rows: ReturnType<typeof cell>[][], more: Partial<TableContent> = {}) => ({
  id: "t",
  type: "table",
  props: { textColor: "default" },
  content: { type: "tableContent", columnWidths: [], rows: rows.map((cells) => ({ cells })), ...more },
  children: [],
});
const words = (...content: unknown[]) => ({ ...line("w", ""), content });
const styled = (text: string, ...styles: string[]) => ({ type: "text", text, styles: Object.fromEntries(styles.map((name) => [name, true])) });

test.each([
  ["a style that is off", words({ type: "text", text: "a", styles: { bold: false } }), words(styled("a"))],
  ["a text in parts", words(styled("a", "bold"), styled("b", "bold"), styled("")), words(styled("ab", "bold"))],
  ["a line break with a style", words(styled("a\n", "bold"), styled("b")), words(styled("a", "bold"), styled("\nb"))],
  ["a short row", table([[cell("a"), cell("b")], [cell("c")]]), table([[cell("a"), cell("b")], [cell("c"), cell("")]])],
  ["a width without a column", table([[cell("a")]], { columnWidths: [100, 200] }), table([[cell("a")]], { columnWidths: [100] })],
  ["a first row of one cell", table([[cell("a", { colspan: 2 })], [cell("b"), cell("c")]], { headerCols: 1 }), table([[cell("a", { colspan: 2 })], [cell("b"), cell("c")]], { headerCols: 1, headerRows: 1 })],
])("%s makes no difference", (_, one, other) => {
  expect(isSame([one], [other])).toBe(true);
  expect(isSame([one], blocksOf(open(firstState([one]))))).toBe(true);
});

test.each([
  ["another word", words(styled("a")), words(styled("b"))],
  ["another style", words(styled("a", "bold")), words(styled("a", "code"))],
  ["a space", words(styled("a")), words(styled("a "))],
  ["another cell", table([[cell("a"), cell("b")]]), table([[cell("b"), cell("a")]])],
  ["a header", table([[cell("a")], [cell("b")]]), table([[cell("a")], [cell("b")]], { headerRows: 1 })],
  ["an empty line in the middle", words(), line("w", "a")],
])("%s makes one", (_, one, other) => {
  expect(isSame([one], [other])).toBe(false);
});

test.each([
  ["cells that overlap", [table([[cell("a"), cell("b", { rowspan: 2 })], [cell("c", { colspan: 2 })]])]],
  ["a cell that is taller than the table", [table([[cell("a", { rowspan: 3 })]])]],
])("%s cannot be opened, and cannot replace a text", (_, blocks) => {
  expect(() => firstState(blocks)).toThrow(Unreadable);
  const document = open(firstState([line("a", "One")]));
  expect(() => replaced(document, blocks)).toThrow(Unreadable);
  expect(blocksOf(document)).toMatchObject([{ id: "a" }]);
});
