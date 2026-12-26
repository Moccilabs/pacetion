import {
  AlertCircleIcon,
  ArrowLeft01Icon,
  ArrowRight02Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  FileSpreadsheetIcon,
  LayoutThreeColumnIcon,
  ListViewIcon,
  Tick02Icon,
  UserMultipleIcon,
} from "@hugeicons/core-free-icons";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type { Import, ImportMapping, Person, Status, User, Workspace } from "../../api/client";
import { statusesQuery, useProjectPeople } from "../../api/queries";
import { initials } from "../../components/avatar";
import { Badge } from "../../components/badge";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { Select } from "../../components/select";
import { count } from "../../time";
import { useAccessCheck } from "../members/table-parts";
import { StatusIcon } from "../work-items/fields";
import { type Decision, type Field, useMapping } from "./use-mapping";
import { FooterNote, Facts, type Fact, panel, Warning, Wizard } from "./wizard";

const fields: Record<Field, string> = {
  "": "Don't import",
  title: "Title",
  description: "Description",
  status: "Status",
  priority: "Priority",
  assignee: "Assignee",
  labels: "Labels",
  due_date: "Due date",
  estimate: "Estimate",
  cycle: "Cycle",
};

type Missing = ImportMapping["missing"][number];

/** What keeps the import from going on, and the column that it is about. */
const reviews: Record<Missing, { field: Field; text: string }> = {
  title: { field: "title", text: "No column holds the title. Every work item needs one." },
  status_value: { field: "status", text: "The column for the status has more than 100 different values. Choose another column, or don't import it." },
  statuses: { field: "status", text: "Some values need a status of the project." },
  people: { field: "assignee", text: "Several people have the same name. Choose who is meant." },
  date_order: { field: "due_date", text: "The due dates can be read in two ways. Choose what comes first." },
};

type ScreenProps = {
  user: User;
  workspace: Workspace;
  current: Import;
  mapping: ImportMapping;
  /** Why somebody is back here. */
  notice: string | undefined;
  onContinue: () => void;
};

export function MapColumnsScreen({ user, workspace, current, mapping, notice, onContinue }: ScreenProps) {
  const { slug } = workspace;
  const { project } = current;
  const { decide, error, isSaving } = useMapping(slug, current.id);
  const statuses = useQuery(statusesQuery(slug, project.id));
  const people = useProjectPeople(slug, project.id);
  useAccessCheck(error ?? statuses.error ?? people.error);
  const has = (field: Field) => mapping.columns.some((column) => column.field === field);
  const matched = mapping.columns.filter(({ field }) => field).length;
  const undecided = mapping.people.filter(({ decided }) => !decided).length;
  // The list ends at 100 names. If all of them need a choice, more of them may follow, and nobody knows yet who is kept as text.
  const kept = undecided === mapping.people.length ? 0 : mapping.people_total - mapping.people_matched - undecided;
  const facts: Fact[] = [
    { name: "Rows in the file", value: current.row_count, icon: ListViewIcon },
    { name: "Columns to import", value: matched, icon: LayoutThreeColumnIcon },
    ...(has("status") ? [{ name: "Statuses", value: mapping.statuses.length, icon: CheckmarkCircle02Icon }] : []),
    ...(has("assignee") ? [{ name: "People", value: mapping.people_total, icon: UserMultipleIcon }] : []),
  ];
  const things = [
    ...mapping.missing.map((what) => reviews[what].text),
    ...(kept > 0 ? [`${kept === 1 ? "1 person has" : `${kept} people have`} no account. Their name is kept as text.`] : []),
  ];
  return (
    <Wizard
      user={user}
      workspace={workspace}
      project={project.name}
      step={2}
      aside={
        <>
          <Facts title="Import summary" facts={facts} />
          {things.length > 0 && (
            <Warning icon={AlertCircleIcon} title={`${count(things.length, "thing")} to review`}>
              <ul className="flex flex-col gap-2.5">
                {things.map((thing) => (
                  <li key={thing}>• {thing}</li>
                ))}
              </ul>
            </Warning>
          )}
        </>
      }
      footer={
        <>
          <Link to="/$slug/settings/import-export/csv" params={{ slug }} search={{ project: project.identifier }} className={buttonClass({ variant: "ghost" })}>
            <Icon icon={ArrowLeft01Icon} />
            Back
          </Link>
          <FooterNote>
            <span className="max-sm:hidden">
              {mapping.missing.length > 0 ? "Something still needs your decision." : "Nothing is imported until you confirm on the next step."}
            </span>
          </FooterNote>
          <Button disabled={mapping.missing.length > 0} loading={isSaving} onClick={onContinue}>
            Continue to preview
          </Button>
        </>
      }
    >
      {notice && <Alert title={notice}>Check the columns, statuses and people below before you go on.</Alert>}
      <div className={`${panel} flex shrink-0 items-center gap-3 px-4 py-3.5`}>
        <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-tile-gray text-on-brand">
          <Icon icon={FileSpreadsheetIcon} size={18} />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <p className="truncate text-[14px] font-semibold">{current.file_name || "CSV file"}</p>
          <p className="text-[12px] text-muted-foreground">{count(current.row_count, "row")} found</p>
        </div>
        <Link to="/$slug/settings/import-export/csv" params={{ slug }} search={{ project: project.identifier }} className={buttonClass({ variant: "ghost", size: "small" })}>
          Change file
        </Link>
      </div>
      <Columns mapping={mapping} matched={matched} onDecide={decide} />
      {mapping.ask_date_order && <Dates mapping={mapping} onDecide={decide} />}
      {mapping.statuses.length > 0 && (
        <MapCard title="Status mapping" description={`Values in the file → statuses in ${project.name}.`}>
          {statuses.error && <CardAlert title="Couldn't load the statuses" error={statuses.error} />}
          <Statuses mapping={mapping} statuses={statuses.data?.items ?? []} onDecide={decide} />
        </MapCard>
      )}
      {mapping.people_total > 0 && (
        <MapCard
          title="People"
          description="Matched by email address or full name."
          action={<span className="shrink-0 text-[12px] text-muted-foreground">{`${mapping.people_matched} of ${mapping.people_total} matched`}</span>}
        >
          {people.error && <CardAlert title="Couldn't load the people" error={people.error} />}
          <People mapping={mapping} people={people.items} onDecide={decide} />
        </MapCard>
      )}
    </Wizard>
  );
}

function MapCard({ title, description, action, children }: { title: string; description: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={title} className={`${panel} shrink-0`}>
      <div className="flex items-center justify-between gap-2.5 px-4 pt-3.5 pb-2.5">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h2 className="text-[15px] font-semibold">{title}</h2>
          <p className="text-[12px] text-muted-foreground">{description}</p>
        </div>
        {action}
      </div>
      {children}
    </section>
  );
}

const CardAlert = ({ title, error }: { title: string; error: Error }) => (
  <div className="px-4 pb-3.5">
    <Alert title={title}>{error.message}</Alert>
  </div>
);

type PartProps = { mapping: ImportMapping; onDecide: (decision: Decision) => void };

/** On a phone the example stands below the name of the column. */
const columnGrid = "grid grid-cols-[minmax(0,1fr)_16px_140px_20px] items-center gap-x-3 px-4 sm:grid-cols-[minmax(0,170fr)_16px_190px_minmax(0,274fr)_20px]";

function Columns({ mapping, matched, onDecide }: PartProps & { matched: number }) {
  const unsettled = new Set(mapping.missing.map((what) => reviews[what].field));
  return (
    <MapCard
      title="Field mapping"
      description="Matched automatically — review anything flagged."
      action={
        <Badge tone={unsettled.size > 0 ? "warning" : "success"} dot>
          {matched} of {mapping.columns.length} matched
        </Badge>
      }
    >
      <div aria-hidden className={`${columnGrid} h-8 border-t border-border bg-sidebar text-[11px] font-semibold tracking-[0.3px] text-muted-foreground`}>
        <span>Column</span>
        <span />
        <span>Pacetion field</span>
        <span className="max-sm:hidden">Sample</span>
        <span />
      </div>
      <ul>
        {mapping.columns.map(({ name, field, sample }, index) => {
          const flagged = field !== "" && unsettled.has(field);
          return (
            <li key={name} className={`${columnGrid} min-h-[46px] border-t border-border py-1.5 ${flagged ? "bg-warning-muted" : ""}`}>
              <span className="min-w-0 font-mono text-[12px] break-words">
                {name}
                <span className="block truncate font-sans text-muted-foreground sm:hidden">{sample}</span>
              </span>
              <Icon icon={ArrowRight02Icon} size={14} className="text-muted-foreground" />
              <Select
                size="small"
                aria-label={`Field for ${name}`}
                value={field}
                className={`w-full ${field ? "" : "text-muted-foreground"}`}
                onChange={(event) => onDecide({ about: "column", index, field: event.target.value as Field })}
              >
                {(Object.keys(fields) as Field[]).map((value) => (
                  <option key={value} value={value}>
                    {fields[value]}
                  </option>
                ))}
              </Select>
              <span className="truncate text-[12px] text-muted-foreground max-sm:hidden">{sample}</span>
              <ColumnState state={flagged ? "flagged" : field ? "matched" : "ignored"} />
            </li>
          );
        })}
      </ul>
    </MapCard>
  );
}

const states = {
  matched: { label: "Is imported", icon: Tick02Icon, look: "bg-success-muted text-success" },
  flagged: { label: "Needs your decision", icon: AlertCircleIcon, look: "text-warning" },
  ignored: { label: "Is not imported", icon: Cancel01Icon, look: "bg-muted text-muted-foreground" },
};

function ColumnState({ state }: { state: keyof typeof states }) {
  const { label, icon, look } = states[state];
  return (
    <span className={`flex size-5 items-center justify-center rounded-full ${look}`}>
      <Icon icon={icon} size={12} />
      <span className="sr-only">{label}</span>
    </span>
  );
}

function Dates({ mapping, onDecide }: PartProps) {
  return (
    <MapCard
      title="Dates"
      description="No date in the file shows whether the day or the month comes first."
      action={
        <Select
          size="small"
          aria-label="What comes first in the dates"
          className="w-[172px] shrink-0"
          value={mapping.date_order}
          onChange={(event) => onDecide({ about: "dates", order: event.target.value as "day_first" | "month_first" })}
        >
          {!mapping.date_order && <option value="">Choose</option>}
          <option value="day_first">Day first (31/12)</option>
          <option value="month_first">Month first (12/31)</option>
        </Select>
      }
    >
      {null}
    </MapCard>
  );
}

function Statuses({ mapping, statuses, onDecide }: PartProps & { statuses: Status[] }) {
  return (
    <ul className="grid gap-x-4 gap-y-2 px-4 pt-1 pb-3.5 lg:grid-cols-2">
      {mapping.statuses.map(({ value, rows, status_id: statusId }) => (
        <li key={value} className={`flex items-center gap-2.5 rounded-md border px-2.5 py-2 ${statusId ? "border-border" : "border-warning-border bg-warning-muted"}`}>
          <div className="flex min-w-0 flex-1 flex-col gap-px">
            <span className="truncate text-[13px] font-medium" title={value}>
              {value}
            </span>
            <span className="text-[11px] text-muted-foreground">{count(rows, "row")}</span>
          </div>
          <Icon icon={ArrowRight02Icon} size={14} className="text-muted-foreground" />
          <Select
            size="tiny"
            aria-label={`Status for ${value}`}
            className="w-[140px] shrink-0"
            icon={statusId && <StatusIcon status={statuses.find(({ id }) => id === statusId)} />}
            value={statusId ?? ""}
            onChange={(event) => onDecide({ about: "status", value, statusId: event.target.value })}
          >
            {!statusId && <option value="">Choose</option>}
            {statuses.map(({ id, name }) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </Select>
        </li>
      ))}
    </ul>
  );
}

function People({ mapping, people, onDecide }: PartProps & { people: Person[] }) {
  const hidden = mapping.people_total - mapping.people_matched - mapping.people.filter(({ person }) => !person).length;
  if (mapping.people.length === 0) return <p className="border-t border-border px-4 py-3.5 text-[13px] text-muted-foreground">Everyone in the file has an account.</p>;
  return (
    <ul>
      {mapping.people.map(({ value, rows, decided, person, candidates }) => {
        // Several people can have the same name, so the address says who is who.
        const likely = candidates.map(({ user_id, name, email }) => ({ user_id, name: `${name} (${email})` }));
        const others = people.filter(({ user_id }) => !candidates.some((candidate) => candidate.user_id === user_id));
        const known = [...likely, ...others];
        return (
          <li key={value} className={`flex flex-wrap items-center gap-3 border-t border-border px-4 py-3 ${decided ? "" : "bg-warning-muted"}`}>
            <span aria-hidden className="flex size-[26px] shrink-0 items-center justify-center rounded-full bg-muted text-[9px] font-semibold text-muted-foreground">
              {initials(value)}
            </span>
            <div className="flex min-w-0 flex-1 basis-14 flex-col gap-0.5">
              <span className="text-[13px] font-medium break-words">{value}</span>
              <span className="text-[12px] text-muted-foreground">{count(rows, "row")}</span>
            </div>
            <Select
              size="small"
              aria-label={`Person for ${value}`}
              className="w-[202px] shrink-0 max-sm:text-[12px]! sm:w-[216px]"
              value={!decided ? "" : (person?.user_id ?? asText)}
              onChange={({ target }) => onDecide({ about: "person", value, person: people.find(({ user_id }) => user_id === target.value) ?? candidates.find(({ user_id }) => user_id === target.value) })}
            >
              {!decided && <option value="">Choose who it is</option>}
              <option value={asText}>{candidates.length > 0 ? "Keep as text" : "Keep as text (no account)"}</option>
              {/* Until the list of people has loaded. */}
              {person && !known.some(({ user_id }) => user_id === person.user_id) && <option value={person.user_id}>{person.name}</option>}
              {known.map(({ user_id, name }) => (
                <option key={user_id} value={user_id}>
                  {name}
                </option>
              ))}
            </Select>
          </li>
        );
      })}
      {hidden > 0 && <li className="border-t border-border px-4 py-3 text-[12px] text-muted-foreground">And {hidden} more without a match. Those that need a choice come first.</li>}
    </ul>
  );
}

const asText = "text";
