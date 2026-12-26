import { readdirSync, readFileSync } from "node:fs";
import type { Block } from "@pacetion/editor-schema";
import { expect, test } from "vitest";
import * as Y from "yjs";
import { adds, blocksOf, firstState, replaced } from "./text";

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
