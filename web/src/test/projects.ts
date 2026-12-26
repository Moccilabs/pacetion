import type { ArchivedItem, Label, Project, ProjectItem, ProjectMember, ProjectOverview, References, Status, User } from "../api/client";
import { answerCycles, type FakeCycle } from "./cycles";
import { answerPages, type FakePage } from "./pages";
import { type Answer, problem } from "./server";
import { answerViews, type FakeView } from "./views";
import { answerWorkItemPage, type Page } from "./work-item-page";
import { answerWorkItems, type FakeWorkItem } from "./work-items";

/** A project with everything that belongs to it. */
export type FakeProject = Project & { statuses: Status[]; order_version: number; people: ProjectMember[]; former: string[]; archived: boolean };

export const status = (id: string, name: string, category: Status["category"], change: Partial<Status> = {}): Status => ({
  id,
  name,
  category,
  color: "chart-1",
  version: 1,
  ...change,
});

export const project = (identifier: string, name: string, change: Partial<FakeProject> = {}): FakeProject => ({
  id: `project-${identifier}`,
  name,
  identifier,
  description: "",
  visibility: "workspace",
  permissions: ["project.view", "project.manage", "cycle.manage", "view.share", "page.create", "page.edit"],
  version: 1,
  created_at: "2026-12-25T00:00:00Z",
  statuses: [
    status("backlog", "Backlog", "open"),
    status("not-started", "Not started", "open"),
    status("working-on", "Working on", "in_progress"),
    status("completed", "Completed", "done"),
  ],
  order_version: 1,
  people: [],
  former: [],
  archived: false,
  ...change,
});

export const label = (group: Label["group"], name: string, change: Partial<Label> = {}): Label => ({
  id: `label-${name}`,
  group,
  name,
  description: "",
  color: "chart-1",
  version: 1,
  item_count: 0,
  ...change,
});

export type State = { pages: Record<string, Page>; written: FakePage[]; references: References; workItems: FakeWorkItem[]; cycles: FakeCycle[]; views: FakeView[]; user: User | null; projects: FakeProject[]; labels: Label[]; members: { user_id: string; name: string; email: string; role: ProjectMember["role"] }[] };
type Change = Record<string, unknown> & { version: number };

export const conflict = () => problem(409, "version_conflict", "Someone else changed it in the meantime.");
export const notFound = () => problem(404, "not_found", "Not found.");

/** Answers the operations below a workspace that are about projects and labels. */
export function answerProjects(state: State, operation: string, url: URL, body: unknown): Answer | undefined {
  const [method, path = ""] = operation.split(" ");
  const [, area, ref, part, id, more] = path.split("/");
  const written = answerPages(state, method!, path.split("/").slice(1), body, url.searchParams);
  if (written) return written;
  if (area === "labels") return answerLabels(state, method!, ref, url, body);
  if (area === "work-items" || area === "documents" || area === "comments") {
    const answer = answerWorkItemPage(state, method!, path.split("/").slice(1), url, body);
    if (answer) return answer;
  }
  if (area === "work-items") return answerWorkItems(state, method!, ref, undefined, url, body, part);
  if (area === "archive") return archive(state, url);
  if (area !== "projects") return undefined;
  if (!ref) return method === "GET" ? list(state, url) : create(state, body as Partial<Project> & { lead_id?: string });
  const found = state.projects.find((p) => p.id === ref || p.identifier === ref || p.former.includes(ref));
  if (!found || (found.archived && part !== "restore")) return notFound();
  if (part === "work-items" || part === "work-item-groups" || part === "people") return answerWorkItems(state, method!, part, found, url, body);
  if (part === "cycles") return answerCycles(state, method!, found, id, more, url, body);
  if (part === "views") return answerViews(state, method!, found, id, body);
  const lead = (userId: unknown) => state.members.find((m) => m.user_id === userId);

  switch (`${method} ${part ?? ""}`) {
    case "GET ":
      return { body: found };
    case "PATCH ": {
      const { version, lead_id: leadId, ...change } = body as Change;
      if (version !== found.version) return conflict();
      if (change.identifier && change.identifier !== found.identifier) found.former.push(found.identifier);
      Object.assign(found, change, { version: version + 1 });
      if (leadId !== undefined) {
        const person = lead(leadId);
        delete found.lead;
        if (person) found.lead = { user_id: person.user_id, name: person.name };
        found.people = found.people.map((other) => ({ ...other, is_lead: other.user_id === leadId }));
        if (person && found.visibility === "private" && !found.people.some((other) => other.user_id === leadId)) {
          const { user_id, name, email, role } = person;
          found.people.push({ user_id, name, email, role, is_lead: true });
        }
      }
      return { body: found };
    }
    case "POST archive":
      found.archived = true;
      return { status: 204 };
    case "POST restore":
      found.archived = false;
      return { body: found };
    case "GET overview":
      return { body: overview(state, found) };
    case "GET statuses":
      return { body: { items: found.statuses, order_version: found.order_version } };
    case "POST statuses": {
      const created = status(`status-${found.statuses.length}`, "", "open", body as Partial<Status>);
      found.statuses = [...found.statuses, created];
      return { status: 201, body: created };
    }
    case "PUT status-order": {
      const { status_ids: ids, order_version: version } = body as { status_ids: string[]; order_version: number };
      if (version !== found.order_version) return conflict();
      found.statuses = ids.map((statusId) => found.statuses.find((s) => s.id === statusId)!);
      found.order_version += 1;
      return { body: { items: found.statuses, order_version: found.order_version } };
    }
    case "PATCH statuses": {
      const { version, ...change } = body as Change;
      if (found.statuses.find((s) => s.id === id)?.version !== version) return conflict();
      found.statuses = found.statuses.map((s) => (s.id === id ? { ...s, ...change, version: version + 1 } : s));
      return { body: found.statuses.find((s) => s.id === id) };
    }
    case "DELETE statuses":
      found.statuses = found.statuses.filter((s) => s.id !== id);
      return { status: 204 };
    case "GET members": {
      const role = url.searchParams.get("role");
      return { body: { items: found.people.filter((person) => !role || person.role === role) } };
    }
    case "PUT members": {
      const { user_id, name, email, role } = lead(id)!;
      found.people = [...found.people, { user_id, name, email, role, is_lead: false }];
      return { status: 204 };
    }
    case "DELETE members":
      found.people = found.people.filter((person) => person.user_id !== id);
      return { status: 204 };
    default:
      return undefined;
  }
}

function list(state: State, url: URL): Answer {
  const visible = state.projects.filter((p) => !p.archived && (!url.searchParams.has("manage") || p.permissions.includes("project.manage")));
  const search = (url.searchParams.get("search") ?? "").toLowerCase();
  const lead = url.searchParams.get("lead");
  const items: ProjectItem[] = visible
    .filter((p) => `${p.name} ${p.identifier}`.toLowerCase().includes(search) && (!lead || p.lead?.user_id === lead))
    .map((p) => ({ ...p, item_count: state.workItems.filter((item) => item.project === p.id && !item.archived).length, percent_done: 0, updated_at: p.created_at }));
  const leads = new Map(visible.flatMap((p) => (p.lead ? [[p.lead.user_id, p.lead]] : [])));
  return { body: { items, total: visible.length, leads: [...leads.values()] } };
}

/** The percentages are only rounded, not corrected to sum to 100. */
function overview(state: State, found: FakeProject): ProjectOverview {
  const items = state.workItems.filter((item) => item.project === found.id && !item.archived);
  const today = new Date().toISOString().slice(0, 10);
  const parts = { completed: 0, in_progress: 0, not_started: 0, overdue: 0 };
  for (const item of items) {
    const category = found.statuses.find((s) => s.id === item.status_id)?.category;
    if (category === "done") parts.completed += 1;
    else if (item.due_date && item.due_date < today) parts.overdue += 1;
    else parts[category === "in_progress" ? "in_progress" : "not_started"] += 1;
  }
  const part = (count: number) => ({ count, percent: items.length === 0 ? 0 : Math.round((100 * count) / items.length) });
  const people = found.visibility === "private" ? found.people : state.members;
  const members = people
    .map(({ user_id, name }) => ({ user_id, name, title: "", is_lead: user_id === found.lead?.user_id }))
    .toSorted((a, b) => Number(b.is_lead) - Number(a.is_lead));
  return {
    total: items.length,
    completed: part(parts.completed),
    in_progress: part(parts.in_progress),
    not_started: part(parts.not_started),
    overdue: part(parts.overdue),
    members,
    member_total: members.length,
  };
}

const entry = (type: ArchivedItem["type"], { id }: { id: string }, code: string, title: string, at: string, mayRestore: boolean): ArchivedItem => ({
  type,
  id,
  code,
  title,
  archived_at: at,
  archived_by: { user_id: "u1", name: "Rafi Pratama" },
  deleted_at: new Date(Date.parse(at) + 90 * 86_400_000).toISOString(),
  can_restore: mayRestore,
});

/** What is archived, for 90 days from when it was changed last. The items of an archived project come with it. */
function archive(state: State, url: URL): Answer {
  const projects = state.projects.filter((p) => p.archived).map((p) => entry("project", p, p.identifier, p.name, p.created_at, p.permissions.includes("project.manage")));
  const items = state.workItems
    .filter((item) => item.archived && !state.projects.some((p) => p.id === item.project && p.archived))
    .map((item) => entry("work_item", item, item.code, item.title, item.updated_at, item.can_archive));
  const pages = state.written.filter(({ id, archived }) => archived === id).map((one) => entry("page", one, one.project.identifier, one.title, one.edited_at, one.can_edit));
  const type = url.searchParams.get("type");
  const shown = [...projects, ...items, ...pages].filter((item) => !type || item.type === type).toSorted((a, b) => b.archived_at.localeCompare(a.archived_at));
  return { body: { items: shown, project_total: projects.length, work_item_total: items.length, page_total: pages.length } };
}

function create(state: State, { lead_id: leadId, ...fields }: Partial<Project> & { lead_id?: string }): Answer {
  if (state.projects.some((p) => p.identifier === fields.identifier || p.former.includes(fields.identifier!))) {
    return problem(409, "identifier_taken", "This identifier is or was used by another project of this workspace.");
  }
  const person = state.members.find((m) => m.user_id === leadId);
  const created = project(fields.identifier!, fields.name!, { ...fields, ...(person && { lead: { user_id: person.user_id, name: person.name } }) });
  state.projects.push(created);
  return { status: 201, body: created };
}

function answerLabels(state: State, method: string, id: string | undefined, url: URL, body: unknown): Answer | undefined {
  const group = url.searchParams.get("group");
  const search = (url.searchParams.get("search") ?? "").toLowerCase();
  switch (method) {
    case "GET": {
      const all = state.labels.filter((l) => !group || l.group === group);
      return { body: { items: all.filter((l) => `${l.name} ${l.description}`.toLowerCase().includes(search)), total: all.length } };
    }
    case "POST": {
      const fields = body as Label;
      if (state.labels.some((l) => l.group === fields.group && l.name.toLowerCase() === fields.name.toLowerCase())) return problem(409, "label_name_taken", "Taken.");
      const created = label(fields.group, fields.name, fields);
      state.labels.push(created);
      return { status: 201, body: created };
    }
    case "PATCH": {
      const { version, ...change } = body as Change;
      const found = state.labels.find((l) => l.id === id)!;
      if (found.version !== version) return conflict();
      Object.assign(found, change, { version: version + 1 });
      return { body: found };
    }
    case "DELETE":
      state.labels = state.labels.filter((l) => l.id !== id);
      return { status: 204 };
    default:
      return undefined;
  }
}
