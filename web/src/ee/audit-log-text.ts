import type { components } from "./schema";

export type AuditEntry = components["schemas"]["AuditEntry"];
type Change = components["schemas"]["AuditChange"];

/** What people filter by, in the order of the menu. */
export const groupNames = {
  members: "Members and roles",
  invites: "Invites",
  project_access: "Project access",
  security: "Sign-in and security",
  workspace_settings: "Workspace settings",
  integrations: "Integrations",
  saml: "SAML",
  license: "License",
  exports: "Exports",
  archive: "Archive",
};
export type Group = keyof typeof groupNames;

/** Who did what nobody did, such as a daily job. */
export const system = "Pacetion";

// ee/audit/audit.go and sentence.go have all of this too, for the CSV file. The tests of both read
// ee/audit/testdata/sentences.json, which keeps them alike.

const labels: Record<string, string> = {
  name: "Name",
  slug: "Workspace URL",
  description: "Description",
  timezone: "Timezone",
  week_start: "Week starts on",
  logo_id: "Logo",
  identifier: "Identifier",
  lead_id: "Lead",
  visibility: "Visibility",
  role: "Role",
  expires_at: "Valid until",
  key: "License key",
  valid_until: "Valid until",
  features: "Features",
  metadata: "Metadata",
  metadata_url: "Metadata URL",
  id_attribute: "ID attribute",
  session_hours: "Session length",
  enabled: "Continue with SSO",
  required: "Require SSO",
  password: "Password",
  email: "Email",
  provider: "Service",
  account: "Account",
  app_id: "App ID",
  private_key: "Private key",
  webhook_secret: "Webhook secret",
  bot_token: "Bot token",
  repository: "Repository",
  project_id: "Project",
  plan: "Plan",
  status: "Payment",
  opened_status_id: "Pull request opened",
  merged_status_id: "Merged into the main branch",
  closed_status_id: "Closed without merging",
};

/** The values that are names for programs, by field. */
const words: Record<string, Record<string, string>> = {
  role: { owner: "Owner", admin: "Admin", member: "Member", guest: "Guest" },
  visibility: { workspace: "Workspace", private: "Private" },
  week_start: { monday: "Monday", sunday: "Sunday", saturday: "Saturday" },
  features: { saml: "SAML", audit_log: "Audit log" },
  method: { password: "With a password", saml: "With SSO", clerk: "With Clerk", reset_link: "With a reset link" },
  reason: {
    wrong_password: "Wrong password",
    sso_required: "SSO is required",
    other_identity: "Another SSO identity is connected",
    signed_out: "Signed out",
    revoked: "Signed out from another session",
    new_password: "Password changed",
    account_closed: "The account was closed",
    deleted: "The account was deleted",
    banned: "The account was banned",
  },
  status: { free: "Not needed", trialing: "Trial", active: "Active", cancelled: "Cancelled", past_due: "Failed", ended: "Ended" },
  failure: { disk_full: "The server has no space left", internal: "Something went wrong" },
};

const maxValue = 80;
const nothing = "none";

const own = <T>(record: Record<string, T>, key: string): T | undefined => (Object.hasOwn(record, key) ? record[key] : undefined);

/** One value as people read it. */
function text(field: string, value: unknown): string {
  if (typeof value === "boolean") return value ? "On" : "Off";
  if (typeof value === "number") return String(value);
  if (Array.isArray(value)) return value.map((part) => text(field, part)).join(", ") || nothing;
  if (typeof value !== "string") return nothing;
  const word = own(own(words, field) ?? {}, value);
  if (word) return word;
  if ((field === "expires_at" || field === "valid_until") && /^\d{4}-\d{2}-\d{2}/.test(value)) {
    const day = new Date(`${value.slice(0, 10)}T00:00:00Z`);
    if (!Number.isNaN(day.getTime())) return new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" }).format(day).replace("Sept", "Sep");
  }
  return short(value);
}

/** Puts a value on one line and cuts it off. */
function short(value: string): string {
  const line = value.trim().replace(/\s+/g, " ");
  const characters = [...line];
  return characters.length > maxValue ? `${characters.slice(0, maxValue).join("")}…` : line || nothing;
}

const isEmpty = (value: unknown) => value === null || value === undefined || value === "" || (Array.isArray(value) && value.length === 0);

/** How one field changed, such as "Session length: 12 → 8 hours". */
function describe(change: Change): string {
  const label = own(labels, change.field) ?? change.field;
  if (change.secret || change.field === "logo_id") return `${label} changed`;
  const before = change.old_name || change.old;
  const after = change.new_name || change.new;
  const unit = change.field !== "session_hours" ? "" : after === 1 ? " hour" : " hours";
  const now = `${text(change.field, after)}${unit}`;
  return isEmpty(before) ? `${label}: ${now}` : `${label}: ${text(change.field, before)} → ${now}`;
}

/** What changed. A field that was set again to what it was is no change. */
const changesOnly = (entry: AuditEntry) =>
  entry.changes
    .filter((change) => change.secret || JSON.stringify(change.old) !== JSON.stringify(change.new))
    .map(describe)
    .join("; ");

const change = (entry: AuditEntry, field: string) => entry.changes.find((other) => other.field === field);
const counted = (count: number, noun: string) => `${count} ${noun}${count === 1 ? "" : "s"}`;
const nameOfSubject = (entry: AuditEntry) => short(entry.subject.name);
const always = (sentence: string) => () => sentence;

/** Names the account at the other service, such as an organization. */
function withAccount(entry: AuditEntry): string {
  const account = change(entry, "account")?.new ?? change(entry, "account")?.old;
  return account ? `${nameOfSubject(entry)} · ${text("account", account)}` : nameOfSubject(entry);
}

/** Names what the change is about: a repository, or a project. */
function changedIntegration(entry: AuditEntry): string {
  const repository = change(entry, "repository")?.new;
  const about = repository ? text("repository", repository) : entry.project && short(entry.project.name);
  return [nameOfSubject(entry), ...(about ? [about] : []), changesOnly(entry)].join(" · ");
}

/** About the role that somebody got or would have got. */
function withRole(entry: AuditEntry): string {
  const role = change(entry, "role")?.new ?? change(entry, "role")?.old;
  return role ? `${nameOfSubject(entry)} as ${text("role", role)}` : nameOfSubject(entry);
}

const inProject = (word: string) => (entry: AuditEntry) => `${entry.project ? short(entry.project.name) : nothing} ${word} ${nameOfSubject(entry)}`;

/** Why something was refused, or else how it was done. */
function reasonAndMethod(entry: AuditEntry): string {
  const count = change(entry, "count")?.new;
  if (typeof count === "number") return `${counted(count, "more attempt")} within an hour`;
  const reason = change(entry, "reason")?.new;
  return reason ? text("reason", reason) : text("method", change(entry, "method")?.new);
}

function endedSessions(entry: AuditEntry): string {
  const count = change(entry, "count")?.new;
  const reason = text("reason", change(entry, "reason")?.new);
  return typeof count === "number" && count > 1 ? `${reason} (${counted(count, "session")})` : reason;
}

type Kind = [group: Group, title: string, details: (entry: AuditEntry) => string];

const kinds: Record<string, Kind> = {
  "member.joined": ["members", "Member joined", withRole],
  "member.role_changed": ["members", "Role changed", (entry) => `${nameOfSubject(entry)}: ${text("role", change(entry, "role")?.old)} → ${text("role", change(entry, "role")?.new)}`],
  "member.removed": ["members", "Member removed", (entry) => entry.subject.email || nameOfSubject(entry)],

  "invite.created": ["invites", "Member invited", withRole],
  "invite.revoked": ["invites", "Invite revoked", withRole],
  "invite.expired": ["invites", "Invite ended early", nameOfSubject],
  "join_link.created": ["invites", "Join link created", changesOnly],
  "join_link.revoked": ["invites", "Join link revoked", always("The link no longer works")],

  "project.created": ["project_access", "Project created", (entry) => `${nameOfSubject(entry)}${change(entry, "visibility")?.new === "private" ? " (private)" : ""}`],
  "project.updated": ["project_access", "Project settings changed", (entry) => `${nameOfSubject(entry)} · ${changesOnly(entry)}`],
  "project_member.added": ["project_access", "Project shared", inProject("with")],
  "project_member.removed": ["project_access", "Project access removed", inProject("without")],

  "account.signed_in": ["security", "Signed in", reasonAndMethod],
  "account.sign_in_failed": ["security", "Sign-in failed", reasonAndMethod],
  "account.password_changed": ["security", "Password changed", reasonAndMethod],
  "account.password_refused": ["security", "Password change failed", reasonAndMethod],
  "account.session_ended": ["security", "Session ended", endedSessions],
  "account.identity_connected": ["security", "SSO connected", always("Can sign in with SSO from now on")],
  "account.closed": ["security", "Account closed", reasonAndMethod],
  "account.reopened": ["security", "Account reopened", always("Can sign in again")],
  "account.email_changed": ["security", "Email changed", changesOnly],

  "workspace.created": ["workspace_settings", "Workspace created", nameOfSubject],
  "workspace.updated": ["workspace_settings", "Workspace settings changed", changesOnly],
  "billing.changed": ["workspace_settings", "Plan changed", changesOnly],

  "integration.connected": ["integrations", "Integration connected", withAccount],
  "integration.updated": ["integrations", "Integration settings changed", changedIntegration],
  "integration.disconnected": ["integrations", "Integration disconnected", withAccount],

  "instance.saml_settings_changed": ["saml", "SAML settings changed", changesOnly],

  "instance.license_installed": ["license", "License installed", changesOnly],

  "export.started": ["exports", "Export started", always("The whole workspace")],
  "export.completed": [
    "exports",
    "Export completed",
    (entry) => `${counted(Number(change(entry, "project_count")?.new ?? 0), "project")}, ${counted(Number(change(entry, "work_item_count")?.new ?? 0), "work item")}`,
  ],
  "export.failed": ["exports", "Export failed", (entry) => text("failure", change(entry, "failure")?.new)],

  "project.archived": ["archive", "Project archived", nameOfSubject],
  "project.restored": ["archive", "Project restored", nameOfSubject],
  "project.deleted": ["archive", "Project deleted", nameOfSubject],
  "workspace.archived": ["archive", "Workspace deleted", nameOfSubject],
  "workspace.restored": ["archive", "Workspace restored", nameOfSubject],
};

export const groupOf = (event: string): Group | undefined => own(kinds, event)?.[0];

/** What people call an event. One that only a newer server knows keeps its name. */
export const titleOf = (event: string): string => own(kinds, event)?.[1] ?? event;

export const detailsOf = (entry: AuditEntry): string => (own(kinds, entry.event)?.[2] ?? changesOnly)(entry);
