import { UserAdd01Icon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import type { User, Workspace } from "../api/client";
import { invitesQuery, membersQuery } from "../api/queries";
import { AppShell } from "../components/app-shell";
import { Button } from "../components/button";
import { Tabs } from "../components/tabs";
import { can } from "../roles";
import { InviteModal } from "./members/invite-modal";
import { MemberTable } from "./members/member-table";
import { PendingInvites } from "./members/pending-invites";
import { RolePermissions } from "./members/role-permissions";

type Tab = "members" | "invites";

export function MembersScreen({ user, workspace, tab }: { user: User; workspace: Workspace; tab: Tab }) {
  const navigate = useNavigate();
  const [inviting, setInviting] = useState(false);
  const canInvite = can(workspace, "member.manage");
  const active = canInvite ? tab : "members";
  const members = useInfiniteQuery(membersQuery(workspace.slug, { search: "", role: "" }));
  const invites = useInfiniteQuery({ ...invitesQuery(workspace.slug, { search: "", role: "" }), enabled: canInvite });
  const open = (next: Tab) => navigate({ to: "/$slug/settings/members", params: { slug: workspace.slug }, search: next === "invites" ? { tab: next } : {} });

  const tabs: { id: Tab; label: string; count?: number | undefined }[] = [{ id: "members", label: "Members", count: members.data?.pages[0]?.total }];
  if (canInvite) tabs.push({ id: "invites", label: "Pending invites", count: invites.data?.pages[0]?.total });

  return (
    <AppShell
      user={user}
      workspace={workspace}
      title="Members"
      section="settings"
      actions={
        canInvite && (
          <Button icon={UserAdd01Icon} onClick={() => setInviting(true)}>
            Invite
          </Button>
        )
      }
    >
      <title>{`Members · ${workspace.name} · Pacetion`}</title>
      <div className="flex flex-wrap items-start justify-between gap-3 px-4 pt-7 lg:px-10">
        <div className="flex min-w-0 flex-col gap-1">
          <h1 className="text-[24px] font-semibold tracking-[-0.5px]">Members & roles</h1>
          <p className="text-[14px] break-words text-muted-foreground">Manage who has access to {workspace.name} and what they can do.</p>
        </div>
        {canInvite && (
          <Button icon={UserAdd01Icon} onClick={() => setInviting(true)}>
            Invite members
          </Button>
        )}
      </div>
      <Tabs label="Members & roles" tabs={tabs} active={active} onChange={(next) => void open(next)}>
        {active === "members" ? (
          <>
            <MemberTable user={user} workspace={workspace} />
            <RolePermissions workspace={workspace} />
          </>
        ) : (
          <PendingInvites workspace={workspace} />
        )}
      </Tabs>
      {inviting && (
        <InviteModal
          workspace={workspace}
          onClose={() => setInviting(false)}
          onSent={() => {
            setInviting(false);
            void open("invites");
          }}
        />
      )}
    </AppShell>
  );
}
