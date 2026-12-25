import { Add01Icon, MoreHorizontalIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { api, type Label, type User, type Workspace } from "../../api/client";
import { labelsQuery } from "../../api/queries";
import { Button } from "../../components/button";
import { type Color, ColorDot, ColorField } from "../../components/color";
import { Alert } from "../../components/feedback";
import { SelectField, TextField } from "../../components/field";
import { Icon } from "../../components/icon";
import { Menu, MenuItem } from "../../components/menu";
import { Modal, ModalActions } from "../../components/modal";
import { SearchField, useSearch } from "../../components/search-field";
import { required, useFieldErrors } from "../../form";
import { can } from "../../roles";
import { count } from "../../time";
import { LoadMore, useAccessCheck } from "../members/table-parts";
import { ConflictNotice } from "./conflict-notice";
import { Card, SettingsPage } from "./settings-page";
import { useEdited, useLatest } from "./use-edited";
import { codeOf } from "./use-workspace-settings";

type Group = Label["group"];
type Open = { edit?: Label; remove?: Label };

const groups: Record<Group, { name: string; description: string }> = {
  type: { name: "Type", description: "Exclusive — a work item can have one type." },
  area: { name: "Area", description: "A work item can have many areas." },
};

export function LabelsScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const { search, ...field } = useSearch();
  const [open, setOpen] = useState<Open>();
  const close = () => setOpen(undefined);
  const manages = can(workspace, "label.manage");
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="Labels"
      description="Organise work items across every project in the workspace."
      aside={
        <p className="hidden rounded-lg border border-border p-4 text-[13px] leading-5 text-muted-foreground xl:block">
          Colours follow your theme, so they stay readable in light and dark mode.
        </p>
      }
    >
      <div className="flex items-center justify-between gap-2">
        <SearchField label="Search labels" placeholder="Search labels…" search={field} maxLength={80} className="h-9 flex-1 text-[14px] sm:max-w-[260px]" />
        {manages && (
          <Button icon={Add01Icon} onClick={() => setOpen({})}>
            New label
          </Button>
        )}
      </div>
      <GroupCard workspace={workspace} group="type" search={search} onOpen={manages ? setOpen : undefined} />
      <GroupCard workspace={workspace} group="area" search={search} onOpen={manages ? setOpen : undefined} />
      {open?.remove ? <DeleteModal workspace={workspace} label={open.remove} onClose={close} /> : open && <LabelModal workspace={workspace} label={open.edit} onClose={close} />}
    </SettingsPage>
  );
}

type GroupCardProps = { workspace: Workspace; group: Group; search: string; onOpen: ((open: Open) => void) | undefined };

function GroupCard({ workspace, group, search, onOpen }: GroupCardProps) {
  const query = useInfiniteQuery({ ...labelsQuery(workspace.slug, group, search), placeholderData: keepPreviousData });
  useAccessCheck(query.error);
  const labels = query.data?.pages.flatMap((page) => page.items) ?? [];
  const total = query.data?.pages[0]?.total;
  return (
    <Card title={groups[group].name} description={groups[group].description} divided>
      <div className="px-5 py-3">
        {query.isError && <Alert title="Couldn't load the labels">{query.error.message}</Alert>}
        {labels.length === 0 && !query.isError && (
          <p className="py-2 text-[13px] text-muted-foreground">
            {total === undefined ? "Loading…" : total === 0 ? "No labels in this group yet." : "No label matches this search."}
          </p>
        )}
        <ul>
          {labels.map((label) => (
            <li key={label.id} className="flex min-h-12 items-center gap-3 sm:min-h-[51px]">
              <ColorDot color={label.color} />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="truncate text-[14px] font-medium">{label.name}</span>
                {label.description && <span className="hidden truncate text-[13px] text-muted-foreground sm:block">{label.description}</span>}
              </div>
              <span className="shrink-0 text-[13px] text-muted-foreground">{count(label.item_count, "item")}</span>
              {onOpen && (
                <Menu
                  label={`Actions for ${label.name}`}
                  trigger={<Icon icon={MoreHorizontalIcon} />}
                  triggerClassName="flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
                >
                  <MenuItem onClick={() => onOpen({ edit: label })}>Edit</MenuItem>
                  <MenuItem destructive onClick={() => onOpen({ remove: label })}>
                    Delete
                  </MenuItem>
                </Menu>
              )}
            </li>
          ))}
        </ul>
        {query.hasNextPage && (
          <div className="flex justify-center py-2">
            <LoadMore query={query} />
          </div>
        )}
      </div>
    </Card>
  );
}

type Draft = { name: string; description: string; group: Group; color: Color };

const newLabel: Draft = { name: "", description: "", group: "type", color: "chart-1" };

function LabelModal({ workspace, label, onClose }: { workspace: Workspace; label: Label | undefined; onClose: () => void }) {
  const queryClient = useQueryClient();
  const { saved, draft, edit, adopt } = useEdited<Draft & Partial<Label>, Draft>(label ?? newLabel, ({ name, description, group, color }) => ({ name, description, group, color }));
  const refresh = () => queryClient.invalidateQueries({ queryKey: ["workspaces", "labels", workspace.slug] });

  const save = useMutation({
    mutationFn: async () => {
      const { group, color } = draft;
      const body = { name: draft.name.trim(), description: draft.description.trim(), color };
      if (!label) return api.POST("/api/v1/workspaces/{slug}/labels", { params: { path: { slug: workspace.slug } }, body: { ...body, group } });
      return api.PATCH("/api/v1/workspaces/{slug}/labels/{label_id}", {
        params: { path: { slug: workspace.slug, label_id: label.id } },
        body: { ...body, version: saved.version! },
      });
    },
    onSuccess: async () => {
      await refresh();
      onClose();
    },
  });
  const latest = useLatest(
    save.error,
    () => findLabel(workspace, label!),
    async (next) => {
      save.reset();
      if (next) adopt(next);
      else onClose();
      await refresh();
    },
  );
  const taken = codeOf(save.error) === "label_name_taken";
  const { errors, formError, check, clear } = useFieldErrors(latest.conflict ? null : save.error, taken ? { name: "This group already has a label with this name." } : undefined);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, required({ name: draft.name }, { name: "Enter a name." }))) save.mutate();
  };
  return (
    <Modal tall title={label ? "Edit label" : "New label"} description={`Labels work in every project of ${workspace.name}.`} onClose={onClose}>
      <form noValidate onSubmit={submit} className="flex flex-col gap-4">
        {latest.conflict && (
          <ConflictNotice title="Someone else changed this label" loading={latest.load.isPending} onLoad={() => latest.load.mutate()}>
            {latest.load.error?.message ?? "Nothing of yours is saved yet. Loading the latest version replaces what you see here."}
          </ConflictNotice>
        )}
        {formError && <Alert title="Couldn't save the label">{formError.message}</Alert>}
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
        <TextField
          label="Description"
          name="description"
          autoComplete="off"
          maxLength={160}
          value={draft.description}
          error={errors.description}
          onChange={(event) => {
            edit({ description: event.target.value });
            clear("description");
          }}
        />
        {/* A label keeps its group: a work item could end up with two types. */}
        {!label && (
          <SelectField label="Group" name="group" value={draft.group} onChange={(event) => edit({ group: event.target.value as Group })}>
            {(Object.keys(groups) as Group[]).map((group) => (
              <option key={group} value={group}>
                {groups[group].name}
              </option>
            ))}
          </SelectField>
        )}
        <ColorField value={draft.color} onChange={(color) => edit({ color })} />
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" loading={save.isPending}>
            {label ? "Save changes" : "Create label"}
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}

/** Returns the label as it is now, or undefined if someone deleted it. */
async function findLabel(workspace: Workspace, { id, group }: Label): Promise<Label | undefined> {
  for (let cursor: string | undefined = ""; cursor !== undefined; ) {
    const query = { group, limit: 100, ...(cursor && { cursor }) };
    // Each page needs the cursor of the one before.
    // oxlint-disable-next-line no-await-in-loop
    const page: { items: Label[]; next_cursor?: string } = (await api.GET("/api/v1/workspaces/{slug}/labels", { params: { path: { slug: workspace.slug }, query } })).data!;
    const found = page.items.find((label) => label.id === id);
    if (found) return found;
    cursor = page.next_cursor;
  }
  return undefined;
}

function DeleteModal({ workspace, label, onClose }: { workspace: Workspace; label: Label; onClose: () => void }) {
  const queryClient = useQueryClient();
  const remove = useMutation({
    mutationFn: () => api.DELETE("/api/v1/workspaces/{slug}/labels/{label_id}", { params: { path: { slug: workspace.slug, label_id: label.id } } }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["workspaces", "labels", workspace.slug] });
      onClose();
    },
  });
  return (
    <Modal compact title={`Delete ${label.name}?`} description="It disappears from every project of this workspace. This can't be undone." onClose={onClose}>
      {remove.isError && <Alert title="Couldn't delete the label">{remove.error.message}</Alert>}
      <ModalActions>
        <Button variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="destructive" loading={remove.isPending} onClick={() => remove.mutate()}>
          Delete label
        </Button>
      </ModalActions>
    </Modal>
  );
}
