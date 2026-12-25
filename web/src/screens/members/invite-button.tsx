import { UserAdd01Icon } from "@hugeicons/core-free-icons";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import type { Workspace } from "../../api/client";
import { Button } from "../../components/button";
import { can } from "../../roles";
import { InviteModal } from "./invite-modal";

/** For the header of any page, if the user may invite people. */
export function InviteButton({ workspace }: { workspace: Workspace }) {
  const navigate = useNavigate();
  const [inviting, setInviting] = useState(false);
  if (!can(workspace, "member.manage")) return null;
  return (
    <>
      <Button icon={UserAdd01Icon} onClick={() => setInviting(true)}>
        Invite
      </Button>
      {inviting && (
        <InviteModal
          workspace={workspace}
          onClose={() => setInviting(false)}
          onSent={() => {
            setInviting(false);
            void navigate({ to: "/$slug/settings/members", params: { slug: workspace.slug }, search: { tab: "invites" } });
          }}
        />
      )}
    </>
  );
}
