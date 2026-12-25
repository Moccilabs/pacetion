import { keepPreviousData, useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { api, type Invite, type Workspace } from "../../api/client";
import { invitesQuery, useSendsEmail } from "../../api/queries";
import { Button } from "../../components/button";
import { CopyLinkButton } from "../../components/copy";
import { Alert } from "../../components/feedback";
import { Cell, type Column, Row, Table } from "../../components/table";
import { canManage, roles } from "../../roles";
import { isPast, timeLeft } from "../../time";
import { ListToolbar, LoadMore, TableMessage, useAccessCheck, useListFilter } from "./table-parts";

const columns: Column[] = [
  { name: "Email" },
  { name: "Role", width: 136 },
  { name: "Invited by", width: 176 },
  { name: "Expires", width: 132 },
  { name: "Actions", heading: <span className="sr-only">Actions</span>, width: 220 },
];

export function PendingInvites({ workspace }: { workspace: Workspace }) {
  const queryClient = useQueryClient();
  const sendsEmail = useSendsEmail();
  const list = useListFilter();
  const query = useInfiniteQuery({ ...invitesQuery(workspace.slug, list.filter), placeholderData: keepPreviousData });
  useAccessCheck(query.error);
  const invites = query.data?.pages.flatMap((page) => page.items) ?? [];
  const change = useMutation({
    mutationFn: async ({ invite, action }: { invite: Invite; action: "renew" | "revoke" }) => {
      const params = { path: { slug: workspace.slug, invite_id: invite.id } };
      await (action === "renew"
        ? api.POST("/api/v1/workspaces/{slug}/invites/{invite_id}/renew", { params })
        : api.DELETE("/api/v1/workspaces/{slug}/invites/{invite_id}", { params }));
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["workspaces", "invites", workspace.slug] }),
  });

  const empty = query.data?.pages[0]?.total === 0 ? "No pending invites. People you invite show up here until they join." : "No invite matches this search.";

  return (
    <>
      <ListToolbar list={list} searchLabel="Search by email" />
      {query.isError && <Alert title="Couldn't load the invites">{query.error.message}</Alert>}
      {change.isError && (
        <Alert title={`Couldn't ${change.variables.action} the invite for ${change.variables.invite.email}`}>{change.error.message}</Alert>
      )}
      <Table label="Pending invites" columns={columns} minWidth={860}>
        {invites.map((invite) => {
          const expired = isPast(invite.expires_at);
          return (
            <Row key={invite.id}>
              <Cell className="truncate pr-3 text-[14px] font-medium">{invite.email}</Cell>
              <Cell>{roles[invite.role].name}</Cell>
              <Cell className="truncate pr-3 text-muted-foreground">{invite.invited_by ?? "–"}</Cell>
              <Cell className={expired ? "text-destructive" : "text-muted-foreground"}>{expired ? "Expired" : timeLeft(invite.expires_at)}</Cell>
              <Cell>
                {canManage(workspace, invite) && (
                  <div className="flex justify-end gap-2">
                    {invite.url && !expired ? (
                      <CopyLinkButton text={invite.url} subject={invite.email} size="small" plain />
                    ) : (
                      <Button variant="outline" size="small" disabled={change.isPending} onClick={() => change.mutate({ invite, action: "renew" })}>
                        {sendsEmail ? "Send again" : "New link"}
                      </Button>
                    )}
                    <Button
                      variant="destructiveGhost"
                      size="small"
                      aria-label={`Revoke the invite for ${invite.email}`}
                      disabled={change.isPending}
                      onClick={() => change.mutate({ invite, action: "revoke" })}
                    >
                      Revoke
                    </Button>
                  </div>
                )}
              </Cell>
            </Row>
          );
        })}
        {invites.length === 0 && (
          <TableMessage columns={columns.length}>{query.isPending ? "Loading…" : empty}</TableMessage>
        )}
      </Table>
      <LoadMore query={query} />
    </>
  );
}
