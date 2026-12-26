import { Cancel01Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { memo, type ReactNode, useCallback, useMemo, useState } from "react";
import type { Label, Status, User, Workspace, YourWorkItem } from "../../api/client";
import { statusesQuery, useAllLabels, yourWorkGroupsQuery, yourWorkQuery } from "../../api/queries";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Checkbox } from "../../components/field";
import { Icon } from "../../components/icon";
import { type Column, Table } from "../../components/table";
import { useAccessCheck } from "../members/table-parts";
import { BulkBar } from "../work-items/bulk-bar";
import { roomFor } from "../work-items/fields";
import { Group, pageSize, SkeletonRows, useIsWide } from "../work-items/group";
import { ItemRow } from "../work-items/item-row";
import { maxSelected, without } from "../work-items/list";
import { today } from "../work-items/view";
import { categories, dues, filtersOf, type ListSearch, type ListTab, withins } from "./view";

type WorkListProps = { user: User; workspace: Workspace; list: ListTab; search: ListSearch; onChange: (search: ListSearch) => void };

/** Work items of all projects by when they are due. Every field can be changed as in the list of a project. */
export function WorkList({ user, workspace, list, search, onChange }: WorkListProps) {
  const { slug } = workspace;
  const filters = filtersOf(list, search);
  const groups = useQuery({ ...yourWorkGroupsQuery(slug, filters), placeholderData: keepPreviousData });
  const labels = useAllLabels(slug);
  useAccessCheck(groups.error ?? labels.error);
  const labelsById = useMemo(() => new Map(labels.items.map((label) => [label.id, label])), [labels.items]);
  const now = today(user.timezone);
  const isPhone = !useIsWide();

  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set());
  const select = useCallback((id: string) => setSelected((current) => without(current, id) ?? new Set([...current, id])), [setSelected]);
  // The rows that each open group shows. Only they can be selected.
  const [shown, setShown] = useState<Readonly<Record<string, YourWorkItem[]>>>({});
  const show = useCallback((key: string, items: YourWorkItem[]) => setShown((current) => ({ ...current, [key]: items })), []);
  const toggle = (key: string) => {
    setCollapsed((current) => without(current, key) ?? new Set([...current, key]));
    // Rows that nobody sees are not selected.
    if (!collapsed.has(key)) setSelected((current) => new Set([...current].filter((id) => !shown[key]?.some((item) => item.id === id))));
  };
  const change = (next: ListSearch) => {
    setSelected(new Set());
    onChange(next);
  };

  const rows = [...new Map(Object.values(shown).flatMap((items) => items.map((item) => [item.id, item] as const))).values()];
  const chosen = rows.filter(({ id }) => selected.has(id));
  const all = Math.min(rows.length, maxSelected);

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
      // The other headings are for screen readers only where rows are stacked, so it needs its own space.
      className: `${roomFor.select} @max-[560px]:py-2.5`,
    },
    { name: "Priority", heading: <span className="sr-only">Priority</span>, width: 26, className: roomFor.stacked },
    { name: "ID", width: 76, className: roomFor.stacked },
    { name: "Status", heading: <span className="sr-only">Status</span>, width: 26, className: "@max-[560px]:w-[42px]!" },
    { name: "Title" },
    { name: "Labels", heading: <span>Labels</span>, width: 182, className: roomFor.labels },
    { name: "Due", heading: <span>Due</span>, width: 92, className: roomFor.due },
    { name: "Assignee", heading: <span className="sr-only">Assignee</span>, width: 36 },
    { name: "Actions", heading: <span className="sr-only">Actions</span>, width: 32 },
  ];

  // The URL also names the tab.
  const isFiltered = ["within", "due", "category", "completed"].some((name) => name in search);
  const { data, error } = groups;
  return (
    <div className="@container flex flex-1 flex-col">
      {isPhone && list === "assigned" && !isFiltered && <Glance slug={slug} />}
      {isFiltered && <Filters list={list} search={search} onChange={change} />}
      {!data && error ? (
        <div className="p-4 md:p-6">
          <Alert
            title="Couldn't load your work"
            action={
              <Button variant="outline" size="small" icon={ReloadIcon} loading={groups.isFetching} onClick={() => void groups.refetch()}>
                Try again
              </Button>
            }
          >
            {error.message}
          </Alert>
        </div>
      ) : data?.total === 0 ? (
        <Nothing list={list} slug={slug} onClear={isFiltered ? () => change({}) : undefined} />
      ) : (
        <Table label={`Your work: ${list}`} columns={columns} minWidth={0} flush grouped>
          {!data && (
            <tbody>
              <SkeletonRows count={8} columns={columns.length} />
            </tbody>
          )}
          {data?.groups.map(({ due, count }) => (
            <Group
              key={due}
              pages={yourWorkQuery(slug, { ...filters, due }, pageSize)}
              id={due}
              name={dues[due]}
              count={count}
              columns={columns.length}
              open={!collapsed.has(due)}
              onToggle={toggle}
              onShow={show}
              renderRow={(item) => (
                <Row
                  key={item.id}
                  slug={slug}
                  item={item}
                  labels={labelsById}
                  today={now}
                  selected={selected.has(item.id)}
                  selectable={chosen.length < maxSelected || selected.has(item.id)}
                  onSelect={select}
                />
              )}
            />
          ))}
        </Table>
      )}
      {chosen.length > 0 && (
        <div className="sticky bottom-0 mt-auto p-4">
          <Selection slug={slug} items={chosen} onClear={() => setSelected(new Set())} />
        </div>
      )}
    </div>
  );
}

type RowProps = {
  slug: string;
  item: YourWorkItem;
  labels: ReadonlyMap<string, Label>;
  today: string;
  selected: boolean;
  selectable: boolean;
  onSelect: (id: string) => void;
};

/** A row knows its own project, whose statuses and people it offers. */
const Row = memo(function Row({ slug, item, ...row }: RowProps) {
  const { project, status } = item;
  const place = useMemo(() => ({ slug, project: project.id }), [slug, project.id]);
  // The one that it has is enough for its icon, until the others are there.
  const statuses = useStatuses(slug, project.id) ?? [status];
  return <ItemRow place={place} list={usual} item={item} statuses={statuses} {...row} stacked />;
});

/** The page of a work item shows the ones before and after it in its project. */
const usual = {};

const useStatuses = (slug: string, project: string): Status[] | undefined => useQuery({ ...statusesQuery(slug, project), staleTime: 60_000 }).data?.items;

function Selection({ slug, items, onClear }: { slug: string; items: YourWorkItem[]; onClear: () => void }) {
  const projects = new Set(items.map(({ project }) => project.id));
  const [project] = projects;
  return projects.size === 1 ? <OfProject slug={slug} project={project!} items={items} onClear={onClear} /> : <BulkBar place={{ slug }} statuses={[]} items={items} onClear={onClear} />;
}

function OfProject({ slug, project, items, onClear }: { slug: string; project: string; items: YourWorkItem[]; onClear: () => void }) {
  return <BulkBar place={{ slug, project }} statuses={useStatuses(slug, project) ?? []} items={items} onClear={onClear} />;
}

/** On a phone, the most important numbers stand above the list. */
function Glance({ slug }: { slug: string }) {
  const open = useQuery(yourWorkGroupsQuery(slug, filtersOf("assigned", {}))).data;
  const fresh = useQuery(yourWorkGroupsQuery(slug, filtersOf("assigned", { within: "this_week" }))).data;
  if (!open || !fresh || open.total === 0) return null;
  const due = (name: keyof typeof dues) => open.groups.find((group) => group.due === name)?.count ?? 0;
  return (
    <dl className="flex gap-4 px-4 py-5">
      <Figure name="Assigned" value={open.total} note={`${fresh.total} new this week`} />
      <Figure name="Due this week" value={due("today") + due("this_week")} note={`${due("today")} due today`} />
    </dl>
  );
}

function Figure({ name, value, note }: { name: string; value: number; note: string }) {
  return (
    <div className="flex flex-1 flex-col gap-1">
      <dt className="flex items-center gap-2 text-[13px] text-muted-foreground">
        <span className="size-2 rounded-full bg-success" />
        {name}
      </dt>
      <dd className="flex items-baseline gap-2">
        <span className="text-[24px] leading-[29px] font-semibold tracking-[-0.6px]">{value}</span>
        <span className="text-[13px] text-muted-foreground">{note}</span>
      </dd>
    </div>
  );
}

const verbs: Record<ListTab, string> = { assigned: "Assigned", created: "Created", subscribed: "Followed since" };

/** What the list leaves out, or shows besides. Each part can be taken away. */
function Filters({ list, search, onChange }: { list: ListTab; search: ListSearch; onChange: (search: ListSearch) => void }) {
  const { within, due, category, completed, ...rest } = search;
  const chips: { name: string; without: ListSearch }[] = [];
  const others = { ...rest, ...(within && { within }), ...(due && { due }), ...(category && { category }), ...(completed && { completed }) };
  const leave = (key: keyof ListSearch) => {
    const { [key]: _, ...left } = others;
    return left;
  };
  if (within) chips.push({ name: `${verbs[list]} ${withins[within]}`, without: leave("within") });
  if (due) chips.push({ name: due === "today" ? "Due today" : dues[due], without: leave("due") });
  if (category) chips.push({ name: categories[category], without: leave("category") });
  if (completed && !due && !category) chips.push({ name: "With completed ones", without: leave("completed") });
  return (
    <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-2.5">
      <ul aria-label="Filters" className="contents">
        {chips.map(({ name, without: left }) => (
          <li key={name} className="flex h-7 items-center rounded-md border border-border bg-background pl-2.5 text-[12px] font-medium">
            {name}
            <button type="button" aria-label={`Remove the filter: ${name}`} onClick={() => onChange(left)} className="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:text-foreground">
              <Icon icon={Cancel01Icon} size={12} />
            </button>
          </li>
        ))}
      </ul>
      <Button variant="ghost" size="tiny" onClick={() => onChange({})}>
        Clear filters
      </Button>
    </div>
  );
}

const empty: Record<ListTab, { title: string; text: string }> = {
  assigned: { title: "Nothing is assigned to you", text: "Work items from all your projects appear here as soon as someone assigns them to you." },
  created: { title: "You have no open work items of your own", text: "Work items that you create in any project appear here until they are completed." },
  subscribed: { title: "You follow nothing that is open", text: "Work items that you create, get, comment on or follow appear here until they are completed." },
};

function Nothing({ list, slug, onClear }: { list: ListTab; slug: string; onClear: (() => void) | undefined }): ReactNode {
  const { title, text } = onClear ? { title: "No work item matches these filters", text: "Without them there may be more." } : empty[list];
  return (
    <div className="p-4 md:p-6">
      <div className="flex flex-col items-center gap-2 rounded-lg border border-border px-6 py-[72px] text-center">
        <h2 className="text-[16px] font-semibold">{title}</h2>
        <p className="text-[14px] text-muted-foreground">{text}</p>
        <div className="mt-2">
          {onClear ? (
            <Button variant="outline" size="small" onClick={onClear}>
              Clear filters
            </Button>
          ) : (
            <Link to="/$slug/projects" params={{ slug }} className={buttonClass({ variant: "outline", size: "small" })}>
              Browse projects
            </Link>
          )}
        </div>
      </div>
    </div>
  );
}
