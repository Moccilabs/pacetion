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

/** The editor refuses a whole text in which code has another style or is a link. Other programs can write that. */
export const forEditor = (blocks: Block[]): Block[] =>
  blocks.map((block) => {
    const children = forEditor(block.children);
    if (block.type === "image") return { ...block, content: undefined, children } as unknown as Block;
    if (block.type === "callout") return { ...block, props: {}, content: block.content.map(inlineForEditor), children } as unknown as Block;
    if (block.type !== "table") return { ...block, content: block.content.map(inlineForEditor), children } as Block;
    const { columnWidths, rows } = block.content;
    const content = {
      ...block.content,
      columnWidths: columnWidths.map((width) => width ?? undefined),
      rows: rows.map(({ cells }) => ({ cells: cells.map((cell) => ({ ...cell, content: cell.content.map(inlineForEditor) })) })),
    };
    return { ...block, content: content as TableContent, children };
  });

const inlineForEditor = (part: Inline): Inline => (part.type === "link" ? { ...part, content: part.content.map(withoutCode) } : part.type === "text" ? plainCode(part) : part);
const withoutCode = (text: StyledText): StyledText => ({ ...text, styles: Object.fromEntries(Object.entries(text.styles).filter(([name]) => name !== "code")) });
const plainCode = (text: StyledText): StyledText => (text.styles.code ? { ...text, styles: { code: true } } : text);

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
