import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { api, type Project, type SavedView } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { viewsKey } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { TextField } from "../../components/field";
import { Modal, ModalActions } from "../../components/modal";
import { Option } from "../../components/option";
import { required, useFieldErrors } from "../../form";
import { canShareViews } from "../../roles";
import { ConflictNotice } from "../settings/conflict-notice";
import { explain, keep, newerView, useViewChange } from "./changes";
import { settingsOf, type Sheet } from "./settings";

type ModalProps = { slug: string; project: Project; onClose: () => void };

const maxName = 80;
const checkName = (name: string) => required({ name }, { name: "Enter a name." });

/** Saves what the table shows as a new view. */
export function SaveViewModal({ slug, project, sheet, onSaved, onClose }: ModalProps & { sheet: Sheet; onSaved: (view: SavedView) => void }) {
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const [visibility, setVisibility] = useState<SavedView["visibility"]>("personal");
  const save = useMutation({
    mutationFn: async (): Promise<SavedView> => {
      const params = { path: { slug, project: project.id } };
      return (await api.POST("/api/v1/workspaces/{slug}/projects/{project}/views", { params, body: { name: name.trim(), visibility, settings: settingsOf(sheet) } })).data!;
    },
    onSuccess: (view) => {
      keep(queryClient, { slug, project: project.id }, view);
      onSaved(view);
    },
  });
  const { errors, formError, check, clear } = useFieldErrors(save.error);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, checkName(name))) save.mutate();
  };
  return (
    <Modal title="Save view" description="Keeps these filters, columns and order." onClose={onClose}>
      <form noValidate onSubmit={submit} className="flex flex-col gap-3">
        {formError && <Alert title="Couldn't save the view">{formError.message}</Alert>}
        <TextField
          label="Name"
          name="name"
          autoComplete="off"
          maxLength={maxName}
          value={name}
          error={errors.name}
          onChange={(event) => {
            setName(event.target.value);
            clear("name");
          }}
        />
        {canShareViews(project) && (
          <fieldset className="flex min-w-0 flex-col gap-3">
            <legend className="sr-only">Who can open it</legend>
            <Option name="visibility" checked={visibility === "personal"} onChoose={() => setVisibility("personal")} title="Only me" />
            <Option
              name="visibility"
              checked={visibility === "shared"}
              onChoose={() => setVisibility("shared")}
              title={`Everyone who can see ${project.name}`}
              description="People see only the work items they have access to"
            />
          </fieldset>
        )}
        <div className="mt-2">
          <ModalActions>
            <Button variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" loading={save.isPending}>
              Save view
            </Button>
          </ModalActions>
        </div>
      </form>
    </Modal>
  );
}

type ChangeProps = ModalProps & {
  view: SavedView;
  /** Gets the view as it was saved, and the version that it had before. */
  onChanged: (view: SavedView, before: number) => void;
};

export function RenameViewModal({ slug, project, view, onChanged, onClose }: ChangeProps) {
  // The version that the user sees. Another one could already have another name.
  const [seen, setSeen] = useState(view);
  const [name, setName] = useState(view.name);
  const change = useViewChange({ slug, project: project.id }, view.id);
  const newer = newerView(change.error);
  const { errors, formError, check, clear } = useFieldErrors(newer ? null : change.error);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!check(event, checkName(name))) return;
    change.mutate({ version: seen.version, name: name.trim() }, { onSuccess: (saved) => onChanged(saved, seen.version) });
  };
  return (
    <Modal compact title="Rename view" onClose={onClose}>
      <form noValidate onSubmit={submit} className="flex flex-col gap-4">
        {newer && (
          <ConflictNotice
            title="Someone else changed this view"
            loading={false}
            onLoad={() => {
              setSeen(newer);
              setName(newer.name);
              change.reset();
            }}
          >
            Your name is still here, but not saved. Loading the latest version replaces it.
          </ConflictNotice>
        )}
        {formError && <Alert title="Couldn't rename the view">{formError.message}</Alert>}
        <TextField
          label="Name"
          name="name"
          autoComplete="off"
          maxLength={maxName}
          value={name}
          error={errors.name}
          onChange={(event) => {
            setName(event.target.value);
            clear("name");
          }}
        />
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" loading={change.isPending}>
            Rename
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}

/** Asks before a view of somebody else becomes theirs alone. */
export function MakePersonalModal({ slug, project, view, author, onChanged, onClose }: ChangeProps & { author: string }) {
  const change = useViewChange({ slug, project: project.id }, view.id);
  const newer = newerView(change.error);
  return (
    <Modal
      compact
      title={`Make ${view.name} personal?`}
      description={`Only ${author}, who made it, can open it then. Nobody else can, and neither can you.`}
      onClose={onClose}
    >
      {change.isError && <Alert title="Couldn't make the view personal">{newer ? "Someone else changed it in the meantime. Try again if you still want to." : explain(change.error)}</Alert>}
      <ModalActions>
        <Button variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button
          loading={change.isPending}
          onClick={() => {
            const { version } = newer ?? view;
            change.mutate({ version, visibility: "personal" }, { onSuccess: (saved) => onChanged(saved, version) });
          }}
        >
          Make personal
        </Button>
      </ModalActions>
    </Modal>
  );
}

export function DeleteViewModal({ slug, project, view, onDeleted, onClose }: ModalProps & { view: SavedView; onDeleted: () => void }) {
  const queryClient = useQueryClient();
  const remove = useMutation({
    mutationFn: () => api.DELETE("/api/v1/workspaces/{slug}/projects/{project}/views/{view}", { params: { path: { slug, project: project.id, view: view.id } } }),
    onSuccess: () => {
      onDeleted();
      void loadAgain(queryClient, [...viewsKey(slug, project.id), "list"]);
    },
  });
  const shared = view.visibility === "shared" ? "It is gone for everyone in the project. " : "";
  return (
    <Modal compact title={`Delete ${view.name}?`} description={`${shared}The work items in it stay as they are. This can't be undone.`} onClose={onClose}>
      {remove.isError && <Alert title="Couldn't delete the view">{remove.error.message}</Alert>}
      <ModalActions>
        <Button variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="destructive" loading={remove.isPending} onClick={() => remove.mutate()}>
          Delete view
        </Button>
      </ModalActions>
    </Modal>
  );
}
