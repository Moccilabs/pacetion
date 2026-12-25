import { useLayoutEffect, useRef, useState } from "react";
import type { WorkItem } from "../../api/client";
import { useItemChange } from "../work-items/changes";
import { maxTitle } from "../work-items/view";
import { useUnsaved } from "./unsaved";

type Props = { place: { slug: string; project: string }; item: WorkItem; readOnly: boolean };

const look = "text-[26px] leading-[33px] font-semibold tracking-[-0.5px] break-words";

/** The title, which becomes a field when somebody clicks on it. */
export function Title({ place, item, readOnly }: Props) {
  const save = useItemChange(place, item.id);
  // The work item as it was when somebody started: a title that came later must not get lost.
  const [edited, setEdited] = useState<{ item: WorkItem; text: string }>();
  const area = useRef<HTMLTextAreaElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const isEditing = edited !== undefined;
  const wasEditing = useRef(false);
  const latest = useRef(item);
  useUnsaved(edited !== undefined && edited.text.trim() !== edited.item.title);
  useLayoutEffect(() => {
    latest.current = item;
  });
  useLayoutEffect(() => {
    if (isEditing) area.current?.focus();
    // Enter and Escape return to where the field was opened. Whoever clicked elsewhere stays there.
    else if (wasEditing.current && document.activeElement === document.body) button.current?.focus();
    wasEditing.current = isEditing;
  }, [isEditing]);

  if (readOnly && !edited) return <h1 className={look}>{item.title}</h1>;
  if (!edited) {
    return (
      <h1 className={look}>
        <button
          ref={button}
          type="button"
          title="Edit title"
          onClick={() => setEdited({ item, text: item.title })}
          className="-mx-2 -my-1 w-[calc(100%+16px)] cursor-text rounded-md px-2 py-1 text-left break-words hover:bg-accent"
        >
          {item.title}
        </button>
      </h1>
    );
  }
  // Closing the field also takes the focus from it, which is no second answer.
  const isOpen = () => area.current !== null && document.contains(area.current);
  const finish = () => {
    if (!isOpen()) return;
    const title = edited.text.trim();
    setEdited(undefined);
    if (!title || title === edited.item.title) return;
    // A refused title comes back into the field, so that nobody has to type it again.
    save.mutate({ item: edited.item, change: { title } }, { onError: () => setEdited({ item: latest.current, text: title }) });
  };
  return (
    <h1 className={look}>
      <textarea
        ref={area}
        rows={1}
        aria-label="Title"
        maxLength={maxTitle}
        value={edited.text}
        // A title is one line, however many lines it takes here.
        onChange={(event) => setEdited({ ...edited, text: event.target.value.replaceAll("\n", " ") })}
        onKeyDown={(event) => {
          if (event.nativeEvent.isComposing) return;
          if (event.key === "Enter") {
            event.preventDefault();
            finish();
          } else if (event.key === "Escape") setEdited(undefined);
        }}
        onBlur={finish}
        className="control -mx-[9px] -my-[5px] block field-sizing-content w-[calc(100%+18px)] resize-none px-2 py-1 outline-none"
      />
    </h1>
  );
}
