import { CheckListIcon } from "@hugeicons/core-free-icons";
import type { User, Workspace } from "../api/client";
import { AppShell } from "../components/app-shell";
import { EmptyState } from "../components/feedback";

export function DashboardScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  return (
    <AppShell user={user} workspace={workspace} title="Dashboard">
      <title>{`Dashboard · ${workspace.name} · Pacetion`}</title>
      <div className="flex flex-1 items-center justify-center">
        <EmptyState
          icon={CheckListIcon}
          title={`Welcome to ${workspace.name}`}
          description="Your workspace is ready. Your team's work will show up here."
        />
      </div>
    </AppShell>
  );
}
