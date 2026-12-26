import { Tick02Icon } from "@hugeicons/core-free-icons";
import { type ReactNode, useState } from "react";
import type { Cycle, Label, Person, Priority, Status } from "../../api/client";
import { useAllCycles, useAllLabels, useProjectPeople } from "../../api/queries";
import { Button } from "../../components/button";
import { ColorDot } from "../../components/color";
import { Alert } from "../../components/feedback";
import { Checkbox } from "../../components/field";
import { Icon } from "../../components/icon";
import { Assignee, CycleIcon, PriorityIcon, StatusIcon } from "./fields";
import { activeCycle, noCycle, nobody, priorities } from "./view";

/** More choices than this get a field to find one. */
const manyChoices = 8;

export type Choice = { value: string; name: string; icon: ReactNode; count?: number | undefined };

type ListProps = {
  choices: Choice[];
  /** Stands instead of the choices while there are none. */
  empty: string;
  /** Offers no field to find one, for choices that are always the same few. */
  searchable?: boolean;
  children: (choice: Choice) => ReactNode;
};

/** The choices of a picker. Every kind of choice looks the same. */
function ChoiceList({ choices, empty, searchable = true, children }: ListProps) {
  const [typed, setTyped] = useState("");
  const found = choices.filter(({ name }) => name.toLowerCase().includes(typed.trim().toLowerCase()));
  return (
    <>
      {searchable && choices.length > manyChoices && (
        <input
          type="search"
          aria-label="Find"
          placeholder="Find…"
          value={typed}
          onChange={(event) => setTyped(event.target.value)}
          className="control mb-1 h-8 w-full px-2.5 text-[13px] outline-none placeholder:text-muted-foreground"
        />
      )}
      <ul className="flex flex-col">
        {found.map((choice) => (
          <li key={choice.value}>{children(choice)}</li>
        ))}
      </ul>
      {found.length === 0 && <p className="px-2 py-1.5 text-[13px] text-muted-foreground">{choices.length === 0 ? empty : "Nothing matches."}</p>}
    </>
  );
}

/** For everything in a popover that can be chosen. */
export const choiceClass = "flex h-8 w-full items-center gap-2 rounded-sm px-2 text-[14px] hover:bg-accent";

type OneOfProps = Pick<ListProps, "choices" | "searchable"> & { value: string | undefined; empty?: string; onPick: (value: string) => void };

export function OneOf({ choices, value, empty = "Loading…", searchable, onPick }: OneOfProps) {
  return (
    <ChoiceList choices={choices} empty={empty} {...(searchable !== undefined && { searchable })}>
      {(choice) => (
        <button type="button" aria-pressed={choice.value === value} onClick={() => onPick(choice.value)} className={`${choiceClass} focus-visible:outline-offset-[-2px]`}>
          {choice.icon}
          <span className="min-w-0 flex-1 truncate text-left">{choice.name}</span>
          {choice.value === value && <Icon icon={Tick02Icon} size={14} />}
        </button>
      )}
    </ChoiceList>
  );
}

function AnyOf({ choices, values, empty = "Loading…", onChange }: { choices: Choice[]; values: string[]; empty?: string; onChange: (values: string[]) => void }) {
  return (
    <ChoiceList choices={choices} empty={empty}>
      {(choice) => (
        <span className={choiceClass}>
          <Checkbox
            className="flex-1"
            label={
              <span className="flex min-w-0 flex-1 items-center gap-2 text-[14px]">
                {choice.icon}
                <span className="truncate">{choice.name}</span>
              </span>
            }
            checked={values.includes(choice.value)}
            onChange={(event) => onChange(event.target.checked ? [...values, choice.value] : values.filter((other) => other !== choice.value))}
          />
          {choice.count !== undefined && <span className="shrink-0 text-[12px] text-muted-foreground">{choice.count}</span>}
        </span>
      )}
    </ChoiceList>
  );
}

/** What the choice among statuses needs to know about each. */
export type ShownStatus = Pick<Status, "id" | "name" | "color" | "category">;

const statusChoices = (statuses: ShownStatus[]): Choice[] => statuses.map((status) => ({ value: status.id, name: status.name, icon: <StatusIcon status={status} /> }));

const priorityChoices: Choice[] = (Object.keys(priorities) as Priority[]).map((value) => ({ value, name: priorities[value], icon: <PriorityIcon priority={value} /> }));

const labelIcon = (label: Label) => <ColorDot color={label.color} size="medium" />;

export const StatusPicker = ({ statuses, value, onPick }: { statuses: ShownStatus[]; value?: string | undefined; onPick: (id: string) => void }) => (
  <OneOf choices={statusChoices(statuses)} value={value} onPick={onPick} />
);

export const PriorityPicker = ({ value, onPick }: { value?: Priority | undefined; onPick: (priority: Priority) => void }) => (
  <OneOf choices={priorityChoices} value={value} onPick={(next) => onPick(next as Priority)} />
);

type Place = { slug: string; project: string };

/** `value` is null for nobody. */
export function AssigneePicker({ slug, project, value, onPick }: Place & { value?: string | null | undefined; onPick: (person: Person | undefined) => void }) {
  const people = useProjectPeople(slug, project);
  if (people.error) return <Alert title="Couldn't load the people">{people.error.message}</Alert>;
  const choices = [
    { value: "", name: "Nobody", icon: <Assignee person={undefined} /> },
    ...people.items.map((person) => ({ value: person.user_id, name: person.name, icon: <Assignee person={person} /> })),
  ];
  return <OneOf choices={choices} value={value === null ? "" : value} onPick={(id) => onPick(people.items.find((person) => person.user_id === id))} />;
}

/** Leaves out labels that were deleted meanwhile: the server refuses them. */
export const existing = (ids: string[], { items, isComplete }: ReturnType<typeof useAllLabels>) => (isComplete ? ids.filter((id) => items.some((label) => label.id === id)) : ids);

/** Labels of the group type replace each other: a work item has only one of them. */
export function LabelPicker({ slug, values, onChange }: { slug: string; values: string[]; onChange: (ids: string[]) => void }) {
  const labels = useAllLabels(slug);
  if (labels.error) return <Alert title="Couldn't load the labels">{labels.error.message}</Alert>;
  const isType = (id: string) => labels.items.find((label) => label.id === id)?.group === "type";
  const chosen = existing(values, labels);
  const change = (next: string[]) => {
    const added = next.find((id) => !chosen.includes(id));
    onChange(added && isType(added) ? next.filter((id) => id === added || !isType(id)) : next);
  };
  return (
    <>
      {(["type", "area"] as const).map((group) => {
        const choices = labels.items.filter((label) => label.group === group).map((label) => ({ value: label.id, name: label.name, icon: labelIcon(label) }));
        return (
          choices.length > 0 && (
            <fieldset key={group} className="mb-1 min-w-0 last:mb-0">
              <legend className="px-2 py-1 text-[12px] font-medium text-muted-foreground">{group === "type" ? "Type" : "Area"}</legend>
              <AnyOf choices={choices} values={chosen} onChange={change} />
            </fieldset>
          )
        );
      })}
      {labels.items.length === 0 && <p className="px-2 py-1.5 text-[13px] text-muted-foreground">{labels.isComplete ? "This workspace has no labels yet." : "Loading…"}</p>}
    </>
  );
}

/** Leaves out completed cycles, because nothing can be added to them. `value` is null for no cycle. */
export function CyclePicker({ slug, project, value, onPick }: Place & { value?: string | null | undefined; onPick: (id: string | undefined) => void }) {
  const cycles = useAllCycles(slug, project);
  if (cycles.error) return <Alert title="Couldn't load the cycles">{cycles.error.message}</Alert>;
  const open = cycles.items.filter((cycle) => cycle.state !== "completed");
  const choices = [{ value: "", name: "No cycle", icon: <CycleIcon /> }, ...open.map(cycleChoice)];
  return (
    <>
      <OneOf choices={choices} value={value === null ? "" : value} onPick={(id) => onPick(id || undefined)} />
      {cycles.isComplete && open.length === 0 && <p className="px-2 py-1.5 text-[13px] text-muted-foreground">This project has no active or upcoming cycle.</p>}
    </>
  );
}

const cycleChoice = ({ id, name, state }: Cycle): Choice => ({ value: id, name, icon: <CycleIcon state={state} /> });

export function DueDatePicker({ value, onPick }: { value: string | undefined; onPick: (date: string | undefined) => void }) {
  const [date, setDate] = useState(value ?? "");
  return (
    <div className="flex flex-col gap-2 p-1">
      <input
        type="date"
        aria-label="Due date"
        min="1970-01-01"
        max="9999-12-31"
        value={date}
        onChange={(event) => setDate(event.target.value)}
        onKeyDown={(event) => {
          if (event.key !== "Enter" || event.ctrlKey || event.metaKey) return;
          event.preventDefault(); // it may stand in the form of a new work item
          if (date) onPick(date);
        }}
        className="control h-9 w-full px-3 text-[14px] outline-none"
      />
      <div className="flex justify-end gap-2">
        {value !== undefined && (
          <Button variant="ghost" size="small" onClick={() => onPick(undefined)}>
            Remove
          </Button>
        )}
        <Button size="small" disabled={!date} onClick={() => onPick(date)}>
          Set date
        </Button>
      </div>
    </div>
  );
}

type FilterProps = { values: string[]; counts: ReadonlyMap<string, number> | undefined; onChange: (values: string[]) => void };

/** Adds how many work items there are to each choice. */
const counted = (choices: Choice[], counts: FilterProps["counts"]) => choices.map((choice) => ({ ...choice, count: counts && (counts.get(choice.value) ?? 0) }));

export const StatusFilter = ({ statuses, counts, ...rest }: FilterProps & { statuses: Status[] }) => (
  <AnyOf choices={counted(statuses.map((status) => ({ value: status.id, name: status.name, icon: <ColorDot color={status.color} size="medium" /> })), counts)} {...rest} />
);

export const PriorityFilter = ({ counts, ...rest }: FilterProps) => <AnyOf choices={counted(priorityChoices, counts)} {...rest} />;

export function AssigneeFilter({ slug, project, counts, ...rest }: FilterProps & Place) {
  const people = useProjectPeople(slug, project);
  if (people.error) return <Alert title="Couldn't load the people">{people.error.message}</Alert>;
  const choices = [
    { value: nobody, name: "Nobody", icon: <Assignee person={undefined} /> },
    ...people.items.map((person) => ({ value: person.user_id, name: person.name, icon: <Assignee person={person} /> })),
  ];
  return <AnyOf choices={counted(choices, counts)} {...rest} />;
}

export function LabelFilter({ slug, counts, ...rest }: FilterProps & { slug: string }) {
  const labels = useAllLabels(slug);
  if (labels.error) return <Alert title="Couldn't load the labels">{labels.error.message}</Alert>;
  const choices = labels.items.map((label) => ({ value: label.id, name: label.name, icon: labelIcon(label) }));
  return <AnyOf choices={counted(choices, counts)} empty={labels.isComplete ? "This workspace has no labels yet." : "Loading…"} {...rest} />;
}

export function CycleFilter({ slug, project, counts, ...rest }: FilterProps & Place) {
  const cycles = useAllCycles(slug, project);
  if (cycles.error) return <Alert title="Couldn't load the cycles">{cycles.error.message}</Alert>;
  const active = cycles.items.filter((cycle) => cycle.state === "active").reduce((sum, { id }) => sum + (counts?.get(id) ?? 0), 0);
  const choices = [{ value: activeCycle, name: "Active cycle", icon: <CycleIcon state="active" /> }, { value: noCycle, name: "No cycle", icon: <CycleIcon /> }, ...cycles.items.map(cycleChoice)];
  return <AnyOf choices={counted(choices, counts && new Map(counts).set(activeCycle, active))} {...rest} />;
}
