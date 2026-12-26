import { Calendar03Icon, MoreHorizontalIcon, Tag01Icon } from "@hugeicons/core-free-icons";
import { memo } from "react";
import type { Label, WorkItem } from "../../api/client";
import { Checkbox } from "../../components/field";
import { Icon } from "../../components/icon";
import { Popover } from "../../components/popover";
import { type Change, useItemChange } from "./changes";
import { Assignee, Counts, DueDate, LabelPills, NoAccount, PriorityIcon, roomFor, StatusIcon } from "./fields";
import { ItemMenu } from "./item-menu";
import { AssigneePicker, DueDatePicker, LabelPicker, PriorityPicker, type ShownStatus, StatusPicker } from "./pickers";
import { type ListSearch, priorities, shortDate } from "./view";
import { ItemLink } from "../work-item/item-link";

type RowProps = {
  place: { slug: string; project: string };
  /** For the page that the title leads to. */
  list: ListSearch;
  item: WorkItem;
  statuses: ShownStatus[];
  labels: ReadonlyMap<string, Label>;
  today: string;
  selected: boolean;
  selectable: boolean;
  onSelect: (id: string) => void;
  /** Where there is room for little, the code and the due date stand below the title. */
  stacked?: boolean;
};

/** Larger than what it shows, so that it is easy to hit. */
const target = "-m-1.5 flex items-center rounded-md p-1.5 hover:bg-accent";

/** One work item. Every field can be changed where it stands. */
export const ItemRow = memo(function ItemRow({ place, list, item, statuses, labels, today, selected, selectable, onSelect, stacked = false }: RowProps) {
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
      <td className={stacked ? roomFor.stacked : "@max-[400px]:pl-4"}>
        <Popover
          label={`Priority of ${code}: ${priorities[item.priority]}`}
          triggerClassName={`${target} w-fit`}
          trigger={<PriorityIcon priority={item.priority} />}
        >
          {(close) => <PriorityPicker value={item.priority} onPick={(priority) => set({ priority }, close)} />}
        </Popover>
      </td>
      <td className={`font-mono text-[12px] text-muted-foreground ${stacked ? roomFor.stacked : ""}`}>
        <span className="block truncate pr-1">{code}</span>
      </td>
      <td className={stacked ? "@max-[560px]:pl-4" : ""}>
        <Popover label={`Status of ${code}: ${status?.name ?? ""}`} triggerClassName={`${target} w-fit`} trigger={<StatusIcon status={status} />}>
          {(close) => <StatusPicker statuses={statuses} value={item.status_id} onPick={(id) => set({ status_id: id }, close)} />}
        </Popover>
      </td>
      <td className="py-2.5 pr-3">
        <div className="flex items-center gap-3">
          <div className="flex min-w-0 flex-col gap-0.5">
            <ItemLink
              slug={place.slug}
              code={code}
              list={list}
              className={`min-w-0 rounded-[2px] text-[14px] leading-[17px] font-medium break-words hover:underline ${done ? "text-muted-foreground" : ""}`}
            >
              {item.title}
            </ItemLink>
            {stacked && (
              <span className="text-[12px] text-muted-foreground @min-[560px]:hidden">
                {code}
                {item.due_date && ` · ${item.due_date === today ? "Today" : shortDate(item.due_date, today)}`}
              </span>
            )}
          </div>
          <Counts item={item} />
        </div>
      </td>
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
              <NoAccount name={item.assignee_text} />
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
          {(close) => <ItemMenu place={place} item={item} onSet={set} close={close} />}
        </Popover>
      </td>
    </tr>
  );
});

/** A field without a value only shows up for someone who is about to give it one. */
const emptyValue = "text-muted-foreground opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100";
