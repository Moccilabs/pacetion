/**
 * The blocks that a formatted text can have (AD-14). schema.json says the same in detail, and
 * the server refuses everything else. An editor is made of the BlockNote blocks and styles with
 * the names listed here, and offers nothing more.
 *
 * Blocks may be added, with a higher schemaVersion here and in schema.json. They are never
 * renamed or removed, because stored texts have them.
 */
export const schemaVersion = 3;

export const headingLevels = [1, 2, 3] as const;
export const blockTypes = ["paragraph", "heading", "bulletListItem", "numberedListItem", "checkListItem", "quote", "codeBlock", "table", "image", "callout"] as const;
export const styleNames = ["bold", "italic", "underline", "strike", "code"] as const;

export type StyleName = (typeof styleNames)[number];
export type StyledText = { type: "text"; text: string; styles: Partial<Record<StyleName, true>> };
export type Link = { type: "link"; href: string; content: StyledText[] };
/**
 * Somebody, or a work item. Only the IDs are stored: what they are called now, and whether the reader may
 * know that, is looked up every time (INV-1). Each mention has an ID of its own, so that nobody is
 * notified twice of the same one.
 */
export type Mention = { type: "mention"; props: { id: string; user: string } };
export type ItemLink = { type: "workItem"; props: { item: string } };
export type Inline = StyledText | Link | Mention | ItemLink;

type Of<Type extends string, Props, Content = Inline> = { id: string; type: Type; props: Props; content: Content[]; children: Block[] };
type Look = { textColor: "default"; backgroundColor: "default" };
type Aligned = Look & { textAlignment: "left" };

export type Block =
  | Of<"paragraph" | "bulletListItem", Aligned>
  | Of<"heading", Aligned & { level: (typeof headingLevels)[number] }>
  | Of<"numberedListItem", Aligned & { start?: number }>
  | Of<"checkListItem", Aligned & { checked: boolean }>
  | Of<"quote", Look>
  | Of<"codeBlock", { language: string }, StyledText>
  | Of<"callout", Look>
  | ImageBlock
  | { id: string; type: "table"; props: { textColor: "default" }; content: TableContent; children: Block[] };

/** The file belongs to what the text belongs to. The name is what it was called, and stands in for it. */
export type ImageBlock = Of<"image", { file: string; name: string }, never>;

/** Columns without a width share the room. The first row and the first column can be headers. */
export type TableContent = { type: "tableContent"; columnWidths: (number | null)[]; headerRows?: 1; headerCols?: 1; rows: { cells: TableCell[] }[] };
export type TableCell = { type: "tableCell"; content: Inline[]; props: Aligned & { colspan: number; rowspan: number } };

/** Whether a link may be in a text. Others, such as javascript:, could run something. */
export const isLink = (href: string) => href.length <= 2000 && /^(https?:\/\/|mailto:)[^\x00-\x20]+$/i.test(href); // oxlint-disable-line no-control-regex

export const isId = (value: unknown): value is string => typeof value === "string" && /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(value);
