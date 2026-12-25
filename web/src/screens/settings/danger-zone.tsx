import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouter } from "@tanstack/react-router";
import { type FormEvent, useEffect, useState } from "react";
import { api, type User, type Workspace } from "../../api/client";
import { firstWorkspaceQuery, membersQuery } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { SelectField, TextField } from "../../components/field";
import { Modal, ModalActions } from "../../components/modal";
import { roles } from "../../roles";
import { isDenied } from "../members/table-parts";
import { Card, SettingRow } from "./settings-page";

export function DangerZone({ user, workspace, onDenied }: { user: User; workspace: Workspace; onDenied: () => Promise<void> }) {
  const [open, setOpen] = useState<"transfer" | "delete">();
  const close = () => setOpen(undefined);
  return (
    <Card id="danger-zone" title="Danger zone" description="Irreversible actions. Proceed with care." tone="danger">
      <div className="px-4 pb-1 sm:px-6">
        <SettingRow title="Transfer ownership" description="Make another member the owner of this workspace.">
          <Button variant="outline" size="small" onClick={() => setOpen("transfer")}>
            Transfer
          </Button>
        </SettingRow>
        <SettingRow title="Delete workspace" description={`Permanently delete ${workspace.name} and all of its data.`}>
          <Button variant="destructive" size="small" onClick={() => setOpen("delete")}>
            Delete workspace
          </Button>
        </SettingRow>
      </div>
      {open === "transfer" && <TransferModal user={user} workspace={workspace} onClose={close} onDenied={onDenied} />}
      {open === "delete" && <DeleteModal workspace={workspace} onClose={close} onDenied={onDenied} />}
    </Card>
  );
}

type ModalProps = { workspace: Workspace; onClose: () => void; onDenied: () => Promise<void> };

function TransferModal({ user, workspace, onClose, onDenied }: ModalProps & { user: User }) {
  const router = useRouter();
  const queryClient = useQueryClient();
  const [chosen, setChosen] = useState("");
  const { data, error, hasNextPage, isFetching, fetchNextPage } = useInfiniteQuery(membersQuery(workspace.slug, { search: "", role: "" }));
  // Everyone has to be in the list, however many pages that takes.
  useEffect(() => {
    if (hasNextPage && !isFetching && !error) void fetchNextPage();
  }, [hasNextPage, isFetching, error, fetchNextPage]);
  const others = data?.pages.flatMap((page) => page.items).filter((member) => member.user_id !== user.id) ?? [];

  const transfer = useMutation({
    mutationFn: () => api.POST("/api/v1/workspaces/{slug}/transfer", { params: { path: { slug: workspace.slug } }, body: { user_id: chosen } }),
    onSuccess: async () => {
      onClose();
      await Promise.all([router.invalidate(), queryClient.invalidateQueries({ queryKey: ["workspaces"] })]);
    },
    onError: async (failure) => {
      // The member may be gone, or the user is no longer the owner.
      if (isDenied(failure)) await Promise.all([onDenied(), queryClient.invalidateQueries({ queryKey: ["workspaces", "members"] })]);
    },
  });
  const problem = transfer.error ?? error;
  const nobody = data !== undefined && !hasNextPage && others.length === 0;

  return (
    <Modal
      compact
      title="Transfer ownership"
      description={`The new owner can do everything in ${workspace.name}. You become an Admin right away, and only they can make you an owner again.`}
      onClose={onClose}
    >
      <form
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          transfer.mutate();
        }}
        className="flex flex-col gap-5"
      >
        {problem && <Alert title={transfer.error ? "Couldn't transfer the workspace" : "Couldn't load the members"}>{problem.message}</Alert>}
        <SelectField
          label="New owner"
          value={chosen}
          disabled={others.length === 0}
          help={nobody && "Nobody else is in this workspace yet. Invite someone first."}
          onChange={(event) => setChosen(event.target.value)}
        >
          <option value="">Choose a member</option>
          {others.map((member) => (
            <option key={member.user_id} value={member.user_id}>
              {`${member.name} (${member.email}) · ${roles[member.role].name}`}
            </option>
          ))}
        </SelectField>
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" disabled={chosen === ""} loading={transfer.isPending}>
            Transfer ownership
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}

function DeleteModal({ workspace, onClose, onDenied }: ModalProps) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const router = useRouter();
  const [typed, setTyped] = useState("");
  const matches = typed.trim() === workspace.name;
  const remove = useMutation({
    mutationFn: () => api.POST("/api/v1/workspaces/{slug}/archive", { params: { path: { slug: workspace.slug } }, body: { name: typed.trim() } }),
    onSuccess: async () => {
      queryClient.removeQueries({ queryKey: firstWorkspaceQuery.queryKey });
      await navigate({ to: "/" });
      queryClient.removeQueries({ queryKey: ["workspaces"], type: "inactive" });
    },
    // The name or the role of the user may have changed since the page was opened.
    onError: (failure) => (isDenied(failure) ? onDenied() : router.invalidate()),
  });
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (matches) remove.mutate();
  };
  return (
    <Modal
      compact
      title="Delete workspace?"
      description={`${workspace.name} disappears for everyone right away. For 90 days, the person who manages this Pacetion installation can restore it. After that, it is deleted for good, with all of its data.`}
      onClose={onClose}
    >
      <form noValidate onSubmit={submit} className="flex flex-col gap-5">
        {remove.isError && <Alert title="Couldn't delete the workspace">{remove.error.message}</Alert>}
        <TextField
          label={`Type “${workspace.name}” to confirm`}
          name="name"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          value={typed}
          onChange={(event) => setTyped(event.target.value)}
        />
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="destructive" disabled={!matches} loading={remove.isPending}>
            Delete workspace
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}
