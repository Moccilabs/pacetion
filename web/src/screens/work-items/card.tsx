import { MoreHorizontalIcon } from "@hugeicons/core-free-icons";
import { memo, type PointerEvent, type ReactNode } from "react";
import type { Label, Status, WorkItem } from "../../api/client";
import { Icon } from "../../components/icon";
import { Popover } from "../../components/popover";
import { useItemChange } from "./changes";
import { Assignee, Counts, DueDate, LabelPills, PriorityIcon } from "./fields";
import { ItemMenu } from "./item-menu";
import { type ListSearch, priorities } from "./view";
import { ItemLink } from "../work-item/item-link";

/** What people do with cards. It stays the same object, so that a move only renders what it changes. */
export type CardActions = {
  /** The pointer goes down on a card, which may become a drag. */
  press: (event: PointerEvent<HTMLElement>, item: WorkItem) => void;
  /** Leads to its page. */
  open: (item: WorkItem) => void;
  /** Picks a card up with the keyboard, or puts it down. */
  toggle: (item: WorkItem) => void;
  key: (key: string, item: WorkItem) => boolean;
  moveTo: (item: WorkItem, statusId: string) => void;
  /** One place up or down in the column. */
  step: (item: WorkItem, by: -1 | 1) => void;
};

type CardProps = {
  place: { slug: string; project: string };
  list: ListSearch;
  item: WorkItem;
  statuses: Status[];
  labels: ReadonlyMap<string, Label>;
  today: string;
  /** The keyboard has picked it up. */
  carried: boolean;
  /** It hangs on the pointer. The element stays, because a finger only talks to the one that it touched. */
  hidden: boolean;
  first: boolean;
  last: boolean;
  /** Names the element that explains the keys. */
  help: string;
  actions: CardActions;
};

export const isDone = (item: WorkItem, statuses: Status[]) => statuses.find(({ id }) => id === item.status_id)?.category === "done";

const look = "flex flex-col gap-2.5 rounded-xl border bg-card p-[13px] shadow-control";

/** One work item on the board. */
export const Card = memo(function Card({ place, list, item, statuses, labels, today, carried, hidden, first, last, help, actions }: CardProps) {
  const save = useItemChange(place, item.id);
  return (
    <li
      data-card={item.id}
      hidden={hidden}
      onPointerDown={(event) => actions.press(event, item)}
      className={`group relative cursor-grab touch-manipulation select-none [-webkit-touch-callout:none] ${look} ${isDone(item, statuses) ? "opacity-75" : ""} has-[[data-handle]:focus-visible]:outline-2 has-[[data-handle]:focus-visible]:outline-offset-2 has-[[data-handle]:focus-visible]:outline-ring ${
        carried ? "z-1 border-ring shadow-menu" : "border-border"
      }`}
    >
      <CardContent
        item={item}
        done={isDone(item, statuses)}
        labels={labels}
        today={today}
        code={
          // The title is on the way of the Tab key already.
          <ItemLink slug={place.slug} code={item.code} list={list} tabIndex={-1} className="hover:underline">
            {item.code}
          </ItemLink>
        }
        title={
          <button
            type="button"
            data-handle={item.id}
            aria-pressed={carried}
            aria-describedby={help}
            // Space and screen readers click without a pointer. After a drag there is no click.
            onClick={(event) => (event.detail === 0 ? actions.toggle(item) : actions.open(item))}
            onKeyDown={(event) => {
              if (event.key === "Enter" && !carried) {
                event.preventDefault();
                actions.open(item);
              } else if (carried && actions.key(event.key, item)) event.preventDefault();
            }}
            className="w-full cursor-pointer text-left break-words outline-none hover:underline"
          >
            {item.title}
          </button>
        }
        menu={
          <Popover
            label={`Actions for ${item.code}`}
            align="right"
            triggerClassName="-my-1 flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground group-hover:opacity-100 hover:bg-accent focus-visible:opacity-100 pointer-fine:opacity-0"
            trigger={<Icon icon={MoreHorizontalIcon} />}
          >
            {(close) => (
              <ItemMenu
                place={place}
                item={item}
                close={close}
                onSet={(change, done) => {
                  save.mutate({ item, change });
                  done?.();
                }}
                moves={{
                  statuses,
                  onMoveTo: (statusId) => actions.moveTo(item, statusId),
                  onUp: first ? undefined : () => actions.step(item, -1),
                  onDown: last ? undefined : () => actions.step(item, 1),
                }}
              />
            )}
          </Popover>
        }
      />
    </li>
  );
});

type ContentProps = {
  item: WorkItem;
  done: boolean;
  labels: ReadonlyMap<string, Label>;
  today: string;
  code?: ReactNode;
  title: ReactNode;
  menu?: ReactNode;
};

function CardContent({ item, done, labels, today, code = item.code, title, menu }: ContentProps) {
  const itsLabels = item.label_ids.flatMap((id) => labels.get(id) ?? []);
  return (
    <>
      <div className="flex h-[22px] items-center gap-2">
        <PriorityIcon priority={item.priority} />
        <span className="sr-only">{priorities[item.priority]}</span>
        <span className="min-w-0 flex-1 truncate font-mono text-[12px] text-muted-foreground">{code}</span>
        {menu}
        {(item.assignee || item.assignee_text) && (
          <>
            <Assignee person={item.assignee} text={item.assignee_text} size={22} />
            <span className="sr-only">{`Assignee: ${item.assignee?.name ?? `${item.assignee_text} (no account)`}`}</span>
          </>
        )}
      </div>
      <h3 className="text-[14px] leading-5 font-medium">{title}</h3>
      {itsLabels.length > 0 && <LabelPills labels={itsLabels} />}
      {(item.due_date || item.sub_task_count > 0 || item.comment_count > 0) && (
        <div className="flex items-center gap-3.5 border-t border-border pt-2.5">
          {item.due_date && <DueDate date={item.due_date} today={today} overdue={!done && item.due_date < today} />}
          <span className="ml-auto flex gap-3.5">
            <Counts item={item} />
          </span>
        </div>
      )}
    </>
  );
}

/** The same card under the pointer. */
export function CardGhost({ width, height, ...content }: Omit<ContentProps, "code" | "title" | "menu"> & { width: number; height: number }) {
  return (
    <div style={{ width, height }} className={`${look} rotate-1 border-border shadow-menu`}>
      <CardContent {...content} title={content.item.title} />
    </div>
  );
}
