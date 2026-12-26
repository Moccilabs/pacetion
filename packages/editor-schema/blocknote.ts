import { BlockNoteSchema, createCodeBlockSpec, createHeadingBlockSpec, defaultBlockSpecs, defaultStyleSpecs } from "@blocknote/core";
import { headingLevels } from "./index";

const { paragraph, bulletListItem, numberedListItem, checkListItem, quote, table } = defaultBlockSpecs;
const { bold, italic, underline, strike, code } = defaultStyleSpecs;

/** The same blocks for BlockNote, and no more: for the editor and for the service that stores what people type together. */
export const blockNoteSchema = BlockNoteSchema.create({
  blockSpecs: {
    paragraph,
    heading: createHeadingBlockSpec({ levels: headingLevels, allowToggleHeadings: false }),
    bulletListItem,
    numberedListItem,
    checkListItem,
    quote,
    codeBlock: createCodeBlockSpec(),
    table,
  },
  styleSpecs: { bold, italic, underline, strike, code },
});

/** The name of the text inside a Yjs document. */
export const fragmentName = "blocks";
