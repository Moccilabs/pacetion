import { Add01Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { api, ApiError, type Status, type WorkItem } from "../../api/client";
import { useSubTasks } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Checkbox } from "../../components/field";
import { Icon } from "../../components/icon";
import { reload, useItemChange } from "../work-items/changes";
import { Assignee, StatusIcon } from "../work-items/fields";
import { maxTitle } from "../work-items/view";
import { ItemLink } from "./item-link";
import { useUnsaved } from "./unsaved";

type Place = { slug: string; project: string };
type Props = { place: Place; item: WorkItem; statuses: Status[]; readOnly: boolean };

/** The work items below one, with how many of them are done. */
export function SubTasks({ place, item, statuses, readOnly }: Props) {
  const { items, error, isComplete } = useSubTasks(place.slug, place.project, item.id);
  const [adding, setAdding] = useState(false);
  const [title, setTitle] = useState("");
  const button = useRef<HTMLButtonElement>(null);
  const { sub_task_count: total, done_sub_task_count: done } = item;
  // What somebody typed stays when the work item is archived meanwhile.
  const isOpen = adding && (!readOnly || title.trim() !== "");
  if (readOnly && total === 0 && !isOpen) return null;
  const close = () => {
    setAdding(false);
    setTitle("");
  };
  return (
    <section aria-labelledby="sub-tasks" className="flex flex-col gap-3">
      <div className="flex min-h-[30px] items-center gap-2.5">
        <h2 id="sub-tasks" className="text-[15px] font-semibold">
          Sub-tasks
        </h2>
        {total > 0 && (
          <>
            <span className="text-[13px] text-muted-foreground">
              {done} / {total}
              <span className="sr-only"> done</span>
            </span>
            <span aria-hidden className="h-1.5 w-[120px] overflow-hidden rounded-full bg-muted">
              <span className="block h-full rounded-full bg-success transition-[width] duration-300" style={{ width: `${(100 * done) / total}%` }} />
            </span>
          </>
        )}
        {!readOnly && (
          <button
            ref={button}
            type="button"
            aria-label="Add sub-task"
            aria-expanded={adding}
            onClick={() => (adding ? close() : setAdding(true))}
            className="ml-auto flex h-[30px] items-center gap-2 rounded-md px-3 text-[13px] font-medium hover:bg-accent"
          >
            <Icon icon={Add01Icon} />
            Add
          </button>
        )}
      </div>
      {error && (
        <Alert
          title="Couldn't load the sub-tasks"
          action={
            <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => window.location.reload()}>
              Reload page
            </Button>
          }
        >
          {error.message}
        </Alert>
      )}
      {(items.length > 0 || isOpen) && (
        <div className="overflow-hidden rounded-lg border border-border">
          <ul aria-label="Sub-tasks" aria-busy={!isComplete} className="divide-y divide-border empty:hidden">
            {items.map((subTask) => (
              <SubTask key={subTask.id} place={place} item={subTask} statuses={statuses} readOnly={readOnly} />
            ))}
          </ul>
          {isOpen && (
            <NewSubTask
              place={place}
              parent={item}
              first={items.length === 0}
              title={title}
              onChange={setTitle}
              isArchived={readOnly}
              onClose={() => {
                close();
                button.current?.focus();
              }}
            />
          )}
        </div>
      )}
    </section>
  );
}

function SubTask({ place, item, statuses, readOnly }: Props) {
  const save = useItemChange(place, item.id);
  const status = statuses.find(({ id }) => id === item.status_id);
  const isDone = status?.category === "done";
  // To the first status that means the other thing. Every project has one for work that is open and one that is done.
  const other = statuses.find(({ category }) => category === (isDone ? "open" : "done"));
  return (
    <li className="flex min-h-10 items-center gap-2.5 px-3 py-1">
      <Checkbox
        label={`${item.code} is done`}
        hideLabel
        checked={isDone}
        disabled={readOnly || !other}
        onChange={() => other && save.mutate({ item, change: { status_id: other.id } })}
      />
      <StatusIcon status={status} />
      <span className="sr-only">{status?.name}</span>
      <span className="min-w-14 shrink-0 font-mono text-[12px] text-muted-foreground">{item.code}</span>
      <ItemLink slug={place.slug} code={item.code} className={`min-w-0 flex-1 rounded-[2px] text-[13px] leading-4 break-words hover:underline ${isDone ? "text-muted-foreground" : ""}`}>
        {item.title}
      </ItemLink>
      {(item.assignee || item.assignee_text) && (
        <>
          <Assignee person={item.assignee} text={item.assignee_text} size={22} />
          <span className="sr-only">{`Assignee: ${item.assignee?.name ?? `${item.assignee_text} (no account)`}`}</span>
        </>
      )}
    </li>
  );
}

type NewSubTaskProps = { place: Place; parent: WorkItem; first: boolean; title: string; onChange: (title: string) => void; isArchived: boolean; onClose: () => void };

/** Adds one after the other, until it is closed. */
function NewSubTask({ place, parent, first, title, onChange, isArchived, onClose }: NewSubTaskProps) {
  const queryClient = useQueryClient();
  const input = useRef<HTMLInputElement>(null);
  useUnsaved(title.trim() !== "");
  useEffect(() => input.current?.focus(), []);
  const create = useMutation({
    mutationFn: async () => {
      const body = { title: title.trim(), priority: "none" as const, parent_id: parent.id };
      return (await api.POST("/api/v1/workspaces/{slug}/projects/{project}/work-items", { params: { path: place }, body })).data!;
    },
    onSuccess: () => {
      onChange("");
      return reload(queryClient, place.slug);
    },
  });
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (title.trim() && !isArchived && !create.isPending) create.mutate();
  };
  const { error } = create;
  return (
    <form onSubmit={submit} className={`flex flex-col gap-2 p-2 ${first ? "" : "border-t border-border"}`}>
      <div className="flex items-center gap-2">
        <input
          ref={input}
          aria-label="Title of the sub-task"
          placeholder="What has to be done?"
          maxLength={maxTitle}
          value={title}
          readOnly={create.isPending}
          onChange={(event) => onChange(event.target.value)}
          onKeyDown={(event) => event.key === "Escape" && !title.trim() && onClose()}
          className="h-8 min-w-0 flex-1 bg-transparent px-1 text-[13px] outline-none placeholder:text-muted-foreground"
        />
        <Button variant="ghost" size="small" onClick={onClose}>
          Close
        </Button>
        <Button type="submit" size="small" loading={create.isPending} disabled={!title.trim() || isArchived}>
          Add
        </Button>
      </div>
      <output className="px-1 text-[12px] text-muted-foreground empty:hidden">
        {isArchived && "This work item was archived, so nothing can be added to it. Copy the title if you still need it."}
      </output>
      <p role="alert" className="px-1 text-[12px] text-destructive empty:hidden">
        {error && ((error instanceof ApiError && Object.values(error.fields)[0]) || error.message)}
      </p>
    </form>
  );
}
