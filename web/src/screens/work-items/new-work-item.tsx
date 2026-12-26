import { Calendar03Icon, CubeIcon, Flag02Icon, Tag01Icon, UserIcon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createContext, type FormEvent, type ReactNode, use, useEffect, useRef, useState } from "react";
import { api, type NewWorkItem, type Project, type User, type Workspace } from "../../api/client";
import { projectsQuery, statusesQuery, useAllCycles, useAllLabels } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { TextAreaField, TextField } from "../../components/field";
import { Icon } from "../../components/icon";
import { Modal, ModalActions } from "../../components/modal";
import { Popover } from "../../components/popover";
import { Switch } from "../../components/switch";
import { useToast } from "../../components/toast";
import { required, useFieldErrors } from "../../form";
import { type Change, isOutdated, reload, useArchive } from "./changes";
import { Assignee, CycleIcon, PriorityIcon } from "./fields";
import { AssigneePicker, CyclePicker, DueDatePicker, existing, LabelPicker, OneOf, PriorityPicker, StatusPicker } from "./pickers";
import { maxTitle, priorities, shortDate, today } from "./view";

type OpenNewWorkItem = (defaults?: Change) => void;

const NewWorkItemContext = createContext<OpenNewWorkItem | undefined>(undefined);

/** Opens the form for a new work item. Undefined while there is no project to put one into. */
export const useNewWorkItem = () => use(NewWorkItemContext);

type ProviderProps = {
  user: User;
  workspace: Workspace;
  /** The one that the page is about. On other pages the user chooses. */
  project: Project | undefined;
  children: ReactNode;
};

/** Whether a key belongs to a text, and is no shortcut. */
export const isTyping = (target: EventTarget | null) => target instanceof HTMLElement && (target.isContentEditable || target.matches("input:not([type=checkbox], [type=radio]), textarea, select"));

/** Lets every page below open the form, and everyone with the key C. */
export function NewWorkItemProvider({ user, workspace, project, children }: ProviderProps) {
  const [defaults, setDefaults] = useState<Change>();
  const projects = useInfiniteQuery(projectsQuery(workspace.slug));
  const first = project ?? projects.data?.pages[0]?.items[0];
  const possible = first !== undefined;

  useEffect(() => {
    if (!possible) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key.toLowerCase() !== "c" || event.ctrlKey || event.metaKey || event.altKey || event.repeat || event.defaultPrevented) return;
      if (isTyping(event.target) || document.querySelector("dialog[open]")) return;
      event.preventDefault(); // or the letter would end up in the title
      setDefaults({});
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [possible]);

  return (
    <NewWorkItemContext value={possible ? (next = {}) => setDefaults(next) : undefined}>
      {children}
      {defaults && first && (
        <NewWorkItemModal user={user} workspace={workspace} project={first} fixed={project !== undefined} defaults={defaults} onClose={() => setDefaults(undefined)} />
      )}
    </NewWorkItemContext>
  );
}

type Place = Pick<Project, "id" | "name" | "identifier">;

type ModalProps = { user: User; workspace: Workspace; project: Place; fixed: boolean; defaults: Change; onClose: () => void };

const chip =
  "flex h-[30px] max-w-full shrink-0 items-center gap-1.5 rounded-md border border-border bg-background px-2.5 text-[13px] font-medium shadow-control hover:bg-accent";

function NewWorkItemModal({ user, workspace, project, fixed, defaults, onClose }: ModalProps) {
  const { slug } = workspace;
  const queryClient = useQueryClient();
  const toast = useToast();
  const archive = useArchive(slug);
  const form = useRef<HTMLFormElement>(null);
  const [place, setPlace] = useState(project);
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [fields, setFields] = useState(defaults);
  const [another, setAnother] = useState(false);
  const statuses = useQuery(statusesQuery(slug, place.id)).data?.items ?? [];
  const labels = useAllLabels(slug);
  const labelIds = existing(fields.label_ids ?? [], labels);
  const status = statuses.find(({ id }) => id === fields.status_id) ?? statuses.find(({ category }) => category === "open");
  const now = today(user.timezone);
  const cycles = useAllCycles(slug, place.id);
  const cycle = cycles.items.find(({ id, state }) => id === fields.cycle_id && state !== "completed");
  // The server refuses one that was deleted or completed meanwhile.
  const cycleId = cycle || !cycles.isComplete ? fields.cycle_id : undefined;

  const create = useMutation({
    mutationFn: async () => {
      const body: NewWorkItem = {
        title: title.trim(),
        ...(description.trim() && { description: description.trim() }),
        ...(status && { status_id: status.id }),
        priority: fields.priority ?? "none",
        ...(fields.assignee && { assignee_id: fields.assignee.user_id }),
        ...(labelIds.length > 0 && { label_ids: labelIds }),
        ...(fields.due_date && { due_date: fields.due_date }),
        ...(cycleId && { cycle_id: cycleId }),
      };
      return (await api.POST("/api/v1/workspaces/{slug}/projects/{project}/work-items", { params: { path: { slug, project: place.id } }, body })).data!;
    },
    onSuccess: (item) => {
      toast({
        title: "Work item created",
        description: `${item.code} was added to ${statuses.find(({ id }) => id === item.status_id)?.name ?? place.name}.`,
        action: { label: "Undo", run: () => archive.mutate([item]) },
      });
      void reload(queryClient, slug);
      if (!another) return onClose();
      setTitle("");
      setDescription("");
      form.current?.querySelector("input")?.focus();
    },
    onError: (error) => {
      if (isOutdated(error)) void reload(queryClient, slug);
    },
  });
  const { errors, formError, check, clear } = useFieldErrors(create.error);
  // The other fields have no place for a message of their own.
  const otherError = Object.entries(errors).find(([name, message]) => message && name !== "title" && name !== "description")?.[1];

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (create.isPending) return;
    if (check(event, required({ title }, { title: "Enter a title." }))) create.mutate();
  };
  const set = (change: Change, close?: () => void) => {
    setFields((current) => ({ ...current, ...change }));
    for (const name of ["status_id", "assignee_id", "label_ids", "due_date", "cycle_id"]) clear(name);
    close?.();
  };

  return (
    <Modal tall wide title="New work item" description={fixed ? `${place.name} · ${place.identifier}` : undefined} onClose={onClose}>
      {/* The keys work in every field. */}
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions */}
      <form
        ref={form}
        noValidate
        onSubmit={submit}
        onKeyDown={(event) => {
          if (event.key !== "Enter" || !(event.ctrlKey || event.metaKey)) return;
          event.preventDefault();
          event.currentTarget.requestSubmit();
        }}
        className="flex flex-col gap-4"
      >
        {(formError ?? otherError) && <Alert title="Couldn't create the work item">{formError?.message ?? otherError}</Alert>}
        <TextField
          label="Title"
          name="title"
          autoComplete="off"
          maxLength={maxTitle}
          value={title}
          error={errors.title}
          onChange={(event) => {
            setTitle(event.target.value);
            clear("title");
          }}
        />
        <TextAreaField
          tall
          label="Description"
          name="description"
          placeholder="Add details, steps or links…"
          maxLength={20_000}
          value={description}
          error={errors.description}
          onChange={(event) => {
            setDescription(event.target.value);
            clear("description");
          }}
        />
        <div className="flex flex-wrap gap-2">
          {!fixed && (
            <Popover
              label={`Project: ${place.name}`}
              triggerClassName={chip}
              trigger={
                <>
                  <Icon icon={CubeIcon} size={14} />
                  <span className="truncate">{place.name}</span>
                </>
              }
            >
              {(close) => (
                <ProjectPicker
                  slug={slug}
                  value={place.id}
                  onPick={(next) => {
                    setPlace(next);
                    // These belong to the project.
                    set({ status_id: undefined, assignee: undefined, cycle_id: undefined }, close);
                  }}
                />
              )}
            </Popover>
          )}
          <Popover label={`Status: ${status?.name ?? "loading"}`} triggerClassName={chip} trigger={status?.name ?? "Status"} disabled={!status}>
            {(close) => <StatusPicker statuses={statuses} value={status?.id} onPick={(id) => set({ status_id: id }, close)} />}
          </Popover>
          <Popover
            label={`Priority: ${priorities[fields.priority ?? "none"]}`}
            triggerClassName={chip}
            trigger={
              <>
                {(fields.priority ?? "none") === "none" ? <Icon icon={Flag02Icon} size={14} className="text-muted-foreground" /> : <PriorityIcon priority={fields.priority!} />}
                {priorities[fields.priority ?? "none"]}
              </>
            }
          >
            {(close) => <PriorityPicker value={fields.priority ?? "none"} onPick={(priority) => set({ priority }, close)} />}
          </Popover>
          <Popover
            label={`Assignee: ${fields.assignee?.name ?? "nobody"}`}
            triggerClassName={chip}
            trigger={
              <>
                {fields.assignee ? <span className="-ml-1 flex scale-75"><Assignee person={fields.assignee} /></span> : <Icon icon={UserIcon} size={14} className="text-muted-foreground" />}
                <span className="truncate">{fields.assignee?.name ?? "Assignee"}</span>
              </>
            }
          >
            {(close) => <AssigneePicker slug={slug} project={place.id} value={fields.assignee?.user_id ?? null} onPick={(assignee) => set({ assignee }, close)} />}
          </Popover>
          <Popover
            label={`Labels: ${labelIds.length}`}
            triggerClassName={chip}
            trigger={
              <>
                <Icon icon={Tag01Icon} size={14} className="text-muted-foreground" />
                <span className="truncate">{labels.items.filter(({ id }) => labelIds.includes(id)).map(({ name }) => name).join(", ") || "Labels"}</span>
              </>
            }
          >
            {() => <LabelPicker slug={slug} values={labelIds} onChange={(ids) => set({ label_ids: ids })} />}
          </Popover>
          <Popover
            label={`Due date: ${fields.due_date ? shortDate(fields.due_date, now) : "none"}`}
            triggerClassName={chip}
            trigger={
              <>
                <Icon icon={Calendar03Icon} size={14} className="text-muted-foreground" />
                {fields.due_date ? shortDate(fields.due_date, now) : "Due date"}
              </>
            }
          >
            {(close) => <DueDatePicker value={fields.due_date} onPick={(date) => set({ due_date: date }, close)} />}
          </Popover>
          <Popover
            label={`Cycle: ${cycleId ? (cycle?.name ?? "loading") : "none"}`}
            triggerClassName={chip}
            trigger={
              <>
                <CycleIcon state={cycle?.state} />
                <span className="truncate">{cycle?.name ?? "Cycle"}</span>
              </>
            }
          >
            {(close) => <CyclePicker slug={slug} project={place.id} value={cycleId ?? null} onPick={(id) => set({ cycle_id: id }, close)} />}
          </Popover>
        </div>
        <Switch label="Create another after this one" checked={another} onChange={(event) => setAnother(event.target.checked)} />
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" aria-keyshortcuts="Control+Enter Meta+Enter" loading={create.isPending}>
            Create work item
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}

function ProjectPicker({ slug, value, onPick }: { slug: string; value: string; onPick: (project: Place) => void }) {
  const query = useInfiniteQuery(projectsQuery(slug));
  const projects = query.data?.pages.flatMap((page) => page.items) ?? [];
  const choices = projects.map(({ id, name }) => ({ value: id, name, icon: <Icon icon={CubeIcon} size={14} /> }));
  return (
    <>
      <OneOf choices={choices} value={value} onPick={(id) => onPick(projects.find((project) => project.id === id)!)} />
      {query.hasNextPage && (
        <Button variant="ghost" size="small" loading={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()} className="w-full">
          Show more
        </Button>
      )}
    </>
  );
}
