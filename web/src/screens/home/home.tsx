import { UserCircleIcon } from "@hugeicons/core-free-icons";
import { useNavigate } from "@tanstack/react-router";
import type { User, Workspace } from "../../api/client";
import { AppShell } from "../../components/app-shell";
import { Icon } from "../../components/icon";
import { InviteButton } from "../members/invite-button";
import { type HomeSearch, parseHomeSearch } from "./period";
import { Summary } from "./summary";

/** The first page of a workspace: what the user has to do, in all projects that they see. */
export function HomeScreen({ user, workspace, search }: { user: User; workspace: Workspace; search: HomeSearch }) {
  const navigate = useNavigate();
  return (
    <AppShell user={user} workspace={workspace} title="Home" actions={<InviteButton workspace={workspace} />}>
      <title>{`Home · ${workspace.name} · Pacetion`}</title>
      <Summary
        user={user}
        workspace={workspace}
        search={search}
        onChange={(next) => void navigate({ to: "/$slug", params: { slug: workspace.slug }, search: parseHomeSearch(next), replace: true })}
        heading={<PageHeading>Home</PageHeading>}
      />
    </AppShell>
  );
}

export function PageHeading({ children }: { children: string }) {
  return (
    <div className="flex h-[60px] shrink-0 items-center gap-2.5 border-b border-border px-4 max-md:hidden md:px-6">
      <Icon icon={UserCircleIcon} size={18} />
      <h1 className="text-[17px] font-semibold tracking-[-0.2px]">{children}</h1>
    </div>
  );
}
