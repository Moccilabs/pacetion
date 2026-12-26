import type { Cycle, CycleProgress } from "../api/client";
import { conflict, type FakeProject, notFound, type State } from "./projects";
import { type Answer, problem } from "./server";
import type { FakeWorkItem } from "./work-items";

/** `project` is its ID. The server would compute the state and the progress from days and events. */
export type FakeCycle = Pick<Cycle, "id" | "name" | "description" | "starts_on" | "ends_on" | "state" | "version" | "lead" | "completed_at" | "completed_by"> & {
  project: string;
  burndown?: CycleProgress["burndown"];
  scope_changes?: CycleProgress["scope_changes"];
  /** Its numbers since somebody completed it. */
  result?: CycleProgress;
};

/** The day that it is for every fake cycle. */
export const cycleToday = "2026-11-11";

export const cycle = (name: string, starts: string, ends: string, change: Partial<FakeCycle> = {}): FakeCycle => ({
  id: `cycle-${name.replace(" ", "-")}`,
  project: "project-WEB",
  name,
  description: "",
  starts_on: starts,
  ends_on: ends,
  state: starts > cycleToday ? "upcoming" : "active",
  version: 1,
  ...change,
});

const itemsIn = (state: State, { id }: FakeCycle) => state.workItems.filter((item) => item.cycle_id === id && !item.archived);

function listed(state: State, project: FakeProject, found: FakeCycle): Cycle {
  const { project: _, burndown: __, scope_changes: ___, result, ...fields } = found;
  if (result) return result.cycle;
  const items = itemsIn(state, found);
  const part = (...categories: string[]) => {
    const count = items.filter((item) => categories.includes(project.statuses.find((s) => s.id === item.status_id)!.category)).length;
    return { count, percent: items.length === 0 ? 0 : Math.round((100 * count) / items.length) };
  };
  const people = shares(state, items).flatMap(({ person }) => person ?? []);
  return {
    ...fields,
    created_at: "2026-11-01T00:00:00Z",
    total: items.length,
    completed: part("done"),
    in_progress: part("in_progress"),
    not_started: part("open"),
    assignees: people.slice(0, 3),
    assignee_count: people.length,
  };
}

function shares(state: State, items: FakeWorkItem[]): CycleProgress["assignees"] {
  const done = (item: FakeWorkItem) => state.projects.find((p) => p.id === item.project)!.statuses.find((s) => s.id === item.status_id)!.category === "done";
  const keys = [...new Set(items.map((item) => item.assignee?.user_id))].toSorted((a, b) => Number(!a) - Number(!b));
  return keys.map((key) => {
    const theirs = items.filter((item) => item.assignee?.user_id === key);
    const person = theirs[0]!.assignee;
    return { ...(person && { person }), total: theirs.length, completed: theirs.filter(done).length };
  });
}

function progressOf(state: State, project: FakeProject, found: FakeCycle): CycleProgress {
  if (found.result) return found.result;
  const items = itemsIn(state, found);
  return {
    cycle: listed(state, project, found),
    today: cycleToday,
    assignees: shares(state, items),
    burndown: found.burndown ?? { unit: "items", scope: items.length, days: [{ day: found.starts_on, ideal: items.length }, { day: found.ends_on, ideal: 0 }] },
    scope_changes: found.scope_changes ?? { added: 0, carried_over: [] },
  };
}

const order = ["active", "upcoming", "completed"];

/** Answers the operations below `/projects/{project}/cycles`. */
export function answerCycles(state: State, method: string, project: FakeProject, id: string | undefined, part: string | undefined, url: URL, body: unknown): Answer {
  const cycles = state.cycles.filter((c) => c.project === project.id).toSorted((a, b) => order.indexOf(a.state) - order.indexOf(b.state) || a.starts_on.localeCompare(b.starts_on));
  const lead = (userId: unknown) => state.members.find((m) => m.user_id === userId);
  if (!id) {
    if (method === "POST") {
      const { lead_id: leadId, ...fields } = body as { name: string; starts_on: string; ends_on: string; lead_id?: string };
      const other = cycles.find((c) => c.starts_on <= fields.ends_on && fields.starts_on <= c.ends_on);
      if (other) return problem(409, "cycle_overlap", `These days overlap with ${other.name}.`);
      const person = lead(leadId);
      const created = cycle(fields.name, fields.starts_on, fields.ends_on, { ...fields, project: project.id, ...(person && { lead: { user_id: person.user_id, name: person.name } }) });
      state.cycles.push(created);
      return { status: 201, body: created };
    }
    const wanted = url.searchParams.get("state");
    const search = (url.searchParams.get("search") ?? "").toLowerCase();
    const count = (which: string) => cycles.filter((c) => c.state === which).length;
    const items = cycles.filter((c) => (!wanted || c.state === wanted) && c.name.toLowerCase().includes(search)).map((c) => listed(state, project, c));
    return { body: { items, counts: { active: count("active"), upcoming: count("upcoming"), completed: count("completed") }, today: cycleToday } };
  }
  const found = cycles.find((c) => c.id === id);
  if (!found) return notFound();
  if (part === "complete") {
    const { version, leftovers } = body as { version: number; leftovers: { to: "cycle" | "new_cycle" | "none" | "nothing"; cycle_id?: string; new_cycle?: { name: string; starts_on: string; ends_on: string } } };
    if (found.state === "completed") return problem(409, "already_completed", `${found.completed_by?.name ?? "Someone"} has already completed this cycle.`);
    if (version !== found.version) return conflict();
    let to = cycles.find((c) => c.id === leftovers.cycle_id && c.state !== "completed");
    if (leftovers.to === "cycle" && !to) return problem(409, "target_gone", "The cycle that the rest should move to was deleted or completed in the meantime. Nothing has changed. Choose where it goes again.");
    const { new_cycle: fresh } = leftovers;
    if (fresh) {
      const other = cycles.find((c) => c.starts_on <= fresh.ends_on && fresh.starts_on <= c.ends_on);
      if (other) return problem(409, "cycle_overlap", `These days overlap with ${other.name}.`);
      to = cycle(fresh.name, fresh.starts_on, fresh.ends_on, { project: project.id });
      state.cycles.push(to);
    }
    const left = itemsIn(state, found).filter((item) => project.statuses.find((s) => s.id === item.status_id)!.category !== "done");
    if (leftovers.to === "nothing" && left.length > 0) return problem(409, "something_left", "Someone reopened or added work items in the meantime, so the cycle is not completed. Choose where they go.");
    const by = { user_id: state.user!.id, name: state.user!.name };
    const { cycle: before, ...rest } = progressOf(state, project, found);
    const ref = to && { id: to.id, name: to.name };
    Object.assign(found, { state: "completed", version: version + 1, completed_at: `${cycleToday}T10:00:00Z`, completed_by: by });
    found.result = {
      ...rest,
      cycle: { ...before, state: "completed", version: version + 1, completed_at: `${cycleToday}T10:00:00Z`, completed_by: by },
      scope_changes: { ...rest.scope_changes, leftovers: { count: left.length, ...(ref && { moved_to: ref }) } },
    };
    for (const item of left) {
      if (to) item.cycle_id = to.id;
      else delete item.cycle_id;
    }
    return { body: { cycle: found, moved: left.length, ...(ref && { moved_to: ref }) } };
  }
  if (part === "progress") return { body: progressOf(state, project, found) };
  switch (method) {
    case "PATCH": {
      const { version, lead_id: leadId, ...change } = body as { version: number; lead_id?: string | null };
      if (version !== found.version) return conflict();
      const person = lead(leadId);
      delete found.lead;
      Object.assign(found, change, { version: version + 1 }, person && { lead: { user_id: person.user_id, name: person.name } });
      return { body: found };
    }
    case "DELETE":
      state.cycles = state.cycles.filter((c) => c !== found);
      for (const item of state.workItems) if (item.cycle_id === id) delete item.cycle_id;
      return { status: 204 };
    default:
      return { body: found };
  }
}
