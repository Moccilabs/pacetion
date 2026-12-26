import { Add01Icon, Calendar03Icon, Cancel01Icon, Clock01Icon, HourglassIcon, Tag01Icon } from "@hugeicons/core-free-icons";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, type ReactNode, useState } from "react";
import { api, ApiError, type Status, type User, type WorkItem, type WorkItemRef } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { useAllCycles, useAllLabels, useWorkItemLinks, workItemKey } from "../../api/queries";
import { Avatar } from "../../components/avatar";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { Popover } from "../../components/popover";
import { useToast } from "../../components/toast";
import { count } from "../../time";
import type { Change } from "../work-items/changes";
import { Assignee, CycleIcon, LabelPills, NoAccount, PriorityIcon, refStatus, StatusIcon } from "../work-items/fields";
import { AssigneePicker, CyclePicker, DueDatePicker, LabelPicker, PriorityPicker, StatusPicker } from "../work-items/pickers";
import { dayOf, fullDate, priorities, today } from "../work-items/view";
import { ItemLink } from "./item-link";
import { ItemSearch } from "./item-search";

type Props = {
  user: User;
  place: { slug: string; project: string };
  item: WorkItem;
  statuses: Status[];
  readOnly: boolean;
  onSet: (change: Change) => void;
};

/** Everything about a work item that is no text, next to it or below. */
export function Properties({ user, place, item, statuses, readOnly, onSet }: Props) {
  const labels = useAllLabels(place.slug);
  const itsLabels = item.label_ids.flatMap((id) => labels.items.find((label) => label.id === id) ?? []);
  const status = statuses.find(({ id }) => id === item.status_id);
  const cycles = useAllCycles(place.slug, place.project, item.cycle_id !== undefined);
  const cycle = cycles.items.find(({ id }) => id === item.cycle_id);
  const isOverdue = item.due_date !== undefined && status?.category !== "done" && item.due_date < today(user.timezone);
  const none = <span className="font-normal text-muted-foreground">None</span>;
  return (
    <>
      <Heading>Properties</Heading>
      <Property
        name="Status"
        value={status?.name ?? ""}
        shown={
          <>
            <StatusIcon status={status} />
            <span className="truncate">{status?.name}</span>
          </>
        }
        readOnly={readOnly}
      >
        {(close) => <StatusPicker statuses={statuses} value={item.status_id} onPick={(id) => (close(), id !== item.status_id && onSet({ status_id: id }))} />}
      </Property>
      <Property
        name="Priority"
        value={priorities[item.priority]}
        shown={
          <>
            <span className="flex w-3.5 justify-center">
              <PriorityIcon priority={item.priority} />
            </span>
            {priorities[item.priority]}
          </>
        }
        readOnly={readOnly}
      >
        {(close) => <PriorityPicker value={item.priority} onPick={(priority) => (close(), priority !== item.priority && onSet({ priority }))} />}
      </Property>
      <Property
        name="Assignee"
        value={item.assignee?.name ?? (item.assignee_text ? `${item.assignee_text} (no account)` : "nobody")}
        shown={
          <>
            <Assignee person={item.assignee} text={item.assignee_text} size={22} />
            {item.assignee ? (
              <span className="truncate">{item.assignee.name}</span>
            ) : item.assignee_text ? (
              <span className="truncate">
                {item.assignee_text} <span className="font-normal text-muted-foreground">(no account)</span>
              </span>
            ) : (
              <span className="font-normal text-muted-foreground">Nobody</span>
            )}
          </>
        }
        readOnly={readOnly}
      >
        {(close) => (
          <>
            <NoAccount name={item.assignee_text} />
            <AssigneePicker {...place} value={item.assignee?.user_id ?? (item.assignee_text ? undefined : null)} onPick={(assignee) => (close(), onSet({ assignee }))} />
          </>
        )}
      </Property>
      <Property
        name="Labels"
        value={itsLabels.map(({ name }) => name).join(", ") || "none"}
        shown={
          itsLabels.length > 0 ? (
            <LabelPills labels={itsLabels} />
          ) : (
            <>
              <Icon icon={Tag01Icon} size={14} className="text-muted-foreground" />
              {none}
            </>
          )
        }
        readOnly={readOnly}
      >
        {() => <LabelPicker slug={place.slug} values={item.label_ids} onChange={(ids) => onSet({ label_ids: ids })} />}
      </Property>
      <Property
        name="Due date"
        value={item.due_date ? fullDate(item.due_date) : "none"}
        shown={
          <>
            <Icon icon={Calendar03Icon} size={14} className="text-muted-foreground" />
            {item.due_date ? <span className={isOverdue ? "text-destructive" : ""}>{fullDate(item.due_date)}</span> : none}
          </>
        }
        readOnly={readOnly}
      >
        {(close) => <DueDatePicker value={item.due_date} onPick={(date) => (close(), onSet({ due_date: date }))} />}
      </Property>
      <Property
        name="Estimate"
        value={item.estimate === undefined ? "none" : count(item.estimate, "point")}
        shown={
          <>
            <Icon icon={HourglassIcon} size={14} className="text-muted-foreground" />
            {item.estimate === undefined ? none : count(item.estimate, "point")}
          </>
        }
        readOnly={readOnly}
      >
        {(close) => <EstimatePicker value={item.estimate} onPick={(estimate) => (close(), onSet({ estimate }))} />}
      </Property>
      <Property
        name="Cycle"
        value={item.cycle_id === undefined ? "none" : (cycle?.name ?? "loading")}
        shown={
          <>
            <CycleIcon state={cycle?.state} />
            {item.cycle_id === undefined ? none : <span className="truncate">{cycle?.name}</span>}
          </>
        }
        readOnly={readOnly}
      >
        {(close) => <CyclePicker {...place} value={item.cycle_id ?? null} onPick={(id) => (close(), id !== item.cycle_id && onSet({ cycle_id: id }))} />}
      </Property>
      <hr className="my-2.5 border-border" />
      <Row name="Created by">
        <span className={value}>
          <Avatar id={item.created_by?.user_id ?? ""} name={item.created_by?.name ?? "?"} size={22} />
          <span className="truncate">{item.created_by?.name ?? "Someone"}</span>
        </span>
      </Row>
      <Row name="Created">
        <span className={`${value} font-normal! text-muted-foreground`}>
          <Icon icon={Clock01Icon} size={14} />
          {fullDate(dayOf(item.created_at, user.timezone))}
        </span>
      </Row>
      <LinkedItems slug={place.slug} item={item} readOnly={readOnly} />
    </>
  );
}

const Heading = ({ children }: { children: string }) => <h2 className="flex h-8 items-center text-[12px] font-semibold tracking-[0.4px] text-muted-foreground uppercase">{children}</h2>;

const value = "flex min-h-[30px] max-w-full min-w-0 items-center gap-2 rounded-md px-2 text-left text-[13px] font-medium";

const Row = ({ name, children }: { name: string; children: ReactNode }) => (
  <div className="flex min-h-[34px] items-center gap-3">
    <span className="w-24 shrink-0 text-[13px] text-muted-foreground">{name}</span>
    {/* The padding of a value may stand in the one of the pane, so that the value has the whole width. */}
    <div className="-mr-2 flex min-w-0 flex-1">{children}</div>
  </div>
);

type PropertyProps = {
  name: string;
  /** The value in words. */
  value: string;
  shown: ReactNode;
  readOnly: boolean;
  /** Chooses another value. */
  children: (close: () => void) => ReactNode;
};

const Property = ({ name, value: words, shown, readOnly, children }: PropertyProps) => (
  <Row name={name}>
    {readOnly ? (
      <span className={value}>{shown}</span>
    ) : (
      <Popover label={`${name}: ${words}`} triggerClassName={`${value} hover:bg-accent`} trigger={shown}>
        {children}
      </Popover>
    )}
  </Row>
);

const maxEstimate = 100;

function EstimatePicker({ value: points, onPick }: { value: number | undefined; onPick: (points: number | undefined) => void }) {
  const [typed, setTyped] = useState(points === undefined ? "" : String(points));
  const [refused, setRefused] = useState(false);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const next = Number(typed);
    if (!/^\d+$/.test(typed.trim()) || next > maxEstimate) setRefused(true);
    else onPick(next);
  };
  return (
    <form onSubmit={submit} noValidate className="flex flex-col gap-2 p-1">
      <input
        type="text"
        inputMode="numeric"
        aria-label="Estimate in points"
        aria-invalid={refused}
        data-invalid={refused}
        placeholder="Points"
        value={typed}
        onChange={(event) => {
          setTyped(event.target.value);
          setRefused(false);
        }}
        className="control h-9 w-full px-3 text-[14px] outline-none placeholder:text-muted-foreground"
      />
      <p role="alert" className="text-[12px] text-destructive empty:hidden">
        {refused && `Use a whole number from 0 to ${maxEstimate}.`}
      </p>
      <div className="flex justify-end gap-2">
        {points !== undefined && (
          <Button variant="ghost" size="small" onClick={() => onPick(undefined)}>
            Remove
          </Button>
        )}
        <Button type="submit" size="small">
          Set estimate
        </Button>
      </div>
    </form>
  );
}

const explain = (error: Error) => (error instanceof ApiError && Object.values(error.fields)[0]) || error.message;

/** Work items that belong together, in any project. Those that the user may not see are not mentioned. */
function LinkedItems({ slug, item, readOnly }: { slug: string; item: WorkItem; readOnly: boolean }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const links = useWorkItemLinks(slug, item.id);
  const path = { slug, item: item.id };
  const onSettled = () => loadAgain(queryClient, workItemKey(slug));
  const link = useMutation({
    mutationFn: (other: WorkItemRef) => api.POST("/api/v1/workspaces/{slug}/work-items/{item}/links", { params: { path }, body: { item: other.id } }),
    onError: (error, other) => toast({ failed: true, title: `Couldn't link ${other.code}`, description: explain(error) }),
    onSettled,
  });
  const unlink = useMutation({
    mutationFn: (other: WorkItemRef) => api.DELETE("/api/v1/workspaces/{slug}/work-items/{item}/links/{other}", { params: { path: { ...path, other: other.id } } }),
    onError: (error, other) => toast({ failed: true, title: `Couldn't remove the link to ${other.code}`, description: explain(error) }),
    onSettled,
  });
  if (readOnly && links.items.length === 0) return null;
  return (
    <>
      <hr className="my-2.5 border-border" />
      <div className="flex items-center justify-between">
        <Heading>Linked items</Heading>
        {!readOnly && (
          <Popover
            label="Link a work item"
            align="right"
            width={300}
            triggerClassName="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
            trigger={<Icon icon={Add01Icon} size={14} />}
          >
            {(close) => (
              <ItemSearch
                slug={slug}
                without={new Set([item.id, ...links.items.map(({ id }) => id)])}
                onPick={(other) => {
                  close();
                  link.mutate(other);
                }}
              />
            )}
          </Popover>
        )}
      </div>
      {links.error && <Alert title="Couldn't load the links">{links.error.message}</Alert>}
      {links.isComplete && links.items.length === 0 && <p className="text-[13px] text-muted-foreground">None</p>}
      <ul aria-label="Linked items" hidden={links.items.length === 0} className="flex flex-col gap-1.5">
        {links.items.map((other) => (
          <li key={other.id} className="group flex min-h-[34px] items-center gap-2 rounded-md border border-border bg-background px-2">
            <StatusIcon status={refStatus(other)} />
            <span className="sr-only">{other.status_name}</span>
            <ItemLink slug={slug} code={other.code} className="flex min-w-0 flex-1 items-center gap-2 rounded-[2px] hover:underline">
              <span className="shrink-0 font-mono text-[12px] text-muted-foreground">{other.code}</span>
              <span className="truncate text-[13px]">{other.title}</span>
            </ItemLink>
            {!readOnly && (
              <button
                type="button"
                aria-label={`Remove the link to ${other.code}`}
                disabled={unlink.isPending}
                onClick={() => unlink.mutate(other)}
                className="-mr-1 flex size-6 shrink-0 items-center justify-center rounded-sm text-muted-foreground group-hover:opacity-100 hover:bg-accent focus-visible:opacity-100 pointer-fine:opacity-0"
              >
                <Icon icon={Cancel01Icon} size={12} />
              </button>
            )}
          </li>
        ))}
      </ul>
    </>
  );
}
