import { AtIcon } from "@hugeicons/core-free-icons";
import { type FormEvent, type KeyboardEvent, type ReactNode, useId, useLayoutEffect, useRef, useState } from "react";
import { ApiError, type Person } from "../../api/client";
import { useProjectPeople } from "../../api/queries";
import { Avatar } from "../../components/avatar";
import { Icon } from "../../components/icon";
import { choiceClass } from "../work-items/pickers";
import { type Draft, mention, moved, searchAt } from "./mentions";

type Props = {
  place: { slug: string; project: string };
  label: string;
  placeholder?: string;
  draft: Draft;
  onChange: (draft: Draft) => void;
  onSend: () => void;
  onCancel?: () => void;
  pending: boolean;
  error: Error | null;
  /** Begins to write at once. */
  focused?: boolean;
  /** What goes with the text. */
  files?: ReactNode;
  /** The buttons at the beginning. */
  tools?: ReactNode;
  /** The buttons at the end. */
  children: ReactNode;
};

const maxShown = 6;

/** A field for the text of a comment. After an @ it offers the people who see the project. */
export function CommentForm({ place, label, placeholder = "Leave a comment… use @ to mention", draft, onChange, onSend, onCancel, pending, error, focused = false, files, tools, children }: Props) {
  const id = useId();
  const area = useRef<HTMLTextAreaElement>(null);
  const [caret, setCaret] = useState<number>();
  // The @ signs whose list has been closed, with or without choosing somebody.
  const [closed, setClosed] = useState<number[]>([]);
  const [active, setActive] = useState(0);
  const people = useProjectPeople(place.slug, place.project);

  const searching = caret === undefined ? undefined : searchAt(draft.text, caret);
  const isOpen = searching !== undefined && !closed.includes(searching.from);
  const matches = isOpen ? people.items.filter(({ name }) => name.toLowerCase().includes(searching.search.toLowerCase())).slice(0, maxShown) : [];
  const chosen = matches[Math.min(active, matches.length - 1)];

  // After a person was put into the text, it goes on behind the name.
  const goTo = useRef<number>(undefined);
  useLayoutEffect(() => {
    if (goTo.current === undefined) return;
    area.current?.focus();
    area.current?.setSelectionRange(goTo.current, goTo.current);
    goTo.current = undefined;
  });
  useLayoutEffect(() => {
    if (!focused) return;
    const element = area.current!;
    element.focus();
    element.setSelectionRange(element.value.length, element.value.length);
  }, [focused]);

  const change = (next: Draft, position: number) => {
    onChange(next);
    setClosed(moved(closed, draft.text, next.text));
    setCaret(position);
    setActive(0);
  };
  const pick = (person: Person) => {
    const next = mention(draft, person, searching!.from, caret!);
    goTo.current = next.caret;
    change(next.draft, next.caret);
    // A longer name may begin with this one.
    setClosed([...moved(closed, draft.text, next.draft.text), searching!.from]);
  };
  const start = () => {
    const element = area.current!;
    const [from, to] = [element.selectionStart, element.selectionEnd];
    const before = draft.text.slice(0, from);
    const sign = /(^|[\s(])$/.test(before) ? "@" : " @";
    goTo.current = from + sign.length;
    change({ ...draft, text: before + sign + draft.text.slice(to) }, goTo.current);
  };
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.nativeEvent.isComposing) return;
    if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      onSend();
    } else if (chosen && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
      event.preventDefault();
      setActive((matches.indexOf(chosen) + (event.key === "ArrowDown" ? 1 : matches.length - 1)) % matches.length);
    } else if (chosen && !event.shiftKey && (event.key === "Enter" || event.key === "Tab")) {
      event.preventDefault();
      pick(chosen);
    } else if (event.key === "Escape") {
      if (chosen) setClosed([...closed, searching!.from]);
      else onCancel?.();
    }
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    onSend();
  };
  const message = error && ((error instanceof ApiError && Object.values(error.fields)[0]) || error.message);
  return (
    <form onSubmit={submit} className="flex flex-col gap-3.5">
      <div className="relative">
        <textarea
          ref={area}
          rows={1}
          aria-label={label}
          aria-describedby={`${id}-error`}
          aria-invalid={message !== null}
          aria-autocomplete="list"
          aria-controls={chosen && `${id}-people`}
          aria-activedescendant={chosen && `${id}-${chosen.user_id}`}
          placeholder={placeholder}
          value={draft.text}
          readOnly={pending}
          onChange={(event) => change({ ...draft, text: event.target.value }, event.target.selectionStart)}
          onSelect={(event) => setCaret(event.currentTarget.selectionStart)}
          onBlur={() => setCaret(undefined)}
          onKeyDown={onKeyDown}
          className="block field-sizing-content max-h-80 min-h-[22px] w-full resize-none bg-transparent text-[14px] leading-[22px] outline-none placeholder:text-muted-foreground"
        />
        {chosen && (
          // The browser has no list of its own that stands next to a text.
          // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
          <div id={`${id}-people`} role="listbox" aria-label="People" className="absolute bottom-full left-0 z-20 mb-2 w-64 max-w-full rounded-lg border border-border bg-card p-1.5 shadow-menu">
            {matches.map((person) => (
              // The keys stay in the text.
              // oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/interactive-supports-focus, jsx-a11y/prefer-tag-over-role
              <div role="option"
                key={person.user_id}
                id={`${id}-${person.user_id}`}
                aria-selected={person === chosen}
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => pick(person)}
                className={`${choiceClass} cursor-pointer ${person === chosen ? "bg-accent" : ""}`}
              >
                <Avatar id={person.user_id} name={person.name} size={22} />
                <span className="min-w-0 truncate text-[13px]">{person.name}</span>
              </div>
            ))}
          </div>
        )}
        <span aria-live="polite" className="sr-only">
          {isOpen && (matches.length > 0 ? `${matches.length} people, use the arrow keys` : "")}
        </span>
      </div>
      {files}
      <p id={`${id}-error`} role="alert" className="text-[12px] break-words text-destructive empty:hidden">
        {message}
      </p>
      <div className="flex flex-wrap items-center gap-2">
        {tools}
        <button
          type="button"
          aria-label="Mention someone"
          title="Mention someone"
          disabled={pending}
          onMouseDown={(event) => event.preventDefault()}
          onClick={start}
          className="flex size-7 first:-ml-1.5 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
        >
          <Icon icon={AtIcon} />
        </button>
        <div className="ml-auto flex items-center gap-2">{children}</div>
      </div>
    </form>
  );
}
