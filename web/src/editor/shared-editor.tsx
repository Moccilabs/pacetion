import "@blocknote/core/style.css";
import "./editor.css";
import { BlockNoteEditor } from "@blocknote/core";
import { type CollaborationUser, withCollaboration } from "@blocknote/core/yjs";
import { Add01Icon } from "@hugeicons/core-free-icons";
import { fragmentName } from "@pacetion/editor-schema/blocknote";
import { useQueryClient } from "@tanstack/react-query";
import { TextSelection } from "prosemirror-state";
import { type ClipboardEvent, type DragEvent, type KeyboardEvent, useEffect, useEffectEvent, useId, useRef, useState } from "react";
import { colorOf } from "../collab/colors";
import type { SharedText } from "../collab/shared-text";
import { Icon } from "../components/icon";
import { useDemo } from "../demo";
import type { TextPlace } from "./embeds";
import { HostedEmbeds, Hosts } from "./hosts";
import { listenForMentions, MentionMenu } from "./mention-menu";
import { pasteItem } from "./paste-item";
import type { SuggestionsHandle } from "./suggestions";
import type { Editor } from "./toolbar";
import { filesIn, hasFiles } from "../screens/work-item/uploads";
import { editorOptions } from "./create";
import { FloatingToolbar } from "./floating-toolbar";
import { ImageUploads, imageTypes, spotAt, UploadingImages } from "./image-uploads";
import { listenForSlash, openAtEnd, SlashMenu } from "./slash-menu";

/** A place in the window, as for `posAtCoords`. */
export type Point = { left: number; top: number };

/** How the text looks where it stands. */
export type Look = {
  /** The name of the text for those who do not see it. */
  label: string;
  /** Says in an empty text that people can write there. */
  empty: string;
  className?: string;
  /** For the line below the text that adds a block. */
  hintClassName: string;
};

type Props = {
  look: Look;
  place: TextPlace;
  /** The project of the text, whose people can be mentioned. */
  project: string;
  shared: SharedText;
  canEdit: boolean;
  /** Where somebody wanted to write before the editor was there. */
  pressed: Point | undefined;
  /** Gets a function that puts the cursor into the text. */
  onReady?: (focus: (() => void) | undefined) => void;
};

export const setEditable = (editor: Editor, is: boolean) => {
  if (editor.isEditable !== is) editor.isEditable = is;
};

/** What the element of an editor needs for `editor.css`. */
export const editorClass = "bn-root pacetion-editor";

const hintText = "Type / for blocks, @ to mention";

/** Opening a text must not change it, whatever is in it. */
export function openEditor({ document, awareness }: SharedText, { label, empty }: Look, hosts: Hosts, uploads: ImageUploads): Editor {
  const user = awareness.getLocalState()!.user as { id: string; name: string; color: string };
  const editor = BlockNoteEditor.create(
    withCollaboration({
      ...editorOptions(label, hosts),
      extensions: [uploads.extension],
      // Otherwise everyone who opens the text would add a block to it.
      trailingBlock: false,
      placeholders: { default: hintText, emptyDocument: empty },
      collaboration: { fragment: document.getXmlFragment(fragmentName), user, provider: { awareness }, renderCursor, showCursorLabels: "always" },
    }),
  );
  listenForSlash(editor);
  listenForMentions(editor);
  uploads.editor = editor;
  return editor;
}

/** The place where somebody else writes. What it shows comes from their browser. */
function renderCursor({ id, name }: CollaborationUser): HTMLElement {
  const cursor = document.createElement("span");
  const label = document.createElement("span");
  cursor.className = "text-cursor";
  cursor.style.setProperty("--person", colorOf(String(id)));
  label.className = "text-cursor-label";
  label.textContent = name.slice(0, 80);
  // Characters without a width keep the line as it is.
  cursor.append("⁠", label, "⁠");
  return cursor;
}

/** Near the end of a line, there may be no room for a name on the usual side. */
function placeNames(text: HTMLElement) {
  const { right } = text.getBoundingClientRect();
  for (const label of text.querySelectorAll<HTMLElement>(".text-cursor-label")) {
    const start = label.parentElement!.getBoundingClientRect().left;
    label.classList.toggle("text-cursor-label-before", start + label.offsetWidth > right);
  }
}

/** Edits a text together with everyone else who has it open. `shared` stays the same for as long as the editor is there. */
export function SharedEditor({ look, place, project, shared, canEdit, onReady, pressed }: Props) {
  const queryClient = useQueryClient();
  const [hosts] = useState(() => new Hosts());
  const [uploads] = useState(() => new ImageUploads(place));
  const [editor] = useState(() => openEditor(shared, look, hosts, uploads));
  const [isAtEnd, setAtEnd] = useState(false);
  const frame = useRef<HTMLDivElement>(null);
  const text = useRef<HTMLDivElement>(null);
  const tools = useRef<{ focus: () => void }>(null);
  const hint = useRef<HTMLButtonElement>(null);
  const slash = useRef<SuggestionsHandle>(null);
  const mentions = useRef<SuggestionsHandle>(null);
  const chooser = useRef<HTMLInputElement>(null);
  const help = useId();
  const canUpload = !useDemo();
  const ready = useEffectEvent((focus: (() => void) | undefined) => onReady?.(focus));
  const start = useEffectEvent(() => {
    const view = editor.prosemirrorView;
    const spot = pressed && canEdit && document.activeElement === document.body && view.posAtCoords(pressed);
    if (!spot) return;
    view.dispatch(view.state.tr.setSelection(TextSelection.near(view.state.doc.resolve(spot.pos))));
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
    const update = () => {
      const last = editor.document.at(-1);
      setAtEnd(editor.isFocused() && last?.type === "paragraph" && last.content.length === 0 && editor.getTextCursorPosition().block.id === last.id);
    };
    const element = text.current!;
    const stops = [editor.onSelectionChange(update), editor.onChange(update)];
    element.addEventListener("focusin", update);
    element.addEventListener("focusout", update);
    // Cursors move with every change to the text, also without being drawn again.
    let next = 0;
    const replace = () => {
      cancelAnimationFrame(next);
      next = requestAnimationFrame(() => placeNames(element));
    };
    const { _tiptapEditor: changes } = editor;
    changes.on("transaction", replace);
    window.addEventListener("resize", replace);
    return () => {
      cancelAnimationFrame(next);
      changes.off("transaction", replace);
      window.removeEventListener("resize", replace);
      stops.forEach((stop) => stop());
      element.removeEventListener("focusin", update);
      element.removeEventListener("focusout", update);
      ready(undefined);
      uploads.stop();
      editor.unmount();
    };
  }, [editor, uploads, help]);
  useEffect(() => setEditable(editor, canEdit), [editor, canEdit]);
  useEffect(() => start(), []);

  const onKeyDown = (event: KeyboardEvent) => {
    if (!text.current!.contains(event.target as Node) || !canEdit) return;
    const isTaken = slash.current?.onKey(event) || mentions.current?.onKey(event) || moveOut(event);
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
  const onPaste = (event: ClipboardEvent) => {
    if (!text.current!.contains(event.target as Node) || !canEdit) return;
    const { clipboardData } = event;
    if (hasFiles(clipboardData)) {
      if (canUpload) uploads.add(...withSpot(clipboardData, editor.getTextCursorPosition().block));
    } else if (!pasteItem(editor, queryClient, place.slug, clipboardData)) return;
    event.preventDefault();
    event.stopPropagation();
  };
  /** The browser would open a file that nobody takes. */
  const onDrag = (event: DragEvent) => {
    if (!event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    event.stopPropagation();
    if (!canEdit || !canUpload) event.dataTransfer.dropEffect = "none";
    else if (event.type === "drop") uploads.add(...withSpot(event.dataTransfer, blockAt(editor, { left: event.clientX, top: event.clientY })));
  };
  return (
    <div ref={frame} onKeyDownCapture={onKeyDown} onPasteCapture={onPaste} onDragOverCapture={onDrag} onDropCapture={onDrag} className="group/text relative flow-root">
      <div ref={text} className={`${editorClass} ${look.className ?? ""}`} />
      <HostedEmbeds editor={editor} hosts={hosts} place={place} />
      <UploadingImages uploads={uploads} canEdit={canEdit} />
      {canEdit && (
        <>
          <p id={help} hidden>
            Type a slash for a list of blocks, and an at sign for people and work items. Press Alt and F10 for the tools for selected text or a table, and Escape to leave the text.
          </p>
          <FloatingToolbar editor={editor} frame={frame} handle={tools} />
          <SlashMenu editor={editor} frame={frame} handle={slash} onImage={canUpload ? () => chooser.current!.click() : undefined} />
          <MentionMenu slug={place.slug} project={project} editor={editor} frame={frame} handle={mentions} />
          {canUpload && (
            <input
              ref={chooser}
              type="file"
              accept={imageTypes}
              multiple
              hidden
              aria-label="Images"
              onChange={({ target }) => {
                if (target.files) uploads.add([...target.files], spotAt(editor.getTextCursorPosition().block));
                target.value = ""; // so that the same file can be chosen again
              }}
            />
          )}
          <button
            ref={hint}
            type="button"
            onClick={() => openAtEnd(editor)}
            className={`flex h-8 items-center gap-2.5 rounded-sm text-left text-muted-foreground hover:opacity-100 focus:opacity-100 ${look.hintClassName} ${isAtEnd ? "opacity-0!" : ""}`}
          >
            <Icon icon={Add01Icon} />
            {hintText}
          </button>
        </>
      )}
    </div>
  );
}

/** What `ImageUploads.add` takes. */
function withSpot(transfer: DataTransfer, block: Parameters<typeof spotAt>[0]): Parameters<ImageUploads["add"]> {
  const [files, folders] = filesIn(transfer);
  return [files, spotAt(block), folders];
}

/** The block below the pointer, or the last one. */
function blockAt(editor: Editor, place: Point) {
  const view = editor.prosemirrorView;
  const found = view.posAtCoords(place);
  let block: ReturnType<Editor["getBlock"]>;
  if (found) {
    const at = view.state.doc.resolve(found.pos);
    // From the outside to the inside.
    for (let depth = 1; depth <= at.depth; depth++) block = editor.getBlock((at.node(depth).attrs.id as string | null) ?? "") ?? block;
    // A block without a text of its own is next to the place, not around it.
    block = editor.getBlock((at.nodeAfter?.attrs.id as string | null | undefined) ?? "") ?? block;
  }
  return block ?? editor.document.at(-1)!;
}
