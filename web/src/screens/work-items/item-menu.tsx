import { Archive02Icon, ArrowDown02Icon, ArrowLeft01Icon, ArrowUp02Icon, Calendar03Icon, CheckmarkCircle02Icon, Flag02Icon, RefreshIcon, Tag01Icon, UserIcon } from "@hugeicons/core-free-icons";
import { type ReactNode, useEffect, useRef, useState } from "react";
import type { Status, WorkItem } from "../../api/client";
import { Icon, type IconSvgElement } from "../../components/icon";
import { type Change, useArchive } from "./changes";
import { NoAccount } from "./fields";
import { AssigneePicker, choiceClass, CyclePicker, DueDatePicker, LabelPicker, PriorityPicker, StatusPicker } from "./pickers";

/** What a card on the board can do besides. */
export type CardMoves = {
  statuses: Status[];
  onMoveTo: (statusId: string) => void;
  /** Missing at the end of the column. */
  onUp: (() => void) | undefined;
  onDown: (() => void) | undefined;
};

type MenuProps = {
  place: { slug: string; project: string };
  item: WorkItem;
  onSet: (change: Change, close?: () => void) => void;
  close: () => void;
  moves?: CardMoves;
};

type Field = "status" | "priority" | "assignee" | "labels" | "due" | "cycle";
const names: Record<Field, string> = { status: "Move to", priority: "Priority", assignee: "Assignee", labels: "Labels", due: "Due date", cycle: "Cycle" };

/** The content of the menu of one work item. It leads to all fields that the row or card has no button for. */
export function ItemMenu({ place, item, onSet, close, moves }: MenuProps) {
  const archive = useArchive(place.slug);
  const [field, setField] = useState<Field>();
  const pick = (change: Change) => onSet(change, close);
  // For everyone who uses the keyboard: the button that led here is gone.
  const panel = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (field) panel.current?.querySelector<HTMLElement>("input, button")?.focus();
  }, [field]);

  if (field) {
    return (
      <>
        <button type="button" onClick={() => setField(undefined)} className={`${choiceClass} mb-1 text-[13px] font-semibold focus-visible:outline-offset-[-2px]`}>
          <Icon icon={ArrowLeft01Icon} size={14} />
          {names[field]}
        </button>
        <div ref={panel}>
          {field === "status" && moves && (
            <StatusPicker
              statuses={moves.statuses}
              value={item.status_id}
              onPick={(id) => {
                close();
                if (id !== item.status_id) moves.onMoveTo(id);
              }}
            />
          )}
          {field === "priority" && <PriorityPicker value={item.priority} onPick={(priority) => pick({ priority })} />}
          {field === "assignee" && (
            <>
              <NoAccount name={item.assignee_text} />
              <AssigneePicker {...place} value={item.assignee?.user_id ?? (item.assignee_text ? undefined : null)} onPick={(assignee) => pick({ assignee })} />
            </>
          )}
          {field === "labels" && <LabelPicker slug={place.slug} values={item.label_ids} onChange={(ids) => onSet({ label_ids: ids })} />}
          {field === "due" && <DueDatePicker value={item.due_date} onPick={(date) => pick({ due_date: date })} />}
          {field === "cycle" && <CyclePicker {...place} value={item.cycle_id ?? null} onPick={(id) => pick({ cycle_id: id })} />}
        </div>
      </>
    );
  }
  const run = (action: () => void) => () => {
    close();
    action();
  };
  return (
    <>
      {moves && (
        <>
          <Action icon={CheckmarkCircle02Icon} onClick={() => setField("status")}>
            Move to
          </Action>
          {moves.onUp && (
            <Action icon={ArrowUp02Icon} onClick={run(moves.onUp)}>
              Move up
            </Action>
          )}
          {moves.onDown && (
            <Action icon={ArrowDown02Icon} onClick={run(moves.onDown)}>
              Move down
            </Action>
          )}
          <hr className="-mx-1.5 my-1 border-border" />
          <Action icon={Flag02Icon} onClick={() => setField("priority")}>
            Priority
          </Action>
          <Action icon={UserIcon} onClick={() => setField("assignee")}>
            Assignee
          </Action>
        </>
      )}
      <Action icon={Tag01Icon} onClick={() => setField("labels")}>
        Labels
      </Action>
      <Action icon={Calendar03Icon} onClick={() => setField("due")}>
        Due date
      </Action>
      <Action icon={RefreshIcon} onClick={() => setField("cycle")}>
        Cycle
      </Action>
      {item.can_archive && (
        <Action icon={Archive02Icon} onClick={run(() => archive.mutate([item]))}>
          Archive
        </Action>
      )}
    </>
  );
}

function Action({ icon, onClick, children }: { icon: IconSvgElement; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" onClick={onClick} className={`${choiceClass} focus-visible:outline-offset-[-2px]`}>
      <Icon icon={icon} size={14} />
      {children}
    </button>
  );
}
