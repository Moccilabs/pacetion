import { Calendar03Icon } from "@hugeicons/core-free-icons";
import { Link } from "@tanstack/react-router";
import { Fragment, type ReactNode } from "react";
import type { Cycle } from "../../api/client";
import { Badge } from "../../components/badge";
import { Icon } from "../../components/icon";
import { dayOf, plainDate } from "../work-items/view";
import { daysOf, timeOf } from "./days";
import { type Place, Progress, ProgressMissing, useCycleProgress } from "./progress";

export type State = Cycle["state"];
export const states: Record<State, { name: string; tone: "success" | "info" | "neutral" }> = {
  active: { name: "Active", tone: "success" },
  upcoming: { name: "Upcoming", tone: "info" },
  completed: { name: "Completed", tone: "neutral" },
};

export const StateBadge = ({ state }: { state: State }) => (
  <Badge dot tone={states[state].tone}>
    {states[state].name}
  </Badge>
);

export const WorkItemsLink = ({ place: { slug, project }, cycle, className }: { place: Place; cycle: Cycle; className: string }) => (
  <Link to="/$slug/projects/$project/work-items" params={{ slug, project: project.identifier }} search={{ cycle: cycle.id }} className={className}>
    View work items
  </Link>
);

/** "Completed 3 Nov by Rafi Pratama" */
function completionOf({ completed_at: at, completed_by: by, ends_on: last }: Cycle, timezone: string) {
  return at && `Completed ${plainDate(dayOf(at, timezone), last)}${by ? ` by ${by.name}` : ""}`;
}

type CycleCardProps = {
  place: Place;
  cycle: Cycle;
  /** Of the user. */
  timezone: string;
  /** What to do with the cycle, as it is next to the numbers. */
  renderActions: (cycle: Cycle) => ReactNode;
};

/** One cycle with everything about it. */
export function CycleCard({ place, cycle: listed, timezone, renderActions }: CycleCardProps) {
  const query = useCycleProgress(place, listed.id);
  // What stands next to the numbers is as old as they are.
  const cycle = query.data?.cycle ?? listed;
  const today = query.data?.today;
  const time = cycle.state === "completed" ? completionOf(cycle, timezone) : today && timeOf(cycle, today);
  return (
    <article aria-label={cycle.name} className="flex flex-col gap-6 rounded-lg border border-border bg-card p-4 shadow-control md:p-6">
      <div className="flex flex-col gap-3 lg:flex-row lg:items-center">
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <div className="flex items-center gap-2.5">
            <h3 className="min-w-0 text-[20px] leading-[normal] font-semibold tracking-[-0.4px] break-words">{cycle.name}</h3>
            <StateBadge state={cycle.state} />
          </div>
          <p className="flex items-start gap-1.5 text-[13px] leading-[normal] text-muted-foreground">
            <Icon icon={Calendar03Icon} size={14} className="mt-px" />
            <span className="min-w-0 break-words">
              {daysOf(cycle)}
              {[time, cycle.lead && `Lead: ${cycle.lead.name}`].map(
                (part) =>
                  part && (
                    <Fragment key={part}>
                      <span className="mr-1 ml-2">·</span> <span className="inline-block">{part}</span>
                    </Fragment>
                  ),
              )}
            </span>
          </p>
          {cycle.description && <p className="mt-1 text-[13px] leading-normal break-words whitespace-pre-line text-muted-foreground">{cycle.description}</p>}
        </div>
        <div className="flex shrink-0 flex-wrap gap-2 sm:gap-3">{renderActions(cycle)}</div>
      </div>
      {query.data ? <Progress place={place} progress={query.data} /> : <ProgressMissing query={query} />}
    </article>
  );
}
