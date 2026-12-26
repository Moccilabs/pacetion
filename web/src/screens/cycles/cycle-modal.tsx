import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { api, ApiError, type Cycle, type User } from "../../api/client";
import { useProjectPeople } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { SelectField, TextAreaField, TextField } from "../../components/field";
import { Modal, ModalActions } from "../../components/modal";
import { useToast } from "../../components/toast";
import { type FieldErrors, required, useFieldErrors } from "../../form";
import { count } from "../../time";
import { ConflictNotice } from "../settings/conflict-notice";
import { useEdited, useLatest } from "../settings/use-edited";
import { reload } from "../work-items/changes";
import { daysBetween } from "./days";
import type { Place } from "./progress";

type Fields = Pick<Cycle, "name" | "description" | "starts_on" | "ends_on" | "lead" | "version">;
type Draft = { name: string; description: string; starts_on: string; ends_on: string; lead_id: string };

const draftOf = ({ name, description, starts_on, ends_on, lead }: Fields): Draft => ({ name, description, starts_on, ends_on, lead_id: lead?.user_id ?? "" });

/** With the first and the last day. The server allows no more either. */
const maxDays = 366;

/** What the server would refuse. */
export function checkCycle({ name, starts_on: first, ends_on: last }: Pick<Draft, "name" | "starts_on" | "ends_on">): FieldErrors {
  const errors = required({ name, starts_on: first, ends_on: last }, { name: "Enter a name.", starts_on: "Choose the first day.", ends_on: "Choose the last day." });
  if (first && last && last < first) errors.ends_on = "The end can't be before the start.";
  else if (first && last && daysBetween(first, last) >= maxDays) errors.ends_on = `A cycle has up to ${maxDays} days.`;
  return errors;
}

type CycleModalProps = {
  user: User;
  place: Place;
  /** Missing for a new one. */
  cycle?: Cycle | undefined;
  /** The days that a new one starts with. */
  days?: Pick<Cycle, "starts_on" | "ends_on">;
  onClose: () => void;
};

export function CycleModal({ user, place: { slug, project }, cycle, days = { starts_on: "", ends_on: "" }, onClose }: CycleModalProps) {
  const queryClient = useQueryClient();
  const [fresh] = useState<Fields>({ name: "", description: "", ...days, lead: { user_id: user.id, name: user.name }, version: 0 });
  const { saved, draft, edit, adopt } = useEdited<Fields, Draft>(cycle ?? fresh, draftOf);
  const people = useProjectPeople(slug, project.id);
  const params = { path: { slug, project: project.id } };

  const save = useMutation({
    mutationFn: async () => {
      const { lead_id: lead, ...fields } = { ...draft, name: draft.name.trim(), description: draft.description.trim() };
      if (!cycle) return api.POST("/api/v1/workspaces/{slug}/projects/{project}/cycles", { params, body: { ...fields, ...(lead && { lead_id: lead }) } });
      return api.PATCH("/api/v1/workspaces/{slug}/projects/{project}/cycles/{cycle}", {
        params: { path: { ...params.path, cycle: cycle.id } },
        body: { ...fields, lead_id: lead || null, version: saved.version },
      });
    },
    onSuccess: async () => {
      await reload(queryClient, slug);
      onClose();
    },
  });
  const latest = useLatest(
    save.error,
    async () => {
      try {
        return (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/cycles/{cycle}", { params: { path: { ...params.path, cycle: cycle!.id } } })).data!;
      } catch (error) {
        if (error instanceof ApiError && error.status === 404) return undefined;
        throw error;
      }
    },
    async (next) => {
      save.reset();
      if (next) adopt(next);
      else onClose();
      await reload(queryClient, slug);
    },
  );
  const { errors, formError, check, clear } = useFieldErrors(latest.conflict ? null : save.error);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, checkCycle(draft))) save.mutate();
  };
  const field = (name: keyof Draft) => ({
    name,
    value: draft[name],
    error: errors[name],
    onChange: (event: { target: { value: string } }) => {
      edit({ [name]: event.target.value });
      clear(name);
      // Which of the two days is wrong depends on both.
      if (name === "starts_on") clear("ends_on");
    },
  });
  const lead = saved.lead;
  const leads = lead && !people.items.some(({ user_id: id }) => id === lead.user_id) ? [lead, ...people.items] : people.items;

  return (
    <Modal tall title={cycle ? "Edit cycle" : "New cycle"} description={`A cycle is a fixed period of work in ${project.name}.`} onClose={onClose}>
      <form noValidate onSubmit={submit} className="flex flex-col gap-4">
        {latest.conflict && (
          <ConflictNotice title="Someone else changed this cycle" loading={latest.load.isPending} onLoad={() => latest.load.mutate()}>
            {latest.load.error?.message ?? "Your changes are still here, but not saved. Loading the latest version replaces them."}
          </ConflictNotice>
        )}
        {formError && <Alert title={cycle ? "Couldn't save the cycle" : "Couldn't create the cycle"}>{formError.message}</Alert>}
        <TextField label="Name" autoComplete="off" maxLength={80} {...field("name")} />
        <div className="flex flex-col gap-4 sm:flex-row sm:gap-3">
          <TextField type="date" label="Starts" min="1970-01-01" max="9999-12-31" {...field("starts_on")} />
          <TextField type="date" label="Ends" min={draft.starts_on || "1970-01-01"} max="9999-12-31" {...field("ends_on")} />
        </div>
        <SelectField label="Lead" {...field("lead_id")}>
          <option value="">No lead</option>
          {leads.map(({ user_id: id, name }) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </SelectField>
        <TextAreaField label="Description (optional)" placeholder="What is this cycle for?" maxLength={500} {...field("description")} />
        <p className="text-[12px] text-muted-foreground">Cycles in one project cannot overlap.</p>
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" loading={save.isPending}>
            {cycle ? "Save changes" : "Create cycle"}
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}

export function DeleteCycleModal({ place: { slug, project }, cycle, onClose }: { place: Place; cycle: Cycle; onClose: () => void }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const remove = useMutation({
    mutationFn: () => api.DELETE("/api/v1/workspaces/{slug}/projects/{project}/cycles/{cycle}", { params: { path: { slug, project: project.id, cycle: cycle.id } } }),
    onSuccess: async () => {
      await reload(queryClient, slug);
      toast({ title: "Cycle deleted", description: `${cycle.name} is gone. Its work items are still in the project.` });
      onClose();
    },
  });
  const items = cycle.total === 0 ? "It has no work items." : `Its ${count(cycle.total, "work item")} ${cycle.total === 1 ? "stays" : "stay"} in the project, without a cycle.`;
  return (
    <Modal compact title={`Delete ${cycle.name}?`} description={`${items} This can't be undone.`} onClose={onClose}>
      {remove.isError && <Alert title="Couldn't delete the cycle">{remove.error.message}</Alert>}
      <ModalActions>
        <Button variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="destructive" loading={remove.isPending} onClick={() => remove.mutate()}>
          Delete cycle
        </Button>
      </ModalActions>
    </Modal>
  );
}
