import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useRouter } from "@tanstack/react-router";
import type { FormEvent } from "react";
import { api, type Project, type User, type Workspace } from "../../api/client";
import { projectQuery, useEveryone } from "../../api/queries";
import { Avatar } from "../../components/avatar";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { SelectField, TextAreaField, TextField } from "../../components/field";
import { useToast } from "../../components/toast";
import { useFieldErrors } from "../../form";
import { canManageProject } from "../../roles";
import { count } from "../../time";
import { isDenied } from "../members/table-parts";
import { checkProject, cleanIdentifier, projectMessages } from "../projects/identifier";
import { LeadOptions } from "../projects/lead-options";
import { ConflictNotice } from "./conflict-notice";
import { ProjectPeople } from "./project-people";
import { ProjectStatuses } from "./project-statuses";
import { Card, CardFooter, SettingsPage } from "./settings-page";
import { useEdited, useLatest } from "./use-edited";

type ProjectProps = { user: User; workspace: Workspace; project: Project };

export function ProjectSettingsScreen({ user, workspace, project }: ProjectProps) {
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title={project.name}
      description={`Project settings · ${project.identifier}`}
      aside={
        <div className="hidden xl:block">
          <WhoSeesIt workspace={workspace} />
        </div>
      }
    >
      <GeneralCard workspace={workspace} project={project} />
      <ProjectStatuses workspace={workspace} project={project} />
      <ProjectPeople key={project.visibility} workspace={workspace} project={project} />
      <DangerZone workspace={workspace} project={project} />
    </SettingsPage>
  );
}

/** Everyone in the workspace, because most projects are open to them. */
function WhoSeesIt({ workspace }: { workspace: Workspace }) {
  const { members, isComplete } = useEveryone(workspace.slug);
  const admins = members.filter((member) => member.role === "owner" || member.role === "admin").length;
  return (
    <section aria-label="Workspace members" className="flex flex-col items-start gap-2.5 rounded-lg border border-border p-4">
      <div className="flex">
        {members.slice(0, 3).map((member) => (
          <span key={member.user_id} className="rounded-full bg-background p-0.5 not-first:-ml-2.5">
            <Avatar id={member.user_id} name={member.name} size={28} />
          </span>
        ))}
      </div>
      <p className="text-[13px] text-muted-foreground">{isComplete ? `${count(members.length, "member")} · ${count(admins, "admin")}` : "Loading…"}</p>
      <Link to="/$slug/settings/members" params={{ slug: workspace.slug }} className={buttonClass({ variant: "outline", size: "small" })}>
        Manage members
      </Link>
    </section>
  );
}

const draftOf = ({ name, identifier, description, lead, visibility }: Project) => ({ name, identifier, description, lead: lead?.user_id ?? "", visibility });

function GeneralCard({ workspace, project }: Omit<ProjectProps, "user">) {
  const queryClient = useQueryClient();
  const router = useRouter();
  const navigate = useNavigate();
  const { saved, draft, isDirty, edit, adopt } = useEdited(project, draftOf);
  // Someone else's change that arrives while nothing is typed.
  if (project.version > saved.version && !isDirty) adopt(project);

  /** Shows the project everywhere on the page, at its own address. */
  const show = async (next: Project, sent?: typeof draft) => {
    adopt(next, sent);
    queryClient.setQueryData(projectQuery(workspace.slug, next.identifier).queryKey, next);
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["workspaces", "projects", workspace.slug] }),
      // The lead is marked in the list of people. Who no longer manages the project may not load that list.
      queryClient.invalidateQueries({
        queryKey: ["workspaces", "project", workspace.slug, project.id, "members"],
        refetchType: canManageProject(next) ? "active" : "none",
      }),
    ]);
    const params = { slug: workspace.slug, project: next.identifier };
    // Who hands over the lead may not change the settings any more.
    if (!canManageProject(next)) await navigate({ to: "/$slug/projects/$project", params });
    else if (next.identifier === project.identifier) await router.invalidate();
    else await navigate({ to: "/$slug/settings/projects/$project", params, replace: true });
  };

  const save = useMutation({
    mutationFn: async ({ lead, ...fields }: typeof draft) => {
      const params = { path: { slug: workspace.slug, project: project.id } };
      return (await api.PATCH("/api/v1/workspaces/{slug}/projects/{project}", { params, body: { ...fields, lead_id: lead || null, version: saved.version } })).data!;
    },
    onSuccess: (next, sent) => show(next, sent),
    onError: (error) => (isDenied(error) ? router.invalidate() : undefined),
  });
  const latest = useLatest(
    save.error,
    () => queryClient.fetchQuery(projectQuery(workspace.slug, project.id)),
    async (next) => {
      save.reset();
      if (next) await show(next);
    },
  );
  const { errors, formError, check, clear } = useFieldErrors(latest.conflict ? null : save.error, projectMessages(save.error));

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, checkProject(draft))) save.mutate(draft);
  };
  const change = (field: string, value: Partial<typeof draft>) => {
    edit(value);
    clear(field);
    if (save.isSuccess) save.reset();
  };

  return (
    <>
      {latest.conflict && (
        <ConflictNotice title="Someone else changed these settings" loading={latest.load.isPending} onLoad={() => latest.load.mutate()}>
          {latest.load.error?.message ?? "Your changes are still here, but not saved. Loading the latest version replaces them."}
        </ConflictNotice>
      )}
      <Card title="General" divided>
        <form noValidate onSubmit={submit}>
          <div className="flex flex-col gap-4 p-5">
            {formError && <Alert title="Couldn't save the changes">{formError.message}</Alert>}
            <div className="flex flex-col gap-4 sm:flex-row">
              <TextField
                label="Project name"
                name="name"
                autoComplete="off"
                maxLength={80}
                value={draft.name}
                error={errors.name}
                onChange={(event) => change("name", { name: event.target.value })}
              />
              <TextField
                label="Identifier"
                name="identifier"
                autoComplete="off"
                autoCapitalize="characters"
                spellCheck={false}
                value={draft.identifier}
                error={errors.identifier}
                help={draft.identifier !== saved.identifier ? `Links with ${saved.identifier} still lead to this project.` : undefined}
                onChange={(event) => change("identifier", { identifier: cleanIdentifier(event.target.value) })}
              />
            </div>
            <TextAreaField
              growing
              label="Description"
              name="description"
              maxLength={500}
              value={draft.description}
              error={errors.description}
              onChange={(event) => change("description", { description: event.target.value })}
            />
            <div className="flex flex-col gap-4 sm:flex-row">
              <SelectField label="Lead" name="lead_id" value={draft.lead} error={errors.lead_id} onChange={(event) => change("lead_id", { lead: event.target.value })}>
                <LeadOptions workspace={workspace} current={saved.lead} />
              </SelectField>
              <SelectField
                label="Visibility"
                name="visibility"
                value={draft.visibility}
                help={draft.visibility === "private" ? "Owners and admins also see it. The lead and people in the project stay." : undefined}
                onChange={(event) => change("visibility", { visibility: event.target.value as Project["visibility"] })}
              >
                <option value="workspace">Workspace — everyone can view</option>
                <option value="private">Private — only people in the project</option>
              </SelectField>
            </div>
          </div>
          {(isDirty || save.isSuccess) && (
            <CardFooter>
              <p aria-live="polite" className="text-muted-foreground">
                {isDirty ? "You have unsaved changes." : "Saved."}
              </p>
              {isDirty && (
                <Button type="submit" size="small" loading={save.isPending}>
                  Save changes
                </Button>
              )}
            </CardFooter>
          )}
        </form>
      </Card>
    </>
  );
}

function DangerZone({ workspace, project }: Omit<ProjectProps, "user">) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const router = useRouter();
  const showToast = useToast();
  const params = { path: { slug: workspace.slug, project: project.id } };
  const refresh = () => queryClient.invalidateQueries({ queryKey: ["workspaces", "projects", workspace.slug] });

  // It runs from the notice, when this page is long gone.
  const undo = async () => {
    try {
      await api.POST("/api/v1/workspaces/{slug}/projects/{project}/restore", { params });
      showToast({ title: `${project.name} is back`, description: "Everything in it is as it was." });
    } catch (error) {
      showToast({ failed: true, title: `Couldn't restore ${project.name}`, description: (error as Error).message, action: { label: "Try again", run: () => void undo() } });
    }
    await refresh();
  };
  const archive = useMutation({
    mutationFn: () => api.POST("/api/v1/workspaces/{slug}/projects/{project}/archive", { params }),
    onSuccess: async () => {
      showToast({ title: `${project.name} is archived`, description: "It's hidden for everyone now.", action: { label: "Undo", run: () => void undo() } });
      await navigate({ to: "/$slug/projects", params: { slug: workspace.slug } });
      queryClient.removeQueries({ queryKey: ["workspaces", "project", workspace.slug], type: "inactive" });
      await refresh();
    },
    onError: (error) => (isDenied(error) ? router.invalidate() : undefined),
  });

  return (
    <section aria-label="Danger zone" className="flex flex-col gap-3 rounded-lg border border-danger-border bg-destructive-muted p-5">
      <h2 className="text-[15px] font-semibold text-destructive">Danger zone</h2>
      {archive.isError && <Alert title="Couldn't archive the project">{archive.error.message}</Alert>}
      <div className="flex flex-col items-center gap-2.5 sm:flex-row sm:gap-4">
        <div className="flex w-full min-w-0 flex-1 flex-col gap-0.5">
          <h3 className="text-[14px] font-medium">Archive project</h3>
          <p className="text-[13px] text-muted-foreground">Hide it for everyone, with everything in it. You can undo this right afterwards.</p>
        </div>
        <Button variant="outline" loading={archive.isPending} onClick={() => archive.mutate()}>
          Archive
        </Button>
      </div>
    </section>
  );
}
