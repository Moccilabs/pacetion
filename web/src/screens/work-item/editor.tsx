import "@blocknote/core/style.css";
import "./editor.css";
import { BlockNoteEditor } from "@blocknote/core";
import { type Block, isLink } from "@pacetion/editor-schema";
import { createSchema } from "@pacetion/editor-schema/blocknote";
import { clean, type EditorBlock, forEditor } from "@pacetion/editor-schema/convert";
import { type KeyboardEvent, type ReactNode, useEffect, useEffectEvent, useId, useRef, useState } from "react";
import type { TextPlace } from "../../editor/embeds";
import { calloutIcon, HostedEmbeds, Hosts } from "../../editor/hosts";
import { type Editor, Toolbar } from "../../editor/toolbar";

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

const setEditable = (editor: Editor, is: boolean) => {
  editor.isEditable = is;
};

export const contentOf = (editor: Editor) => clean(editor.document as unknown as EditorBlock[]);

type Props = {
  label: string;
  place: TextPlace;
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
export default function RichTextEditor({ label, place, initial, onReady, onEdit, onSave, saving, notice, children }: Props) {
  const [hosts] = useState(() => new Hosts());
  const [editor] = useState(() => createEditor(label, initial, hosts));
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
      <HostedEmbeds editor={editor} hosts={hosts} place={place} />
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
