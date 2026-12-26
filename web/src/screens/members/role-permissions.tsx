import { Tick02Icon } from "@hugeicons/core-free-icons";
import { useQuery } from "@tanstack/react-query";
import type { Workspace } from "../../api/client";
import { instanceQuery, rolesQuery } from "../../api/queries";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { Cell, type Column, Row, Table } from "../../components/table";
import { roles } from "../../roles";

/**
 * Permissions in the order of the list. One without a label is left out: there is no page to
 * use it on yet, or it depends on the project and not on the role, such as changing work items.
 */
const labels: Record<string, string> = {
  "workspace.view": "Open the workspace",
  "workspace.manage": "Change the workspace settings",
  "workspace.delete": "Delete the workspace",
  "workspace.export": "Export the whole workspace",
  "project.view_open": "See every project that isn't private",
  "project.create": "Create projects",
  "project.lead": "Lead projects",
  "project.view": "See private projects",
  "project.manage": "Change & archive every project",
  "work_item.archive": "Archive every work item",
  "label.manage": "Create, change & delete labels",
  "member.view": "See members",
  "member.manage": "Invite & remove members, change roles",
  "owner.manage": "Add, change & remove owners",
  "billing.manage": "Manage the plan & payments",
};

export function RolePermissions({ workspace }: { workspace: Workspace }) {
  const { data, error } = useQuery(rolesQuery(workspace.slug));
  const hasPlans = useQuery(instanceQuery).data?.features.includes("billing");
  const list = data ?? [];
  const columns: Column[] = [
    { name: "Permission" },
    ...list.map(({ role }, n) => ({
      name: roles[role].name,
      heading: <span className="font-semibold text-foreground">{roles[role].name}</span>,
      // The last one also holds the space to the edge of the card.
      width: n === list.length - 1 ? 134 : 110,
      align: "center" as const,
    })),
  ];
  return (
    <section aria-labelledby="role-permissions" className="overflow-hidden rounded-lg border border-border bg-background">
      <div className="flex flex-col gap-[3px] px-4 py-5 sm:px-6">
        <h2 id="role-permissions" className="text-[16px] font-semibold">
          Role permissions
        </h2>
        <p className="text-[13px] text-muted-foreground">What each role can do across the workspace.</p>
      </div>
      {error && (
        <div className="px-4 pb-5 sm:px-6">
          <Alert title="Couldn't load the roles">{error.message}</Alert>
        </div>
      )}
      {data && (
        <Table label="Role permissions" columns={columns} minWidth={680} plain>
          {Object.entries(labels).filter(([permission]) => hasPlans || permission !== "billing.manage").map(([permission, label]) => (
            <Row key={permission} className="h-11">
              <Cell>{label}</Cell>
              {list.map(({ role, permissions }) => (
                <Cell key={role} className="text-center">
                  <Mark allowed={permissions.includes(permission)} />
                </Cell>
              ))}
            </Row>
          ))}
        </Table>
      )}
    </section>
  );
}

function Mark({ allowed }: { allowed: boolean }) {
  return (
    <span className={`inline-flex size-5 items-center justify-center rounded-full align-middle ${allowed ? "bg-success-muted text-success" : ""}`}>
      {allowed ? <Icon icon={Tick02Icon} size={12} /> : <span className="h-0.5 w-2.5 rounded-[1px] bg-border" />}
      <span className="sr-only">{allowed ? "Yes" : "No"}</span>
    </span>
  );
}
