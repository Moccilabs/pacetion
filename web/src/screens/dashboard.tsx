import { CheckListIcon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import type { User, Workspace } from "../api/client";
import { projectsQuery } from "../api/queries";
import { AppShell } from "../components/app-shell";
import { Button, buttonClass } from "../components/button";
import { Alert, EmptyState } from "../components/feedback";
import { can } from "../roles";
import { useAccessCheck } from "./members/table-parts";
import { NewProjectModal } from "./projects/new-project-modal";

export function DashboardScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const [creating, setCreating] = useState(false);
  const query = useInfiniteQuery(projectsQuery(workspace.slug));
  useAccessCheck(query.error);
  const total = query.data?.pages[0]?.total;
  const mayCreate = can(workspace, "project.create");
  const first = mayCreate ? "Create your first project so everyone starts in the same place." : "Projects show up here once someone shares one with you.";
  const next = total === 0 ? first : "Your workspace is ready. Open a project to see what your team works on.";
  return (
    <AppShell user={user} workspace={workspace} title="Dashboard">
      <title>{`Dashboard · ${workspace.name} · Pacetion`}</title>
      <div className="flex flex-1 items-center justify-center">
        <EmptyState
          icon={CheckListIcon}
          title={`Welcome to ${workspace.name}`}
          description={total === undefined ? "Your workspace is ready." : next}
        >
          {total === undefined && query.isError && (
            <>
              <Alert title="Couldn't load the projects">{query.error.message}</Alert>
              <Button variant="outline" size="small" loading={query.isFetching} onClick={() => void query.refetch()}>
                Try again
              </Button>
            </>
          )}
          {total === 0 && mayCreate && (
            <Button size="small" onClick={() => setCreating(true)}>
              Create your first project
            </Button>
          )}
          {total !== undefined && total > 0 && (
            <Link to="/$slug/projects" params={{ slug: workspace.slug }} className={buttonClass({ size: "small" })}>
              Go to projects
            </Link>
          )}
        </EmptyState>
      </div>
      {creating && <NewProjectModal user={user} workspace={workspace} onClose={() => setCreating(false)} />}
    </AppShell>
  );
}
