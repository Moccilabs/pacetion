import { Add01Icon, ArrowUpDownIcon, Cancel01Icon, CheckListIcon, CheckmarkCircle02Icon, Download01Icon, KanbanIcon, LeftToRightListBulletIcon, PlusSignCircleIcon, PreferenceHorizontalIcon, ReloadIcon } from "@hugeicons/core-free-icons";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { type ReactNode, useCallback, useEffect, useEffectEvent, useMemo, useState } from "react";
import type { Cycle, Priority, Project, Status, User, WorkItem, Workspace } from "../../api/client";
import { statusesQuery, useAllCycles, useAllLabels, workItemGroupsQuery, workItemsKey, workItemsQuery } from "../../api/queries";
import { AppShell } from "../../components/app-shell";
import { Avatar } from "../../components/avatar";
import { Badge } from "../../components/badge";
import { Button, buttonClass } from "../../components/button";
import { Alert, EmptyState } from "../../components/feedback";
import { Checkbox, SelectField } from "../../components/field";
import { Icon, type IconSvgElement } from "../../components/icon";
import { Popover } from "../../components/popover";
import { SearchField, useSearch } from "../../components/search-field";
import { Switch } from "../../components/switch";
import { type Column, Table } from "../../components/table";
import { useDemo } from "../../demo";
import { canManageProject } from "../../roles";
import { InviteButton } from "../members/invite-button";
import { useAccessCheck } from "../members/table-parts";
import { Board } from "./board";
import { BulkBar } from "./bulk-bar";
import type { Change } from "./changes";
import { Assignee, CycleIcon, PriorityIcon, roomFor, StatusIcon } from "./fields";
import { Group, pageSize, SkeletonRows } from "./group";
import { ItemRow } from "./item-row";
import { useLoadedAt } from "./moves";
import { useNewWorkItem } from "./new-work-item";
import { AssigneeFilter, CycleFilter, LabelFilter, OneOf, PriorityFilter, StatusFilter } from "./pickers";
import {
  addedLater,
  type FilterName,
  type Grouping,
  groupings,
  filtersOf,
  type Layout,
  layouts,
  type ListSearch,
  maxTitle,
  noCycle,
  nobody,
  type Order,
  orders,
  parseSearch,
  priorities,
  searchOf,
  today,
  useListOf,
  type View,
  viewOf,
} from "./view";

type ScreenProps = { user: User; workspace: Workspace; project: Project; search: ListSearch };

/** The most work items that one change can cover. */
export const maxSelected = 100;

/** Always the same, so that no row is drawn again for it. */
const noStatuses: Status[] = [];

/** The work items of a project, as a list or a board. What it shows stands in the URL, so that it can be passed on. */
export function WorkItemsScreen({ user, workspace, project, search }: ScreenProps) {
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title="Work items"
      section="projects"
      project={project}
      parent={<span className="max-w-60 truncate">{project.name}</span>}
      actions={
        <>
          <a href={`/api/v1/workspaces/${encodeURIComponent(workspace.slug)}/projects/${project.id}/export`} download className={buttonClass({ variant: "outline" })}>
            <Icon icon={Download01Icon} />
            Export
          </a>
          <InviteButton workspace={workspace} />
        </>
      }
    >
      <title>{`Work items · ${project.name} · Pacetion`}</title>
      <WorkItems user={user} workspace={workspace} project={project} view={viewOf(search)} />
    </AppShell>
  );
}

function WorkItems({ user, workspace, project, view }: Omit<ScreenProps, "search"> & { view: View }) {
  const demo = useDemo();
  const { slug } = workspace;
  const place = useMemo(() => ({ slug, project: project.id }), [slug, project.id]);
  const list = useListOf(view);
  const navigate = useNavigate();
  const openNew = useNewWorkItem();
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const setView: ViewProps["onChange"] = (change) => {
    // Rows that a filter hides are not selected.
    setSelected(new Set());
    void navigate({
      to: "/$slug/projects/$project/work-items",
      params: { slug, project: project.identifier },
      search: (search: Record<string, unknown>) => {
        const current = viewOf(parseSearch(search));
        return searchOf({ ...current, ...(typeof change === "function" ? change(current) : change) });
      },
      replace: true,
    });
  };

  const statuses = useQuery(statusesQuery(slug, project.id));
  const labels = useAllLabels(slug);
  const isBoard = view.layout === "board";
  const grouping = isBoard ? "status" : view.group;
  const cycles = useAllCycles(slug, project.id, grouping === "cycle");
  const groups = useQuery({
    ...workItemGroupsQuery(slug, project.id, { ...filtersOf(view), group_by: grouping }),
    // While a filter changes, the old groups stay. Those of another field would have other keys.
    placeholderData: (previous, query) => ((query?.queryKey.at(-1) as { group_by?: string } | undefined)?.group_by === grouping ? previous : undefined),
  });
  const countedAt = useLoadedAt(groups);
  useAccessCheck(groups.error ?? statuses.error ?? labels.error);
  const error = (!groups.data && groups.error) || (!statuses.data && statuses.error);

  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set());
  const select = useCallback((id: string) => setSelected((current) => without(current, id) ?? new Set([...current, id])), []);
  // The rows that each open group shows. Only they can be selected.
  const [shown, setShown] = useState<Readonly<Record<string, WorkItem[]>>>({});
  const show = useCallback((key: string, items: WorkItem[]) => setShown((current) => ({ ...current, [key]: items })), []);

  const toggle = (key: string) => {
    setCollapsed((current) => without(current, key) ?? new Set([...current, key]));
    // Rows that nobody sees are not selected.
    if (!collapsed.has(key)) setSelected((current) => new Set([...current].filter((id) => !shown[key]?.some((item) => item.id === id))));
  };

  const statusList = statuses.data?.items ?? noStatuses;
  const labelsById = useMemo(() => new Map(labels.items.map((label) => [label.id, label])), [labels.items]);
  const now = today(user.timezone);
  const inGroups = Object.values(shown).flat();
  const rows = [...new Map(inGroups.map((item) => [item.id, item])).values()];
  // A changed row stays where it was, until the group that it belongs to now is loaded and has it too.
  const twice = rows.length < inGroups.length;
  const queryClient = useQueryClient();
  useEffect(() => {
    if (twice) void queryClient.invalidateQueries({ queryKey: workItemsKey(slug, project.id) });
  }, [twice, queryClient, slug, project.id]);
  const chosen = rows.filter(({ id }) => selected.has(id));
  const all = Math.min(rows.length, maxSelected);
  const total = groups.data?.total;

  const columns: Column[] = [
    {
      name: "Select",
      heading: (
        <Checkbox
          label="Select all"
          hideLabel
          disabled={rows.length === 0}
          checked={all > 0 && chosen.length === all}
          onChange={(event) => setSelected(new Set(event.target.checked ? rows.slice(0, maxSelected).map(({ id }) => id) : []))}
        />
      ),
      width: 44,
      className: roomFor.select,
    },
    { name: "Priority", heading: <span className="sr-only">Priority</span>, width: 26, className: "@max-[400px]:w-[42px]!" },
    { name: "ID", width: 76 },
    { name: "Status", heading: <span className="sr-only">Status</span>, width: 26 },
    { name: "Title" },
    { name: "Labels", heading: <span>Labels</span>, width: 182, className: roomFor.labels },
    { name: "Due", heading: <span>Due</span>, width: 92, className: roomFor.due },
    { name: "Assignee", heading: <span className="sr-only">Assignee</span>, width: 36 },
    { name: "Actions", heading: <span className="sr-only">Actions</span>, width: 32 },
  ];

  return (
    <>
      <div className="flex min-h-[60px] shrink-0 items-center gap-2.5 border-b border-border px-4 md:px-6">
        <Icon icon={CheckmarkCircle02Icon} size={18} className="text-success" />
        <h1 className="truncate text-[17px] font-semibold tracking-[-0.2px]">Work items</h1>
        {total !== undefined && <Badge>{total}</Badge>}
        <div className="ml-auto flex shrink-0 gap-2.5">
          <DisplayMenu view={view} onChange={setView} />
          <Button icon={Add01Icon} onClick={() => openNew?.()} className="max-lg:hidden">
            New work item
          </Button>
        </div>
      </div>
      <Toolbar slug={slug} project={project.id} statuses={statusList} view={view} onChange={setView} />
      {isBoard && !error ? (
        <Board
          place={place}
          view={view}
          list={list}
          statuses={statusList}
          groups={groups.data?.groups}
          countedAt={countedAt}
          labels={labels.items}
          today={now}
          onAdd={openNew && ((statusId) => openNew({ status_id: statusId }))}
        />
      ) : (
        <div className="@container flex flex-1 flex-col gap-4 p-4 md:p-6">
          {error ? (
            <Alert
              title="Couldn't load work items"
              action={
                <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void Promise.all([groups, statuses].map((query) => query.refetch()))}>
                  Try again
                </Button>
              }
            >
              {error.message}
            </Alert>
          ) : total === 0 ? (
            <div className="flex flex-1 items-center justify-center">
              <EmptyState icon={CheckListIcon} title="No work items yet" description="Work items track everything your team is doing.">
                <div className="flex flex-wrap justify-center gap-2">
                  <Button icon={Add01Icon} onClick={() => openNew?.()}>
                    New work item
                  </Button>
                  {canManageProject(project) && !demo && (
                    <Link to="/$slug/settings/import-export/csv" params={{ slug }} search={{ project: project.identifier }} className={buttonClass({ variant: "outline" })}>
                      Import a CSV
                    </Link>
                  )}
                </div>
              </EmptyState>
            </div>
          ) : (
            <Table label="Work items" columns={columns} minWidth={0} grouped>
              {!groups.data && (
                <tbody>
                  <SkeletonRows count={8} columns={columns.length} />
                </tbody>
              )}
              {groups.data?.groups.map(({ key, name, count }) => {
                const heading = headingOf(view.group, key, name, statusList, cycles.items);
                return (
                  <Group
                    key={`${view.group} ${key}`}
                    pages={workItemsQuery(slug, project.id, { ...filtersOf(view), group_by: view.group, group: key, sort: view.sort, limit: pageSize })}
                    id={key}
                    icon={heading.icon}
                    name={heading.name}
                    count={count}
                    columns={columns.length}
                    open={!collapsed.has(key)}
                    onToggle={toggle}
                    onShow={show}
                    onAdd={openNew && heading.defaults && (() => openNew(heading.defaults))}
                    renderRow={(item) => (
                      <ItemRow
                        key={item.id}
                        place={place}
                        list={list}
                        item={item}
                        statuses={statusList}
                        labels={labelsById}
                        today={now}
                        selected={selected.has(item.id)}
                        selectable={chosen.length < maxSelected || selected.has(item.id)}
                        onSelect={select}
                      />
                    )}
                  />
                );
              })}
              {groups.data?.groups.length === 0 && (
                <tbody>
                  <tr className="border-t border-border">
                    <td colSpan={columns.length} className="px-4 py-8 text-center text-[13px] text-muted-foreground">
                      <p className="mb-3">No work item matches these filters.</p>
                      <Button
                        variant="outline"
                        size="small"
                        onClick={() => setView({ status: [], priority: [], assignee: [], label: [], cycle: [], scope: "", title: "", completed: true })}
                      >
                        Clear filters
                      </Button>
                    </td>
                  </tr>
                </tbody>
              )}
            </Table>
          )}
          {chosen.length > 0 && <BulkBar place={place} statuses={statusList} items={chosen} onClear={() => setSelected(new Set())} />}
        </div>
      )}
    </>
  );
}

/** Returns nothing if the set does not have the key. */
export function without(set: ReadonlySet<string>, key: string): ReadonlySet<string> | undefined {
  return set.has(key) ? new Set([...set].filter((other) => other !== key)) : undefined;
}

/** How a group is shown, and what a new work item in it starts with. Nothing can be added to a group without `defaults`. */
function headingOf(grouping: Grouping, key: string, name: string, statuses: Status[], cycles: Cycle[]): { icon: ReactNode; name: string; defaults?: Change } {
  switch (grouping) {
    case "status": {
      const status = statuses.find(({ id }) => id === key);
      return { icon: <StatusIcon status={status} />, name: status?.name ?? name, defaults: { status_id: key } };
    }
    case "priority":
      return { icon: <PriorityIcon priority={key as Priority} />, name: priorities[key as Priority], defaults: { priority: key as Priority } };
    case "assignee":
      if (key === nobody) return { icon: <Assignee person={undefined} />, name: "Nobody", defaults: {} };
      return { icon: <Avatar id={key} name={name} size={24} />, name, defaults: { assignee: { user_id: key, name } } };
    case "cycle": {
      if (key === noCycle) return { icon: <CycleIcon />, name: "No cycle", defaults: {} };
      const state = cycles.find(({ id }) => id === key)?.state;
      return { icon: <CycleIcon state={state} />, name, ...(state && state !== "completed" && { defaults: { cycle_id: key } }) };
    }
  }
}

/** A change that builds on the view gets the one of the URL: `view` may not be there yet after the change before. */
type ViewProps = { view: View; onChange: (change: Partial<View> | ((current: View) => Partial<View>)) => void };

function DisplayMenu({ view, onChange }: ViewProps) {
  return (
    <Popover
      label="Display"
      align="right"
      width={260}
      triggerClassName={buttonClass({ variant: "outline" })}
      trigger={
        <>
          <Icon icon={PreferenceHorizontalIcon} />
          Display
        </>
      }
    >
      {() => (
        <div className="flex flex-col gap-3 p-1.5">
          {view.layout === "list" && (
            <>
              <SelectField label="Group by" value={view.group} onChange={(event) => onChange({ group: event.target.value as Grouping })}>
                {Object.entries(groupings).map(([value, name]) => (
                  <option key={value} value={value}>
                    {name}
                  </option>
                ))}
              </SelectField>
              <SelectField label="Order by" value={view.sort} onChange={(event) => onChange({ sort: event.target.value as Order })}>
                {Object.entries(orders).map(([value, name]) => (
                  <option key={value} value={value}>
                    {name}
                  </option>
                ))}
              </SelectField>
            </>
          )}
          <Switch labelFirst label="Show completed" checked={view.completed} onChange={(event) => onChange({ completed: event.target.checked })} />
        </div>
      )}
    </Popover>
  );
}

type ToolbarProps = ViewProps & { slug: string; project: string; statuses: Status[] };

const filterLabels: Record<FilterName, string> = { status: "Status", priority: "Priority", assignee: "Assignee", label: "Labels", cycle: "Cycle" };

function Toolbar(props: ToolbarProps) {
  const { view, onChange } = props;
  return (
    // On a phone it scrolls sideways.
    <div className="flex h-14 shrink-0 items-center gap-2 overflow-x-auto border-b border-border px-4 md:px-6">
      <LayoutSwitch value={view.layout} onChange={(layout) => onChange({ layout })} />
      <span className="h-5 w-px shrink-0 bg-border" />
      {(Object.keys(filterLabels) as FilterName[]).map((name) => (
        <Popover
          key={name}
          label={`Filter by ${filterLabels[name].toLowerCase()}${view[name].length > 0 ? `: ${view[name].length} chosen` : ""}`}
          triggerClassName={`flex h-[30px] shrink-0 items-center gap-1.5 rounded-md border border-border px-2.5 text-[13px] font-medium shadow-control hover:bg-accent ${
            view[name].length > 0 ? "bg-muted" : "bg-background"
          }`}
          trigger={
            <>
              <Icon icon={PlusSignCircleIcon} size={14} className="text-muted-foreground" />
              {filterLabels[name]}
              {view[name].length > 0 && <span className="rounded-full bg-primary px-1.5 text-[11px] leading-4 text-primary-foreground">{view[name].length}</span>}
            </>
          }
        >
          {() => <Filter {...props} name={name} />}
        </Popover>
      ))}
      {view.scope && <ScopeFilter {...props} />}
      <TitleFilter view={view} onChange={onChange} />
      {/* A board has its own order. */}
      {view.layout === "list" && (
        <Popover
          label={`Order by: ${orders[view.sort]}`}
          align="right"
          width={200}
          triggerClassName={buttonClass({ variant: "ghost", size: "small" })}
          trigger={
            <>
              <Icon icon={ArrowUpDownIcon} size={14} />
              {orders[view.sort]}
            </>
          }
        >
          {(close) => (
            <OneOf
              choices={Object.entries(orders).map(([value, name]) => ({ value, name, icon: null }))}
              value={view.sort}
              onPick={(sort) => {
                onChange({ sort: sort as Order });
                close();
              }}
            />
          )}
        </Popover>
      )}
    </div>
  );
}

const layoutIcons: Record<Layout, IconSvgElement> = { list: LeftToRightListBulletIcon, board: KanbanIcon };

function LayoutSwitch({ value, onChange }: { value: Layout; onChange: (layout: Layout) => void }) {
  return (
    <fieldset aria-label="View" className="flex shrink-0 gap-0.5 rounded-lg bg-muted p-[3px]">
      {(Object.keys(layouts) as Layout[]).map((layout) => (
        <button
          key={layout}
          type="button"
          aria-pressed={layout === value}
          onClick={() => layout !== value && onChange(layout)}
          className={`flex h-7 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium ${
            layout === value ? "bg-background shadow-control" : "text-muted-foreground hover:text-foreground"
          }`}
        >
          <Icon icon={layoutIcons[layout]} size={14} />
          {layouts[layout]}
        </button>
      ))}
    </fieldset>
  );
}

function Filter({ slug, project, statuses, view, onChange, name }: ToolbarProps & { name: FilterName }) {
  // How many there would be with each choice, next to the other filters.
  const counts = useQuery(workItemGroupsQuery(slug, project, { ...filtersOf({ ...view, [name]: [], ...withoutScope(name) }), group_by: name }));
  const props = {
    values: view[name],
    counts: counts.data && new Map(counts.data.groups.map(({ key, count }) => [key, count])),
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
      {name === "assignee" && <AssigneeFilter slug={slug} project={project} {...props} />}
      {name === "label" && <LabelFilter slug={slug} {...props} />}
      {name === "cycle" && <CycleFilter slug={slug} project={project} {...props} />}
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
const withoutScope = (name: FilterName) => (name === "cycle" ? { scope: "" } : {});

/** Says that only a change of the scope of a cycle is listed. The page of the cycles leads here. */
function ScopeFilter({ slug, project, view, onChange }: ToolbarProps) {
  const cycles = useAllCycles(slug, project);
  const name = (id: string | undefined, otherwise: string) => cycles.items.find((cycle) => cycle.id === id)?.name ?? otherwise;
  const text = view.scope === addedLater ? `Added after ${name(view.cycle[0], "the cycle")} started` : `Carried over from ${name(view.scope, "another cycle")}`;
  return (
    <span className="flex h-[30px] shrink-0 items-center gap-1 rounded-md border border-border bg-muted pr-1 pl-2.5 text-[13px] font-medium">
      {text}
      <button
        type="button"
        aria-label={`Remove the filter: ${text}`}
        onClick={() => onChange({ scope: "" })}
        className="flex size-[22px] items-center justify-center rounded-sm text-muted-foreground hover:bg-accent hover:text-foreground"
      >
        <Icon icon={Cancel01Icon} size={12} />
      </button>
    </span>
  );
}

function TitleFilter({ view, onChange }: ViewProps) {
  const { search, ...field } = useSearch(view.title);
  const apply = useEffectEvent((title: string) => {
    if (title !== view.title) onChange({ title });
  });
  useEffect(() => apply(search), [search]);
  // The filter can also go away with "Clear filters".
  const clear = useEffectEvent(() => {
    if (field.typed.trim() === search) field.setTyped("");
  });
  useEffect(() => {
    if (!view.title) clear();
  }, [view.title]);
  return (
    <SearchField label="Filter by title" placeholder="Filter work items…" search={field} maxLength={maxTitle} className="ml-auto h-8 w-[260px] shrink-0 lg:min-w-[180px] lg:shrink text-[14px]" />
  );
}
