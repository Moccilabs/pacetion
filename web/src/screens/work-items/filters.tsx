import { useQuery } from "@tanstack/react-query";
import type { Status, User } from "../../api/client";
import { useAllCycles, workItemGroupsQuery } from "../../api/queries";
import { AssigneeFilter, CycleFilter, DueFilter, LabelFilter, PriorityFilter, StatusFilter } from "./pickers";
import { addedLater, type FilterName, type Filters, filtersOf } from "./view";

export const filterLabels: Record<FilterName, string> = { status: "Status", priority: "Priority", assignee: "Assignee", label: "Labels", cycle: "Cycle", due: "Due date" };

/** A change that builds on what is shown gets the one of the URL: the page may not have it yet after the change before. */
export type OnChange<T> = (change: Partial<T> | ((current: T) => Partial<T>)) => void;

type FilterProps = {
  slug: string;
  project: string;
  statuses: Status[];
  view: Filters;
  /** Offers whoever looks as an assignee, for something that several people open. */
  me?: User;
  onChange: OnChange<Filters>;
  name: FilterName;
};

/** The choices of one filter, for a popover. */
export function Filter({ slug, project, statuses, view, me, onChange, name }: FilterProps) {
  // How many there would be with each choice, next to the other filters.
  const counts = useQuery({ ...workItemGroupsQuery(slug, project, { ...filtersOf({ ...view, [name]: [], ...withoutScope(name) }), group_by: name === "due" ? "status" : name }), enabled: name !== "due" });
  const props = {
    values: view[name],
    counts: name === "due" ? undefined : counts.data && new Map(counts.data.groups.map(({ key, count }) => [key, count])),
    onChange: (values: string[]) =>
      onChange((current) => ({
        // Only what was clicked, so that two quick clicks both count.
        [name]: [...current[name].filter((value) => values.includes(value) || !view[name].includes(value)), ...values.filter((value) => !view[name].includes(value))],
        ...withoutScope(name),
      })),
  };
  return (
    <>
      <p className="px-2 pt-1.5 pb-1 text-[13px] font-semibold">{filterLabels[name]}</p>
      {name === "status" && <StatusFilter statuses={statuses} {...props} />}
      {name === "priority" && <PriorityFilter {...props} />}
      {name === "assignee" && <AssigneeFilter slug={slug} project={project} me={me} {...props} />}
      {name === "label" && <LabelFilter slug={slug} {...props} />}
      {name === "cycle" && <CycleFilter slug={slug} project={project} {...props} />}
      {name === "due" && <DueFilter {...props} />}
      <hr className="-mx-1.5 my-1 border-border" />
      <button
        type="button"
        disabled={view[name].length === 0}
        onClick={() => onChange({ [name]: [], ...withoutScope(name) })}
        className="flex h-8 w-full items-center rounded-sm px-2 text-[14px] text-muted-foreground focus-visible:outline-offset-[-2px] enabled:hover:bg-accent disabled:opacity-50"
      >
        Clear
      </button>
    </>
  );
}

/** The scope is about the cycle that is chosen, so it does not outlive it. */
export const withoutScope = (name: FilterName) => (name === "cycle" ? { scope: "" } : {});

/** Says which change of the scope of a cycle is listed. */
export function useScopeText({ slug, project, view }: { slug: string; project: string; view: Filters }): string {
  const cycles = useAllCycles(slug, project, view.scope !== "");
  const name = (id: string | undefined, otherwise: string) => cycles.items.find((cycle) => cycle.id === id)?.name ?? otherwise;
  return view.scope === addedLater ? `Added after ${name(view.cycle[0], "the cycle")} started` : `Carried over from ${name(view.scope, "another cycle")}`;
}
