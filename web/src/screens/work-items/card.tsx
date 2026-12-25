import { MoreHorizontalIcon } from "@hugeicons/core-free-icons";
import { memo, type PointerEvent, type ReactNode } from "react";
import type { Label, Status, WorkItem } from "../../api/client";
import { Icon } from "../../components/icon";
import { Popover } from "../../components/popover";
import { useItemChange } from "./changes";
import { Assignee, DueDate, LabelPills, PriorityIcon } from "./fields";
import { ItemMenu } from "./item-menu";
import { priorities } from "./view";

/** What people do with cards. It stays the same object, so that a move only renders what it changes. */
export type CardActions = {
  /** The pointer goes down on a card, which may become a drag. */
  press: (event: PointerEvent<HTMLElement>, item: WorkItem) => void;
  /** Picks a card up with the keyboard, or puts it down. */
  toggle: (item: WorkItem) => void;
  key: (key: string, item: WorkItem) => boolean;
  moveTo: (item: WorkItem, statusId: string) => void;
  /** One place up or down in the column. */
  step: (item: WorkItem, by: -1 | 1) => void;
};

type CardProps = {
  place: { slug: string; project: string };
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
export const Card = memo(function Card({ place, item, statuses, labels, today, carried, hidden, first, last, help, actions }: CardProps) {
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
        title={
          <button
            type="button"
            data-handle={item.id}
            aria-pressed={carried}
            aria-describedby={help}
            // Space, Enter and screen readers click without a pointer.
            onClick={(event) => event.detail === 0 && actions.toggle(item)}
            onKeyDown={(event) => {
              if (carried && actions.key(event.key, item)) event.preventDefault();
            }}
            className="w-full cursor-grab text-left break-words outline-none"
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
  title: ReactNode;
  menu?: ReactNode;
};

function CardContent({ item, done, labels, today, title, menu }: ContentProps) {
  const itsLabels = item.label_ids.flatMap((id) => labels.get(id) ?? []);
  return (
    <>
      <div className="flex h-[22px] items-center gap-2">
        <PriorityIcon priority={item.priority} />
        <span className="sr-only">{priorities[item.priority]}</span>
        <span className="min-w-0 flex-1 truncate font-mono text-[12px] text-muted-foreground">{item.code}</span>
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
      {item.due_date && (
        <div className="border-t border-border pt-2.5">
          <DueDate date={item.due_date} today={today} overdue={!done && item.due_date < today} />
        </div>
      )}
    </>
  );
}

/** The same card under the pointer. */
export function CardGhost({ width, height, ...content }: Omit<ContentProps, "title" | "menu"> & { width: number; height: number }) {
  return (
    <div style={{ width, height }} className={`${look} rotate-1 border-border shadow-menu`}>
      <CardContent {...content} title={content.item.title} />
    </div>
  );
}
