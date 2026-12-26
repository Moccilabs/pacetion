import { RefreshIcon } from "@hugeicons/core-free-icons";
import type { Cycle, Project, User, Workspace } from "../../api/client";
import { AppShell } from "../../components/app-shell";
import { buttonClass } from "../../components/button";
import { Icon } from "../../components/icon";
import { InviteButton } from "../members/invite-button";
import { CycleCard, WorkItemsLink } from "./card";

/** A cycle that is completed, with its numbers as they were then. */
export function CompletedCycleScreen({ user, workspace, project, cycle }: { user: User; workspace: Workspace; project: Project; cycle: Cycle }) {
  const place = { slug: workspace.slug, project };
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title={cycle.name}
      section="projects"
      project={project}
      parent={<span className="max-w-60 truncate">{project.name}</span>}
      actions={<InviteButton workspace={workspace} />}
    >
      <title>{`${cycle.name} · ${project.name} · Pacetion`}</title>
      <div className="flex min-h-[60px] shrink-0 items-center gap-2.5 border-b border-border px-4 md:px-6">
        <Icon icon={RefreshIcon} size={18} className="text-destructive" />
        <h1 className="min-w-0 truncate text-[17px] font-semibold tracking-[-0.2px]">{cycle.name}</h1>
      </div>
      <div className="p-4 md:p-6">
        <CycleCard
          place={place}
          cycle={cycle}
          timezone={user.timezone}
          renderActions={(shown) => <WorkItemsLink place={place} cycle={shown} className={buttonClass({ variant: "outline", size: "small" })} />}
        />
      </div>
    </AppShell>
  );
}
