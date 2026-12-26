import { Add01Icon, Calendar03Icon, MoreHorizontalIcon, RefreshIcon, ReloadIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Fragment, type ReactNode, useId, useState } from "react";
import type { Cycle, Project, User, Workspace } from "../../api/client";
import { cyclesQuery, useAllCycles } from "../../api/queries";
import { AppShell } from "../../components/app-shell";
import { Avatar } from "../../components/avatar";
import { Badge } from "../../components/badge";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { Menu, MenuItem } from "../../components/menu";
import { SearchField, useSearch } from "../../components/search-field";
import { Tabs } from "../../components/tabs";
import { canPlanCycles } from "../../roles";
import { count } from "../../time";
import { InviteButton } from "../members/invite-button";
import { LoadMore, useAccessCheck } from "../members/table-parts";
import { CycleModal, DeleteCycleModal } from "./cycle-modal";
import { addDays, daysOf, timeOf } from "./days";
import { type Place, Progress, ProgressMissing, useCycleProgress } from "./progress";

type State = Cycle["state"];
const states: Record<State, { name: string; tone: "success" | "info" | "neutral" }> = {
  active: { name: "Active", tone: "success" },
  upcoming: { name: "Upcoming", tone: "info" },
  completed: { name: "Completed", tone: "neutral" },
};

/** Which tab is open, as it stands in the URL. Without a state it is the one with all cycles. */
export type CyclesSearch = { state?: State };

export const parseCyclesSearch = ({ state }: Record<string, unknown>): CyclesSearch =>
  typeof state === "string" && Object.hasOwn(states, state) ? { state: state as State } : {};

type ScreenProps = { user: User; workspace: Workspace; project: Project; state: State | undefined };

/** The cycles of a project: how far the active one is, what comes next, and what was. */
export function CyclesScreen({ user, workspace, project, state }: ScreenProps) {
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title="Cycles"
      section="projects"
      project={project}
      parent={<span className="max-w-60 truncate">{project.name}</span>}
      actions={<InviteButton workspace={workspace} />}
    >
      <title>{`Cycles · ${project.name} · Pacetion`}</title>
      <Cycles user={user} place={{ slug: workspace.slug, project }} state={state} />
    </AppShell>
  );
}

type Open = "new" | { edit: Cycle } | { remove: Cycle };

function Cycles({ user, place, state }: { user: User; place: Place; state: State | undefined }) {
  const { slug, project } = place;
  const navigate = useNavigate();
  const { search, ...field } = useSearch();
  const [open, setOpen] = useState<Open>();
  const close = () => setOpen(undefined);
  const query = useInfiniteQuery({ ...cyclesQuery(slug, project.id, { state, search }), placeholderData: keepPreviousData });
  useAccessCheck(query.error);
  const cycles = query.data?.pages.flatMap((page) => page.items) ?? [];
  // The last page is the one that was loaded last.
  const { counts, today } = query.data?.pages.at(-1) ?? {};
  const total = counts && counts.active + counts.upcoming + counts.completed;
  const mayPlan = canPlanCycles(project);
  // Whatever the tab and the search show, a new cycle must not overlap with any.
  const all = useAllCycles(slug, project.id, mayPlan);
  const onOpen = mayPlan ? setOpen : undefined;
  const inState = (wanted: State) => cycles.filter((cycle) => cycle.state === wanted);

  return (
    <>
      <div className="flex min-h-[60px] shrink-0 items-center gap-2.5 border-b border-border px-4 md:px-6">
        <Icon icon={RefreshIcon} size={18} className="text-destructive" />
        <h1 className="text-[17px] font-semibold tracking-[-0.2px]">Cycles</h1>
        {total ? <Badge>{total}</Badge> : null}
        <div className="ml-auto flex min-w-0 items-center gap-2.5">
          {total ? <SearchField label="Search cycles" placeholder="Search cycles…" search={field} maxLength={80} className="h-8 w-[240px] min-w-0 text-[14px]" /> : null}
          {mayPlan && (
            <Button aria-label="New cycle" icon={Add01Icon} onClick={() => setOpen("new")} className="max-md:size-8 max-md:px-0">
              <span className="max-md:hidden">New cycle</span>
            </Button>
          )}
        </div>
      </div>
      {query.isError && !query.data ? (
        <div className="p-4 md:p-6">
          <Alert
            title="Couldn't load the cycles"
            action={
              <Button variant="outline" size="small" icon={ReloadIcon} loading={query.isFetching} onClick={() => void query.refetch()}>
                Try again
              </Button>
            }
          >
            {query.error.message}
          </Alert>
        </div>
      ) : total === 0 ? (
        <div className="p-4 md:p-6">
          <div className="flex min-h-[259px] flex-col items-center justify-center gap-3 rounded-lg border border-border bg-card px-6 py-8 text-center">
            <h2 className="text-[16px] font-semibold">{mayPlan ? "Plan your first cycle" : "No cycles yet"}</h2>
            <p className="max-w-[420px] text-[14px] leading-5 text-muted-foreground">
              A cycle is a fixed period of work, such as two weeks. You see what belongs to it and whether it will be done in time.
            </p>
            {mayPlan && (
              <Button size="small" onClick={() => setOpen("new")}>
                New cycle
              </Button>
            )}
          </div>
        </div>
      ) : (
        <Tabs
          inPage
          label="Cycles"
          tabs={[
            { id: "all" as const, label: "All", count: total },
            ...(Object.keys(states) as State[]).map((id) => ({ id, label: states[id].name, count: counts?.[id] })),
          ]}
          active={state ?? "all"}
          onChange={(next) =>
            void navigate({ to: "/$slug/projects/$project/cycles", params: { slug, project: project.identifier }, search: next === "all" ? {} : { state: next }, replace: true })
          }
        >
          {!query.data && <div aria-hidden className="h-[443px] animate-pulse rounded-lg border border-border bg-muted" />}
          {inState("active").length > 0 && (
            <section aria-label="Active cycle" className="flex flex-col gap-7">
              <h2 className={headingClass}>Active cycle</h2>
              {inState("active").map((cycle) => (
                <ActiveCycle key={cycle.id} place={place} cycle={cycle} onOpen={onOpen} />
              ))}
            </section>
          )}
          {(["upcoming", "completed"] as const).map(
            (wanted) =>
              inState(wanted).length > 0 && (
                <section key={wanted} aria-label={states[wanted].name} className="flex flex-col gap-3">
                  <h2 className={`${headingClass} flex items-baseline gap-2`}>
                    {states[wanted].name}
                    {!search && <span className="text-[13px] font-normal text-muted-foreground">{counts?.[wanted]}</span>}
                  </h2>
                  <ul className="overflow-hidden rounded-lg border border-border bg-card">
                    {inState(wanted).map((cycle) => (
                      <CycleRow key={cycle.id} place={place} cycle={cycle} onOpen={onOpen} />
                    ))}
                  </ul>
                </section>
              ),
          )}
          {query.data && cycles.length === 0 && (
            <p className="py-10 text-center text-[13px] text-muted-foreground">{search ? "No cycle matches this search." : `There is no ${state} cycle.`}</p>
          )}
          <LoadMore query={query} />
        </Tabs>
      )}
      {open === "new" && (all.items.length > 0 || all.isComplete || all.error) && (
        <CycleModal user={user} place={place} {...(today && !all.error && { days: nextDays(all.items, today) })} onClose={close} />
      )}
      {typeof open === "object" && "edit" in open && <CycleModal key={open.edit.id} user={user} place={place} cycle={open.edit} onClose={close} />}
      {typeof open === "object" && "remove" in open && <DeleteCycleModal place={place} cycle={open.remove} onClose={close} />}
    </>
  );
}

const headingClass = "text-[15px] leading-[normal] font-semibold";

/** Two weeks after the last cycle, but not in the past. */
function nextDays(cycles: Cycle[], today: string) {
  const first = cycles.reduce((day, cycle) => (cycle.ends_on >= day ? addDays(cycle.ends_on, 1) : day), today);
  return { starts_on: first, ends_on: addDays(first, 13) };
}

type CycleProps = { place: Place; cycle: Cycle; onOpen: ((open: Open) => void) | undefined };

const StateBadge = ({ state }: { state: State }) => (
  <Badge dot tone={states[state].tone}>
    {states[state].name}
  </Badge>
);

function ActiveCycle({ place, cycle: listed, onOpen }: CycleProps) {
  const query = useCycleProgress(place, listed.id);
  // What stands next to the numbers is as old as they are.
  const cycle = query.data?.cycle ?? listed;
  const today = query.data?.today;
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
              {[today && timeOf(cycle, today), cycle.lead && `Lead: ${cycle.lead.name}`].map(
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
        <div className="flex shrink-0 gap-3">
          <WorkItemsLink place={place} cycle={cycle} className={buttonClass({ variant: "outline", size: "small" })} />
          {onOpen && (
            <Menu
              label={`Actions for ${cycle.name}`}
              trigger={<Icon icon={MoreHorizontalIcon} />}
              triggerClassName="flex size-8 items-center justify-center rounded-md border border-border bg-background text-muted-foreground shadow-control hover:bg-accent"
            >
              <PlanItems cycle={cycle} onOpen={onOpen} />
            </Menu>
          )}
        </div>
      </div>
      {query.data ? <Progress place={place} progress={query.data} /> : <ProgressMissing query={query} />}
    </article>
  );
}

const WorkItemsLink = ({ place: { slug, project }, cycle, className }: { place: Place; cycle: Cycle; className: string }) => (
  <Link to="/$slug/projects/$project/work-items" params={{ slug, project: project.identifier }} search={{ cycle: cycle.id }} className={className}>
    View work items
  </Link>
);

const PlanItems = ({ cycle, onOpen }: { cycle: Cycle; onOpen: (open: Open) => void }) => (
  <>
    <MenuItem onClick={() => onOpen({ edit: cycle })}>Edit</MenuItem>
    <hr className="-mx-1 my-1 border-border" />
    <MenuItem destructive onClick={() => onOpen({ remove: cycle })}>
      Delete
    </MenuItem>
  </>
);

/** One line for a cycle that is not active. Its name opens how far it is. */
function CycleRow({ place, cycle, onOpen }: CycleProps) {
  const id = useId();
  const [shown, setShown] = useState(false);
  const { name, state, total, completed, assignees, assignee_count: people } = cycle;
  const isPlanned = state === "upcoming";
  return (
    <li className="not-first:border-t not-first:border-border">
      <div className="flex min-h-[59px] items-center gap-2.5 px-4 py-2 md:gap-3.5">
        <Ring percent={completed.percent} />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5 lg:w-60 lg:flex-none">
          <button type="button" aria-expanded={shown} aria-controls={id} onClick={() => setShown(!shown)} className="max-w-full self-start truncate rounded-[2px] text-[14px] leading-[normal] font-semibold hover:underline">
            {name}
          </button>
          <span className="text-[12px] leading-[normal] text-muted-foreground">{daysOf(cycle)}</span>
        </div>
        <StateBadge state={state} />
        <span className="hidden flex-1 lg:block" />
        <span className="hidden w-[110px] shrink-0 text-[13px] text-muted-foreground lg:block">
          {isPlanned && completed.count === 0 ? `${count(total, "item")} planned` : `${completed.count} / ${count(total, "item")}`}
        </span>
        <span aria-hidden className="hidden h-1.5 w-[140px] shrink overflow-hidden rounded-full bg-muted lg:block">
          <span className="block h-full rounded-full bg-success" style={{ width: `${completed.percent}%` }} />
        </span>
        <span className={`shrink-0 text-right text-[13px] font-semibold lg:w-10 ${isPlanned ? "text-muted-foreground" : ""}`}>
          {completed.percent}%<span className="sr-only"> completed</span>
        </span>
        <span className="hidden w-16 shrink-0 lg:flex" title={assignees.map((person) => person.name).join(", ") + (people > assignees.length ? ` and ${people - assignees.length} more` : "")}>
          {assignees.map((person) => (
            <span key={person.user_id} className="rounded-full bg-card p-px not-first:-ml-2">
              {/* One letter, because the next person covers the rest. */}
              <Avatar id={person.user_id} name={person.name.split(" ")[0]!} size={24} />
            </span>
          ))}
          {people > 0 && <span className="sr-only">{count(people, "assignee")}</span>}
        </span>
        <Menu
          label={`Actions for ${name}`}
          trigger={<Icon icon={MoreHorizontalIcon} />}
          triggerClassName="-mr-2 flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
        >
          <WorkItemsLink place={place} cycle={cycle} className="flex h-8 w-full items-center gap-2 rounded-sm px-2 text-[13px] hover:bg-accent focus-visible:outline-offset-[-2px]" />
          {onOpen && state !== "completed" && <PlanItems cycle={cycle} onOpen={onOpen} />}
        </Menu>
      </div>
      <div id={id} hidden={!shown} className="border-t border-border p-4 md:p-6">
        {shown && <RowProgress place={place} cycle={cycle} />}
      </div>
    </li>
  );
}

function RowProgress({ place, cycle }: Omit<CycleProps, "onOpen">): ReactNode {
  const query = useCycleProgress(place, cycle.id);
  if (!query.data) return <ProgressMissing query={query} />;
  const { description, lead } = query.data.cycle;
  return (
    <div className="flex flex-col gap-5">
      {(description || lead) && (
        <div className="flex flex-col gap-1 text-[13px] leading-normal text-muted-foreground">
          {lead && <p>Lead: {lead.name}</p>}
          {description && <p className="break-words whitespace-pre-line">{description}</p>}
        </div>
      )}
      <Progress place={place} progress={query.data} />
    </div>
  );
}

/** How much is done, as a circle that closes. */
function Ring({ percent }: { percent: number }) {
  const length = 2 * Math.PI * 14.7;
  return (
    <svg viewBox="0 0 32 32" width={32} height={32} fill="none" strokeWidth={2.6} className="shrink-0 -rotate-90" aria-hidden>
      <circle cx={16} cy={16} r={14.7} stroke="currentColor" className="text-muted" />
      {percent > 0 && <circle cx={16} cy={16} r={14.7} stroke="currentColor" className="text-success" strokeDasharray={`${(length * percent) / 100} ${length}`} />}
    </svg>
  );
}
