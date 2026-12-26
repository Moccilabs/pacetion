import { Add01Icon, Archive01Icon, CheckListIcon, Download01Icon, MoreHorizontalIcon, ReloadIcon, Share01Icon, Tick02Icon } from "@hugeicons/core-free-icons";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import type { Project, ProjectOverview, User, Workspace } from "../../api/client";
import { overviewQuery } from "../../api/queries";
import { AppShell } from "../../components/app-shell";
import { Avatar } from "../../components/avatar";
import { Button, buttonClass } from "../../components/button";
import { useCopy } from "../../components/copy";
import { Alert, EmptyState } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { Menu, MenuItem } from "../../components/menu";
import { useToast } from "../../components/toast";
import { canManageProject } from "../../roles";
import { InviteButton } from "../members/invite-button";
import { useAccessCheck } from "../members/table-parts";
import { useNewWorkItem } from "../work-items/new-work-item";
import { useArchiveProject } from "./archive";
import { ProjectTile } from "./project-tile";

type OverviewProps = { user: User; workspace: Workspace; project: Project };

/** How a project is doing: the page that every link to it leads to. */
export function ProjectOverviewScreen({ user, workspace, project }: OverviewProps) {
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title="Overview"
      section="projects"
      project={project}
      parent={<span className="max-w-60 truncate">{project.name}</span>}
      actions={
        <>
          <a href={`/api/v1/workspaces/${encodeURIComponent(workspace.slug)}/projects/${project.id}/export`} download className={buttonClass({ variant: "outline" })}>
            <Icon icon={Download01Icon} />
            Export
          </a>
          <InviteButton workspace={workspace} />
        </>
      }
    >
      <title>{`${project.name} · Pacetion`}</title>
      <Overview workspace={workspace} project={project} />
    </AppShell>
  );
}

function Overview({ workspace, project }: Omit<OverviewProps, "user">) {
  const { slug } = workspace;
  const query = useQuery(overviewQuery(slug, project.id));
  useAccessCheck(query.error);
  const { data: overview, error } = query;
  return (
    <>
      <div className="flex shrink-0 flex-col items-start gap-[18px] px-4 pt-6 md:px-7">
        <Heading slug={slug} project={project} />
        <div className="flex min-h-6 max-w-full flex-wrap items-center gap-x-5 gap-y-2">
          <span className="flex min-w-0 items-center gap-2 text-[13px]">
            <span className="text-muted-foreground">Lead</span>
            <Lead lead={project.lead} />
          </span>
          {overview && <Faces overview={overview} />}
        </div>
        <Pages slug={slug} project={project} total={overview?.total} />
      </div>
      <div className="flex flex-1 flex-col xl:flex-row">
        <div className="flex min-w-0 flex-1 flex-col px-4 py-6 md:p-7">
          {overview ? (
            <Progress overview={overview} />
          ) : error ? (
            <Alert
              title="Couldn't load the overview"
              action={
                <Button variant="outline" size="small" icon={ReloadIcon} loading={query.isFetching} onClick={() => void query.refetch()}>
                  Try again
                </Button>
              }
            >
              {error.message}
            </Alert>
          ) : (
            <div aria-hidden className="h-[173px] animate-pulse rounded-lg border border-border bg-muted" />
          )}
        </div>
        <aside aria-label="About the project" className="flex shrink-0 flex-col gap-0.5 border-border px-5 py-6 md:max-xl:border-t xl:w-80 xl:border-l">
          <h2 className={asideHeading}>Properties</h2>
          <div className="flex h-[34px] items-center gap-3 text-[13px]">
            <span className="w-[88px] shrink-0 text-muted-foreground">Lead</span>
            <span className="flex min-w-0 items-center gap-2 px-2">
              <Lead lead={project.lead} />
            </span>
          </div>
          <hr className="my-3 border-border" />
          {overview && <Members slug={slug} project={project} overview={overview} />}
        </aside>
      </div>
    </>
  );
}

const asideHeading = "flex h-8 items-center text-[12px] font-semibold tracking-[0.4px] text-muted-foreground uppercase";

function Heading({ slug, project }: { slug: string; project: Project }) {
  const openNew = useNewWorkItem();
  const { state, copy } = useCopy();
  const archive = useArchiveProject(slug, project);
  const toast = useToast();
  return (
    <div className="flex w-full flex-col items-start gap-3 md:flex-row md:flex-wrap md:items-center md:gap-3.5 lg:flex-nowrap">
      <ProjectTile id={project.id} large />
      <div className="flex w-full min-w-0 flex-1 flex-col gap-[3px] md:max-lg:basis-3/4">
        <h1 className="text-[24px] leading-[normal] font-semibold tracking-[-0.6px] break-words">{project.name}</h1>
        {project.description && <p className="text-[14px] leading-[normal] break-words whitespace-pre-line text-muted-foreground">{project.description}</p>}
      </div>
      <Button variant="outline" icon={state === "copied" ? Tick02Icon : Share01Icon} onClick={() => copy(`${window.location.origin}/${slug}/projects/${project.identifier}`)}>
        <span aria-live="polite">{{ idle: "Share", copied: "Link copied", failed: "Couldn't copy" }[state]}</span>
      </Button>
      <Button icon={Add01Icon} onClick={() => openNew?.()}>
        New work item
      </Button>
      {canManageProject(project) && (
        <Menu
          label={`Actions for ${project.name}`}
          triggerClassName="flex size-9 shrink-0 items-center justify-center rounded-md border border-border text-muted-foreground transition-colors duration-150 hover:bg-accent"
          trigger={<Icon icon={MoreHorizontalIcon} />}
        >
          <MenuItem
            disabled={archive.isPending}
            onClick={() => archive.mutate(undefined, { onError: (error) => toast({ failed: true, title: `Couldn't archive ${project.name}`, description: error.message }) })}
          >
            <Icon icon={Archive01Icon} size={14} />
            Archive project
          </MenuItem>
        </Menu>
      )}
    </div>
  );
}

function Lead({ lead }: Pick<Project, "lead">) {
  if (!lead) return <span className="font-medium">Nobody</span>;
  return (
    <>
      <Avatar id={lead.user_id} name={lead.name} size={22} />
      <span className="truncate font-medium">{lead.name}</span>
    </>
  );
}

/** How many people the row above the tabs shows. */
const faces = 4;

function Faces({ overview: { members, member_total: total } }: { overview: ProjectOverview }) {
  return (
    <span className="flex items-center gap-2 text-[13px]">
      <span className="text-muted-foreground">Members</span>
      <span aria-hidden className="flex">
        {members.slice(0, faces).map((person) => (
          <span key={person.user_id} className="rounded-full bg-background p-px not-first:-ml-2">
            <Avatar id={person.user_id} name={person.name} size={24} />
          </span>
        ))}
        {total > faces && (
          <span className="-ml-2 rounded-full bg-background p-px">
            <span className="flex h-6 min-w-6 items-center justify-center rounded-full bg-muted px-1 text-[9px] font-semibold text-muted-foreground">+{total - faces}</span>
          </span>
        )}
      </span>
      <span className="sr-only">{total}</span>
    </span>
  );
}

const page = "flex h-11 shrink-0 items-center gap-2 border-b-2 border-transparent px-0.5 text-[14px] font-medium text-muted-foreground transition-colors duration-150 hover:text-foreground";

function Pages({ slug, project, total }: { slug: string; project: Project; total: number | undefined }) {
  const params = { slug, project: project.identifier };
  return (
    <nav aria-label="Project" className="flex w-full gap-6 overflow-x-auto border-b border-border">
      <Link to="/$slug/projects/$project" params={params} activeOptions={{ exact: true }} className={`${page} border-foreground! text-foreground!`}>
        Overview
      </Link>
      <Link to="/$slug/projects/$project/work-items" params={params} className={page}>
        Work items
        {total !== undefined && <span className="flex h-[18px] items-center rounded-full bg-muted px-1.5 text-[11px]">{total}</span>}
      </Link>
      <Link to="/$slug/projects/$project/cycles" params={params} className={page}>
        Cycles
      </Link>
      <Link to="/$slug/projects/$project/views" params={params} className={page}>
        Views
      </Link>
      <Link to="/$slug/projects/$project/pages" params={params} className={page}>
        Pages
      </Link>
      {canManageProject(project) && (
        <Link to="/$slug/settings/projects/$project" params={params} className={page}>
          Settings
        </Link>
      )}
    </nav>
  );
}

const parts = [
  { key: "completed", name: "Completed", color: "bg-success" },
  { key: "in_progress", name: "In progress", color: "bg-chart-1" },
  { key: "not_started", name: "Not started", color: "bg-chart-4" },
  { key: "overdue", name: "Overdue", color: "bg-destructive" },
] as const;

function Progress({ overview }: { overview: ProjectOverview }) {
  const openNew = useNewWorkItem();
  if (overview.total === 0) {
    return (
      <div className="flex flex-1 items-center justify-center">
        <EmptyState icon={CheckListIcon} title="No work items yet" description="The progress of the project shows up here.">
          <Button icon={Add01Icon} onClick={() => openNew?.()}>
            New work item
          </Button>
        </EmptyState>
      </div>
    );
  }
  return (
    <section aria-label="Progress" className="@container flex flex-col gap-[18px] rounded-lg border border-border bg-card p-4 md:p-[22px]">
      <div className="flex items-end gap-2.5">
        <p className="text-[26px] leading-none font-semibold tracking-[-0.8px] @md:text-[40px] @md:tracking-[-1.5px]">{overview.completed.percent}%</p>
        <div className="flex flex-col gap-0.5">
          <p className="text-[14px] leading-[normal] font-medium">complete</p>
          <p className="text-[13px] leading-[normal] text-muted-foreground">
            {overview.completed.count} of {overview.total} work {overview.total === 1 ? "item" : "items"}
          </p>
        </div>
      </div>
      <div aria-hidden className="flex h-2.5 gap-[3px] overflow-hidden rounded-full">
        {parts.map(({ key, color }) => overview[key].count > 0 && <span key={key} className={`min-w-1 basis-0 ${color}`} style={{ flexGrow: overview[key].count }} />)}
      </div>
      <dl className="flex flex-col gap-4 @md:flex-row">
        {parts.map(({ key, name, color }) => (
          <div key={key} className="flex flex-1 flex-col gap-1">
            <dt className="flex items-center gap-1.5 text-[12px] leading-[normal] text-muted-foreground">
              <span aria-hidden className={`size-2 rounded-full ${color}`} />
              {name}
            </dt>
            <dd className="flex items-baseline gap-1.5">
              <span className="text-[20px] leading-[normal] font-semibold tracking-[-0.6px]">{overview[key].count}</span>{" "}
              <span className="text-[12px] leading-[normal] text-muted-foreground">{overview[key].percent}%</span>
            </dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

/** How many people the list has before someone asks for all. */
const firstMembers = 8;

function Members({ slug, project, overview: { members, member_total: total } }: { slug: string; project: Project; overview: ProjectOverview }) {
  const [all, setAll] = useState(false);
  const shown = all ? members : members.slice(0, firstMembers);
  return (
    <section aria-labelledby="project-members" className="flex flex-col gap-0.5">
      <div className="flex items-center justify-between">
        <h2 id="project-members" className={asideHeading}>
          Members · {total}
        </h2>
        {canManageProject(project) && (
          <Link
            to="/$slug/settings/projects/$project"
            params={{ slug, project: project.identifier }}
            hash="people"
            aria-label="Add people"
            className="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
          >
            <Icon icon={Add01Icon} />
          </Link>
        )}
      </div>
      <ul className="flex flex-col gap-0.5">
        {shown.map((person) => (
          <li key={person.user_id} className="flex h-10 items-center gap-2.5 px-1">
            <Avatar id={person.user_id} name={person.name} size={28} />
            <span className="flex min-w-0 flex-col leading-[normal]">
              <span className="truncate text-[13px] font-medium">{person.name}</span>
              {(person.title || person.is_lead) && <span className="truncate text-[12px] text-muted-foreground">{person.title || "Lead"}</span>}
            </span>
          </li>
        ))}
      </ul>
      {!all && members.length > firstMembers && (
        <Button variant="ghost" size="small" onClick={() => setAll(true)} className="self-start">
          Show all
        </Button>
      )}
      {all && total > members.length && <p className="px-1 text-[12px] text-muted-foreground">and {total - members.length} more</p>}
    </section>
  );
}
