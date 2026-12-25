import { type Block, blockTypes, headingLevels, type Inline, isLink, type StyledText, styleNames } from "@pacetion/editor-schema";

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

const isEmpty = ({ type, content, children }: Block) => type === "paragraph" && content.length === 0 && children.length === 0;

function cleanBlock(block: EditorBlock): Block {
  const { id, props } = block;
  const children = block.children.map(cleanBlock);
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
      const texts = content.flatMap((part) => (part.type === "link" ? part.content : part)).map(({ text }) => text);
      return { id, type, props: { language }, content: texts.length > 0 ? [{ type: "text", text: texts.join(""), styles: {} }] : [], children };
    }
    default:
      return { id, type, props: aligned, content, children };
  }
}

type LooseInline = { type?: unknown; text?: unknown; styles?: Record<string, unknown>; href?: unknown; content?: unknown };

function cleanContent(content: unknown): Inline[] {
  if (!Array.isArray(content)) return [];
  return (content as LooseInline[]).flatMap((part): Inline[] => {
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
  blocks.map(
    (block) =>
      ({
        ...block,
        content: block.content.map((part) => (part.type === "link" ? { ...part, content: part.content.map(withoutCode) } : plainCode(part))),
        children: forEditor(block.children),
      }) as Block,
  );

const withoutCode = (text: StyledText): StyledText => ({ ...text, styles: Object.fromEntries(Object.entries(text.styles).filter(([name]) => name !== "code")) });
const plainCode = (text: StyledText): StyledText => (text.styles.code ? { ...text, styles: { code: true } } : text);

/** The text without its formatting, for the clipboard. Lists keep their signs. */
export function plainText(blocks: Block[], indent = ""): string {
  let number = 0;
  return blocks
    .map((block) => {
      number = block.type === "numberedListItem" ? (number === 0 ? (block.props.start ?? 1) : number + 1) : 0;
      const text = block.content.map((part) => (part.type === "link" ? linkText(part.href, plain(part.content)) : part.text)).join("");
      const line = `${signOf(block, number)}${text}`.replaceAll("\n", `\n${indent}`);
      return `${indent}${line}${block.children.length > 0 ? `\n${plainText(block.children, `${indent}  `)}` : ""}`;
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
