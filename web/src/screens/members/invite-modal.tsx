import { useState } from "react";
import type { Invite, Workspace } from "../../api/client";
import { useSendsEmail } from "../../api/queries";
import { Button } from "../../components/button";
import { Modal, ModalActions } from "../../components/modal";
import { InviteLinks, InviteRows, passLinksOn, useInviteForm, useInviteLabel } from "../../invite-form";
import { JoinLink } from "../../join-link";

type InviteModalProps = { workspace: Workspace; onClose: () => void; onSent: () => void };

export function InviteModal({ workspace, onClose, onSent }: InviteModalProps) {
  const sendsEmail = useSendsEmail();
  const [created, setCreated] = useState<Invite[]>([]);
  const form = useInviteForm(workspace, (invites) => (sendsEmail ? onSent() : setCreated(invites)));
  const label = useInviteLabel(form);
  if (created.length > 0) return <InviteLinksModal key="links" invites={created} onClose={onSent} />;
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

/** The links of new invites, for an installation that sends no email. */
export function InviteLinksModal({ invites, onClose }: { invites: Invite[]; onClose: () => void }) {
  return (
    <Modal title="Share the invite links" description={passLinksOn} onClose={onClose}>
      <InviteLinks invites={invites} />
      <ModalActions>
        <Button onClick={onClose}>Done</Button>
      </ModalActions>
    </Modal>
  );
}
