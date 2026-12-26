import type { BlockNoteEditor, PartialBlock } from "@blocknote/core";
import { insertOrUpdateBlockForSlashMenu, SuggestionMenu } from "@blocknote/core/extensions";
import { type KeyboardEvent, type RefObject, useCallback, useEffect, useId, useImperativeHandle, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { type Editor, kinds } from "../../editor/toolbar";

type NewBlock = PartialBlock;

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
};

const emptyRow = { cells: ["", "", ""] };
const table: NewBlock = { type: "table", content: { type: "tableContent", headerRows: 1, rows: [emptyRow, emptyRow, emptyRow] } };

const choices = [
  ...Object.entries(kinds).map(([id, { name, type, props }]) => ({ id, name: name.replace(" block", ""), ...details[id]!, block: { type, props } as NewBlock })),
  { id: "table", name: "Table", keys: undefined, words: "grid rows columns", block: table },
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

export type SlashMenuHandle = {
  /** Takes the keys that the open menu needs, and says whether it did. */
  onKey: (event: KeyboardEvent) => boolean;
};

type Props = {
  editor: Editor;
  /** What the menu is placed in. */
  frame: RefObject<HTMLElement | null>;
  handle: RefObject<SlashMenuHandle | null>;
};

/** The blocks to choose from after "/". The cursor stays in the text, so that people can type a name. */
export function SlashMenu({ editor, frame, handle }: Props) {
  const menu = editor.getExtension(SuggestionMenu)!;
  const subscribe = useCallback(
    (listener: () => void) => menu.store.subscribe(listener),
    [menu],
  );
  const state = useSyncExternalStore(subscribe, () => menu.store.state);
  const found = state?.show ? matching(state.query) : [];
  const isOpen = found.length > 0;
  // The choice belongs to what was typed: another letter starts at the top again.
  const [picked, setPicked] = useState({ query: "", at: 0 });
  const at = picked.query === state?.query ? Math.min(picked.at, found.length - 1) : 0;
  const id = useId();
  const list = useRef<HTMLDivElement>(null);
  const idOf = (choice: string) => `${id}-${choice}`;
  const current = isOpen ? idOf(found[at]!.id) : undefined;

  useLayoutEffect(() => {
    if (!isOpen) return;
    const box = frame.current!.getBoundingClientRect();
    const { style, offsetWidth } = list.current!;
    style.left = `${Math.max(0, Math.min(state!.referencePos.left - box.left, box.width - offsetWidth))}px`;
    style.top = `${state!.referencePos.bottom - box.top + 6}px`;
  });
  useEffect(() => {
    if (isOpen) list.current!.scrollIntoView({ block: "nearest" });
  }, [isOpen]);
  useEffect(() => {
    const text = editor.domElement;
    if (!current || !text) return;
    text.setAttribute("aria-controls", id);
    text.setAttribute("aria-activedescendant", current);
    return () => {
      text.removeAttribute("aria-controls");
      text.removeAttribute("aria-activedescendant");
    };
  }, [editor, id, current]);

  const pick = (n: number) => {
    menu.closeMenu();
    menu.clearQuery();
    insertOrUpdateBlockForSlashMenu(editor as unknown as BlockNoteEditor, found[n]!.block);
    editor.focus();
  };
  useImperativeHandle(handle, () => ({
    onKey: ({ key, nativeEvent }) => {
      if (!isOpen || nativeEvent.isComposing) return false;
      const step = { ArrowDown: 1, ArrowUp: -1 }[key];
      if (step) setPicked({ query: state!.query, at: (at + step + found.length) % found.length });
      else if (key === "Enter" || key === "Tab") pick(at);
      else if (key === "Escape") menu.closeMenu();
      else return false;
      return true;
    },
  }));

  if (!isOpen) return null;
  return (
    // The choice belongs to the text, which a <select> cannot.
    // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
    <div ref={list} id={id} role="listbox" aria-label="Blocks" tabIndex={-1} className="absolute z-10 w-[260px] max-w-full rounded-lg border border-border bg-card p-1 shadow-menu">
      {found.map(({ id: choice, name, keys }, n) => (
        // The text keeps the cursor, and its keys move the choice.
        // oxlint-disable-next-line jsx-a11y/click-events-have-key-events
        <div
          key={choice}
          id={idOf(choice)}
          // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
          role="option"
          tabIndex={-1}
          aria-selected={n === at}
          onPointerMove={() => n !== at && setPicked({ query: state!.query, at: n })}
          onMouseDown={(event) => event.preventDefault()}
          onClick={() => pick(n)}
          className={`flex h-8 cursor-pointer items-center justify-between rounded-sm px-2 text-[14px] ${n === at ? "bg-accent" : ""}`}
        >
          {name}
          {keys && (
            <span aria-hidden className="text-[11px] text-muted-foreground">
              {keys}
            </span>
          )}
        </div>
      ))}
    </div>
  );
}
