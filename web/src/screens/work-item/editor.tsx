import "@blocknote/core/style.css";
import "./editor.css";
import { BlockNoteEditor, BlockNoteSchema, createCodeBlockSpec, createHeadingBlockSpec, defaultBlockSpecs, defaultStyleSpecs } from "@blocknote/core";
import { ArrowDown01Icon, Link01Icon, SourceCodeIcon, TextBoldIcon, TextItalicIcon, TextStrikethroughIcon, TextUnderlineIcon } from "@hugeicons/core-free-icons";
import { type Block, headingLevels, isLink, type StyleName } from "@pacetion/editor-schema";
import { type FormEvent, type KeyboardEvent, type ReactNode, useEffect, useEffectEvent, useId, useReducer, useRef, useState } from "react";
import { Button } from "../../components/button";
import { Icon, type IconSvgElement } from "../../components/icon";
import { Popover } from "../../components/popover";
import { OneOf } from "../work-items/pickers";
import { clean, type EditorBlock, forEditor } from "./convert";

const { paragraph, bulletListItem, numberedListItem, checkListItem, quote } = defaultBlockSpecs;
const { bold, italic, underline, strike, code } = defaultStyleSpecs;

/** The blocks of packages/editor-schema, and no more. */
const schema = BlockNoteSchema.create({
  blockSpecs: {
    paragraph,
    heading: createHeadingBlockSpec({ levels: headingLevels, allowToggleHeadings: false }),
    bulletListItem,
    numberedListItem,
    checkListItem,
    quote,
    codeBlock: createCodeBlockSpec(),
  },
  styleSpecs: { bold, italic, underline, strike, code },
});

export const createEditor = (label: string, content: Block[]) =>
  BlockNoteEditor.create({
    schema,
    // An empty list is no text for the editor.
    ...(content.length > 0 && { initialContent: forEditor(content) as never }),
    animations: false,
    links: { isValidLink: isLink },
    domAttributes: { editor: { "aria-label": label } },
    // The Content-Security-Policy refuses the style element that it would add.
    _tiptapOptions: { injectCSS: false },
  });

type Editor = ReturnType<typeof createEditor>;

const setEditable = (editor: Editor, is: boolean) => {
  editor.isEditable = is;
};

export const contentOf = (editor: Editor) => clean(editor.document as unknown as EditorBlock[]);

type Props = {
  label: string;
  initial: Block[];
  /** Gets a function that returns the text as it is now, and nothing when the editor goes away. */
  onReady: (read: (() => Block[]) | undefined) => void;
  /** Called with the first change. */
  onEdit: () => void;
  onSave: () => void;
  /** Nothing can be changed while it is being saved. */
  saving: boolean;
  /** Stands below the text, before the buttons. */
  notice?: ReactNode;
  /** The buttons at the end. */
  children: ReactNode;
};

/** Edits a formatted text. It is loaded only when somebody does that. */
export default function RichTextEditor({ label, initial, onReady, onEdit, onSave, saving, notice, children }: Props) {
  const [editor] = useState(() => createEditor(label, initial));
  const text = useRef<HTMLDivElement>(null);
  const footer = useRef<HTMLDivElement>(null);
  const help = useId();
  const edited = useEffectEvent(onEdit);
  const ready = useEffectEvent(onReady);

  useEffect(() => {
    editor.mount(text.current!);
    ready(() => contentOf(editor));
    editor.domElement?.setAttribute("aria-describedby", help);
    // To where people go on writing.
    const last = editor.document.at(-1);
    if (last) editor.setTextCursorPosition(last, "end");
    editor.focus();
    const stop = editor.onChange(() => edited());
    return () => {
      stop();
      ready(undefined);
      editor.unmount();
    };
  }, [editor, help]);

  const wasSaving = useRef(false);
  useEffect(() => {
    if (saving === wasSaving.current) return;
    wasSaving.current = saving;
    setEditable(editor, !saving);
    // It could not be saved, so people go on writing.
    if (!saving) editor.focus();
  }, [editor, saving]);

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      event.stopPropagation(); // the editor would start a new line
      onSave();
    } else if (event.key === "Escape" && text.current!.contains(event.target as Node)) {
      event.preventDefault();
      footer.current!.querySelector<HTMLElement>("button")?.focus();
    }
  };
  return (
    <div onKeyDownCapture={onKeyDown} className="control flex flex-col rounded-lg!">
      <div ref={text} className="bn-root pacetion-editor max-h-[70dvh] min-h-28 overflow-y-auto py-2" />
      <p id={help} hidden>
        Tab moves a list item further in. Press Escape to get to the buttons below, and Control or Command with Enter to save.
      </p>
      {notice}
      <div ref={footer} className="flex flex-wrap items-center gap-x-1 gap-y-2 border-t border-border p-2">
        <fieldset disabled={saving} className="contents">
          <Toolbar editor={editor} />
        </fieldset>
        <div className="ml-auto flex gap-2">{children}</div>
      </div>
    </div>
  );
}

const kinds = {
  paragraph: { name: "Text", type: "paragraph", props: {} },
  "heading-1": { name: "Heading 1", type: "heading", props: { level: 1 } },
  "heading-2": { name: "Heading 2", type: "heading", props: { level: 2 } },
  "heading-3": { name: "Heading 3", type: "heading", props: { level: 3 } },
  bulletListItem: { name: "Bulleted list", type: "bulletListItem", props: {} },
  numberedListItem: { name: "Numbered list", type: "numberedListItem", props: {} },
  checkListItem: { name: "Checklist", type: "checkListItem", props: {} },
  quote: { name: "Quote", type: "quote", props: {} },
  codeBlock: { name: "Code block", type: "codeBlock", props: {} },
} as const;

const styles: { name: StyleName; label: string; icon: IconSvgElement }[] = [
  { name: "bold", label: "Bold", icon: TextBoldIcon },
  { name: "italic", label: "Italic", icon: TextItalicIcon },
  { name: "underline", label: "Underline", icon: TextUnderlineIcon },
  { name: "strike", label: "Strikethrough", icon: TextStrikethroughIcon },
  { name: "code", label: "Code", icon: SourceCodeIcon },
];

const tool = "flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent aria-pressed:bg-accent aria-pressed:text-foreground disabled:opacity-40";

function Toolbar({ editor }: { editor: Editor }) {
  const [, refresh] = useReducer((n: number) => n + 1, 0);
  useEffect(() => {
    const stops = [editor.onSelectionChange(refresh), editor.onChange(refresh)];
    return () => stops.forEach((stop) => stop());
  }, [editor]);

  const { block } = editor.getTextCursorPosition();
  const level = "level" in block.props ? `-${block.props.level}` : "";
  const kind = `${block.type}${level}` as keyof typeof kinds;
  const inCode = block.type === "codeBlock";
  const active: Partial<Record<StyleName, boolean>> = editor.getActiveStyles();
  const setKind = (next: keyof typeof kinds) => {
    const { type, props } = kinds[next];
    for (const chosen of editor.getSelection()?.blocks ?? [block]) editor.updateBlock(chosen, { type, props } as Parameters<Editor["updateBlock"]>[1]);
    editor.focus();
  };
  return (
    // A press on a button leaves the selection in the text.
    // oxlint-disable-next-line jsx-a11y/interactive-supports-focus
    <div role="toolbar" aria-label="Formatting" onMouseDown={(event) => !(event.target as Element).closest("input") && event.preventDefault()} className="flex flex-wrap items-center gap-0.5">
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
              setKind(next as keyof typeof kinds);
            }}
          />
        )}
      </Popover>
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
