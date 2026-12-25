import { Settings01Icon } from "@hugeicons/core-free-icons";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { Project, User, Workspace } from "../../api/client";
import { statusesQuery } from "../../api/queries";
import { AppShell } from "../../components/app-shell";
import { Avatar } from "../../components/avatar";
import { buttonClass } from "../../components/button";
import { ColorDot } from "../../components/color";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { canManageProject } from "../../roles";
import { InviteButton } from "../members/invite-button";
import { useAccessCheck } from "../members/table-parts";
import { ProjectTile } from "./project-tile";
import { categories } from "./statuses";

/** What a project is about. Its work items take this place once they exist. */
export function ProjectScreen({ user, workspace, project }: { user: User; workspace: Workspace; project: Project }) {
  const statuses = useQuery(statusesQuery(workspace.slug, project.id));
  useAccessCheck(statuses.error);
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title={project.name}
      section="projects"
      parent={
        <Link to="/$slug/projects" params={{ slug: workspace.slug }} className="rounded-sm hover:text-foreground">
          Projects
        </Link>
      }
      actions={<InviteButton workspace={workspace} />}
    >
      <title>{`${project.name} · ${workspace.name} · Pacetion`}</title>
      <div className="flex min-h-[60px] shrink-0 items-center gap-2.5 border-b border-border px-4 py-2.5 md:px-6">
        <ProjectTile id={project.id} />
        <h1 className="min-w-0 truncate text-[17px] font-semibold tracking-[-0.2px]">{project.name}</h1>
        <span className="shrink-0 text-[13px] text-muted-foreground">{project.identifier}</span>
        {canManageProject(project) && (
          <Link
            to="/$slug/settings/projects/$project"
            params={{ slug: workspace.slug, project: project.identifier }}
            className={`ml-auto ${buttonClass({ variant: "outline" })}`}
          >
            <Icon icon={Settings01Icon} />
            Settings
          </Link>
        )}
      </div>
      <div className="flex max-w-[800px] flex-col gap-6 px-4 py-6 md:px-6">
        {project.description && <p className="text-[14px] leading-[21px] break-words whitespace-pre-line">{project.description}</p>}
        <div className="flex items-center gap-2 text-[14px]">
          {project.lead && <Avatar id={project.lead.user_id} name={project.lead.name} size={24} />}
          <span className="min-w-0 truncate text-muted-foreground">{project.lead ? `Lead · ${project.lead.name}` : "No lead"}</span>
        </div>
        <section aria-labelledby="statuses" className="overflow-hidden rounded-lg border border-border">
          <h2 id="statuses" className="px-[18px] py-3.5 text-[14px] font-semibold">
            Statuses
          </h2>
          {statuses.isError && (
            <div className="px-[18px] pb-[18px]">
              <Alert title="Couldn't load the statuses">{statuses.error.message}</Alert>
            </div>
          )}
          <ul>
            {statuses.data?.items.map((status) => (
              <li key={status.id} className="flex h-12 items-center gap-2.5 border-t border-border px-[18px]">
                <ColorDot color={status.color} />
                <span className="min-w-0 flex-1 truncate text-[14px] font-medium">{status.name}</span>
                <span className="w-[110px] shrink-0 text-[13px] text-muted-foreground">{categories[status.category]}</span>
              </li>
            ))}
          </ul>
        </section>
      </div>
    </AppShell>
  );
}
