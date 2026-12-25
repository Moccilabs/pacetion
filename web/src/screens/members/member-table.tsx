import { MoreHorizontalIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouter } from "@tanstack/react-router";
import { useState } from "react";
import { api, type Member, type User, type Workspace } from "../../api/client";
import { firstWorkspaceQuery, membersQuery, rolesQuery } from "../../api/queries";
import { Avatar } from "../../components/avatar";
import { Badge } from "../../components/badge";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Checkbox } from "../../components/field";
import { Icon } from "../../components/icon";
import { Menu, MenuItem } from "../../components/menu";
import { Modal, ModalActions } from "../../components/modal";
import { Select } from "../../components/select";
import { Cell, type Column, Row, Table } from "../../components/table";
import { can, canManage, manageableRoles, type Role, roles } from "../../roles";
import { count, isOnline, lastActive } from "../../time";
import { isDenied, ListToolbar, LoadMore, TableMessage, useAccessCheck, useListFilter } from "./table-parts";

type Change = { people: Member[]; role: Role } | { people: Member[]; role: null };
type Failure = { person: Member; error: Error };

/** Changes or removes members one by one, and reports those for whom it failed. */
function useMemberChange(workspace: Workspace) {
  const queryClient = useQueryClient();
  const router = useRouter();
  return useMutation({
    mutationFn: async ({ people, role }: Change) => {
      const failures: Failure[] = [];
      for (const person of people) {
        const params = { path: { slug: workspace.slug, user_id: person.user_id } };
        try {
          // One after the other: the server would make them wait for each other anyway.
          // oxlint-disable-next-line no-await-in-loop
          await (role
            ? api.PATCH("/api/v1/workspaces/{slug}/members/{user_id}", { params, body: { role, version: person.version } })
            : api.DELETE("/api/v1/workspaces/{slug}/members/{user_id}", { params }));
        } catch (error) {
          failures.push({ person, error: error instanceof Error ? error : new Error(String(error)) });
        }
      }
      return failures;
    },
    onSettled: async (failures) => {
      // What this user may do has changed since the page was opened.
      if (failures?.some(({ error }) => isDenied(error))) await router.invalidate();
      await Promise.all(["members", "invites", "join-link"].map((kind) => queryClient.invalidateQueries({ queryKey: ["workspaces", kind, workspace.slug] })));
    },
  });
}

export function MemberTable({ user, workspace }: { user: User; workspace: Workspace }) {
  const list = useListFilter();
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [removing, setRemoving] = useState<Member[]>([]);
  const [leaving, setLeaving] = useState(false);

  const query = useInfiniteQuery({ ...membersQuery(workspace.slug, list.filter), placeholderData: keepPreviousData });
  useAccessCheck(query.error);
  const members = query.data?.pages.flatMap((page) => page.items) ?? [];
  const change = useMemberChange(workspace);
  const run = (next: Change) =>
    change.mutate(next, {
      // Whoever failed stays selected, so that it can be tried again.
      onSuccess: (failures) => {
        if (next.people.length > 1) setSelected(new Set(failures.map(({ person }) => person.user_id)));
      },
    });

  const manages = can(workspace, "member.manage");
  const selectable = (member: Member) => member.user_id !== user.id && canManage(workspace, member);
  const choices = members.filter(selectable);
  const chosen = choices.filter((member) => selected.has(member.user_id));
  const toggle = (member: Member, on: boolean) => {
    const next = new Set(selected);
    if (on) next.add(member.user_id);
    else next.delete(member.user_id);
    setSelected(next);
  };

  const columns: Column[] = [{ name: "Member" }, { name: "Role", width: 152 }, { name: "Last active", width: 132 }];
  if (manages) {
    const all = (
      <Checkbox
        label="Select everyone"
        hideLabel
        disabled={choices.length === 0}
        checked={choices.length > 0 && chosen.length === choices.length}
        onChange={(event) => setSelected(new Set(event.target.checked ? choices.map((member) => member.user_id) : []))}
      />
    );
    columns.unshift({ name: "Select", heading: all, width: 64 });
  }
  columns.push({ name: "Actions", heading: <span className="sr-only">Actions</span>, width: 48 });

  return (
    <>
      <ListToolbar list={list} searchLabel="Search by name or email" />
      {query.isError && <Alert title="Couldn't load the members">{query.error.message}</Alert>}
      <Failures change={change.data && change.variables ? { failures: change.data, ...change.variables } : undefined} />
      <Table label="Members" columns={columns} minWidth={manages ? 660 : 600}>
        {members.map((member) => (
          <MemberRow
            key={member.user_id}
            workspace={workspace}
            member={member}
            isUser={member.user_id === user.id}
            selection={manages ? { possible: selectable(member), on: selected.has(member.user_id) && selectable(member), set: (on) => toggle(member, on) } : undefined}
            changingTo={change.isPending && change.variables.people.includes(member) ? change.variables.role : null}
            busy={change.isPending}
            onRole={(next) => run({ people: [member], role: next })}
            onRemove={() => setRemoving([member])}
            onLeave={() => setLeaving(true)}
          />
        ))}
        {members.length === 0 && <TableMessage columns={columns.length}>{query.isPending ? "Loading…" : "Nobody matches this search."}</TableMessage>}
      </Table>
      <LoadMore query={query} />
      {chosen.length > 0 && (
        <BulkBar
          selected={chosen.length}
          roles={manageableRoles(workspace)}
          busy={change.isPending}
          onRole={(next) => run({ people: chosen, role: next })}
          onRemove={() => setRemoving(chosen)}
        />
      )}
      {removing.length > 0 && (
        <RemoveModal
          workspace={workspace}
          people={removing}
          onClose={() => setRemoving([])}
          onConfirm={() => {
            run({ people: removing, role: null });
            setRemoving([]);
          }}
        />
      )}
      {leaving && <LeaveModal user={user} workspace={workspace} onClose={() => setLeaving(false)} />}
    </>
  );
}

type RowProps = {
  workspace: Workspace;
  member: Member;
  isUser: boolean;
  selection: { possible: boolean; on: boolean; set: (on: boolean) => void } | undefined;
  changingTo: Role | null;
  busy: boolean;
  onRole: (role: Role) => void;
  onRemove: () => void;
  onLeave: () => void;
};

function MemberRow({ workspace, member, isUser, selection, changingTo, busy, onRole, onRemove, onLeave }: RowProps) {
  const manageable = !isUser && canManage(workspace, member);
  const online = isOnline(member.last_active_at);
  return (
    <Row selected={selection?.on ?? false}>
      {selection && (
        <Cell>
          <Checkbox label={`Select ${member.name}`} hideLabel disabled={!selection.possible} checked={selection.on} onChange={(event) => selection.set(event.target.checked)} />
        </Cell>
      )}
      <Cell className="pr-3">
        <div className="flex items-center gap-3">
          <Avatar id={member.user_id} name={member.name} />
          <div className="flex min-w-0 flex-col gap-px">
            <span className="flex min-w-0 items-center gap-1.5">
              <span className="truncate text-[14px] font-medium">{member.name}</span>
              {isUser && <Badge>You</Badge>}
              {member.role === "guest" && <Badge tone="warning">External</Badge>}
            </span>
            <span className="truncate text-[12px] text-muted-foreground">{member.email}</span>
          </div>
        </div>
      </Cell>
      <Cell>
        {manageable ? (
          <Select
            aria-label={`Role of ${member.name}`}
            size="small"
            className="w-[124px]"
            disabled={busy}
            value={changingTo ?? member.role}
            onChange={(event) => onRole(event.target.value as Role)}
          >
            {manageableRoles(workspace).map((role) => (
              <option key={role} value={role}>
                {roles[role].name}
              </option>
            ))}
          </Select>
        ) : (
          <span className="text-muted-foreground">{roles[member.role].name}</span>
        )}
      </Cell>
      <Cell className={online ? "text-success" : "text-muted-foreground"}>
        <span className="flex items-center gap-1.5">
          {online && <span className="size-[7px] rounded-full bg-success" />}
          {lastActive(member.last_active_at)}
        </span>
      </Cell>
      <Cell>
        {(isUser || manageable) && (
          <Menu
            label={`Actions for ${member.name}`}
            disabled={busy}
            trigger={<Icon icon={MoreHorizontalIcon} />}
            triggerClassName="flex size-8 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
          >
            <MenuItem destructive onClick={isUser ? onLeave : onRemove}>
              {isUser ? "Leave workspace" : "Remove from workspace"}
            </MenuItem>
          </Menu>
        )}
      </Cell>
    </Row>
  );
}

type BulkBarProps = { selected: number; roles: Role[]; busy: boolean; onRole: (role: Role) => void; onRemove: () => void };

function BulkBar({ selected, roles: choices, busy, onRole, onRemove }: BulkBarProps) {
  const button = "flex h-[30px] items-center rounded-sm px-2.5 text-[12px] font-medium disabled:opacity-50";
  return (
    <div role="toolbar" aria-label="Selected members" className="flex min-h-12 items-center gap-3 rounded-lg bg-primary px-4 text-primary-foreground">
      <p aria-live="polite" className="flex-1 text-[13px] font-semibold">
        {selected} selected
      </p>
      <Menu label="Change role" disabled={busy} trigger="Change role" triggerClassName={`${button} border border-current/20`}>
        {choices.map((role) => (
          <MenuItem key={role} onClick={() => onRole(role)}>
            {roles[role].name}
          </MenuItem>
        ))}
      </Menu>
      <button type="button" disabled={busy} onClick={onRemove} className={`${button} bg-destructive text-on-destructive`}>
        Remove
      </button>
    </div>
  );
}

function Failures({ change }: { change: (Change & { failures: Failure[] }) | undefined }) {
  if (!change || change.failures.length === 0) return null;
  const { failures, people, role } = change;
  const action = role ? "change the role of" : "remove";
  const only = people.length === 1 ? people[0]!.name : `${failures.length} of ${count(people.length, "member")}`;
  return (
    <Alert title={`Couldn't ${action} ${only}`}>
      {failures.map(({ person, error }) => (
        <span key={person.user_id} className="block">
          {people.length > 1 && <span className="font-medium">{person.name}: </span>}
          {error.message}
        </span>
      ))}
    </Alert>
  );
}

type RemoveModalProps = { workspace: Workspace; people: Member[]; onClose: () => void; onConfirm: () => void };

function RemoveModal({ workspace, people, onClose, onConfirm }: RemoveModalProps) {
  const { data: grants = [] } = useQuery(rolesQuery(workspace.slug));
  const managed = grants.some(({ role, permissions }) => permissions.includes("member.manage") && people.some((person) => person.role === role));
  const who = people.length === 1 ? people[0]!.name : count(people.length, "member");
  return (
    <Modal
      title={`Remove ${who}?`}
      description={`They lose access to ${workspace.name} right away. ${
        managed
          ? "The current join link and the open invites they could see stop working too. You can renew the invites under Pending invites."
          : "The current join link and any open invite for them stop working too."
      }`}
      onClose={onClose}
    >
      <ModalActions>
        <Button variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="destructive" onClick={onConfirm}>
          Remove
        </Button>
      </ModalActions>
    </Modal>
  );
}

function LeaveModal({ user, workspace, onClose }: { user: User; workspace: Workspace; onClose: () => void }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const leave = useMutation({
    mutationFn: () => api.DELETE("/api/v1/workspaces/{slug}/members/{user_id}", { params: { path: { slug: workspace.slug, user_id: user.id } } }),
    onSuccess: async () => {
      queryClient.removeQueries({ queryKey: firstWorkspaceQuery.queryKey });
      await navigate({ to: "/" });
      queryClient.removeQueries({ queryKey: ["workspaces"], type: "inactive" });
    },
  });
  return (
    <Modal
      title={`Leave ${workspace.name}?`}
      description={`You lose access right away and need a new invite to come back. ${
        can(workspace, "member.manage")
          ? "The current join link and the open invites you could see stop working for everyone. Other admins can renew the invites under Pending invites."
          : "The current join link stops working for everyone."
      }`}
      onClose={onClose}
    >
      {leave.isError && <Alert title="Couldn't leave">{leave.error.message}</Alert>}
      <ModalActions>
        <Button variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="destructive" loading={leave.isPending} onClick={() => leave.mutate()}>
          Leave
        </Button>
      </ModalActions>
    </Modal>
  );
}
