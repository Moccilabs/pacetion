import { Link } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { type ApiError, onPlanRefusal, type PlanLimit, type Workspace } from "../api/client";
import { Button, buttonClass } from "../components/button";
import { Modal, ModalActions } from "../components/modal";
import { fileSize } from "../file-size";
import { can } from "../roles";
import { count } from "../time";

type Text = {
  /** "The Free plan has …" */
  has: (max: number) => string;
  /** "Acme has …" */
  uses: (used: number) => string;
  /** "Upgrade to …" */
  toDo: string;
  stays: string;
};

const number = (n: number) => n.toLocaleString("en");
const texts: Record<PlanLimit["kind"], Text> = {
  seats: {
    has: (max) => count(max, "member"),
    uses: number,
    toDo: "invite more people",
    stays: "Everyone who is here can work on as before, and guests with an open invite can still be removed.",
  },
  projects: {
    has: (max) => count(max, "project"),
    uses: number,
    toDo: "add more projects",
    stays: "All projects that are here work on as before. Archiving one makes room for another.",
  },
  storage: {
    has: (max) => `${fileSize(max)} of files`,
    uses: fileSize,
    toDo: "add larger or more files",
    stays: "All files that are here stay, and can still be opened, downloaded and deleted.",
  },
};

/** Says why the plan of the workspace refused something, and what to do about it. What was asked for stays open below it. */
export function PlanNotice({ workspace }: { workspace: Workspace }) {
  const [error, setError] = useState<ApiError>();
  useEffect(() => onPlanRefusal(setError), []);
  if (!error) return null;
  const close = () => setError(undefined);
  const isOwner = can(workspace, "billing.manage");
  const { limit } = error;
  const text = limit && texts[limit.kind];
  const [title, description] = text
    ? [`The ${limit.plan} plan has ${text.has(limit.max)}`, `${workspace.name} has ${text.uses(limit.used)}. ${isOwner ? "Upgrade" : "Ask an owner to upgrade"} to ${text.toDo}.`]
    : ["Your plan doesn't include this", error.message];
  return (
    <Modal title={title} description={description} onClose={close}>
      {text && <p className="text-[13px] leading-5">{text.stays}</p>}
      <ModalActions>
        <Button variant="outline" onClick={close}>
          {isOwner ? "Cancel" : "Close"}
        </Button>
        {isOwner && (
          <Link
            to="/$slug/settings/$page"
            params={{ slug: workspace.slug, page: "billing" }}
            onClick={() => {
              closeDialogs();
              close();
            }}
            className={buttonClass({})}
          >
            See plans
          </Link>
        )}
      </ModalActions>
    </Modal>
  );
}

/** The form that asked for more can be open on the page with the plans itself, which would stay behind it. */
function closeDialogs() {
  for (const dialog of document.querySelectorAll("dialog[open]")) dialog.dispatchEvent(new Event("cancel", { cancelable: true }));
}
