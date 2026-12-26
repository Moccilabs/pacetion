import { Calendar03Icon, Comment01Icon, GitBranchIcon, RefreshIcon, UserIcon } from "@hugeicons/core-free-icons";
import type { Cycle, Label, Person, Priority, Status, WorkItem, WorkItemRef } from "../../api/client";
import { Avatar, initials } from "../../components/avatar";
import { ColorDot, colorText } from "../../components/color";
import { Icon } from "../../components/icon";
import { count } from "../../time";
import { shortDate } from "./view";

/** A ring in the color of the status: half full for work in progress, with a dot for done. */
export function StatusIcon({ status }: { status: Pick<Status, "color" | "category"> | undefined }) {
  return (
    <svg viewBox="0 0 14 14" width={14} height={14} className={`shrink-0 ${status ? colorText(status.color) : "text-muted-foreground"}`} fill="none" aria-hidden>
      <circle cx={7} cy={7} r={6.1} stroke="currentColor" strokeWidth={1.6} />
      {status?.category === "in_progress" && <path d="M7 3a4 4 0 0 1 0 8Z" fill="currentColor" />}
      {status?.category === "done" && <circle cx={7} cy={7} r={4} fill="currentColor" />}
    </svg>
  );
}

const bars: Record<Priority, number> = { urgent: 3, high: 3, medium: 2, low: 1, none: 0 };

export function PriorityIcon({ priority }: { priority: Priority }) {
  return (
    <span aria-hidden className={`flex h-[11px] shrink-0 items-end gap-0.5 ${priority === "urgent" ? "text-destructive" : ""}`}>
      {["h-[5px]", "h-2", "h-[11px]"].map((height, n) => (
        <span key={height} className={`w-[3px] rounded-[1px] bg-current ${height} ${n < bars[priority] ? "" : "opacity-20"}`} />
      ))}
    </span>
  );
}

/** The labels that fit into a row, and how many there are besides. Without `max` they take as many lines as they need. */
export function LabelPills({ labels, max = Infinity }: { labels: Label[]; max?: number }) {
  return (
    <span className={`flex min-w-0 items-center gap-1.5 ${max === Infinity ? "flex-wrap" : ""}`}>
      {labels.slice(0, max).map((label) => (
        <span key={label.id} className="flex min-w-0 items-center gap-1.5 rounded-full border border-border px-2 py-px text-[12px] leading-[normal] text-muted-foreground">
          <ColorDot color={label.color} size="small" />
          <span className="truncate">{label.name}</span>
        </span>
      ))}
      {labels.length > max && <span className="text-[12px] text-muted-foreground">+{labels.length - max}</span>}
    </span>
  );
}

export function DueDate({ date, today, overdue }: { date: string; today: string; overdue: boolean }) {
  return (
    <span className="flex items-center gap-1.5 text-[12px] leading-[normal] whitespace-nowrap text-muted-foreground">
      <Icon icon={Calendar03Icon} size={14} />
      <span className={overdue ? "text-destructive" : ""}>{shortDate(date, today)}</span>
    </span>
  );
}

/** How many sub-tasks are done, and how many comments there are. It says nothing about none. */
export function Counts({ item }: { item: WorkItem }) {
  const { sub_task_count: subTasks, done_sub_task_count: done, comment_count: comments } = item;
  return (
    <>
      {subTasks > 0 && (
        <span title={`${done} of ${subTasks} sub-tasks done`} className={countClass}>
          <Icon icon={GitBranchIcon} size={14} />
          <span aria-hidden>{`${done}/${subTasks}`}</span>
          <span className="sr-only">{`${done} of ${subTasks} sub-tasks done`}</span>
        </span>
      )}
      {comments > 0 && (
        <span title={count(comments, "comment")} className={countClass}>
          <Icon icon={Comment01Icon} size={14} />
          <span aria-hidden>{comments}</span>
          <span className="sr-only">{count(comments, "comment")}</span>
        </span>
      )}
    </>
  );
}

const countClass = "relative flex shrink-0 items-center gap-1 text-[12px] leading-[normal] font-normal text-muted-foreground";

/** Says above the people to choose from that an import left the name of someone without an account. */
export function NoAccount({ name }: { name: string | undefined }) {
  return (
    name && (
      <p className="mb-1 border-b border-border px-2 pt-1 pb-2 text-[13px] break-words text-muted-foreground">
        <span className="font-medium text-foreground">{name}</span> has no account. Choosing someone replaces the name.
      </p>
    )
  );
}

const cycleColors: Record<Cycle["state"], string> = { active: "text-success", upcoming: "text-info", completed: "text-foreground" };

/** In the color of the state. Without one it stands for no cycle. */
export const CycleIcon = ({ state }: { state?: Cycle["state"] | undefined }) => <Icon icon={RefreshIcon} size={14} className={state ? cycleColors[state] : "text-muted-foreground"} />;

/** The status of a work item that a page only mentions, for its icon. */
export const refStatus = ({ status_color: color, status_category: category }: WorkItemRef) => ({ color, category });

/** `text` is the name of someone without an account, from an import. */
export function Assignee({ person, text, size = 24 }: { person: Person | undefined; text?: string | undefined; size?: 20 | 22 | 24 }) {
  if (person) return <Avatar id={person.user_id} name={person.name} size={size} />;
  if (text) {
    return (
      <span title={`${text} (no account)`} style={{ width: size, height: size }} className="flex shrink-0 items-center justify-center rounded-full border border-dashed border-ring text-[9px] font-semibold text-muted-foreground">
        {initials(text)}
      </span>
    );
  }
  return (
    <span className={`flex shrink-0 items-center justify-center rounded-full border border-dashed border-border text-muted-foreground ${size === 20 ? "size-5" : "size-6"}`}>
      <Icon icon={UserIcon} size={12} />
    </span>
  );
}

/**
 * For the cells of columns that a narrow list has no room for. The cells stay, but take no space:
 * without them a row that spans all columns would add empty ones.
 */
export const roomFor = {
  select: "@max-[400px]:w-0! @max-[400px]:p-0! @max-[400px]:*:hidden",
  due: "@max-[560px]:w-0! @max-[560px]:p-0! @max-[560px]:*:hidden",
  labels: "@max-[760px]:w-0! @max-[760px]:p-0! @max-[760px]:*:hidden",
  /** What a row says below the title instead, or in its menu. */
  stacked: "@max-[560px]:w-0! @max-[560px]:p-0! @max-[560px]:*:hidden",
};
