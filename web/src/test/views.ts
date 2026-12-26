import type { MissingFilter, SavedView, ViewSettings } from "../api/client";
import { type FakeProject, notFound, type State } from "./projects";
import { type Answer, problem } from "./server";

/** `project` is its ID. */
export type FakeView = SavedView & { project: string };

const settings: ViewSettings = { format: 1, completed: true, group_by: "none", sort: "due_date", order: "asc", columns: ["status", "priority", "assignee", "labels", "estimate", "due_date"] };

export const savedView = (name: string, change: Partial<Omit<FakeView, "settings">> & { settings?: Partial<ViewSettings> } = {}): FakeView => ({
  id: `view-${name.replaceAll(" ", "-")}`,
  name,
  visibility: "personal",
  author: { user_id: "u1", name: "Rafi Pratama" },
  updated_by: { user_id: "u1", name: "Rafi Pratama" },
  can_edit: true,
  can_make_personal: true,
  version: 1,
  created_at: "2026-12-25T00:00:00Z",
  updated_at: "2026-12-25T00:00:00Z",
  project: "project-WEB",
  ...change,
  settings: { ...settings, ...change.settings },
});

/** The values of filters that stand for nothing. */
export function missingIn(state: State, project: FakeProject, valuesOf: (filter: string) => string[]): MissingFilter[] {
  const known: Record<Exclude<MissingFilter["filter"], "scope">, string[]> = {
    status: project.statuses.map(({ id }) => id),
    assignee: ["me", "none", ...state.members.map((member) => member.user_id)],
    label: state.labels.map(({ id }) => id),
    cycle: ["none", "active", ...state.cycles.map(({ id }) => id)],
  };
  return Object.entries(known).flatMap(([filter, ids]) =>
    valuesOf(filter)
      .filter((value) => !ids.includes(value))
      .map((value) => ({ filter: filter as MissingFilter["filter"], value })),
  );
}

type Fields = Partial<Pick<SavedView, "name" | "visibility" | "settings">>;

export function answerViews(state: State, method: string, project: FakeProject, id: string | undefined, body: unknown): Answer | undefined {
  const user = state.user!;
  const visible = state.views.filter((view) => view.project === project.id && (view.visibility === "shared" || view.author?.user_id === user.id));
  if (!id) {
    if (method === "GET") return { body: { items: visible } };
    const fields = body as Fields & { name: string };
    if (fields.visibility === "shared" && !project.permissions.includes("view.share")) return problem(403, "forbidden", "Guests cannot share views.");
    const me = { user_id: user.id, name: user.name };
    const created = savedView(fields.name, { ...fields, project: project.id, author: me, updated_by: me });
    state.views = [...state.views, created];
    return { status: 201, body: created };
  }
  const found = visible.find((view) => view.id === id);
  if (!found) return notFound();
  switch (method) {
    case "GET":
      return { body: { view: found, missing: missingIn(state, project, (filter) => (found.settings[filter as "status"] ?? [])) } };
    case "PATCH": {
      const { version, ...fields } = body as Fields & { version: number };
      if (version !== found.version) return problem(409, "version_conflict", "Someone else changed this view in the meantime.", { current: found });
      const changed = { ...found, ...fields, version: version + 1, updated_by: { user_id: user.id, name: user.name } };
      state.views = state.views.map((view) => (view === found ? changed : view));
      return { body: changed };
    }
    case "DELETE":
      state.views = state.views.filter((view) => view !== found);
      return { status: 204 };
    default:
      return undefined;
  }
}
