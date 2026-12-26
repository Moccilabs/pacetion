import type { Member, Project, Workspace } from "./api/client";

export type Role = Workspace["role"];

/** The most powerful role first. `phrase` completes "join … as". */
export const roles: Record<Role, { name: string; phrase: string }> = {
  owner: { name: "Owner", phrase: "an Owner" },
  admin: { name: "Admin", phrase: "an Admin" },
  member: { name: "Member", phrase: "a Member" },
  guest: { name: "Guest", phrase: "a Guest" },
};

export type Permission =
  | "workspace.manage"
  | "workspace.delete"
  | "workspace.export"
  | "audit_log.view"
  | "billing.manage"
  | "project.create"
  | "project.manage"
  | "label.manage"
  | "member.view"
  | "member.manage"
  | "owner.manage";

/** What the signed-in user may do. Only for deciding what to show: the server checks every request. */
export const can = (workspace: Workspace, permission: Permission) => workspace.permissions.includes(permission);

/** The same for one project: owners, admins and its lead may change it. */
export const canManageProject = (project: Project) => project.permissions.includes("project.manage");

/** Everyone who sees a project may plan its cycles, except guests. */
export const canPlanCycles = (project: Project) => project.permissions.includes("cycle.manage");

/** Everyone who sees a project may save views for themselves, and everyone but guests for the others too. */
export const canShareViews = (project: Project) => project.permissions.includes("view.share");

/** The roles the signed-in user may give, change and take away. */
export function manageableRoles(workspace: Workspace): Role[] {
  if (!can(workspace, "member.manage")) return [];
  return (Object.keys(roles) as Role[]).filter((role) => role !== "owner" || can(workspace, "owner.manage"));
}

export const canManage = (workspace: Workspace, person: Pick<Member, "role">) => manageableRoles(workspace).includes(person.role);
