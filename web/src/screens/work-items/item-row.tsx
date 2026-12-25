import { Archive02Icon, ArrowLeft01Icon, Calendar03Icon, MoreHorizontalIcon, Tag01Icon } from "@hugeicons/core-free-icons";
import { memo, useState } from "react";
import type { Label, Status, WorkItem } from "../../api/client";
import { Checkbox } from "../../components/field";
import { Icon } from "../../components/icon";
import { Popover } from "../../components/popover";
import { type Change, useArchive, useItemChange } from "./changes";
import { Assignee, DueDate, LabelPills, PriorityIcon, roomFor, StatusIcon } from "./fields";
import { AssigneePicker, choiceClass, DueDatePicker, LabelPicker, PriorityPicker, StatusPicker } from "./pickers";
import { priorities, shortDate } from "./view";

type RowProps = {
  place: { slug: string; project: string };
  item: WorkItem;
  statuses: Status[];
  labels: ReadonlyMap<string, Label>;
  today: string;
  selected: boolean;
  selectable: boolean;
  onSelect: (id: string) => void;
};

/** Larger than what it shows, so that it is easy to hit. */
const target = "-m-1.5 flex items-center rounded-md p-1.5 hover:bg-accent";

/** One work item. Every field can be changed where it stands. */
export const ItemRow = memo(function ItemRow({ place, item, statuses, labels, today, selected, selectable, onSelect }: RowProps) {
  const save = useItemChange(place, item.id);
  const { code } = item;
  const status = statuses.find(({ id }) => id === item.status_id);
  const done = status?.category === "done";
  const itsLabels = item.label_ids.flatMap((id) => labels.get(id) ?? []);
  const set = (change: Change, close?: () => void) => {
    save.mutate({ item, change });
    close?.();
  };
  return (
    <tr className={`h-11 border-t border-border ${selected ? "bg-muted" : ""}`}>
      <td className={`pl-4 ${roomFor.select}`}>
        <Checkbox label={`Select ${code}`} hideLabel checked={selected} disabled={!selectable} onChange={() => onSelect(item.id)} />
      </td>
      <td className="@max-[400px]:pl-4">
        <Popover
          label={`Priority of ${code}: ${priorities[item.priority]}`}
          triggerClassName={`${target} w-fit`}
          trigger={<PriorityIcon priority={item.priority} />}
        >
          {(close) => <PriorityPicker value={item.priority} onPick={(priority) => set({ priority }, close)} />}
        </Popover>
      </td>
      <td className="font-mono text-[12px] text-muted-foreground">
        <span className="block truncate pr-1">{code}</span>
      </td>
      <td>
        <Popover label={`Status of ${code}: ${status?.name ?? ""}`} triggerClassName={`${target} w-fit`} trigger={<StatusIcon status={status} />}>
          {(close) => <StatusPicker statuses={statuses} value={item.status_id} onPick={(id) => set({ status_id: id }, close)} />}
        </Popover>
      </td>
      <td className={`py-2.5 pr-3 text-[14px] leading-[17px] font-medium break-words ${done ? "text-muted-foreground" : ""}`}>{item.title}</td>
      <td className={`pr-3 ${roomFor.labels}`}>
        <Popover
          label={`Labels of ${code}: ${itsLabels.map(({ name }) => name).join(", ") || "none"}`}
          triggerClassName="group -my-1.5 -ml-1.5 flex min-h-8 w-[calc(100%+6px)] items-center rounded-md pl-1.5 hover:bg-accent"
          trigger={itsLabels.length > 0 ? <LabelPills labels={itsLabels} max={2} /> : <Icon icon={Tag01Icon} size={14} className={emptyValue} />}
        >
          {() => <LabelPicker slug={place.slug} values={item.label_ids} onChange={(ids) => set({ label_ids: ids })} />}
        </Popover>
      </td>
      <td className={roomFor.due}>
        <Popover
          label={`Due date of ${code}: ${item.due_date ? shortDate(item.due_date, today) : "none"}`}
          align="right"
          triggerClassName={`group ${target}`}
          trigger={
            item.due_date ? <DueDate date={item.due_date} today={today} overdue={!done && item.due_date < today} /> : <Icon icon={Calendar03Icon} size={14} className={emptyValue} />
          }
        >
          {(close) => <DueDatePicker value={item.due_date} onPick={(date) => set({ due_date: date }, close)} />}
        </Popover>
      </td>
      <td>
        <Popover
          label={`Assignee of ${code}: ${item.assignee?.name ?? (item.assignee_text ? `${item.assignee_text} (no account)` : "nobody")}`}
          align="right"
          triggerClassName="flex items-center rounded-full"
          trigger={<Assignee person={item.assignee} text={item.assignee_text} />}
        >
          {(close) => (
            <>
              {item.assignee_text && (
                <p className="mb-1 border-b border-border px-2 pt-1 pb-2 text-[13px] break-words text-muted-foreground">
                  <span className="font-medium text-foreground">{item.assignee_text}</span> has no account. Choosing someone replaces the name.
                </p>
              )}
              <AssigneePicker {...place} value={item.assignee?.user_id ?? (item.assignee_text ? undefined : null)} onPick={(assignee) => set({ assignee }, close)} />
            </>
          )}
        </Popover>
      </td>
      <td>
        <Popover
          label={`Actions for ${code}`}
          align="right"
          triggerClassName="-ml-1.5 flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
          trigger={<Icon icon={MoreHorizontalIcon} />}
        >
          {(close) => <Actions slug={place.slug} item={item} onSet={set} close={close} />}
        </Popover>
      </td>
    </tr>
  );
});

/** A field without a value only shows up for someone who is about to give it one. */
const emptyValue = "text-muted-foreground opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100";

type ActionsProps = { slug: string; item: WorkItem; onSet: (change: Change, close?: () => void) => void; close: () => void };

/** Also leads to the fields that a narrow list has no room for. */
function Actions({ slug, item, onSet, close }: ActionsProps) {
  const archive = useArchive(slug);
  const [field, setField] = useState<"labels" | "due">();
  if (field) {
    return (
      <>
        <button type="button" onClick={() => setField(undefined)} className={`${choiceClass} mb-1 text-[13px] font-semibold focus-visible:outline-offset-[-2px]`}>
          <Icon icon={ArrowLeft01Icon} size={14} />
          {field === "labels" ? "Labels" : "Due date"}
        </button>
        {field === "labels" ? (
          <LabelPicker slug={slug} values={item.label_ids} onChange={(ids) => onSet({ label_ids: ids })} />
        ) : (
          <DueDatePicker value={item.due_date} onPick={(date) => onSet({ due_date: date }, close)} />
        )}
      </>
    );
  }
  const action = `${choiceClass} focus-visible:outline-offset-[-2px]`;
  return (
    <>
      <button type="button" onClick={() => setField("labels")} className={action}>
        <Icon icon={Tag01Icon} size={14} />
        Labels
      </button>
      <button type="button" onClick={() => setField("due")} className={action}>
        <Icon icon={Calendar03Icon} size={14} />
        Due date
      </button>
      {item.can_archive && (
        <button
          type="button"
          onClick={() => {
            archive.mutate([item]);
            close();
          }}
          className={action}
        >
          <Icon icon={Archive02Icon} size={14} />
          Archive
        </button>
      )}
    </>
  );
}
