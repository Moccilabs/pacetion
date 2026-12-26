import {
  Add01Icon,
  Archive02Icon,
  Attachment01Icon,
  Calendar03Icon,
  CalendarSyncIcon,
  Delete02Icon,
  Download01Icon,
  Flag02Icon,
  GitBranchIcon,
  HourglassIcon,
  Link01Icon,
  PencilEdit02Icon,
  RefreshIcon,
  Tag01Icon,
  Unlink01Icon,
  UserIcon,
} from "@hugeicons/core-free-icons";
import type { ReactNode } from "react";
import type { Activity, FieldChange, Priority } from "../../api/client";
import { Icon, type IconSvgElement } from "../../components/icon";
import { count } from "../../time";
import { fullDate, priorities } from "../work-items/view";
import { ItemLink } from "./item-link";

type Entry = { icon: IconSvgElement; text: ReactNode };

/** What an entry of the history says, after the name of whoever did it. An event can have changed several fields. */
export function entriesOf({ type, cause, imported, changes, work_item: other, file_name: file }: Activity, slug: string): Entry[] {
  const named = other && (
    <ItemLink slug={slug} code={other.code} className="rounded-[2px] font-medium text-foreground hover:underline">
      {other.code} {other.title}
    </ItemLink>
  );
  switch (type) {
    case "work_item.created":
      return [imported ? { icon: Download01Icon, text: "imported this work item" } : { icon: Add01Icon, text: "created this work item" }];
    case "work_item.updated":
      return (changes ?? []).map((change) => (cause === "cycle.completed" && change.field === "cycle" ? { ...entryOf(change), text: leftOver(change) } : entryOf(change)));
    case "work_item.archived":
      return [{ icon: Archive02Icon, text: "archived this work item" }];
    case "work_item.restored":
      return [{ icon: Archive02Icon, text: "restored this work item" }];
    case "work_item.sub_task_added":
      return [{ icon: GitBranchIcon, text: <>added the sub-task {named}</> }];
    case "work_item.sub_task_removed":
      return [{ icon: GitBranchIcon, text: <>removed the sub-task {named}</> }];
    case "work_item.linked":
      return [{ icon: Link01Icon, text: <>linked {named}</> }];
    case "work_item.unlinked":
      return [{ icon: Unlink01Icon, text: <>removed the link to {named}</> }];
    case "document.updated":
      return [{ icon: PencilEdit02Icon, text: "changed the description" }];
    case "comment.deleted":
      return [{ icon: Delete02Icon, text: "deleted a comment" }];
    case "attachment.added":
      return [{ icon: Attachment01Icon, text: `attached ${file ?? "a file"}` }];
    case "attachment.removed":
      return [{ icon: Delete02Icon, text: `deleted the file ${file ?? ""}` }];
    default:
      return []; // from a newer version
  }
}

const icons: Record<FieldChange["field"], IconSvgElement> = {
  title: PencilEdit02Icon,
  status: RefreshIcon,
  priority: Flag02Icon,
  assignee: UserIcon,
  labels: Tag01Icon,
  due_date: Calendar03Icon,
  estimate: HourglassIcon,
  parent: GitBranchIcon,
  cycle: CalendarSyncIcon,
};

const entryOf = (change: FieldChange): Entry => ({ icon: icons[change.field], text: sentence(change) });

/** How a single value reads. */
const valueOf: Partial<Record<FieldChange["field"], (value: string) => string>> = {
  title: (title) => `“${title}”`,
  priority: (priority) => priorities[priority as Priority] ?? priority,
  due_date: fullDate,
  estimate: (points) => count(Number(points), "point"),
};

function sentence({ field, from, to }: FieldChange): string {
  const read = valueOf[field] ?? ((value: string) => value);
  const [before, after] = [from[0], to[0]].map((value) => (value === undefined ? undefined : read(value)));
  if (field === "labels") {
    const [added, removed] = [to.filter((name) => !from.includes(name)), from.filter((name) => !to.includes(name))];
    const parts = [added.length > 0 && `added the ${labels(added)}`, removed.length > 0 && `removed the ${labels(removed)}`];
    return parts.filter(Boolean).join(" and ") || "changed the labels";
  }
  if (field === "assignee") {
    if (before && after) return `changed the assignee from ${before} to ${after}`;
    return after ? `assigned ${after}` : `unassigned ${before ?? "someone"}`;
  }
  if (field === "parent") return after ? `made this a sub-task of ${after}` : `removed this from ${before ?? "its parent"}`;
  if (field === "cycle") {
    if (before && after) return `moved this from ${before} to ${after}`;
    return after ? `added this to ${after}` : `took this out of ${before ?? "its cycle"}`;
  }
  const name = { title: "title", status: "status", priority: "priority", due_date: "due date", estimate: "estimate" }[field];
  if (before && after) return `changed ${name} from ${before} to ${after}`;
  return after ? `set the ${name} to ${after}` : `removed the ${name}${before ? ` ${before}` : ""}`;
}

/** Why a work item left a cycle that somebody completed. */
const leftOver = ({ from: [from = "its cycle"], to: [to] }: FieldChange) => `completed ${from} and ${to === undefined ? "took this out of it" : `moved this to ${to}`}`;

const labels = (names: string[]) => `${names.length === 1 ? "label" : "labels"} ${names.join(", ")}`;

/** One line of the history. */
export function HistoryLine({ icon, actor, time, children }: { icon: IconSvgElement; actor: string; time: ReactNode; children: ReactNode }) {
  return (
    <div className="flex gap-2.5 px-1.5">
      <span className="flex size-6 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground">
        <Icon icon={icon} size={12} />
      </span>
      <p className="min-w-0 py-1 text-[13px] leading-4 break-words text-muted-foreground">
        {actor} {children} <span className="ml-1 text-[12px] whitespace-nowrap">· {time}</span>
      </p>
    </div>
  );
}
