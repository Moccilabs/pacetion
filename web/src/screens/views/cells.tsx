import { type ReactNode, type RefObject, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { Cycle, Label, Status, WorkItem } from "../../api/client";
import { place as placeAt } from "../../components/menu";
import { moveFocus } from "../../components/popover";
import { useHold } from "../../live/hold";
import type { Change } from "../work-items/changes";
import { Assignee, CycleIcon, LabelPills, NoAccount, PriorityIcon, StatusIcon } from "../work-items/fields";
import { AssigneePicker, CyclePicker, DueDatePicker, type Find, LabelPicker, PriorityPicker, StatusPicker } from "../work-items/pickers";
import { dayOf, maxEstimate, maxTitle, priorities, shortDate } from "../work-items/view";
import type { Place } from "./changes";
import type { ColumnName } from "./settings";

/** What the cells need besides the work item. */
export type Sources = {
  place: Place;
  statuses: Status[];
  labels: ReadonlyMap<string, Label>;
  cycles: ReadonlyMap<string, Cycle>;
  /** Where the user is. */
  timezone: string;
  today: string;
};

export type EditableColumn = Exclude<ColumnName, "created" | "updated"> | "title";
export const isEditable = (column: string): column is EditableColumn => column !== "id" && column !== "select" && column !== "created" && column !== "updated";

const labelsOf = (item: WorkItem, { labels }: Sources) => item.label_ids.flatMap((id) => labels.get(id) ?? []);
const cycleOf = (item: WorkItem, { cycles }: Sources) => (item.cycle_id === undefined ? undefined : cycles.get(item.cycle_id));

/** The whole value as text, for a spreadsheet. Dates are written so that it understands them. */
export function textOf(item: WorkItem, column: ColumnName, sources: Sources): string {
  switch (column) {
    case "status":
      return sources.statuses.find(({ id }) => id === item.status_id)?.name ?? "";
    case "priority":
      return item.priority === "none" ? "" : priorities[item.priority];
    case "assignee":
      return item.assignee?.name ?? item.assignee_text ?? "";
    case "labels":
      return labelsOf(item, sources)
        .map(({ name }) => name)
        .join(", ");
    case "estimate":
      return item.estimate === undefined ? "" : String(item.estimate);
    case "due_date":
      return item.due_date ?? "";
    case "cycle":
      return cycleOf(item, sources)?.name ?? "";
    case "created":
      return dayOf(item.created_at, sources.timezone);
    case "updated":
      return dayOf(item.updated_at, sources.timezone);
  }
}

export function CellValue({ item, column, sources }: { item: WorkItem; column: ColumnName; sources: Sources }): ReactNode {
  const { statuses, today, timezone } = sources;
  const status = statuses.find(({ id }) => id === item.status_id);
  switch (column) {
    case "status":
      return <Named icon={<StatusIcon status={status} />}>{status?.name}</Named>;
    case "priority":
      return (
        <Named icon={<PriorityIcon priority={item.priority} />} className={{ urgent: "text-destructive", none: "text-muted-foreground" }[item.priority as string]}>
          {priorities[item.priority]}
        </Named>
      );
    case "assignee": {
      const name = item.assignee?.name ?? item.assignee_text;
      return (
        name && (
          <Named icon={<Assignee person={item.assignee} text={item.assignee_text} size={20} />} className={item.assignee ? "" : "text-muted-foreground"}>
            {name}
          </Named>
        )
      );
    }
    case "labels":
      return <LabelPills labels={labelsOf(item, sources)} max={1} />;
    case "estimate":
      return item.estimate;
    case "due_date":
      return item.due_date && <span className={item.due_date < today && status?.category !== "done" ? "font-medium text-destructive" : ""}>{shortDate(item.due_date, today)}</span>;
    case "cycle": {
      const cycle = cycleOf(item, sources);
      return cycle && <Named icon={<CycleIcon state={cycle.state} />}>{cycle.name}</Named>;
    }
    case "created":
      return <span className="text-muted-foreground">{shortDate(dayOf(item.created_at, timezone), today)}</span>;
    case "updated":
      return <span className="text-muted-foreground">{shortDate(dayOf(item.updated_at, timezone), today)}</span>;
  }
}

const Named = ({ icon, className = "", children }: { icon: ReactNode; className?: string | undefined; children: ReactNode }) => (
  <span className={`flex min-w-0 items-center gap-1.5 ${className}`}>
    <span className="flex min-w-3.5 shrink-0 justify-center">{icon}</span>
    <span className="truncate">{children}</span>
  </span>
);

type EditorProps = {
  item: WorkItem;
  column: EditableColumn;
  /** What somebody typed to begin. */
  typed: string;
  sources: Sources;
  /** Changes the work item as it was when the editor opened: a change of somebody else since then is a conflict. */
  onSet: (item: WorkItem, change: Change) => void;
  onClose: () => void;
};

/** The field or the menu for one cell. */
export function CellEditor({ item, column, typed, sources, onSet, onClose }: EditorProps) {
  const [opened] = useState(item);
  const set = (change: Change) => {
    onSet(opened, change);
    onClose();
  };
  const { slug, project } = sources.place;
  const find = (placeholder: string, numbered = false): Find => ({ placeholder, numbered, typed: numbered && /^\d$/.test(typed) ? "" : typed });
  const { code } = item;
  switch (column) {
    case "title":
      return (
        <TextEditor
          label={`Title of ${code}`}
          value={typed || opened.title}
          isTyped={typed !== ""}
          maxLength={maxTitle}
          accepts={() => true}
          onDone={(value) => (value.trim() && value.trim() !== opened.title ? set({ title: value.trim() }) : onClose())}
          onClose={onClose}
        />
      );
    case "estimate":
      return (
        <TextEditor
          label={`Estimate of ${code} in points, from 0 to ${maxEstimate}`}
          value={typed || String(opened.estimate ?? "")}
          isTyped={typed !== ""}
          numeric
          accepts={(value) => /^\d*$/.test(value) && Number(value) <= maxEstimate}
          onDone={(value) => {
            const points = value === "" ? undefined : Number(value);
            if (points === opened.estimate) onClose();
            else set({ estimate: points });
          }}
          onClose={onClose}
        />
      );
    case "status":
      return (
        <CellPopover label={`Status of ${code}`} width={220} onClose={onClose}>
          <StatusPicker statuses={sources.statuses} value={item.status_id} find={find("Change status…", true)} onPick={(id) => set({ status_id: id })} />
        </CellPopover>
      );
    case "priority":
      return (
        <CellPopover label={`Priority of ${code}`} width={220} onClose={onClose}>
          <PriorityPicker value={item.priority} find={find("Change priority…", true)} onPick={(priority) => set({ priority })} />
        </CellPopover>
      );
    case "assignee":
      return (
        <CellPopover label={`Assignee of ${code}`} width={240} onClose={onClose}>
          <NoAccount name={item.assignee_text} />
          <AssigneePicker
            slug={slug}
            project={project}
            value={item.assignee?.user_id ?? (item.assignee_text ? undefined : null)}
            find={find("Change assignee…")}
            onPick={(assignee) => set({ assignee })}
          />
        </CellPopover>
      );
    case "cycle":
      return (
        <CellPopover label={`Cycle of ${code}`} width={240} onClose={onClose}>
          <CyclePicker slug={slug} project={project} value={item.cycle_id ?? null} find={find("Change cycle…")} onPick={(id) => set({ cycle_id: id })} />
        </CellPopover>
      );
    case "due_date":
      return (
        <CellPopover label={`Due date of ${code}`} width={240} onClose={onClose}>
          <DueDatePicker value={item.due_date} onPick={(date) => set({ due_date: date })} />
        </CellPopover>
      );
    case "labels":
      return (
        <CellPopover label={`Labels of ${code}`} width={240} onClose={onClose}>
          {/* It stays open, so every click builds on the one before. */}
          <LabelPicker slug={slug} values={item.label_ids} onChange={(ids) => onSet(item, { label_ids: ids })} />
        </CellPopover>
      );
  }
}

/** Opens below its cell. The browser closes it on Escape and on a click elsewhere. */
function CellPopover({ label, width, onClose, children }: { label: string; width: number; onClose: () => void; children: ReactNode }) {
  const panel = useRef<HTMLElement>(null);
  useHold(true);
  useLayoutEffect(() => {
    const element = panel.current!;
    placeAt(element, element.closest("td")!, "left", width);
    element.showPopover();
    focusFirst(panel);
    return () => element.hidePopover();
  }, [width]);
  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
    <section
      ref={panel}
      popover="auto"
      aria-label={label}
      style={{ width }}
      onToggle={(event) => event.newState === "closed" && onClose()}
      onKeyDown={moveFocus}
      className="open:animate-menu inset-auto m-0 max-h-[min(60dvh,420px)] max-w-[calc(100vw-16px)] cursor-auto overflow-y-auto rounded-lg border border-border bg-card p-1.5 text-left font-sans whitespace-normal text-foreground shadow-menu"
    >
      {children}
    </section>
  );
}

function focusFirst(panel: RefObject<HTMLElement | null>) {
  const first = panel.current!.querySelector<HTMLElement>("input, select, button");
  first?.focus();
  if (first instanceof HTMLInputElement && first.type === "text") first.setSelectionRange(first.value.length, first.value.length);
}

type TextEditorProps = {
  label: string;
  value: string;
  /** The value is what somebody has begun to type, instead of the one from before. */
  isTyped: boolean;
  numeric?: boolean;
  maxLength?: number;
  accepts: (value: string) => boolean;
  onDone: (value: string) => void;
  onClose: () => void;
};

/** A field in place of the value. Enter and leaving it save, Escape does not. */
function TextEditor({ label, value, isTyped, numeric = false, maxLength, accepts, onDone, onClose }: TextEditorProps) {
  const field = useRef<HTMLInputElement>(null);
  const [typed, setTyped] = useState(value);
  const isDone = useRef(false);
  useHold(true);
  useEffect(() => {
    const input = field.current!;
    input.focus();
    if (isTyped) input.setSelectionRange(input.value.length, input.value.length);
    else input.select();
  }, [isTyped]);
  // Closing it takes the focus away, which must not save again.
  const finish = (how: () => void) => {
    if (isDone.current) return;
    isDone.current = true;
    how();
  };
  return (
    <input
      ref={field}
      type="text"
      data-editor
      inputMode={numeric ? "numeric" : "text"}
      aria-label={label}
      autoComplete="off"
      maxLength={maxLength}
      value={typed}
      onChange={(event) => accepts(event.target.value) && setTyped(event.target.value)}
      onBlur={() => finish(() => onDone(typed))}
      onKeyDown={(event) => {
        if (event.nativeEvent.isComposing) return;
        if (event.key === "Enter") finish(() => onDone(typed));
        else if (event.key === "Escape") finish(onClose);
        else return;
        event.preventDefault();
      }}
      className={`absolute inset-0 size-full bg-background px-2.5 outline-2 -outline-offset-2 outline-info ${numeric ? "text-right font-mono text-[12px]" : "text-[13px] font-medium"}`}
    />
  );
}
