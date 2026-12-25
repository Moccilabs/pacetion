import { DragDropVerticalIcon, MoreHorizontalIcon } from "@hugeicons/core-free-icons";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, type PointerEvent, useState } from "react";
import { api, type Project, type Status, type Workspace } from "../../api/client";
import { statusesQuery } from "../../api/queries";
import { Button } from "../../components/button";
import { ColorDot, ColorField } from "../../components/color";
import { Alert } from "../../components/feedback";
import { SelectField, TextField } from "../../components/field";
import { Icon } from "../../components/icon";
import { Menu, MenuItem } from "../../components/menu";
import { Modal, ModalActions } from "../../components/modal";
import { required, useFieldErrors } from "../../form";
import { useAccessCheck } from "../members/table-parts";
import { categories } from "../projects/statuses";
import { ConflictNotice } from "./conflict-notice";
import { ListCard, ListMessage } from "./list-card";
import { useEdited, useLatest } from "./use-edited";
import { codeOf } from "./use-workspace-settings";

type ProjectProps = { workspace: Workspace; project: Project };

export function ProjectStatuses({ workspace, project }: ProjectProps) {
  const queryClient = useQueryClient();
  const options = statusesQuery(workspace.slug, project.id);
  const query = useQuery(options);
  const [open, setOpen] = useState<{ edit?: Status; remove?: Status }>();
  const close = () => setOpen(undefined);

  const reorder = useMutation({
    mutationFn: async (items: Status[]) => {
      const params = { path: { slug: workspace.slug, project: project.id } };
      const body = { status_ids: items.map((status) => status.id), order_version: query.data!.order_version };
      return (await api.PUT("/api/v1/workspaces/{slug}/projects/{project}/status-order", { params, body })).data!;
    },
    onSuccess: (list) => queryClient.setQueryData(options.queryKey, list),
    // Someone else may have changed the list. Show how it is now.
    onError: () => queryClient.invalidateQueries({ queryKey: options.queryKey }),
  });
  useAccessCheck(query.error ?? reorder.error);
  const statuses = (reorder.isPending ? reorder.variables : query.data?.items) ?? [];

  const move = (from: number, to: number) => {
    if (from === to) return;
    const items = [...statuses];
    items.splice(to, 0, ...items.splice(from, 1));
    reorder.mutate(items);
  };
  const drag = useDrag(statuses.length, move);

  return (
    <ListCard
      title="Statuses"
      description="Columns on the board, from left to right."
      action={
        <Button variant="outline" size="small" onClick={() => setOpen({})}>
          Add status
        </Button>
      }
    >
      {query.isError && (
        <ListMessage>
          <Alert title="Couldn't load the statuses">{query.error.message}</Alert>
        </ListMessage>
      )}
      {reorder.isError && (
        <ListMessage>
          <Alert title="Couldn't change the order">{reorder.error.message}</Alert>
        </ListMessage>
      )}
      <ol>
        {statuses.map((status, n) => (
          <li
            key={status.id}
            style={drag.styleOf(n)}
            className="flex h-12 items-center gap-2.5 border-t border-border bg-background px-[18px]"
          >
            {/* The menu does the same without a pointer. */}
            <span
              aria-hidden
              data-drag={status.name}
              className={`-mx-2 flex h-full w-[30px] shrink-0 touch-none items-center justify-center text-muted-foreground ${reorder.isPending ? "" : "cursor-grab"}`}
              {...(!reorder.isPending && drag.handleOf(n))}
            >
              <Icon icon={DragDropVerticalIcon} size={14} />
            </span>
            <ColorDot color={status.color} />
            <span className="min-w-0 flex-1 truncate text-[14px] font-medium">{status.name}</span>
            <span className="w-20 shrink-0 text-[13px] text-muted-foreground sm:w-[110px]">{categories[status.category]}</span>
            <Menu
              label={`Actions for ${status.name}`}
              disabled={reorder.isPending}
              trigger={<Icon icon={MoreHorizontalIcon} />}
              triggerClassName="-mr-2 flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
            >
              <MenuItem onClick={() => setOpen({ edit: status })}>Edit</MenuItem>
              {n > 0 && <MenuItem onClick={() => move(n, n - 1)}>Move up</MenuItem>}
              {n < statuses.length - 1 && <MenuItem onClick={() => move(n, n + 1)}>Move down</MenuItem>}
              <MenuItem destructive onClick={() => setOpen({ remove: status })}>
                Delete
              </MenuItem>
            </Menu>
          </li>
        ))}
      </ol>
      {open?.remove ? (
        <DeleteModal workspace={workspace} project={project} status={open.remove} others={statuses.filter((other) => other.id !== open.remove!.id)} onClose={close} />
      ) : (
        open && <StatusModal workspace={workspace} project={project} status={open.edit} onClose={close} />
      )}
    </ListCard>
  );
}

type Dragged = { from: number; to: number; startY: number; offset: number; height: number };

/** Lets people drag a row of a list to another place. All rows are equally high. */
function useDrag(length: number, onMove: (from: number, to: number) => void) {
  const [dragged, setDragged] = useState<Dragged>();
  return {
    handleOf: (from: number) => ({
      onPointerDown: (event: PointerEvent<HTMLElement>) => {
        if (event.button !== 0) return;
        event.preventDefault();
        event.currentTarget.setPointerCapture(event.pointerId);
        setDragged({ from, to: from, startY: event.clientY, offset: 0, height: event.currentTarget.closest("li")!.offsetHeight });
      },
      onPointerMove: (event: PointerEvent<HTMLElement>) => {
        if (!dragged) return;
        const offset = event.clientY - dragged.startY;
        const to = Math.min(length - 1, Math.max(0, dragged.from + Math.round(offset / dragged.height)));
        setDragged({ ...dragged, offset, to });
      },
      onPointerUp: () => {
        if (!dragged) return;
        setDragged(undefined);
        onMove(dragged.from, dragged.to);
      },
      onPointerCancel: () => setDragged(undefined),
    }),
    /** The row follows the pointer, and the others make room for it. */
    styleOf: (n: number) => {
      if (!dragged) return undefined;
      const { from, to, offset, height } = dragged;
      if (n === from) return { translate: `0 ${offset}px`, position: "relative" as const, zIndex: 1, boxShadow: "var(--shadow-menu)" };
      const room = n > from && n <= to ? -height : n < from && n >= to ? height : 0;
      return { translate: `0 ${room}px`, transition: "translate 150ms" };
    },
  };
}

type Draft = Pick<Status, "name" | "category" | "color">;

const newStatus: Draft = { name: "", category: "open", color: "chart-1" };

function StatusModal({ workspace, project, status, onClose }: ProjectProps & { status: Status | undefined; onClose: () => void }) {
  const queryClient = useQueryClient();
  const list = statusesQuery(workspace.slug, project.id);
  const { saved, draft, edit, adopt } = useEdited<Draft & Partial<Status>, Draft>(status ?? newStatus, ({ name, category, color }) => ({ name, category, color }));
  const path = { slug: workspace.slug, project: project.id };

  const save = useMutation({
    mutationFn: async () => {
      const body = { ...draft, name: draft.name.trim() };
      if (!status) return api.POST("/api/v1/workspaces/{slug}/projects/{project}/statuses", { params: { path }, body });
      return api.PATCH("/api/v1/workspaces/{slug}/projects/{project}/statuses/{status_id}", {
        params: { path: { ...path, status_id: status.id } },
        body: { ...body, version: saved.version! },
      });
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: list.queryKey });
      onClose();
    },
  });
  const latest = useLatest(
    save.error,
    async () => (await queryClient.fetchQuery(list)).items.find(({ id }) => id === status?.id),
    (next) => {
      save.reset();
      if (next) adopt(next);
      else onClose();
    },
  );
  const taken = codeOf(save.error) === "status_name_taken";
  const { errors, formError, check, clear } = useFieldErrors(latest.conflict ? null : save.error, taken ? { name: "This project already has a status with this name." } : undefined);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, required({ name: draft.name }, { name: "Enter a name." }))) save.mutate();
  };
  return (
    <Modal title={status ? "Edit status" : "New status"} description="Work items move through these statuses." onClose={onClose}>
      <form noValidate onSubmit={submit} className="flex flex-col gap-4">
        {latest.conflict && (
          <ConflictNotice title="Someone else changed this status" loading={latest.load.isPending} onLoad={() => latest.load.mutate()}>
            {latest.load.error?.message ?? "Nothing of yours is saved yet. Loading the latest version replaces what you see here."}
          </ConflictNotice>
        )}
        {formError && <Alert title="Couldn't save the status">{formError.message}</Alert>}
        <TextField
          label="Name"
          name="name"
          autoComplete="off"
          maxLength={40}
          value={draft.name}
          error={errors.name}
          onChange={(event) => {
            edit({ name: event.target.value });
            clear("name");
          }}
        />
        <SelectField
          label="Category"
          name="category"
          value={draft.category}
          help="Decides what counts as open and as done."
          onChange={(event) => edit({ category: event.target.value as Status["category"] })}
        >
          {Object.entries(categories).map(([value, name]) => (
            <option key={value} value={value}>
              {name}
            </option>
          ))}
        </SelectField>
        <ColorField value={draft.color} onChange={(color) => edit({ color })} />
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" loading={save.isPending}>
            {status ? "Save changes" : "Add status"}
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}

function DeleteModal({ workspace, project, status, others, onClose }: ProjectProps & { status: Status; others: Status[]; onClose: () => void }) {
  const queryClient = useQueryClient();
  const [replacement, setReplacement] = useState("");
  const remove = useMutation({
    mutationFn: () =>
      api.DELETE("/api/v1/workspaces/{slug}/projects/{project}/statuses/{status_id}", {
        params: { path: { slug: workspace.slug, project: project.id, status_id: status.id }, query: replacement ? { replacement } : {} },
      }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: statusesQuery(workspace.slug, project.id).queryKey });
      onClose();
    },
  });
  // Only the server knows whether work items have the status, also those that this user cannot see.
  const refused = codeOf(remove.error) === "status_in_use";
  const inUse = refused || replacement !== "";
  return (
    <Modal compact title={`Delete ${status.name}?`} description="It disappears from this project for everyone." onClose={onClose}>
      <form
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          remove.mutate();
        }}
        className="flex flex-col gap-5"
      >
        {remove.isError && <Alert title={refused ? `${status.name} is still in use` : "Couldn't delete the status"}>{remove.error.message}</Alert>}
        {inUse && (
          <SelectField label="Move the work items to" value={replacement} onChange={(event) => setReplacement(event.target.value)}>
            <option value="">Choose a status</option>
            {others.map((other) => (
              <option key={other.id} value={other.id}>
                {other.name}
              </option>
            ))}
          </SelectField>
        )}
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="destructive" disabled={inUse && !replacement} loading={remove.isPending}>
            Delete status
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}
