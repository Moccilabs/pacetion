import { BlockNoteSchema, createBlockSpec, createCodeBlockSpec, createHeadingBlockSpec, createInlineContentSpec, createStyleSpecFromTipTapMark, defaultBlockSpecs, defaultInlineContentSpecs, defaultStyleSpecs } from "@blocknote/core";
import { headingLevels } from "./index";

const { paragraph, bulletListItem, numberedListItem, checkListItem, quote, table } = defaultBlockSpecs;
const { bold, italic, underline, strike } = defaultStyleSpecs;
/** Code that can also be bold or a link, as schema.json allows it. BlockNote alone would take everything else away. */
const code = createStyleSpecFromTipTapMark(defaultStyleSpecs.code.implementation.mark.extend({ excludes: "" }), "boolean");

/** Something in a text that is no text itself, with its properties. */
export type Embed = { type: "mention"; id: string; user: string } | { type: "workItem"; item: string } | { type: "image"; file: string; name: string };

/** Shows an embed. `live` is false for a copy, such as the one for the clipboard, which never changes. */
export type ShowEmbed = (embed: Embed, live: boolean) => { dom: HTMLElement; destroy?: () => void };

const text = { default: "" } as const;
const isLive = (render: { renderType?: string } | undefined) => render?.renderType === "nodeView";

/** The same blocks for BlockNote, and no more. The editor decides how to show what is more than text. */
export const createSchema = (show: ShowEmbed, calloutIcon: () => Element = () => document.createElement("span")) =>
  BlockNoteSchema.create({
    blockSpecs: {
      paragraph,
      heading: createHeadingBlockSpec({ levels: headingLevels, allowToggleHeadings: false }),
      bulletListItem,
      numberedListItem,
      checkListItem,
      quote,
      codeBlock: createCodeBlockSpec(),
      table,
      image: createBlockSpec(
        { type: "image", propSchema: { file: text, name: text }, content: "none" },
        {
          render({ props }) {
            return show({ type: "image", ...props }, isLive(this));
          },
        },
      )(),
      callout: createBlockSpec(
        { type: "callout", propSchema: {}, content: "inline" },
        {
          render: () => {
            const dom = document.createElement("div");
            const contentDOM = document.createElement("p");
            dom.className = "text-callout";
            dom.append(calloutIcon(), contentDOM);
            return { dom, contentDOM };
          },
        },
      )(),
    },
    inlineContentSpecs: {
      ...defaultInlineContentSpecs,
      mention: createInlineContentSpec(
        { type: "mention", propSchema: { id: text, user: text }, content: "none" },
        {
          render({ props }) {
            return show({ type: "mention", ...props }, isLive(this as never));
          },
        },
      ),
      workItem: createInlineContentSpec(
        { type: "workItem", propSchema: { item: text }, content: "none" },
        {
          render({ props }) {
            return show({ type: "workItem", ...props }, isLive(this as never));
          },
        },
      ),
    },
    styleSpecs: { bold, italic, underline, strike, code },
  });

/** For the service that stores what people type together. It never shows any of it. */
export const blockNoteSchema = createSchema(() => ({ dom: document.createElement("span") }));

/** The name of the text inside a Yjs document. */
export const fragmentName = "blocks";
