import { UserAdd01Icon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import type { Invite, User, Workspace } from "../api/client";
import { invitesQuery, membersQuery, useSendsEmail } from "../api/queries";
import { AppShell } from "../components/app-shell";
import { Button } from "../components/button";
import { Modal, ModalActions } from "../components/modal";
import { Tabs } from "../components/tabs";
import { InviteLinks, InviteRows, passLinksOn, useInviteForm, useInviteLabel } from "../invite-form";
import { JoinLink } from "../join-link";
import { can } from "../roles";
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

type InviteModalProps = { workspace: Workspace; onClose: () => void; onSent: () => void };

function InviteModal({ workspace, onClose, onSent }: InviteModalProps) {
  const sendsEmail = useSendsEmail();
  const [created, setCreated] = useState<Invite[]>([]);
  const form = useInviteForm(workspace, (invites) => (sendsEmail ? onSent() : setCreated(invites)));
  const label = useInviteLabel(form);
  if (created.length > 0) {
    return (
      <Modal key="links" title="Share the invite links" description={passLinksOn} onClose={onSent}>
        <InviteLinks invites={created} />
        <ModalActions>
          <Button onClick={onSent}>Done</Button>
        </ModalActions>
      </Modal>
    );
  }
  return (
    <Modal
      key="form"
      title="Invite members"
      description={`They'll join ${workspace.name} with the role you choose. Invites expire in 7 days.`}
      onClose={onClose}
    >
      <form noValidate onSubmit={form.submit} className="flex flex-col gap-5">
        <InviteRows form={form} />
        <JoinLink workspace={workspace} />
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" disabled={form.filled === 0} loading={form.isPending}>
            {label}
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}
