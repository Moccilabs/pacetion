import { Add01Icon, RefreshIcon, ReloadIcon } from "@hugeicons/core-free-icons";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import type { CycleProgress, Project } from "../../api/client";
import { cycleProgressQuery } from "../../api/queries";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon, type IconSvgElement } from "../../components/icon";
import { count } from "../../time";
import { useAccessCheck } from "../members/table-parts";
import { Assignee } from "../work-items/fields";
import { useNewWorkItem } from "../work-items/new-work-item";
import { addedLater, noCycle } from "../work-items/view";
import { Burndown } from "./burndown";

export type Place = { slug: string; project: Project };

export function useCycleProgress({ slug, project }: Place, cycle: string) {
  const query = useQuery(cycleProgressQuery(slug, project.id, cycle));
  useAccessCheck(query.error);
  return query;
}

/** What stands in place of the progress while it is not there. */
export function ProgressMissing({ query }: { query: ReturnType<typeof useCycleProgress> }) {
  if (!query.error) return <div aria-hidden className="h-[330px] animate-pulse rounded-md bg-muted" />;
  return (
    <Alert
      title="Couldn't load the progress"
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

/** How far a cycle is: numbers, burndown, people and changes of its scope. All of it is from the same moment. */
export function Progress({ place, progress }: { place: Place; progress: CycleProgress }) {
  const { cycle, today, assignees, burndown } = progress;
  if (cycle.total === 0) return <EmptyCycle place={place} cycle={cycle} />;
  const parts = [
    { name: "Completed", color: "bg-success", ...cycle.completed },
    { name: "In progress", color: "bg-chart-1", ...cycle.in_progress },
    { name: "Not started", color: "bg-chart-4", ...cycle.not_started },
  ];
  return (
    <div className="@container">
      <div className="flex flex-col gap-7 @[760px]:flex-row">
        <div className="flex min-w-0 flex-1 flex-col gap-5">
          <dl className="flex flex-col gap-4 @[340px]:flex-row">
            <Stat name="Scope" color="bg-foreground" value={cycle.total}>
              {cycle.total === 1 ? "item" : "items"}
            </Stat>
            {parts.map(({ name, color, count: value, percent }) => (
              <Stat key={name} name={name} color={color} value={value}>
                {percent}%
              </Stat>
            ))}
          </dl>
          <div aria-hidden className="flex h-2 gap-[3px] overflow-hidden rounded-full">
            {parts.map(({ name, color, count: value }) => value > 0 && <span key={name} className={`min-w-1 basis-0 ${color}`} style={{ flexGrow: value }} />)}
          </div>
          <Burndown burndown={burndown} today={cycle.state === "completed" ? undefined : today} />
        </div>
        <div className="flex shrink-0 flex-col border-border @[760px]:w-[300px] @[760px]:border-l @[760px]:pl-7">
          <Assignees assignees={assignees} />
          {cycle.state !== "upcoming" && (
            <>
              <hr className="my-3 border-border" />
              <ScopeChanges place={place} progress={progress} />
            </>
          )}
        </div>
      </div>
    </div>
  );
}

const Stat = ({ name, color, value, children }: { name: string; color: string; value: number; children: ReactNode }) => (
  <div className="flex flex-1 flex-col gap-1">
    <dt className="flex items-center gap-1.5 text-[12px] leading-[normal] text-muted-foreground">
      <span aria-hidden className={`size-2 rounded-full ${color}`} />
      {name}
    </dt>
    <dd className="flex items-baseline gap-1.5">
      <span className="text-[24px] leading-[normal] font-semibold tracking-[-0.8px]">{value}</span> <span className="text-[12px] leading-[normal] text-muted-foreground">{children}</span>
    </dd>
  </div>
);

const headingClass = "text-[14px] leading-[normal] font-semibold";

/** How many people the list has before someone asks for all. */
const firstPeople = 8;

function Assignees({ assignees }: Pick<CycleProgress, "assignees">) {
  const [all, setAll] = useState(false);
  return (
    <section aria-label="Assignees" className="flex flex-col gap-1.5">
      <h3 className={`${headingClass} mb-2.5`}>Assignees</h3>
      <ul className="flex flex-col gap-1.5">
        {assignees.slice(0, all ? undefined : firstPeople).map(({ person, total, completed }) => (
          <li key={person?.user_id ?? "nobody"} className="flex h-9 items-center gap-2.5">
            <Assignee person={person} />
            <span className={`min-w-0 flex-1 truncate text-[13px] ${person ? "font-medium" : "text-muted-foreground"}`}>{person?.name ?? "Unassigned"}</span>
            <span aria-hidden className="h-1.5 w-[90px] shrink-0 overflow-hidden rounded-full bg-muted">
              <span className="block h-full rounded-full bg-chart-1" style={{ width: `${(100 * completed) / total}%` }} />
            </span>
            <span className="min-w-9 shrink-0 text-right text-[12px] text-muted-foreground">
              <span aria-hidden>
                {completed} / {total}
              </span>
              <span className="sr-only">
                {completed} of {total} completed
              </span>
            </span>
          </li>
        ))}
      </ul>
      {!all && assignees.length > firstPeople && (
        <Button variant="ghost" size="small" onClick={() => setAll(true)} className="-ml-3 self-start">
          Show all {assignees.length}
        </Button>
      )}
    </section>
  );
}

function ScopeChanges({ place: { slug, project }, progress: { cycle, scope_changes: changes } }: { place: Place; progress: CycleProgress }) {
  const { added, carried_over: carriedOver, leftovers } = changes;
  const lineClass = "flex min-h-7 items-center gap-2 rounded-[2px] text-[13px] text-muted-foreground";
  const change = (scope: string, icon: IconSvgElement, color: string, text: string) => {
    const line = (
      <>
        <Icon icon={icon} size={14} className={color} />
        <span className="min-w-0 break-words">{text}</span>
      </>
    );
    return (
      <li key={scope}>
        {cycle.state === "completed" ? (
          // Its numbers are from then. The list has what is in it now.
          <span className={lineClass}>{line}</span>
        ) : (
          <Link to="/$slug/projects/$project/work-items" params={{ slug, project: project.identifier }} search={{ cycle: cycle.id, scope }} className={`${lineClass} hover:text-foreground hover:underline`}>
            {line}
          </Link>
        )}
      </li>
    );
  };
  return (
    <section aria-label="Scope changes" className="flex flex-col gap-1.5">
      <h3 className={headingClass}>Scope changes</h3>
      {added === 0 && carriedOver.length === 0 && !leftovers?.count ? (
        <p className="flex min-h-7 items-center text-[13px] text-muted-foreground">Nothing was added after the start.</p>
      ) : (
        <ul className="flex flex-col gap-1.5">
          {added > 0 && change(addedLater, Add01Icon, "text-success", `${count(added, "item")} added after start`)}
          {carriedOver.map(({ from, count: n }) => change(from.id, RefreshIcon, "text-warning", `${count(n, "item")} carried over from ${from.name}`))}
          {leftovers && leftovers.count > 0 && change("leftovers", RefreshIcon, "text-warning", `${count(leftovers.count, "item")} ${leftovers.moved_to ? `went to ${leftovers.moved_to.name}` : "taken out of cycles"}`)}
        </ul>
      )}
    </section>
  );
}

function EmptyCycle({ place: { slug, project }, cycle: { id, state } }: { place: Place; cycle: CycleProgress["cycle"] }) {
  const openNew = useNewWorkItem();
  if (state === "completed") return <p className="py-6 text-center text-[13px] text-muted-foreground">There were no work items in this cycle.</p>;
  return (
    <div className="flex flex-col items-center gap-3 px-2 py-8 text-center">
      <p className="text-[14px] font-semibold">No work items in this cycle yet</p>
      <p className="max-w-[420px] text-[13px] leading-normal text-muted-foreground">
        Select work items in the list and choose this cycle for them. Their progress and the burndown show up here.
      </p>
      <div className="flex flex-wrap justify-center gap-2">
        <Link to="/$slug/projects/$project/work-items" params={{ slug, project: project.identifier }} search={{ cycle: noCycle }} className={buttonClass({ size: "small" })}>
          Choose work items
        </Link>
        <Button variant="outline" size="small" onClick={() => openNew?.({ cycle_id: id })}>
          New work item
        </Button>
      </div>
    </div>
  );
}
