import { SuggestionMenu } from "@blocknote/core/extensions";
import { type KeyboardEvent, type ReactNode, type RefObject, useCallback, useEffect, useEffectEvent, useId, useImperativeHandle, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import type { Editor } from "./toolbar";

export type Suggestion = {
  id: string;
  /** Stands above the first one of its kind. */
  group?: string;
  content: ReactNode;
  /** Called when the text has no longer what somebody typed to find it. */
  onPick: () => void;
};

export type SuggestionsHandle = {
  /** Takes the keys that the open menu needs, and says whether it did. */
  onKey: (event: KeyboardEvent) => boolean;
};

/** What somebody types after this character, and undefined while they do not. */
export function useSuggestionQuery(editor: Editor, trigger: string): string | undefined {
  const state = useSuggestionState(editor);
  return state?.show && state.triggerCharacter === trigger ? state.query : undefined;
}

function useSuggestionState(editor: Editor) {
  const { store } = editor.getExtension(SuggestionMenu)!;
  const subscribe = useCallback((listener: () => void) => store.subscribe(listener), [store]);
  return useSyncExternalStore(subscribe, () => store.state);
}

type Props = {
  editor: Editor;
  /** What the menu is placed in. */
  frame: RefObject<HTMLElement | null>;
  handle: RefObject<SuggestionsHandle | null>;
  label: string;
  suggestions: Suggestion[];
  className: string;
  rowClassName: string;
};

/** What somebody can choose from while they type in the text. The cursor stays there, so that they can type more of it. */
export function Suggestions({ editor, frame, handle, label, suggestions: found, className, rowClassName }: Props) {
  const menu = editor.getExtension(SuggestionMenu)!;
  const state = useSuggestionState(editor);
  const isOpen = found.length > 0;
  // The choice belongs to what was typed: another letter starts at the top again.
  const [picked, setPicked] = useState<{ query: string | undefined; id: string }>();
  const at = Math.max(0, picked?.query === state?.query ? found.findIndex((one) => one.id === picked?.id) : 0);
  const id = useId();
  const list = useRef<HTMLDivElement>(null);
  const idOf = (choice: string) => `${id}-${choice}`;
  const current = isOpen ? idOf(found[at]!.id) : undefined;

  const placeAt = ({ left, bottom }: { left: number; bottom: number }) => {
    const box = frame.current!.getBoundingClientRect();
    const { style, offsetWidth } = list.current!;
    style.left = `${Math.max(0, Math.min(left - box.left, box.width - offsetWidth))}px`;
    style.top = `${bottom - box.top + 6}px`;
  };
  useLayoutEffect(() => {
    if (isOpen) placeAt(state!.referencePos);
  });
  // The editor only says where it is when somebody types. The text also moves when a phone is turned.
  const follow = useEffectEvent(() => {
    const view = editor.prosemirrorView;
    if (state && view) placeAt(view.coordsAtPos(view.state.selection.from - state.query.length - 1));
  });
  useEffect(() => {
    if (!isOpen) return;
    window.addEventListener("resize", follow);
    return () => window.removeEventListener("resize", follow);
  }, [isOpen]);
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
    found[n]!.onPick();
  };
  useImperativeHandle(handle, () => ({
    onKey: ({ key, nativeEvent }) => {
      if (!isOpen || nativeEvent.isComposing) return false;
      const step = { ArrowDown: 1, ArrowUp: -1 }[key];
      if (step) setPicked({ query: state?.query, id: found[(at + step + found.length) % found.length]!.id });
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
    <div ref={list} id={id} role="listbox" aria-label={label} tabIndex={-1} className={`absolute z-10 max-w-full border border-border bg-card p-1 ${className}`}>
      {found.map(({ id: choice, group, content }, n) => (
        <div key={choice} role="presentation">
          {group && group !== found[n - 1]?.group && (
            <p aria-hidden className="px-2 pt-2 pb-1 text-[11px] leading-[14px] font-semibold tracking-[0.5px] text-muted-foreground uppercase">
              {group}
            </p>
          )}
          {/* The text keeps the cursor, and its keys move the choice. */}
          {/* oxlint-disable-next-line jsx-a11y/click-events-have-key-events */}
          <div
            id={idOf(choice)}
            // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
            role="option"
            tabIndex={-1}
            aria-selected={n === at}
            onPointerMove={() => n !== at && setPicked({ query: state?.query, id: choice })}
            onMouseDown={(event) => event.preventDefault()}
            onClick={() => pick(n)}
            className={`flex cursor-pointer items-center rounded-sm px-2 ${rowClassName} ${n === at ? "bg-accent" : ""}`}
          >
            {content}
          </div>
        </div>
      ))}
    </div>
  );
}
