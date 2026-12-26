import { readdirSync, readFileSync } from "node:fs";
import { Ajv2020 } from "ajv/dist/2020";
import { blockTypes, headingLevels, isLink, schemaVersion, styleNames } from "@pacetion/editor-schema";
import schema from "@pacetion/editor-schema/schema.json";
import { expect, test } from "vitest";
import { clean, type EditorBlock, plainText } from "@pacetion/editor-schema/convert";
import { contentOf, createEditor } from "./screens/work-item/editor";

const ajv = new Ajv2020({ keywords: ["x-schema-version"], strictTypes: false });
const accepts = ajv.compile(schema);

const samples = (folder: string) => {
  const path = `../packages/editor-schema/samples/${folder}`;
  return readdirSync(path).map((name) => [name, JSON.parse(readFileSync(`${path}/${name}`, "utf8"))] as const);
};

const words = (text: string, styles = {}) => ({ type: "text" as const, text, styles });

// E02-REQ-27. The server checks the same samples in packages/editor-schema/schema_test.go.
test("the schema accepts and refuses what the server does", () => {
  const [accepted, refused] = [samples("accepted"), samples("refused")];
  expect(accepted.length).toBeGreaterThan(3);
  expect(refused.length).toBeGreaterThan(20);
  expect(accepted.filter(([, sample]) => !accepts(sample)).map(([name]) => name)).toEqual([]);
  expect(refused.filter(([, sample]) => accepts(sample)).map(([name]) => name)).toEqual([]);
});

test("the names for the editor are the ones of the schema", () => {
  expect(schema["x-schema-version"]).toBe(schemaVersion);
  expect(schema.$defs.block.properties.type.enum).toEqual(blockTypes);
  expect(Object.keys(schema.$defs.text.properties.styles.properties)).toEqual(styleNames);
  expect(JSON.stringify(schema)).toContain(`"level":{"enum":${JSON.stringify(headingLevels)}}`);
  const pattern = new RegExp(schema.$defs.link.properties.href.pattern);
  for (const href of ["https://a.b/c?d#e", "HTTP://a", "mailto:a@b.c", "javascript:alert(1)", " https://a", "https://a b", "//a.b", "data:text/html,x", "https://"]) {
    expect([href, isLink(href)]).toEqual([href, pattern.test(href)]);
  }
});

test("the editor has the blocks and styles of the schema, and no others", () => {
  const { blockSpecs, inlineContentSpecs, styleSpecs } = createEditor("Description", []).schema;
  expect(Object.keys(blockSpecs).toSorted()).toEqual([...blockTypes].toSorted());
  // The editor says "text" for what has no type of its own in the schema.
  expect(Object.keys(inlineContentSpecs).toSorted()).toEqual(["link", "mention", "text", "workItem"]);
  expect(Object.keys(styleSpecs).toSorted()).toEqual([...styleNames].toSorted());
});

test("the editor keeps every accepted text, and writes nothing that is refused", () => {
  for (const [name, sample] of samples("accepted")) {
    const content = sample as Parameters<typeof createEditor>[1];
    const saved = contentOf(createEditor("Description", content));
    expect([name, accepts(saved)]).toEqual([name, true]);
    expect(plainText(saved)).toBe(plainText(clean(content as unknown as EditorBlock[])));
  }
});

test("the editor opens what other programs may have written", () => {
  const look = { textColor: "default", backgroundColor: "default", textAlignment: "left" } as const;
  const written: Parameters<typeof createEditor>[1] = [
    { id: "a", type: "paragraph", props: look, content: [words(""), words("one\n\ntwo", { code: true, bold: true })], children: [] },
    { id: "a", type: "paragraph", props: look, content: [{ type: "link", href: "https://a.b", content: [words("three", { code: true, italic: true })] }], children: [] },
    { id: "b", type: "paragraph", props: look, content: [{ type: "link", href: "https://a.b", content: [] }], children: [] },
    { id: "c", type: "codeBlock", props: { language: "" }, content: [words("four", { bold: true }), words("\nfive")], children: [] },
  ];
  expect(accepts(written)).toBe(true);
  const saved = contentOf(createEditor("Description", written));
  expect(accepts(saved), JSON.stringify(accepts.errors)).toBe(true);
  expect(plainText(saved)).toBe("one\n\ntwo\nthree (https://a.b)\n\nfour\nfive");
});

test("pasted text loses what is not allowed, but no words", () => {
  const editor = createEditor("Description", []);
  const pasted = editor.tryParseHTMLToBlocks(
    `<h5>Five</h5><p style="text-align:center;color:red">Some <a href="javascript:alert(1)">bad</a> <a href="https://a.b">good</a> <span style="color:blue">blue</span> <b onclick="x()">bold</b></p><script>alert(1)</script><img src="x" onerror="alert(1)">`,
  );
  const saved = clean(pasted as unknown as EditorBlock[]);
  expect(accepts(saved), JSON.stringify(accepts.errors)).toBe(true);
  expect(plainText(saved)).toContain("Some bad good (https://a.b) blue bold");
  expect(JSON.stringify(saved)).not.toMatch(/javascript|alert|onerror/);
  const strange: EditorBlock[] = [
    { id: "a", type: "video", props: { colour: 1 }, content: [{ type: "text", text: "cell", styles: { bold: true, blink: true } }, { type: "button" }], children: [] },
    { id: "b", type: "paragraph", props: {}, content: [], children: [] },
  ];
  expect(clean(strange)).toEqual([
    { id: "a", type: "paragraph", props: { textColor: "default", backgroundColor: "default", textAlignment: "left" }, content: [{ type: "text", text: "cell", styles: { bold: true } }], children: [] },
  ]);
});
