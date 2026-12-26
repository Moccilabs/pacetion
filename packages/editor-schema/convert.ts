import { type Block, blockTypes, headingLevels, type Inline, isId, isLink, type StyledText, styleNames, type TableCell, type TableContent } from "./index";

/** A block as an editor has it: pasted text can bring colors, alignments and links that are not allowed. */
export type EditorBlock = { id: string; type: string; props: Record<string, unknown>; content?: unknown; children: EditorBlock[] };

const look = { textColor: "default", backgroundColor: "default" } as const;
const aligned = { ...look, textAlignment: "left" } as const;

/** Returns only what the server accepts, without empty lines at the end. No text gets lost. */
export function clean(blocks: EditorBlock[]): Block[] {
  const cleaned = blocks.map(cleanBlock);
  while (cleaned.length > 0 && isEmpty(cleaned.at(-1)!)) cleaned.pop();
  return cleaned;
}

/**
 * Returns valid blocks in the one form that every text has which says the same: two texts are the same if
 * these are equal. What may differ without any difference for people is
 * - a property that is missing or has its default, such as a style that is false,
 * - empty lines at the end,
 * - how a text with the same styles, or a link to the same address, is split into parts, and parts without any text,
 * - the styles of a line break, and those inside a code block, which nobody ever sees,
 * - in a table, empty cells at the end of a row that is shorter than the others, widths of columns that are not
 *   there, and whether it is the first row or the first column that makes a cell a header.
 */
export const sameForm = (blocks: Block[]): Block[] => clean(blocks as unknown as EditorBlock[]).map(joined);

const joined = (block: Block): Block => {
  const children = block.children.map(joined);
  if (block.type !== "table") return { ...block, content: joinParts(block.content), children } as Block;
  const rows = filled(block.content.rows).map(({ cells }) => ({ cells: cells.map((cell) => ({ ...cell, content: joinParts(cell.content) })) }));
  const { starts, widths } = gridOf(rows);
  const { headerRows, headerCols } = block.content;
  // One cell can be all of the first row or of the first column.
  const isRow = starts[0]!.every((column) => column === 0);
  const isColumn = starts.every((columns, row) => row === 0 || !columns.includes(0));
  const columnWidths = Array.from({ length: Math.max(...widths) }, (_, column) => block.content.columnWidths[column] ?? null);
  const content: TableContent = {
    type: "tableContent",
    columnWidths,
    ...((headerRows || (headerCols && isRow)) && { headerRows: 1 }),
    ...((headerCols || (headerRows && isColumn)) && { headerCols: 1 }),
    rows,
  };
  return { ...block, content, children };
};

/** Every line break as a part of its own, without styles. */
const splitLines = (part: Inline): Inline[] =>
  part.type !== "text" || !part.text.includes("\n") ? [part] : part.text.split(/(\n)/).flatMap((text): StyledText[] => (text === "" ? [] : [{ type: "text", text, styles: text === "\n" ? {} : part.styles }]));

const joinParts = (parts: readonly Inline[]): Inline[] => {
  const result: Inline[] = [];
  for (const part of parts.flatMap(splitLines)) {
    const last = result.at(-1);
    if (part.type === "text" && last?.type === "text" && styleNames.every((name) => part.styles[name] === last.styles[name])) {
      result[result.length - 1] = { ...last, text: last.text + part.text };
    } else if (part.type === "link" && last?.type === "link" && last.href === part.href) {
      result[result.length - 1] = { ...last, content: joinParts([...last.content, ...part.content]) as StyledText[] };
    } else result.push(part.type === "link" ? { ...part, content: joinParts(part.content) as StyledText[] } : part);
  }
  return result;
};

const isEmpty = (block: Block) => block.type === "paragraph" && block.content.length === 0 && block.children.length === 0;

function cleanBlock(block: EditorBlock): Block {
  const { id, props } = block;
  const children = block.children.map(cleanBlock);
  const table = block.type === "table" ? cleanTable(block.content) : undefined;
  if (table) return { id, type: "table", props: { textColor: "default" }, content: table, children };
  const content = cleanContent(block.content);
  const type = blockTypes.find((known) => known === block.type) ?? "paragraph";
  switch (type) {
    case "heading": {
      const level = headingLevels.find((known) => known === props.level) ?? headingLevels.at(-1)!;
      return { id, type, props: { ...aligned, level }, content, children };
    }
    case "numberedListItem": {
      const start = props.start;
      const isStart = typeof start === "number" && Number.isInteger(start) && start >= 0 && start <= 1_000_000;
      return { id, type, props: { ...aligned, ...(isStart && { start }) }, content, children };
    }
    case "checkListItem":
      return { id, type, props: { ...aligned, checked: props.checked === true }, content, children };
    case "quote":
      return { id, type, props: look, content, children };
    case "codeBlock": {
      const language = typeof props.language === "string" && /^[A-Za-z0-9+#._-]{0,40}$/.test(props.language) ? props.language : "text";
      const texts = content.flatMap((part) => (part.type === "link" ? part.content : part.type === "text" ? part : [])).map(({ text }) => text);
      return { id, type, props: { language }, content: texts.length > 0 ? [{ type: "text", text: texts.join(""), styles: {} }] : [], children };
    }
    case "bulletListItem":
      return { id, type, props: aligned, content, children };
    case "callout":
      return { id, type, props: look, content, children };
    case "image":
      if (!isId(props.file)) return { id, type: "paragraph", props: aligned, content, children };
      return { id, type, props: { file: props.file, name: typeof props.name === "string" ? props.name.replaceAll("\0", "").slice(0, 255) : "" }, content: [], children };
    default:
      return { id, type: "paragraph", props: aligned, content, children };
  }
}

type LooseTable = { columnWidths?: unknown; headerRows?: unknown; headerCols?: unknown; rows?: unknown };
type LooseCell = { content?: unknown; props?: Record<string, unknown> };

function cleanTable(content: unknown): TableContent | undefined {
  const { columnWidths, headerRows, headerCols, rows } = (content ?? {}) as LooseTable;
  if (!Array.isArray(rows) || rows.length === 0) return undefined;
  return {
    type: "tableContent",
    columnWidths: Array.isArray(columnWidths) ? columnWidths.map((width) => (isCount(width, 10_000) ? Math.round(width) : null)) : [],
    ...(isCount(headerRows) && { headerRows: 1 }),
    ...(isCount(headerCols) && { headerCols: 1 }),
    rows: (rows as { cells?: LooseCell[] }[]).map(({ cells = [] }) => ({ cells: cells.map(cleanCell) })),
  };
}

const isCount = (value: unknown, most = 1000): value is number => typeof value === "number" && value >= 1 && value <= most;

function cleanCell({ content, props = {} }: LooseCell): TableCell {
  const span = (value: unknown) => (isCount(value) ? Math.round(value) : 1);
  return { type: "tableCell", content: cleanContent(content), props: { ...aligned, colspan: span(props.colspan), rowspan: span(props.rowspan) } };
}

type LooseInline = { type?: unknown; props?: Record<string, unknown>; text?: unknown; styles?: Record<string, unknown>; href?: unknown; content?: unknown };

function cleanContent(content: unknown): Inline[] {
  if (!Array.isArray(content)) return [];
  return (content as LooseInline[]).flatMap((part): Inline[] => {
    const { id, user, item } = part.props ?? {};
    if (part.type === "mention") return isId(id) && isId(user) ? [{ type: "mention", props: { id, user } }] : [];
    if (part.type === "workItem") return isId(item) ? [{ type: "workItem", props: { item } }] : [];
    if (part.type !== "link") return cleanText(part);
    const texts = Array.isArray(part.content) ? (part.content as LooseInline[]).flatMap(cleanText) : [];
    return typeof part.href === "string" && isLink(part.href) && texts.length > 0 ? [{ type: "link", href: part.href, content: texts }] : texts;
  });
}

function cleanText({ text, styles = {} }: LooseInline): StyledText[] {
  if (typeof text !== "string" || text === "") return [];
  const kept = Object.fromEntries(styleNames.filter((name) => styles[name] === true).map((name) => [name, true]));
  return [{ type: "text", text: text.replaceAll("\0", ""), styles: kept }];
}

/** The same blocks as an editor takes them. */
export const forEditor = (blocks: Block[]): Block[] =>
  blocks.map((block) => {
    const children = forEditor(block.children);
    if (block.type === "image") return { ...block, content: undefined, children } as unknown as Block;
    if (block.type === "callout") return { ...block, props: {}, children } as unknown as Block;
    if (block.type !== "table") return { ...block, children };
    const { columnWidths } = block.content;
    // Somebody's browser would add the cells that are missing, and that would look like a change of theirs.
    const content = { ...block.content, columnWidths: columnWidths.map((width) => width ?? undefined), rows: filled(block.content.rows) };
    return { ...block, content: content as TableContent, children };
  });

type Rows = TableContent["rows"];

/** Returns in which column each cell begins, and how many columns every row has. */
function gridOf(rows: Rows): { starts: number[][]; widths: number[] } {
  const taken = rows.map(() => new Set<number>());
  const starts = rows.map(({ cells }, row) => {
    let column = 0;
    return cells.map(({ props: { colspan, rowspan } }) => {
      while (taken[row]!.has(column)) column++;
      for (const below of taken.slice(row, row + rowspan)) for (let n = 0; n < colspan; n++) below.add(column + n);
      return column;
    });
  });
  return { starts, widths: taken.map((columns) => columns.size) };
}

const emptyCell: TableCell = { type: "tableCell", content: [], props: { ...aligned, colspan: 1, rowspan: 1 } };

/** Adds empty cells at the end of rows that are shorter than the others. */
function filled(rows: Rows): Rows {
  const { widths } = gridOf(rows);
  const most = widths.reduce((one, other) => Math.max(one, other), 0);
  if (widths.every((width) => width === most)) return rows;
  return rows.map(({ cells }, row) => ({ cells: [...cells, ...Array.from({ length: most - widths[row]! }, () => emptyCell)] }));
}

/** What to call a person or a work item. The names are not in the text. */
export type NameOf = (part: Extract<Inline, { type: "mention" | "workItem" }>) => string;
const unknown: NameOf = ({ type }) => (type === "mention" ? "@Someone" : "(work item)");

/** The text without its formatting, for the clipboard. Lists keep their signs, and the cells of a table have tabs between them. */
export function plainText(blocks: Block[], nameOf = unknown, indent = ""): string {
  const plainInline = (content: Inline[]) =>
    content.map((part) => (part.type === "link" ? linkText(part.href, plain(part.content)) : part.type === "text" ? part.text : nameOf(part))).join("");
  let number = 0;
  return blocks
    .map((block) => {
      number = block.type === "numberedListItem" ? (number === 0 ? (block.props.start ?? 1) : number + 1) : 0;
      const text = block.type === "image" ? block.props.name : block.type === "table" ? block.content.rows.map(({ cells }) => cells.map((cell) => plainInline(cell.content)).join("\t")).join("\n") : plainInline(block.content);
      const line = `${signOf(block, number)}${text}`.replaceAll("\n", `\n${indent}`);
      return `${indent}${line}${block.children.length > 0 ? `\n${plainText(block.children, nameOf, `${indent}  `)}` : ""}`;
    })
    .join("\n");
}

const plain = (texts: StyledText[]) => texts.map(({ text }) => text).join("");
const linkText = (href: string, text: string) => (text === href ? href : `${text} (${href})`);

function signOf(block: Block, number: number): string {
  switch (block.type) {
    case "heading":
      return `${"#".repeat(block.props.level)} `;
    case "bulletListItem":
      return "- ";
    case "numberedListItem":
      return `${number}. `;
    case "checkListItem":
      return block.props.checked ? "[x] " : "[ ] ";
    case "quote":
      return "> ";
    default:
      return "";
  }
}
