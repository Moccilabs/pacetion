import "@blocknote/core/style.css";
import "../work-item/editor.css";
import "./text.css";
import { BlockNoteEditor } from "@blocknote/core";
import { type CollaborationUser, withCollaboration } from "@blocknote/core/yjs";
import { Add01Icon } from "@hugeicons/core-free-icons";
import type { Block } from "@pacetion/editor-schema";
import { fragmentName } from "@pacetion/editor-schema/blocknote";
import { TextSelection } from "prosemirror-state";
import { type KeyboardEvent, useEffect, useEffectEvent, useId, useRef, useState } from "react";
import { colorOf } from "../../collab/colors";
import type { SharedText } from "../../collab/shared-text";
import { Icon } from "../../components/icon";
import type { Editor } from "../../editor/toolbar";
import { createEditor, editorOptions } from "../work-item/editor";
import { FloatingToolbar } from "./floating-toolbar";
import { listenForSlash, openAtEnd, SlashMenu, type SlashMenuHandle } from "./slash-menu";

type Props = {
  /** The copy for reading, until the shared text is there. */
  blocks: Block[];
  shared: SharedText | undefined;
  canEdit: boolean;
  /** Gets a function that puts the cursor into the text. */
  onReady: (focus: (() => void) | undefined) => void;
};

/** The text of a page. It is loaded after the page itself, because the editor is large. */
export default function PageText({ blocks, shared, canEdit, onReady }: Props) {
  const [pressed, setPressed] = useState<Point>();
  if (!shared) return <Copy blocks={blocks} onPress={setPressed} />;
  return <SharedEditor key={shared.document.guid} shared={shared} canEdit={canEdit} onReady={onReady} pressed={pressed} />;
}

/** A place in the window, as for `posAtCoords`. */
type Point = { left: number; top: number };

const setEditable = (editor: Editor, is: boolean) => {
  if (editor.isEditable !== is) editor.isEditable = is;
};

const root = "bn-root pacetion-editor pacetion-page";

/** The same editor, which nobody can write in yet, so that nothing moves when the shared text comes. */
function Copy({ blocks, onPress }: { blocks: Block[]; onPress: (place: Point) => void }) {
  const [editor] = useState(() => createEditor("Text", blocks));
  const text = useRef<HTMLDivElement>(null);
  useEffect(() => {
    setEditable(editor, false);
    editor.mount(text.current!);
    return () => editor.unmount();
  }, [editor]);
  // Whoever wants to write already gets the cursor there as soon as that works.
  return <div ref={text} aria-busy onPointerUp={({ clientX, clientY }) => onPress({ left: clientX, top: clientY })} className={root} />;
}

function openEditor({ document, awareness }: SharedText): Editor {
  const user = awareness.getLocalState()!.user as { id: string; name: string; color: string };
  const editor = BlockNoteEditor.create(
    withCollaboration({
      ...editorOptions("Text"),
      // Otherwise everyone who opens the page would add a block to it.
      trailingBlock: false,
      placeholders: { default: "Type / for blocks", emptyDocument: "Write something, or type / for blocks" },
      collaboration: { fragment: document.getXmlFragment(fragmentName), user, provider: { awareness }, renderCursor, showCursorLabels: "always" },
    }),
  );
  listenForSlash(editor);
  return editor;
}

/** The place where somebody else writes. What it shows comes from their browser. */
function renderCursor({ id, name }: CollaborationUser): HTMLElement {
  const cursor = document.createElement("span");
  const label = document.createElement("span");
  cursor.className = "page-cursor";
  cursor.style.setProperty("--person", colorOf(String(id)));
  label.className = "page-cursor-label";
  label.textContent = name.slice(0, 80);
  // Characters without a width keep the line as it is.
  cursor.append("⁠", label, "⁠");
  return cursor;
}

function SharedEditor({ shared, canEdit, onReady, pressed }: Omit<Props, "blocks"> & { shared: SharedText; pressed: Point | undefined }) {
  const [editor] = useState(() => openEditor(shared));
  const [isAtEnd, setAtEnd] = useState(false);
  const frame = useRef<HTMLDivElement>(null);
  const text = useRef<HTMLDivElement>(null);
  const tools = useRef<{ focus: () => void }>(null);
  const hint = useRef<HTMLButtonElement>(null);
  const slash = useRef<SlashMenuHandle>(null);
  const help = useId();
  const ready = useEffectEvent(onReady);
  const start = useEffectEvent(() => {
    const view = editor.prosemirrorView;
    const place = pressed && canEdit && document.activeElement === document.body && view.posAtCoords(pressed);
    if (!place) return;
    view.dispatch(view.state.tr.setSelection(TextSelection.near(view.state.doc.resolve(place.pos))));
    editor.focus();
  });

  useEffect(() => {
    editor.mount(text.current!);
    editor.domElement?.setAttribute("aria-describedby", help);
    ready(() => {
      editor.setTextCursorPosition(editor.document[0]!, "start");
      editor.focus();
    });
    // An empty line with the cursor says the same as the hint below the text.
    const look = () => {
      const last = editor.document.at(-1);
      setAtEnd(editor.isFocused() && last?.type === "paragraph" && last.content.length === 0 && editor.getTextCursorPosition().block.id === last.id);
    };
    const element = text.current!;
    const stops = [editor.onSelectionChange(look), editor.onChange(look)];
    element.addEventListener("focusin", look);
    element.addEventListener("focusout", look);
    return () => {
      stops.forEach((stop) => stop());
      element.removeEventListener("focusin", look);
      element.removeEventListener("focusout", look);
      ready(undefined);
      editor.unmount();
    };
  }, [editor, help]);
  useEffect(() => setEditable(editor, canEdit), [editor, canEdit]);
  useEffect(() => start(), []);

  const onKeyDown = (event: KeyboardEvent) => {
    if (!text.current!.contains(event.target as Node) || !canEdit) return;
    const isTaken = slash.current?.onKey(event) || moveOut(event);
    if (!isTaken) return;
    event.preventDefault();
    event.stopPropagation();
  };
  /** Tab moves list items and goes through tables, so other keys lead out of the text. */
  const moveOut = (event: KeyboardEvent) => {
    if (event.key === "F10" && event.altKey) tools.current?.focus();
    else if (event.key === "Escape" && !event.nativeEvent.isComposing) hint.current!.focus();
    else return false;
    return true;
  };
  return (
    <div ref={frame} onKeyDownCapture={onKeyDown} className="relative">
      <div ref={text} className={root} />
      {canEdit && (
        <>
          <p id={help} hidden>
            Type a slash for a list of blocks. Press Alt and F10 for the tools for selected text or a table, and Escape to leave the text.
          </p>
          <FloatingToolbar editor={editor} frame={frame} handle={tools} />
          <SlashMenu editor={editor} frame={frame} handle={slash} />
          <button
            ref={hint}
            type="button"
            onClick={() => openAtEnd(editor)}
            className={`mt-3 flex h-8 w-full items-center gap-2.5 rounded-sm text-left text-[15px] text-muted-foreground opacity-70 hover:opacity-100 focus:opacity-100 ${isAtEnd ? "opacity-0!" : ""}`}
          >
            <Icon icon={Add01Icon} />
            Type / for blocks
          </button>
        </>
      )}
    </div>
  );
}
