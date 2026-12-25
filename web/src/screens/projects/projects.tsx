import { Add01Icon, Folder01Icon, PlusSignCircleIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import type { ProjectItem, User, Workspace } from "../../api/client";
import { projectsQuery } from "../../api/queries";
import { AppShell } from "../../components/app-shell";
import { Avatar } from "../../components/avatar";
import { Button } from "../../components/button";
import { Alert, EmptyState } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { SearchField, useSearch } from "../../components/search-field";
import { can } from "../../roles";
import { count, shortTimeAgo } from "../../time";
import { InviteButton } from "../members/invite-button";
import { LoadMore, useAccessCheck } from "../members/table-parts";
import { NewProjectModal } from "./new-project-modal";
import { ProjectTile } from "./project-tile";

export function ProjectsScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const [creating, setCreating] = useState(false);
  const { search, ...field } = useSearch();
  const [lead, setLead] = useState("");
  const query = useInfiniteQuery({ ...projectsQuery(workspace.slug, { search, lead }), placeholderData: keepPreviousData });
  useAccessCheck(query.error);
  const first = query.data?.pages[0];
  const projects = query.data?.pages.flatMap((page) => page.items) ?? [];
  const mayCreate = can(workspace, "project.create");

  return (
    <AppShell user={user} workspace={workspace} title="Projects" section="projects" actions={<InviteButton workspace={workspace} />}>
      <title>{`Projects · ${workspace.name} · Pacetion`}</title>
      <div className="hidden h-[60px] shrink-0 items-center gap-2.5 border-b border-border px-6 md:flex">
        <Icon icon={Folder01Icon} size={18} />
        <h1 className="text-[17px] font-semibold tracking-[-0.2px]">Projects</h1>
        {first && <span className="rounded-full bg-muted px-2 py-0.5 text-[12px] font-medium">{first.total}</span>}
        {mayCreate && (
          <Button icon={Add01Icon} onClick={() => setCreating(true)} className="ml-auto">
            New project
          </Button>
        )}
      </div>
      {first?.total === 0 ? (
        <div className="flex flex-1 items-center justify-center">
          <EmptyState
            icon={Folder01Icon}
            title="No projects yet"
            description={mayCreate ? "A project holds work items with their own statuses and codes." : "Projects that someone shares with you show up here."}
          >
            {mayCreate && (
              <Button size="small" onClick={() => setCreating(true)}>
                Create your first project
              </Button>
            )}
          </EmptyState>
        </div>
      ) : (
        <>
          <div className="flex h-[52px] shrink-0 items-center gap-2 border-b border-border px-4 md:px-6">
            <LeadFilter leads={first?.leads ?? []} value={lead} onChange={setLead} />
            <SearchField
              label="Search projects"
              placeholder="Search projects…"
              search={field}
              maxLength={80}
              className="ml-auto h-8 flex-1 text-[14px] md:max-w-60"
            />
            {mayCreate && (
              <button
                type="button"
                aria-label="New project"
                onClick={() => setCreating(true)}
                className="flex size-8 shrink-0 items-center justify-center rounded-md bg-primary text-primary-foreground md:hidden"
              >
                <Icon icon={Add01Icon} />
              </button>
            )}
          </div>
          <div className="flex flex-col gap-4 px-4 py-5 md:px-6">
            {query.isError && <Alert title="Couldn't load the projects">{query.error.message}</Alert>}
            {projects.length > 0 ? (
              <ul aria-label="Projects" className="grid grid-cols-1 gap-4 lg:grid-cols-2 xl:grid-cols-3">
                {projects.map((project) => (
                  <ProjectCard key={project.id} workspace={workspace} project={project} />
                ))}
              </ul>
            ) : (
              !query.isError && <p className="py-10 text-center text-[13px] text-muted-foreground">{query.isPending ? "Loading…" : "No project matches this search."}</p>
            )}
            <LoadMore query={query} />
          </div>
        </>
      )}
      {creating && <NewProjectModal user={user} workspace={workspace} onClose={() => setCreating(false)} />}
    </AppShell>
  );
}

function ProjectCard({ workspace, project }: { workspace: Workspace; project: ProjectItem }) {
  return (
    <li className="relative flex min-w-0 flex-col gap-3.5 rounded-lg border border-border bg-card p-4 transition-colors duration-150 hover:bg-accent">
      <div className="flex items-center gap-2.5">
        <ProjectTile id={project.id} />
        <div className="flex min-w-0 flex-col gap-px">
          <h2 className="truncate text-[15px] font-semibold">
            {/* The whole card is the link. */}
            <Link
              to="/$slug/projects/$project"
              params={{ slug: workspace.slug, project: project.identifier }}
              className="outline-none after:absolute after:inset-0 after:rounded-lg focus-visible:after:outline-2 focus-visible:after:outline-offset-2 focus-visible:after:outline-ring"
            >
              {project.name}
            </Link>
          </h2>
          <p className="truncate text-[12px] text-muted-foreground">
            {[project.identifier, count(project.item_count, "work item"), project.visibility === "private" && "Private"].filter(Boolean).join(" · ")}
          </p>
        </div>
      </div>
      <div className="flex items-center gap-2.5">
        <progress max={100} value={project.percent_done} aria-label={`Done in ${project.name}`} className="sr-only" />
        <span aria-hidden className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted">
          <span className="block h-full rounded-full bg-foreground" style={{ width: `${project.percent_done}%` }} />
        </span>
        <span className="text-[12px] font-medium">{project.percent_done}%</span>
      </div>
      <div className="flex h-6 items-center gap-2 text-[12px] text-muted-foreground">
        {project.lead && <Avatar id={project.lead.user_id} name={project.lead.name} size={24} />}
        <span className="min-w-0 flex-1 truncate">{project.lead ? `Lead · ${project.lead.name}` : "No lead"}</span>
        <span className="shrink-0">Updated {shortTimeAgo(project.updated_at)}</span>
      </div>
    </li>
  );
}

type LeadFilterProps = { leads: { user_id: string; name: string }[]; value: string; onChange: (lead: string) => void };

/** Looks like the filters of the design. Below it is the browser's own list. */
function LeadFilter({ leads, value, onChange }: LeadFilterProps) {
  const name = leads.find((lead) => lead.user_id === value)?.name;
  return (
    <div className="control relative flex h-[30px] max-w-[45%] shrink-0 items-center gap-1.5 px-2.5 text-[13px] font-medium hover:bg-accent">
      <Icon icon={PlusSignCircleIcon} size={14} className="text-muted-foreground" />
      <span className="truncate">{value ? `Lead: ${name ?? "…"}` : "Lead"}</span>
      <select
        aria-label="Filter by lead"
        value={value}
        onChange={(event) => onChange(event.target.value)}
        className="absolute inset-0 w-full cursor-pointer appearance-none opacity-0"
      >
        <option value="">Any lead</option>
        {leads.map((lead) => (
          <option key={lead.user_id} value={lead.user_id}>
            {lead.name}
          </option>
        ))}
      </select>
    </div>
  );
}
