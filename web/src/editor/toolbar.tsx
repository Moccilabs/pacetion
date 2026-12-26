import { ArrowDown01Icon, Link01Icon, SourceCodeIcon, TextBoldIcon, TextItalicIcon, TextStrikethroughIcon, TextUnderlineIcon } from "@hugeicons/core-free-icons";
import { isLink, type StyleName } from "@pacetion/editor-schema";
import type { blockNoteSchema } from "@pacetion/editor-schema/blocknote";
import { addColumnAfter, addColumnBefore, addRowAfter, addRowBefore, deleteColumn, deleteRow, deleteTable, toggleHeaderRow } from "prosemirror-tables";
import { type FormEvent, useEffect, useReducer, useState } from "react";
import { Button } from "../components/button";
import { Icon, type IconSvgElement } from "../components/icon";
import { Popover } from "../components/popover";
import { OneOf } from "../screens/work-items/pickers";

export type Editor = typeof blockNoteSchema.BlockNoteEditor;
type Command = Parameters<Editor["exec"]>[0];

/** What a block can be, in the toolbar and in the menu of the "/" key. */
export const kinds = {
  paragraph: { name: "Text", type: "paragraph", props: {} },
  "heading-1": { name: "Heading 1", type: "heading", props: { level: 1 } },
  "heading-2": { name: "Heading 2", type: "heading", props: { level: 2 } },
  "heading-3": { name: "Heading 3", type: "heading", props: { level: 3 } },
  bulletListItem: { name: "Bulleted list", type: "bulletListItem", props: {} },
  numberedListItem: { name: "Numbered list", type: "numberedListItem", props: {} },
  checkListItem: { name: "Checklist", type: "checkListItem", props: {} },
  quote: { name: "Quote", type: "quote", props: {} },
  codeBlock: { name: "Code block", type: "codeBlock", props: {} },
  callout: { name: "Callout", type: "callout", props: {} },
} as const;
export type Kind = keyof typeof kinds;

const styles: { name: StyleName; label: string; icon: IconSvgElement }[] = [
  { name: "bold", label: "Bold", icon: TextBoldIcon },
  { name: "italic", label: "Italic", icon: TextItalicIcon },
  { name: "underline", label: "Underline", icon: TextUnderlineIcon },
  { name: "strike", label: "Strikethrough", icon: TextStrikethroughIcon },
  { name: "code", label: "Code", icon: SourceCodeIcon },
];

const tool = "flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent aria-pressed:bg-accent aria-pressed:text-foreground disabled:opacity-40";

const tableActions: { label: string; command: Command; destructive?: boolean }[] = [
  { label: "Add row above", command: addRowBefore },
  { label: "Add row below", command: addRowAfter },
  { label: "Add column before", command: addColumnBefore },
  { label: "Add column after", command: addColumnAfter },
  { label: "Header row on or off", command: toggleHeaderRow },
  { label: "Delete row", command: deleteRow, destructive: true },
  { label: "Delete column", command: deleteColumn, destructive: true },
  { label: "Delete table", command: deleteTable, destructive: true },
];

/** Changes the table that the cursor is in. */
function TableMenu({ editor }: { editor: Editor }) {
  return (
    <Popover
      label="Table"
      width={200}
      triggerClassName="flex h-8 shrink-0 items-center gap-1.5 rounded-md px-2 text-[13px] font-medium hover:bg-accent"
      trigger={
        <>
          Table
          <Icon icon={ArrowDown01Icon} size={14} className="text-muted-foreground" />
        </>
      }
    >
      {(close) =>
        tableActions.map(({ label, command, destructive }) => (
          <button
            key={label}
            type="button"
            onClick={() => {
              close();
              editor.exec(command);
              editor.focus();
            }}
            className={`flex h-8 w-full items-center rounded-sm px-2 text-[13px] ${destructive ? "text-destructive hover:bg-destructive-muted" : "hover:bg-accent"}`}
          >
            {label}
          </button>
        ))
      }
    </Popover>
  );
}

type ToolbarProps = {
  editor: Editor;
  /** Some places have room for only a few tools when no text is selected. */
  onlyTable?: boolean;
};

export function Toolbar({ editor, onlyTable = false }: ToolbarProps) {
  const [, refresh] = useReducer((n: number) => n + 1, 0);
  useEffect(() => {
    const stops = [editor.onSelectionChange(refresh), editor.onChange(refresh)];
    return () => stops.forEach((stop) => stop());
  }, [editor]);

  const { block } = editor.getTextCursorPosition();
  const level = "level" in block.props ? `-${block.props.level}` : "";
  const kind = `${block.type}${level}` as Kind;
  const inCode = block.type === "codeBlock";
  if (onlyTable) return <TableMenu editor={editor} />;
  const active: Partial<Record<StyleName, boolean>> = editor.getActiveStyles();
  const setKind = (next: Kind) => {
    const { type, props } = kinds[next];
    for (const chosen of editor.getSelection()?.blocks ?? [block]) if (chosen.type !== "table") editor.updateBlock(chosen, { type, props } as Parameters<Editor["updateBlock"]>[1]);
    editor.focus();
  };
  return (
    // A press on a button leaves the selection in the text.
    // oxlint-disable-next-line jsx-a11y/interactive-supports-focus
    <div role="toolbar" aria-label="Formatting" onMouseDown={(event) => !(event.target as Element).closest("input") && event.preventDefault()} className="flex flex-wrap items-center gap-0.5">
      {block.type === "table" ? (
        <TableMenu editor={editor} />
      ) : (
        <Popover
          label={`Style: ${kinds[kind]?.name ?? ""}`}
          width={200}
          triggerClassName="flex h-8 shrink-0 items-center gap-1.5 rounded-md px-2 text-[13px] font-medium hover:bg-accent"
          trigger={
            <>
              {kinds[kind]?.name}
              <Icon icon={ArrowDown01Icon} size={14} className="text-muted-foreground" />
            </>
          }
        >
          {(close) => (
            <OneOf
              choices={Object.entries(kinds).map(([value, { name }]) => ({ value, name, icon: null }))}
              value={kind}
              searchable={false}
              onPick={(next) => {
                close();
                setKind(next as Kind);
              }}
            />
          )}
        </Popover>
      )}
      {styles.map(({ name, label, icon }) => (
        <button
          key={name}
          type="button"
          aria-label={label}
          title={label}
          aria-pressed={active[name] === true}
          disabled={inCode}
          onClick={() => {
            editor.toggleStyles({ [name]: true });
            editor.focus();
          }}
          className={tool}
        >
          <Icon icon={icon} />
        </button>
      ))}
      <Popover label="Link" width={280} disabled={inCode} triggerClassName={tool} trigger={<Icon icon={Link01Icon} />}>
        {(close) => <LinkForm editor={editor} close={close} />}
      </Popover>
    </div>
  );
}

function LinkForm({ editor, close }: { editor: Editor; close: () => void }) {
  const [current] = useState(() => editor.getSelectedLinkUrl());
  const [typed, setTyped] = useState(current ?? "");
  const [refused, setRefused] = useState(false);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const address = typed.trim();
    // People type addresses without the beginning.
    const href = /^[a-z][a-z\d+.-]*:/i.test(address) ? address : `https://${address}`;
    if (!address || !isLink(href)) return setRefused(true);
    close();
    if (current !== undefined) editor.editLink(href, linkText(editor) ?? href);
    else if (editor.getSelectedText()) editor.createLink(href);
    else editor.createLink(href, address);
    editor.focus();
  };
  return (
    <form onSubmit={submit} className="flex flex-col gap-2 p-1">
      <input
        aria-label="Address of the link"
        aria-invalid={refused}
        placeholder="https://…"
        value={typed}
        onChange={(event) => {
          setTyped(event.target.value);
          setRefused(false);
        }}
        data-invalid={refused}
        className="control h-9 w-full px-3 text-[14px] outline-none placeholder:text-muted-foreground"
      />
      <p role="alert" className="text-[12px] text-destructive empty:hidden">
        {refused && "Use an address that starts with https, http or mailto."}
      </p>
      <div className="flex justify-end gap-2">
        {current !== undefined && (
          <Button
            variant="ghost"
            size="small"
            onClick={() => {
              close();
              editor.deleteLink();
              editor.focus();
            }}
          >
            Remove
          </Button>
        )}
        <Button type="submit" size="small">
          {current === undefined ? "Add link" : "Change link"}
        </Button>
      </div>
    </form>
  );
}

/** The words of the link that the cursor is in. */
const linkText = (editor: Editor) => editor.getLinkMarkAtPos(editor.prosemirrorState.selection.from)?.text;
