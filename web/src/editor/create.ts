import { BlockNoteEditor } from "@blocknote/core";
import { type Block, isLink } from "@pacetion/editor-schema";
import { createSchema } from "@pacetion/editor-schema/blocknote";
import { clean, type EditorBlock, forEditor } from "@pacetion/editor-schema/convert";
import { calloutIcon, Hosts } from "./hosts";
import type { Editor } from "./toolbar";

/** What every editor of this app has. */
export const editorOptions = (label: string, hosts: Hosts) => ({
  schema: createSchema(hosts.show, calloutIcon),
  animations: false,
  links: { isValidLink: isLink },
  domAttributes: { editor: { "aria-label": label } },
  // The Content-Security-Policy refuses the style element that it would add.
  _tiptapOptions: { injectCSS: false },
});

export const createEditor = (label: string, content: Block[], hosts = new Hosts()) =>
  BlockNoteEditor.create({
    ...editorOptions(label, hosts),
    // An empty list is no text for the editor.
    ...(content.length > 0 && { initialContent: forEditor(content) as never }),
  });

export const contentOf = (editor: Editor) => clean(editor.document as unknown as EditorBlock[]);
