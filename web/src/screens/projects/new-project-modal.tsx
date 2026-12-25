import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { api, type Project, type User, type Workspace } from "../../api/client";
import { projectQuery } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { SelectField, TextAreaField, TextField } from "../../components/field";
import { Modal, ModalActions } from "../../components/modal";
import { useFieldErrors } from "../../form";
import { checkProject, cleanIdentifier, projectMessages, suggestIdentifier } from "./identifier";
import { LeadOptions } from "./lead-options";

type NewProjectModalProps = { user: User; workspace: Workspace; onClose: () => void };

/** Opens the new project once it exists. */
export function NewProjectModal({ user, workspace, onClose }: NewProjectModalProps) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [name, setName] = useState("");
  // Follows the name until someone types an identifier.
  const [typed, setTyped] = useState<string>();
  const identifier = typed ?? suggestIdentifier(name);
  const [description, setDescription] = useState("");
  const [lead, setLead] = useState(user.id);
  const [visibility, setVisibility] = useState<Project["visibility"]>("workspace");

  const create = useMutation({
    mutationFn: async () => {
      const body = { name: name.trim(), identifier, description: description.trim(), visibility, ...(lead && { lead_id: lead }) };
      return (await api.POST("/api/v1/workspaces/{slug}/projects", { params: { path: { slug: workspace.slug } }, body })).data!;
    },
    onSuccess: async (project) => {
      queryClient.setQueryData(projectQuery(workspace.slug, project.identifier).queryKey, project);
      await queryClient.invalidateQueries({ queryKey: ["workspaces", "projects", workspace.slug] });
      onClose();
      await navigate({ to: "/$slug/projects/$project", params: { slug: workspace.slug, project: project.identifier } });
    },
  });
  const { errors, formError, check, clear } = useFieldErrors(create.error, projectMessages(create.error));

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, checkProject({ name, identifier }))) create.mutate();
  };

  return (
    <Modal tall title="New project" description="A project holds work items with their own statuses and codes." onClose={onClose}>
      <form noValidate onSubmit={submit} className="flex flex-col gap-4">
        {formError && <Alert title="Couldn't create the project">{formError.message}</Alert>}
        <div className="flex flex-col gap-3.5">
          <div className="flex gap-3">
            <TextField
              label="Project name"
              name="name"
              autoComplete="off"
              maxLength={80}
              value={name}
              error={errors.name}
              onChange={(event) => {
                setName(event.target.value);
                clear("name");
                if (typed === undefined) clear("identifier");
              }}
            />
            <div className="w-[130px] shrink-0">
              <TextField
                label="Identifier"
                name="identifier"
                autoComplete="off"
                autoCapitalize="characters"
                spellCheck={false}
                value={identifier}
                error={errors.identifier}
                onChange={(event) => {
                  setTyped(cleanIdentifier(event.target.value));
                  clear("identifier");
                }}
              />
            </div>
          </div>
          <p className="text-[12px] text-muted-foreground">Work items get codes like {identifier || "WEB"}-1. Letters and numbers, 2 to 6 characters.</p>
        </div>
        <TextAreaField
          label="Description"
          name="description"
          placeholder="What is this project about?"
          maxLength={500}
          value={description}
          error={errors.description}
          onChange={(event) => {
            setDescription(event.target.value);
            clear("description");
          }}
        />
        <div className="flex flex-col gap-4 sm:flex-row sm:gap-3">
          <SelectField
            label="Lead"
            name="lead_id"
            value={lead}
            error={errors.lead_id}
            onChange={(event) => {
              setLead(event.target.value);
              clear("lead_id");
            }}
          >
            <LeadOptions workspace={workspace} current={{ user_id: user.id, name: user.name }} />
          </SelectField>
          <SelectField
            label="Visibility"
            name="visibility"
            value={visibility}
            help={visibility === "private" ? "Only people you add, owners and admins see it." : undefined}
            onChange={(event) => setVisibility(event.target.value as Project["visibility"])}
          >
            <option value="workspace">Everyone in {workspace.name}</option>
            <option value="private">Private</option>
          </SelectField>
        </div>
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" loading={create.isPending}>
            Create project
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}
