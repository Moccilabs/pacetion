/**
 * Descriptions as people and programs may have saved them before texts were edited together: the first
 * ones are special cases, the others are made of every kind of block by chance. The same number always
 * gives the same text. Tests of all parts use them, and the Go tests get them as JSON:
 *
 *     node packages/editor-schema/samples/random.ts 1000
 */
import { type Block, blockTypes, type Inline, type StyledText, styleNames, type TableCell } from "@pacetion/editor-schema";

const look = { textColor: "default", backgroundColor: "default" } as const;
const aligned = { ...look, textAlignment: "left" } as const;

/** Numbers that are the same for the same seed (mulberry32). */
function randomFrom(seed: number) {
  let state = seed;
  return (below: number) => {
    state = (state + 0x6d2b79f5) | 0;
    let mixed = Math.imul(state ^ (state >>> 15), 1 | state);
    mixed = (mixed + Math.imul(mixed ^ (mixed >>> 7), 61 | mixed)) ^ mixed;
    return ((mixed ^ (mixed >>> 14)) >>> 0) % below;
  };
}

const words = ["login", "button", "Safari", "über", "日本語", "👩‍👩‍👧 family", "<b>", "&amp;", "\\n", "  two spaces", "tab\there", "مرحبا", "e\u0301", "a\u00a0b", "\u200b", '"quoted"', "{{x}}", "line\nbreak", "https://example.com/?a=1&b=2", "/", "@"];
const links = ["https://example.com/a?b=c#d", "HTTP://EXAMPLE.COM", "mailto:maya@example.com", "https://example.com/%E2%9C%93"];

/** What was there is the same for everyone who makes it, also its IDs. */
function maker(seed: number) {
  const random = randomFrom(seed);
  const hex = (length: number) => Array.from({ length }, () => random(16).toString(16)).join("");
  const id = () => `${hex(8)}-${hex(4)}-7${hex(3)}-8${hex(3)}-${hex(12)}`;
  const one = <T>(list: readonly T[]): T => list[random(list.length)]!;
  const some = <T>(most: number, make: () => T): T[] => Array.from({ length: random(most + 1) }, make);

  const words3 = () => Array.from({ length: 1 + random(3) }, () => one(words)).join(" ");
  const text = (): StyledText => ({ type: "text", text: words3(), styles: Object.fromEntries(styleNames.filter(() => random(4) === 0).map((name) => [name, true])) });
  const inline = (): Inline => {
    switch (random(8)) {
      case 0:
        return { type: "link", href: one(links), content: [{ ...text(), text: one(["the docs", "here", "日本語"]) }, ...some(1, () => ({ ...text(), text: " and more" }))] };
      case 1:
        return { type: "mention", props: { id: id(), user: id() } };
      case 2:
        return { type: "workItem", props: { item: id() } };
      default:
        return text();
    }
  };
  const content = () => some(4, inline);
  const cell = (colspan = 1, rowspan = 1): TableCell => ({ type: "tableCell", content: content(), props: { ...aligned, colspan, rowspan } });
  const table = (): Block => {
    const columns = 1 + random(4);
    const rows = Array.from({ length: 1 + random(4) }, () => ({ cells: Array.from({ length: columns }, () => cell()) }));
    if (columns > 1 && random(4) === 0) rows[0] = { cells: [cell(2), ...Array.from({ length: columns - 2 }, () => cell())] };
    else if (rows.length > 1 && random(4) === 0) {
      rows[0]!.cells[0] = cell(1, 2);
      rows[1]!.cells.shift();
      // A row that has nothing of its own is none for an editor.
      if (rows[1]!.cells.length === 0) rows[0]!.cells[0] = cell();
      if (rows[1]!.cells.length === 0) rows[1]!.cells = [cell()];
    }
    return {
      id: id(),
      type: "table",
      props: { textColor: "default" },
      content: {
        type: "tableContent",
        columnWidths: random(2) === 0 ? [] : Array.from({ length: columns }, () => (random(2) === 0 ? null : 60 + random(300))),
        ...(random(2) === 0 && { headerRows: 1 }),
        ...(random(3) === 0 && { headerCols: 1 }),
        rows,
      },
      children: [],
    };
  };
  const block = (depth: number, type = one(blockTypes)): Block => {
    const rest = { id: id(), children: depth < 3 && random(4) === 0 ? some(3, () => block(depth + 1)) : [] };
    switch (type) {
      case "heading":
        return { ...rest, type, props: { ...aligned, level: one([1, 2, 3] as const) }, content: content() };
      case "numberedListItem":
        return { ...rest, type, props: { ...aligned, ...(random(3) === 0 && { start: random(100) }) }, content: content() };
      case "checkListItem":
        return { ...rest, type, props: { ...aligned, checked: random(2) === 0 }, content: content() };
      case "quote":
      case "callout":
        return { ...rest, type, props: look, content: content() };
      case "codeBlock":
        return { ...rest, type, props: { language: one(["text", "go", "typescript", "c++", ""]) }, content: some(1, () => ({ type: "text" as const, text: `if (a < b) {\n\t${one(words)}\n}\n`, styles: {} })) };
      case "image":
        return { ...rest, type, props: { file: id(), name: one(["screen.png", "Bildschirmfoto 2026-01-02 um 10.00.00.png", ""]) }, content: [] };
      case "table":
        return { ...table(), children: rest.children };
      default:
        return { ...rest, type, props: aligned, content: content() };
    }
  };
  /** What the server makes of a text without formatting: from the dialog, an import or the API. */
  const plain = (value: string) =>
    value.split("\n").map((line): Block => ({ id: id(), type: "paragraph", props: aligned, content: line === "" ? [] : [{ type: "text", text: line, styles: {} }], children: [] }));
  return { block, blocks: () => Array.from({ length: 1 + random(12) }, () => block(0)), plain, inline, id };
}

const special: ((make: ReturnType<typeof maker>) => Block[])[] = [
  () => [],
  ({ plain }) => plain("Fix the header"),
  ({ plain }) => plain("Steps:\n\n1. Open the page\n2. Click\n\nIt should work.\n"),
  ({ plain }) => plain("From a spreadsheet\r\nwith the line ends of Windows\r\n"),
  ({ plain }) => plain("\n\n\n"),
  ({ plain }) => plain("  indented\n\tand with a tab  "),
  // As long as one may be: 1 MB of JSON.
  ({ plain }) => plain(Array.from({ length: 4000 }, (_, n) => `Line ${n} of a very long description`).join("\n")),
  ({ plain }) => plain("long ".repeat(150_000)),
  ({ plain }) => plain("日本語".repeat(80_000)),
  ({ block }) => {
    let inside = block(3, "bulletListItem");
    for (let depth = 1; depth < 50; depth++) inside = { ...block(3, "bulletListItem"), children: [inside] };
    return [inside];
  },
  // One of each kind, and each kind alone.
  ({ block }) => blockTypes.map((type) => block(3, type)),
  ...blockTypes.map((type) => ({ block }: ReturnType<typeof maker>) => [block(3, type)]),
];

/** The description with this number. */
export function description(number: number): Block[] {
  const make = maker(number + 1);
  return special[number]?.(make) ?? make.blocks();
}

export const descriptions = (count: number): Block[][] => Array.from({ length: count }, (_, number) => description(number));

const isScript = (globalThis as { process?: { argv: string[] } }).process?.argv[1]?.endsWith("samples/random.ts");
if (isScript) {
  const { argv, stdout } = (globalThis as unknown as { process: { argv: string[]; stdout: { write: (text: string) => void } } }).process;
  stdout.write(JSON.stringify(descriptions(Number(argv[2] ?? 1000))));
}
