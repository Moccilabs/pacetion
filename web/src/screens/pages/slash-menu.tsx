import type { BlockNoteEditor, PartialBlock } from "@blocknote/core";
import { insertOrUpdateBlockForSlashMenu, SuggestionMenu } from "@blocknote/core/extensions";
import type { RefObject } from "react";
import { Suggestions, type SuggestionsHandle, useSuggestionQuery } from "../../editor/suggestions";
import { type Editor, kinds } from "../../editor/toolbar";

type NewBlock = PartialBlock;
type Choice = { id: string; name: string; keys?: string | undefined; words: string; block?: NewBlock };

/** What else people call a kind of block, and what they can type for it at the start of a line. */
const details: Record<string, { keys?: string; words: string }> = {
  paragraph: { words: "paragraph plain" },
  "heading-1": { keys: "#", words: "h1 title" },
  "heading-2": { keys: "##", words: "h2 subtitle" },
  "heading-3": { keys: "###", words: "h3" },
  bulletListItem: { keys: "-", words: "ul unordered points" },
  numberedListItem: { keys: "1.", words: "ol ordered" },
  checkListItem: { keys: "[ ]", words: "todo task checkbox" },
  quote: { keys: ">", words: "blockquote citation" },
  codeBlock: { keys: "```", words: "pre source" },
  callout: { words: "note tip hint box" },
};

const emptyRow = { cells: ["", "", ""] };
const table: NewBlock = { type: "table", content: { type: "tableContent", headerRows: 1, rows: [emptyRow, emptyRow, emptyRow] } };

const choices: Choice[] = [
  ...Object.entries(kinds).map(([id, { name, type, props }]) => ({ id, name: name.replace(" block", ""), ...details[id]!, block: { type, props } as NewBlock })),
  { id: "table", name: "Table", words: "grid rows columns", block: table },
  { id: "image", name: "Image", words: "picture photo screenshot file" },
];

function matching(query: string) {
  const wanted = query.toLowerCase();
  if (wanted.startsWith(" ")) return []; // a sentence with a slash in it
  return choices.filter(({ name, words }) => name.toLowerCase().includes(wanted) || words.split(" ").some((word) => word.startsWith(wanted)));
}

const inTable = (editor: Editor) => {
  const { $from } = editor.prosemirrorState.selection;
  return Array.from({ length: $from.depth }, (_, depth) => $from.node(depth + 1).type.name).includes("table");
};

/** Makes "/" open the menu at the start of a word. A table and code have no blocks inside. */
export function listenForSlash(editor: Editor): void {
  editor.getExtension(SuggestionMenu)!.addSuggestionMenu({
    triggerCharacter: "/",
    shouldOpen: ({ selection: { $from } }) => /(^|\s)$/.test($from.parent.textBetween(0, $from.parentOffset)) && !inTable(editor),
  });
}

/** Opens the menu below the last block, as if somebody typed "/" there. */
export function openAtEnd(editor: Editor): void {
  const last = editor.document.at(-1)!;
  const isEmpty = last.type === "paragraph" && last.content.length === 0 && last.children.length === 0;
  editor.setTextCursorPosition(isEmpty ? last.id : editor.insertBlocks([{ type: "paragraph" }], last.id, "after")[0]!.id, "end");
  editor.getExtension(SuggestionMenu)!.openSuggestionMenu("/", { deleteTriggerCharacter: true });
}

type Props = {
  editor: Editor;
  frame: RefObject<HTMLElement | null>;
  handle: RefObject<SuggestionsHandle | null>;
  /** Lets somebody choose image files. Missing where nobody can upload any. */
  onImage: (() => void) | undefined;
};

/** The blocks to choose from after "/". */
export function SlashMenu({ editor, onImage, ...where }: Props) {
  const query = useSuggestionQuery(editor, "/");
  const found = query === undefined ? [] : matching(query).filter(({ id }) => id !== "image" || onImage);
  return (
    <Suggestions
      {...where}
      editor={editor}
      label="Blocks"
      className="w-[260px] rounded-lg shadow-menu"
      rowClassName="h-8 justify-between text-[14px]"
      suggestions={found.map(({ id, name, keys, block }) => ({
        id,
        content: (
          <>
            {name}
            {keys && (
              <span aria-hidden className="text-[11px] text-muted-foreground">
                {keys}
              </span>
            )}
          </>
        ),
        onPick: () => {
          if (block) insertOrUpdateBlockForSlashMenu(editor as unknown as BlockNoteEditor, block);
          editor.focus();
          if (!block) onImage?.();
        },
      }))}
    />
  );
}
