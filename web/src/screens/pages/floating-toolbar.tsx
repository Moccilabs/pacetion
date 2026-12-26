import { type RefObject, useEffect, useEffectEvent, useImperativeHandle, useLayoutEffect, useRef, useState } from "react";
import { type Editor, Toolbar } from "../../editor/toolbar";

type Props = {
  editor: Editor;
  /** What the tools are placed in. */
  frame: RefObject<HTMLElement | null>;
  /** For the key that leads to the tools. */
  handle: RefObject<{ focus: () => void } | null>;
};

type Kind = "text" | "table";

/** The tools for the selected text above it, or those for the table that the cursor is in. */
export function FloatingToolbar({ editor, frame, handle }: Props) {
  const [kind, setKind] = useState<Kind>();
  const [, move] = useState(0);
  const tools = useRef<HTMLDivElement>(null);
  const isPressed = useRef(false);
  useImperativeHandle(handle, () => ({ focus: () => tools.current?.querySelector<HTMLElement>("button:not(:disabled)")?.focus() }), []);

  const update = useEffectEvent(() => {
    const { activeElement } = document;
    // The tools stay while somebody uses them.
    if (tools.current?.contains(activeElement)) return;
    const { selection } = editor.prosemirrorState;
    const isInText = editor.domElement?.contains(activeElement) === true;
    if (!isInText || isPressed.current) setKind(undefined);
    else if (!selection.empty && editor.getSelectedText() !== "") setKind("text");
    else setKind(editor.getTextCursorPosition().block.type === "table" ? "table" : undefined);
    move((n) => n + 1);
  });
  useEffect(() => {
    const element = frame.current!;
    const later = () => setTimeout(update); // the focus is still between two elements
    const press = (event: Event) => {
      isPressed.current = editor.domElement?.contains(event.target as Node) === true;
    };
    const release = () => {
      if (!isPressed.current) return;
      isPressed.current = false;
      setTimeout(update); // the editor learns about the selection first
    };
    const stops = [editor.onSelectionChange(() => update(), true), editor.onChange(() => update())];
    element.addEventListener("focusin", later);
    element.addEventListener("focusout", later);
    element.addEventListener("pointerdown", press);
    window.addEventListener("pointerup", release);
    window.addEventListener("pointercancel", release);
    window.addEventListener("resize", later);
    return () => {
      stops.forEach((stop) => stop());
      element.removeEventListener("focusin", later);
      element.removeEventListener("focusout", later);
      element.removeEventListener("pointerdown", press);
      window.removeEventListener("pointerup", release);
      window.removeEventListener("pointercancel", release);
      window.removeEventListener("resize", later);
    };
  }, [editor, frame]);

  useLayoutEffect(() => {
    if (!kind) return;
    const box = frame.current!.getBoundingClientRect();
    const element = tools.current!;
    const { offsetWidth, offsetHeight } = element;
    const table = kind === "table" ? editor.domElement?.querySelector(`[data-id="${editor.getTextCursorPosition().block.id}"] table`) : undefined;
    const about = table?.getBoundingClientRect() ?? editor.getSelectionBoundingBox();
    if (!about) return;
    const left = table ? about.right - offsetWidth : about.left - 4;
    element.style.left = `${Math.max(0, Math.min(left - box.left, box.width - offsetWidth))}px`;
    element.style.top = `${about.top - box.top - offsetHeight + (table ? 12 : -6)}px`;
  });

  if (!kind) return null;
  return (
    // oxlint-disable-next-line jsx-a11y/no-static-element-interactions
    <div
      ref={tools}
      onKeyDown={(event) => {
        // An open menu inside closes first, by itself.
        if (event.key !== "Escape" || tools.current!.querySelector(":popover-open")) return;
        event.stopPropagation();
        editor.focus();
      }}
      className="absolute z-10 max-w-full rounded-md border border-border bg-card p-0.5 shadow-menu"
    >
      <Toolbar editor={editor} onlyTable={kind === "table"} />
    </div>
  );
}
