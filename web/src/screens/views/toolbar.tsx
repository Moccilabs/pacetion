import { ArrowUpDownIcon, Cancel01Icon, FilterHorizontalIcon, Layers01Icon } from "@hugeicons/core-free-icons";
import { type FormEvent, type ReactNode, useEffect, useRef, useState } from "react";
import type { MissingFilter, Priority, Status, User } from "../../api/client";
import { useAllCycles, useAllLabels, useProjectPeople } from "../../api/queries";
import { Button } from "../../components/button";
import { Icon } from "../../components/icon";
import { Popover } from "../../components/popover";
import { Switch } from "../../components/switch";
import { Filter, filterLabels, type OnChange, useScopeText, withoutScope } from "../work-items/filters";
import { choiceClass, OneOf } from "../work-items/pickers";
import { activeCycle, dueDates, type FilterName, filterNames, groupings, maxTitle, me, noCycle, nobody, priorities } from "../work-items/view";
import { ColumnsMenu } from "./columns-menu";
import { type Direction, type Sheet, type Sort, sorts, usualOrder } from "./settings";

type ToolbarProps = {
  user: User;
  slug: string;
  project: string;
  statuses: Status[];
  sheet: Sheet;
  /** The values of filters that stand for nothing any more, or for nothing that the user may know about. */
  missing: MissingFilter[];
  onChange: OnChange<Sheet>;
};

/** What the filters say, one after the other. "Status is", "Due is" … */
const verbs: Record<FilterName, string> = { status: "Status is", priority: "Priority is", assignee: "Assignee is", label: "Label is", cycle: "Cycle is", due: "Due is" };

/** What stands in place of the name. Nobody learns who the person is. */
const gone: Record<FilterName, string> = { status: "Deleted status", assignee: "Unavailable person", label: "Deleted label", cycle: "Deleted cycle", priority: "", due: "" };

/** Takes one value out of a filter. */
export const without = (name: FilterName, value: string) => (current: Sheet): Partial<Sheet> => ({ [name]: current[name].filter((other) => other !== value), ...withoutScope(name) });

const buttonLook = "flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-[12px] font-medium hover:bg-accent";

export function Toolbar(props: ToolbarProps) {
  const { slug, project, statuses, sheet, missing, onChange } = props;
  const nameOf = useNames(slug, project, statuses);
  const isMissing = (filter: MissingFilter["filter"], value: string) => missing.some((other) => other.filter === filter && other.value === value);
  const scope = useScopeText({ slug, project, view: sheet });
  return (
    // On a phone it scrolls sideways.
    <div className="flex h-12 shrink-0 items-center gap-2 overflow-x-auto border-b border-border px-4">
      {filterNames.map((name) => {
        const values = sheet[name];
        const lost = name === "priority" || name === "due" ? [] : values.filter((value) => isMissing(name, value));
        const known = values.filter((value) => !lost.includes(value));
        const names = known.map((value) => nameOf(name, value) ?? "…");
        const text = names.length > 2 ? `${names.slice(0, 2).join(", ")} +${names.length - 2}` : names.join(", ");
        return [
          known.length > 0 && (
            <Chip key={name} about={verbs[name]} text={names.join(", ")} onRemove={() => onChange((current) => ({ [name]: current[name].filter((value) => lost.includes(value)), ...withoutScope(name) }))}>
              <Popover label={`${verbs[name]}: ${names.join(", ")}`} triggerClassName="flex h-full max-w-60 items-center pl-2 font-medium focus-visible:outline-offset-[-2px]" trigger={<span className="truncate">{text}</span>}>
                {() => <SheetFilter {...props} name={name} />}
              </Popover>
            </Chip>
          ),
          ...lost.map((value) => (
            <Chip key={`${name} ${value}`} about={verbs[name]} text={gone[name]} onRemove={() => onChange(without(name, value))}>
              <span className={`pl-2 ${name === "assignee" ? "text-muted-foreground" : "font-medium text-destructive"}`}>{gone[name]}</span>
            </Chip>
          )),
        ];
      })}
      {sheet.scope && (
        <Chip about="Scope is" text={scope} onRemove={() => onChange({ scope: "" })}>
          <span className={`pl-2 font-medium ${isMissing("scope", sheet.scope) ? "text-destructive" : ""}`}>{isMissing("scope", sheet.scope) ? gone.cycle : scope}</span>
        </Chip>
      )}
      {sheet.title && (
        <Chip about="Title has" text={sheet.title} onRemove={() => onChange({ title: "" })}>
          <span className="max-w-60 truncate pl-2 font-medium">{sheet.title}</span>
        </Chip>
      )}
      {!sheet.completed && (
        <Chip about="Status is not" text="Completed" onRemove={() => onChange({ completed: true })}>
          <span className="pl-2 font-medium">Completed</span>
        </Chip>
      )}
      <Popover
        label="Filter"
        triggerClassName={`${buttonLook} font-normal! text-muted-foreground`}
        trigger={
          <>
            <Icon icon={FilterHorizontalIcon} size={14} />
            Filter
          </>
        }
      >
        {(close) => <FilterMenu {...props} close={close} />}
      </Popover>
      <div className="ml-auto flex shrink-0 items-center gap-1">
        <GroupMenu sheet={sheet} onChange={onChange} />
        <SortMenu sheet={sheet} onChange={onChange} />
        <ColumnsMenu className={buttonLook} shown={sheet.columns} onChange={onChange} />
      </div>
    </div>
  );
}

/** Finds the name of the value of a filter. It is undefined until it is known. */
function useNames(slug: string, project: string, statuses: Status[]) {
  const people = useProjectPeople(slug, project);
  const labels = useAllLabels(slug);
  const cycles = useAllCycles(slug, project);
  return (filter: FilterName, value: string): string | undefined => {
    switch (filter) {
      case "status":
        return statuses.find(({ id }) => id === value)?.name;
      case "priority":
        return priorities[value as Priority];
      case "assignee":
        if (value === me) return "Me";
        return value === nobody ? "Nobody" : people.items.find((person) => person.user_id === value)?.name;
      case "label":
        return labels.items.find(({ id }) => id === value)?.name;
      case "cycle":
        if (value === activeCycle) return "Active cycle";
        return value === noCycle ? "No cycle" : cycles.items.find(({ id }) => id === value)?.name;
      case "due":
        return dueDates[value as keyof typeof dueDates];
    }
  };
}

/** One filter. `about` and `text` name it for the button that removes it. */
function Chip({ about, text, onRemove, children }: { about: string; text: string; onRemove: () => void; children: ReactNode }) {
  return (
    <span className="flex h-7 shrink-0 items-center overflow-hidden rounded-md border border-border text-[12px] whitespace-nowrap">
      <span className="flex h-full items-center border-r border-border bg-muted px-2 text-muted-foreground">{about}</span>
      {children}
      <button
        type="button"
        aria-label={`Remove the filter: ${about} ${text}`}
        onClick={onRemove}
        className="flex h-full w-[26px] items-center justify-center text-muted-foreground hover:text-foreground focus-visible:outline-offset-[-2px]"
      >
        <Icon icon={Cancel01Icon} size={12} />
      </button>
    </span>
  );
}

const SheetFilter = ({ user, slug, project, statuses, sheet, onChange, name }: ToolbarProps & { name: FilterName }) => (
  // Two quick clicks both count: the filter only says what it changes in the sheet of the moment.
  <Filter slug={slug} project={project} statuses={statuses} view={sheet} me={user} onChange={(change) => onChange((current) => (typeof change === "function" ? change(current) : change))} name={name} />
);

/** First what to filter by, then the choices. */
function FilterMenu({ close, ...props }: ToolbarProps & { close: () => void }) {
  const { sheet, onChange } = props;
  const [name, setName] = useState<FilterName | "title">();
  const content = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (name) content.current?.querySelector<HTMLElement>("input, button")?.focus();
  }, [name]);
  if (name) {
    return (
      <div ref={content}>
        {name === "title" ? (
          <TitleFilter
            value={sheet.title}
            onApply={(title) => {
              onChange({ title });
              close();
            }}
          />
        ) : (
          <SheetFilter {...props} name={name} />
        )}
      </div>
    );
  }
  const choice = (value: FilterName | "title", label: string) => (
    <li key={value}>
      <button type="button" onClick={() => setName(value)} className={`${choiceClass} text-[13px]! focus-visible:outline-offset-[-2px]`}>
        {label}
      </button>
    </li>
  );
  return (
    <>
      <ul>
        {filterNames.map((filter) => choice(filter, filterLabels[filter]))}
        {choice("title", "Title")}
      </ul>
      <hr className="-mx-1.5 my-1 border-border" />
      <div className="px-2 py-1.5">
        <Switch labelFirst label="Show completed" checked={sheet.completed} onChange={(event) => onChange({ completed: event.target.checked })} />
      </div>
    </>
  );
}

function TitleFilter({ value, onApply }: { value: string; onApply: (title: string) => void }) {
  const [typed, setTyped] = useState(value);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    onApply(typed.trim());
  };
  return (
    <form noValidate onSubmit={submit} className="flex flex-col gap-2 p-1">
      <input
        type="text"
        aria-label="Title has"
        placeholder="Part of the title"
        autoComplete="off"
        maxLength={maxTitle}
        value={typed}
        onChange={(event) => setTyped(event.target.value)}
        className="control h-9 w-full px-3 text-[14px] outline-none placeholder:text-muted-foreground"
      />
      <Button type="submit" size="small" className="self-end">
        Apply
      </Button>
    </form>
  );
}

type MenuProps = { sheet: Sheet; onChange: OnChange<Sheet> };

const choicesOf = (names: Record<string, string>) => Object.entries(names).map(([value, name]) => ({ value, name, icon: null }));

const groups = { none: "None", ...groupings };

const GroupMenu = ({ sheet, onChange }: MenuProps) => (
  <Popover
    label={`Group: ${groups[sheet.group]}`}
    align="right"
    width={200}
    triggerClassName={buttonLook}
    trigger={
      <>
        <Icon icon={Layers01Icon} size={14} className="text-muted-foreground" />
        {`Group: ${groups[sheet.group]}`}
      </>
    }
  >
    {(close) => (
      <OneOf
        choices={choicesOf(groups)}
        value={sheet.group}
        onPick={(group) => {
          onChange({ group: group as Sheet["group"] });
          close();
        }}
      />
    )}
  </Popover>
);

const directions: Record<Direction, string> = { asc: "Ascending", desc: "Descending" };

const SortMenu = ({ sheet, onChange }: MenuProps) => (
  <Popover
    label={`Sort by: ${sorts[sheet.sort]}, ${directions[sheet.order].toLowerCase()}`}
    align="right"
    width={200}
    triggerClassName={buttonLook}
    trigger={
      <>
        <Icon icon={ArrowUpDownIcon} size={14} className="text-muted-foreground" />
        {sorts[sheet.sort]}
      </>
    }
  >
    {() => (
      <>
        <OneOf
          searchable={false}
          choices={choicesOf(sorts)}
          value={sheet.sort}
          onPick={(sort) => onChange({ sort: sort as Sort, order: usualOrder(sort as Sort) })}
        />
        <hr className="-mx-1.5 my-1 border-border" />
        <OneOf choices={choicesOf(directions)} value={sheet.order} onPick={(order) => onChange({ order: order as Direction })} />
      </>
    )}
  </Popover>
);
