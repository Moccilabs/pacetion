import { ArrowRight02Icon, GithubIcon, ReloadIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type { FieldChange, LatestActivity } from "../../api/client";
import { latestActivityQuery, type LatestFilter } from "../../api/queries";
import { Avatar } from "../../components/avatar";
import { Badge } from "../../components/badge";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { actorName } from "../../integrations";
import { timeAgo } from "../../time";
import { LoadMore } from "../members/table-parts";
import { ItemLink } from "../work-item/item-link";
import { fullDate, priorities } from "../work-items/view";
import { Bar } from "./numbers";

export const latestFilters: Record<LatestFilter, string> = { all: "All", mentions: "Mentions", comments: "Comments" };

const nothing: Record<LatestFilter, string> = {
  all: "Nothing has happened yet. Changes of work items show up here.",
  mentions: "Nobody has mentioned you yet.",
  comments: "Nobody has written a comment yet.",
};

/** The few latest entries, for the home page. */
export function RecentActivity({ slug, userId, show, onShow }: { slug: string; userId: string; show: LatestFilter; onShow: (show: LatestFilter) => void }) {
  return (
    <section aria-labelledby="activity" className="flex flex-col gap-1.5">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h2 id="activity" className="flex-1 text-[16px] font-semibold whitespace-nowrap">
          Recent activity
        </h2>
        <ShowSwitch show={show} onShow={onShow} />
        <Link to="/$slug/your-work" params={{ slug }} search={{ tab: "activity", ...(show !== "all" && { show }) }} className={buttonClass({ variant: "ghost", size: "small" })}>
          <Icon icon={ArrowRight02Icon} size={14} />
          View all
        </Link>
      </div>
      <Entries slug={slug} userId={userId} show={show} limit={5} />
    </section>
  );
}

export function ShowSwitch({ show, onShow }: { show: LatestFilter; onShow: (show: LatestFilter) => void }) {
  return (
    <fieldset aria-label="Show" className="flex gap-0.5 rounded-md bg-muted p-[3px]">
      {Object.entries(latestFilters).map(([value, name]) => (
        <button
          key={value}
          type="button"
          aria-pressed={value === show}
          onClick={() => onShow(value as LatestFilter)}
          className={`rounded-sm px-2.5 py-1 text-[13px] leading-4 font-medium transition-colors duration-150 ${value === show ? "bg-background shadow-control" : "text-muted-foreground hover:text-foreground"}`}
        >
          {name}
        </button>
      ))}
    </fieldset>
  );
}

type EntriesProps = {
  slug: string;
  userId: string;
  show: LatestFilter;
  limit: number;
  /** With how comments begin, and everything that happened before. */
  complete?: boolean;
};

export function Entries({ slug, userId, show, limit, complete = false }: EntriesProps) {
  const query = useInfiniteQuery({ ...latestActivityQuery(slug, show, limit), placeholderData: keepPreviousData });
  const entries = query.data?.pages.flatMap((page) => page.items);
  if (!entries) {
    if (query.error) {
      return (
        <Alert
          title="Couldn't load the activity"
          action={
            <Button variant="outline" size="small" icon={ReloadIcon} loading={query.isFetching} onClick={() => void query.refetch()}>
              Try again
            </Button>
          }
        >
          {query.error.message}
        </Alert>
      );
    }
    return Array.from({ length: Math.min(limit, 8) }, (_, n) => <Bar key={n} className="my-3 h-9" />);
  }
  if (entries.length === 0) return <p className="py-8 text-center text-[13px] text-muted-foreground">{nothing[show]}</p>;
  return (
    <>
      <ul className="flex flex-col">
        {entries.map((entry) => (
          <Entry key={entry.id} slug={slug} userId={userId} entry={entry} complete={complete} />
        ))}
      </ul>
      {complete && <LoadMore query={query} />}
    </>
  );
}

function Entry({ slug, userId, entry, complete }: { slug: string; userId: string; entry: LatestActivity; complete: boolean }) {
  const said = sentenceOf(entry, slug, userId);
  if (!said) return null; // from a newer version
  const { actor, integration, project } = entry;
  return (
    <li className="flex items-center gap-3 border-border py-3.5 not-first:border-t">
      {actor ? (
        <Avatar id={actor.user_id} name={actor.name} size={32} />
      ) : (
        <span className="flex size-8 shrink-0 items-center justify-center rounded-full bg-muted">{integration === "github" && <Icon icon={GithubIcon} />}</span>
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <p className="text-[14px] leading-[17px] font-medium break-words">
          {actor?.user_id === userId ? "You" : actor || integration ? actorName(entry) : "Pacetion"} {said.text}
        </p>
        {complete && entry.excerpt && <p className="line-clamp-2 text-[13px] leading-normal break-words">{entry.excerpt}</p>}
        <p className="truncate text-[12px] text-muted-foreground">
          {timeAgo(entry.at)} · {project.name}
        </p>
      </div>
      <Badge tone={said.tone} dot>
        <span className="max-w-24 truncate @min-[600px]:max-w-40">{said.badge}</span>
      </Badge>
    </li>
  );
}

type Sentence = { text: ReactNode; badge: string; tone: "neutral" | "info" | "success" | "warning" };

/** What an entry says after the name of whoever did it, and in one word. Nothing for types that this page does not know. */
function sentenceOf(entry: LatestActivity, slug: string, userId: string): Sentence | undefined {
  const named = ({ code, title }: LatestActivity["work_item"]) => (
    <ItemLink slug={slug} code={code} className="rounded-[2px] hover:underline">
      {code} {title}
    </ItemLink>
  );
  const item = named(entry.work_item);
  const other = entry.other && named(entry.other);
  switch (entry.type) {
    case "comment":
      return { text: <>commented on {item}</>, badge: "Comment", tone: "neutral" };
    case "work_item.created":
      return { text: <>created {item}</>, badge: "Created", tone: "info" };
    case "work_item.updated":
      return updated(entry, item, userId);
    case "work_item.archived":
      return { text: <>archived {item}</>, badge: "Archived", tone: "neutral" };
    case "work_item.restored":
      return { text: <>restored {item}</>, badge: "Restored", tone: "neutral" };
    case "work_item.sub_task_added":
      return { text: <>added the sub-task {other} to {item}</>, badge: "Sub-task", tone: "neutral" };
    case "work_item.sub_task_removed":
      return { text: <>removed the sub-task {other} from {item}</>, badge: "Sub-task", tone: "neutral" };
    case "work_item.linked":
      return { text: <>linked {item} to {other}</>, badge: "Linked", tone: "neutral" };
    case "work_item.unlinked":
      return { text: <>removed the link from {item} to {other}</>, badge: "Unlinked", tone: "neutral" };
    case "document.updated":
      return { text: <>changed the description of {item}</>, badge: "Edited", tone: "neutral" };
    case "comment.deleted":
      return { text: <>deleted a comment on {item}</>, badge: "Comment", tone: "neutral" };
    case "attachment.added":
      return { text: <>attached {entry.file_name || "a file"} to {item}</>, badge: "File", tone: "neutral" };
    case "attachment.removed":
      return { text: <>deleted the file {entry.file_name} of {item}</>, badge: "File", tone: "neutral" };
    default:
      return undefined;
  }
}

const fieldNames: Record<FieldChange["field"], string> = {
  title: "title",
  status: "status",
  priority: "priority",
  assignee: "assignee",
  labels: "labels",
  due_date: "due date",
  estimate: "estimate",
  parent: "parent",
  cycle: "cycle",
};

/** A change of several fields at once says what matters most to others. */
function updated({ actor, completed, changes = [] }: LatestActivity, item: ReactNode, userId: string): Sentence | undefined {
  const of = (field: FieldChange["field"]) => changes.find((change) => change.field === field);
  if (completed) return { text: <>completed {item}</>, badge: "Done", tone: "success" };
  const assignee = of("assignee");
  if (assignee) {
    const [before, after] = [assignee.from[0], assignee.to[0]];
    if (!after) return { text: <>unassigned {before ?? "someone"} from {item}</>, badge: "Unassigned", tone: "neutral" };
    const self = actor !== undefined && actor.user_id === assignee.to_user_id;
    return { text: <>assigned {self ? (actor.user_id === userId ? "yourself" : "themselves") : after} to {item}</>, badge: "Assigned", tone: "info" };
  }
  const status = of("status");
  if (status?.to[0]) return { text: <>moved {item} to {status.to[0]}</>, badge: status.to[0], tone: "warning" };
  if (changes.length !== 1) {
    if (changes.length === 0) return undefined;
    return { text: <>changed the {listed(changes.map(({ field }) => fieldNames[field]))} of {item}</>, badge: "Edited", tone: "neutral" };
  }
  const { field, to } = changes[0]!;
  const value = to[0];
  if (field === "title") return { text: <>renamed {item}</>, badge: "Edited", tone: "neutral" };
  if (value === undefined) return { text: <>removed the {fieldNames[field]} of {item}</>, badge: "Edited", tone: "neutral" };
  const read = field === "priority" ? (priorities[value as keyof typeof priorities] ?? value) : field === "due_date" ? fullDate(value) : to.join(", ");
  return { text: <>set the {fieldNames[field]} of {item} to {read}</>, badge: "Edited", tone: "neutral" };
}

const listed = (names: string[]) => new Intl.ListFormat("en").format(names);
