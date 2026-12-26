import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";
import type { Export, Import, ImportMapping, ImportPreview, ListedImport } from "./api/client";
import { heading, open, press } from "./test/open";
import { project } from "./test/projects";
import { acme, acmeAs, fakeServer, member, problem, rafi } from "./test/server";
import { workItem } from "./test/work-items";

const maya = { id: "u2", name: "Maya Sari", email: "maya@company.com" };
const base = "/api/v1/workspaces/acme";
const path = `${base}/imports/i1`;
const upload = `POST ${base}/projects/project-WEB/imports`;
const page = "/acme/settings/import-export";

const mapping = (change: Partial<ImportMapping> = {}): ImportMapping => ({
  columns: [
    { name: "Task", field: "title", sample: "Homepage copy" },
    { name: "State", field: "status", sample: "To do" },
    { name: "Owner", field: "assignee", sample: "Budi" },
    { name: "Notes", field: "", sample: "" },
  ],
  statuses: [
    { value: "Backlog", rows: 2, status_id: "backlog" },
    { value: "To do", rows: 1, status_id: "not-started" },
  ],
  people: [{ value: "Budi", rows: 6, decided: true, candidates: [] }],
  people_total: 3,
  people_matched: 2,
  date_order: "",
  ask_date_order: false,
  missing: [],
  ...change,
});

const draft = (change: Partial<Import> = {}): Import => ({
  id: "i1",
  project: { id: "project-WEB", name: "Website", identifier: "WEB" },
  file_name: "tasks.csv",
  state: "draft",
  version: 1,
  row_count: 130,
  created_count: 0,
  left_out_count: 0,
  label_count: 0,
  text_name_count: 0,
  can_download: false,
  created_at: "2026-12-25T00:00:00Z",
  mapping: mapping(),
  ...change,
});

const ended = (change: Partial<Import> = {}): Import => {
  const { mapping: _, ...others } = draft({ state: "completed", created_count: 128, left_out_count: 2, label_count: 3, text_name_count: 1, can_download: true });
  return { ...others, started_by: { user_id: rafi.id, name: rafi.name }, ...change };
};

const preview = (change: Partial<ImportPreview> = {}): ImportPreview => ({
  version: 1,
  basis: "abc",
  row_count: 130,
  create_count: 128,
  problem_count: 2,
  items: [{ row: 2, title: "Homepage copy", status: "Not started", status_id: "not-started", assignee_text: "Budi", due_date: "2027-01-12", labels: ["Design"] }],
  new_labels: ["Design"],
  new_label_count: 1,
  kept_names: [{ name: "Budi", rows: 6 }],
  kept_name_count: 1,
  unknown_cycles: [],
  unknown_cycle_count: 0,
  ...change,
});

type Change = { version: number; fields: ImportMapping["columns"][number]["field"][]; statuses: { value: string; status_id: string }[]; people: { value: string; user_id: string | null }[] };

/** One import on the server. Like the real one, it refuses changes of an older version. */
function start(stored: Import, at = `${page}/i1`, initial: Parameters<typeof fakeServer>[0] = {}) {
  const server = fakeServer({ user: rafi, workspaces: [acme], members: [member(rafi, "owner"), member(maya, "member")], projects: [project("WEB", "Website")], ...initial });
  const state = { stored, wait: Promise.resolve() };
  server.on(`GET ${path}`, () => ({ body: state.stored }));
  server.on(`PUT ${path}/mapping`, async ({ body }) => {
    await state.wait;
    const { version, fields, statuses, people } = body as Change;
    const { mapping: before, ...others } = state.stored;
    if (version !== state.stored.version) return problem(409, "version_conflict", "Someone else changed it in the meantime.");
    const next: ImportMapping = {
      ...before!,
      columns: before!.columns.map((column, n) => ({ ...column, field: fields[n]! })),
      statuses: before!.statuses.map((status) => ({ ...status, ...statuses.find(({ value }) => value === status.value) })),
      people: before!.people.map((found) => {
        const choice = people.find(({ value }) => value === found.value);
        const person = server.state.members.find((other) => other.user_id === choice?.user_id);
        const { value, rows, candidates } = found;
        return { value, rows, candidates, decided: found.decided || choice !== undefined, ...(person && { person: { user_id: person.user_id, name: person.name } }) };
      }),
    };
    next.missing = [
      ...(fields.includes("title") ? [] : (["title"] as const)),
      ...(next.statuses.every(({ status_id }) => status_id) ? [] : (["statuses"] as const)),
      ...(next.people.every(({ decided }) => decided) ? [] : (["people"] as const)),
    ];
    state.stored = { ...others, version: version + 1, mapping: next };
    return { body: state.stored };
  });
  server.on(`GET ${path}/preview`, () => ({ body: preview({ version: state.stored.version }) }));
  server.on(`GET ${path}/problems`, () => ({ body: { items: [{ row: 41, problems: [{ message: "The due date is not a date", value: "next friday" }] }, { row: 77, problems: [{ message: "The title is empty", value: "" }] }] } }));
  const app = open(at);
  return { server, state, app };
}

const pick = (label: string, option: string) => userEvent.selectOptions(screen.getByLabelText(label), option);
const mappings = (server: ReturnType<typeof fakeServer>) => server.sent(`PUT ${path}/mapping`) as Change[];
const continues = () => screen.getByRole("button", { name: "Continue to preview" });

const listed = (change: Partial<ListedImport>): ListedImport => ({
  id: "i1",
  project: { id: "project-WEB", name: "Website", identifier: "WEB" },
  file_name: "tasks.csv",
  state: "completed",
  row_count: 130,
  created_count: 128,
  left_out_count: 2,
  started_at: "2026-12-12T12:00:00Z",
  started_by: { user_id: rafi.id, name: rafi.name },
  ...change,
});

const csv = (content: BlobPart = "Task\nOne\n", name = "tasks.csv") => new File([content], name, { type: "text/csv" });
const choose = (...files: File[]) => fireEvent.change(screen.getByLabelText("CSV file"), { target: { files } });

describe("the page", () => {
  test("lists the imports with their numbers", async () => {
    const server = fakeServer({ user: { ...rafi, timezone: "UTC" }, workspaces: [acme], projects: [project("WEB", "Website")] });
    server.on(`GET ${base}/exports`, () => ({ body: { items: [] } }));
    server.on(`GET ${base}/imports`, () => ({ body: { items: [listed({}), listed({ id: "i2", file_name: "old.csv", state: "failed", created_count: 0, left_out_count: 130 })] } }));
    open(page);
    await heading("History");
    const rows = within(screen.getByRole("region", { name: "History" }));
    expect((await rows.findAllByRole("listitem")).map((row) => row.textContent)).toEqual([
      expect.stringMatching(/^tasks\.csvWebsite · 128 work items, 2 left out · Rafi PratamaDec 12.*Completed$/),
      expect.stringMatching(/^old\.csvWebsite · 0 work items, 130 left out · Rafi PratamaDec 12.*Failed$/),
    ]);
    expect(rows.getByRole("link", { name: "tasks.csv" }).getAttribute("href")).toBe(`${page}/i1`);
    // Nothing that does not work yet.
    expect(screen.queryByText(/Linear|Jira|Asana|Format|email you/)).toBeNull();
  });

  test("exists for the lead of a project, and not for other members", async () => {
    const led = project("WEB", "Website");
    const server = fakeServer({ user: rafi, workspaces: [acmeAs("member")], projects: [led] });
    server.on(`GET ${base}/imports`, () => ({ body: { items: [] } }));
    open(page);
    expect(await screen.findByText("Nothing was imported yet.")).toBeTruthy();
    expect(await screen.findByRole("link", { name: "Import & export" })).toBeTruthy();
    cleanup();
    led.permissions = ["project.view"];
    open(page);
    expect(await screen.findByText("404")).toBeTruthy();
  });

  test("the empty list of a project offers an import to those who may", async () => {
    const web = project("WEB", "Website");
    fakeServer({ user: rafi, workspaces: [acmeAs("member")], projects: [web] });
    open("/acme/projects/WEB/work-items");
    await heading("No work items yet");
    expect(screen.getByRole("link", { name: "Import a CSV" }).getAttribute("href")).toBe(`${page}/csv?project=WEB`);
    cleanup();
    web.permissions = ["project.view"];
    open("/acme/projects/WEB/work-items");
    await heading("No work items yet");
    expect(screen.queryByRole("link", { name: "Import a CSV" })).toBeNull();
  });
});

const exported = (change: Partial<Export> = {}): Export => ({
  id: "e1",
  state: "completed",
  project_count: 3,
  work_item_count: 1204,
  size: 1_240_000,
  created_at: "2026-12-20T12:00:00Z",
  finished_at: "2026-12-20T12:01:00Z",
  expires_at: "2026-12-27T12:01:00Z",
  requested_by: { user_id: rafi.id, name: rafi.name },
  ...change,
});
const beingMade = (id = "e1"): Export => {
  const { finished_at: _, expires_at: __, ...others } = exported({ id, state: "running", project_count: 0, work_item_count: 0, size: 0 });
  return others;
};
const showHistory = (exports: Export[], imports: ListedImport[] = [], workspace = acme) => {
  const server = fakeServer({ user: { ...rafi, timezone: "UTC" }, workspaces: [workspace], projects: [project("WEB", "Website")] });
  const state = { exports };
  server.on(`GET ${base}/exports`, () => ({ body: { items: state.exports } }));
  server.on(`GET ${base}/imports`, () => ({ body: { items: imports } }));
  open(page);
  return { server, state };
};
const historyRows = async () => (await within(await screen.findByRole("region", { name: "History" })).findAllByRole("listitem")).map((row) => row.textContent);
const noon = (day: number) => `2026-12-${String(day).padStart(2, "0")}T12:00:00Z`;
const names = async () => (await historyRows()).map((row) => /^(Workspace export|.\.csv)/.exec(row!)?.[0]);

describe("the export", () => {
  test("is asked for once, and offered as a download when it is ready", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const { server, state } = showHistory([]);
      expect(await screen.findByText("Nothing was imported or exported yet.")).toBeTruthy();
      expect(screen.getByText(/private projects, archived work items, comments and the email addresses of members/)).toBeTruthy();
      server.on(`POST ${base}/exports`, () => {
        state.exports = [beingMade()];
        return { status: 202, body: beingMade() };
      });
      fireEvent.click(screen.getByRole("button", { name: "Export workspace" }));
      expect((await screen.findByRole<HTMLButtonElement>("button", { name: "Exporting…" })).disabled).toBe(true);
      expect(await historyRows()).toEqual([expect.stringMatching(/^Workspace exportPreparing the file · Rafi PratamaDec 20.*Running$/)]);
      expect(server.sent(`POST ${base}/exports`)).toHaveLength(1);
      expect(screen.queryByRole("link", { name: /Download/ })).toBeNull();

      state.exports = [exported()];
      await act(() => vi.advanceTimersByTimeAsync(3500));
      const link = await screen.findByRole("link", { name: "Download the export of Dec 20" });
      expect(link.getAttribute("href")).toBe(`${base}/exports/e1/file`);
      expect(link.hasAttribute("download")).toBe(true);
      expect(await historyRows()).toEqual([expect.stringMatching(/^Workspace export3 projects · 1,204 work items · 1.2 MB · Rafi PratamaDec 20.*Download$/)]);
      expect(screen.getByRole<HTMLButtonElement>("button", { name: "Export workspace" }).disabled).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  test("says why there is no file", async () => {
    showHistory([exported({ state: "expired" }), exported({ id: "e2", state: "failed", failure: "disk_full" }), exported({ id: "e3", state: "failed", failure: "internal" })]);
    expect(await historyRows()).toEqual([
      expect.stringMatching(/The file was deleted.*Expired$/),
      expect.stringMatching(/The server has no space left.*Failed$/),
      expect.stringMatching(/Something went wrong on the server.*Failed$/),
    ]);
    expect(screen.queryByRole("link", { name: /Download/ })).toBeNull();
  });

  test("says nothing about an empty history when it cannot be loaded", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    server.on(`GET ${base}/imports`, () => ({ body: { items: [] } }));
    server.on(`GET ${base}/exports`, () => problem(422, "broken", "The history is broken."));
    open(page);
    expect(await screen.findByText("The history is broken.")).toBeTruthy();
    await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
    expect(screen.queryByText(/Nothing was imported/)).toBeNull();
  });

  test("shows that someone else was faster", async () => {
    const { server, state } = showHistory([]);
    await screen.findByText("Nothing was imported or exported yet.");
    server.on(`POST ${base}/exports`, () => {
      state.exports = [beingMade()];
      return problem(409, "export_running", "An export of this workspace is being made already.");
    });
    await press("Export workspace");
    expect(await screen.findByText("An export of this workspace is being made already.")).toBeTruthy();
    expect(await historyRows()).toHaveLength(1);
  });

  test("stands between the imports by its date, also when there are more", async () => {
    const { server } = showHistory([]);
    server.on(`GET ${base}/exports`, () => ({ body: { items: [exported({ created_at: noon(20) }), exported({ id: "e2", created_at: noon(10) })] } }));
    server.on(`GET ${base}/imports`, ({ url }) => ({
      body: url.searchParams.get("cursor")
        ? { items: [listed({ id: "i3", file_name: "c.csv", started_at: noon(5) })] }
        : { items: [listed({ file_name: "a.csv", started_at: noon(22) }), listed({ id: "i2", file_name: "b.csv", started_at: noon(15) })], next_cursor: "next" },
    }));
    cleanup();
    open(page);
    expect(await names()).toEqual(["a.csv", "Workspace export", "b.csv"]);
    await press("Show more");
    await waitFor(async () => expect(await names()).toEqual(["a.csv", "Workspace export", "b.csv", "Workspace export", "c.csv"]));
    expect(screen.queryByRole("button", { name: "Show more" })).toBeNull();
  });

  test("is only for owners", async () => {
    const { server } = showHistory([], [listed({})], acmeAs("admin"));
    expect(await historyRows()).toHaveLength(1);
    expect(screen.queryByRole("region", { name: "Export" })).toBeNull();
    expect(screen.getByText("Bring work in from other tools.")).toBeTruthy();
    expect(server.asked(`GET ${base}/exports`)).toEqual([]);
  });

  test("of one project is on its list, for everyone who sees it", async () => {
    const web = project("WEB", "Website");
    web.permissions = ["project.view"];
    fakeServer({ user: rafi, workspaces: [acmeAs("guest")], projects: [web] });
    open("/acme/projects/WEB/work-items");
    const link = await screen.findByRole("link", { name: "Export" });
    expect(link.getAttribute("href")).toBe(`${base}/projects/project-WEB/export`);
    expect(link.hasAttribute("download")).toBe(true);
  });
});

describe("the file", () => {
  test("is sent as it is, to the chosen project", async () => {
    const { server, app } = start(draft(), `${page}/csv?project=WEB`, { projects: [project("OPS", "Operations"), project("WEB", "Website")] });
    server.on(upload, () => ({ status: 201, body: draft() }));
    await waitFor(() => expect(screen.getByLabelText<HTMLSelectElement>("Import into").value).toBe("WEB"));
    await press("Continue");
    expect(screen.getByText("Choose a file.")).toBeTruthy();
    choose(csv());
    expect(screen.queryByText("Choose a file.")).toBeNull();
    await press("Continue");
    await heading("Field mapping");
    expect(server.sent(upload)).toEqual(["Task\nOne\n"]);
    expect(server.asked(upload)).toEqual(["?file_name=tasks.csv"]);
    expect(app.path()).toBe(`${page}/i1`);
  });

  test("is refused with the reason", async () => {
    const { server } = start(draft(), `${page}/csv`);
    server.on(upload, () => problem(422, "import_no_rows", "This file has only the names of the columns, and no rows."));
    // The only project needs no choice.
    await waitFor(() => expect(screen.getByLabelText<HTMLSelectElement>("Import into").value).toBe("WEB"));
    choose(csv(new Uint8Array(10 * 1024 * 1024 + 1)));
    expect(screen.getByText("This file is larger than 10 MB. Split it into smaller files.")).toBeTruthy();
    choose(csv(), csv());
    expect(screen.getByText("Choose one file at a time.")).toBeTruthy();
    choose(csv("Task\n"));
    await press("Continue");
    expect(await screen.findByText("This file has only the names of the columns, and no rows.")).toBeTruthy();
    expect(server.sent(upload)).toHaveLength(1);
    choose(csv());
    expect(screen.queryByText(/only the names of the columns/)).toBeNull();
  });

  test("needs a project when there are several", async () => {
    start(draft(), `${page}/csv`, { projects: [project("OPS", "Operations"), project("WEB", "Website")] });
    await screen.findByRole("option", { name: "Website · WEB" });
    await press("Continue");
    expect(screen.getByText("Choose a project.")).toBeTruthy();
    await pick("Import into", "WEB");
    expect(screen.queryByText("Choose a project.")).toBeNull();
    expect(screen.getByText("Turn each row into a work item in Website.")).toBeTruthy();
  });
});

describe("the mapping", () => {
  test("saves each choice, on top of the one before", async () => {
    const { server, state } = start(draft());
    await heading("Field mapping");
    await screen.findAllByRole("option", { name: "Working on" });
    let answer: (() => void) | undefined;
    state.wait = new Promise<void>((resolve) => (answer = resolve));
    // A field moves from one column to the other.
    fireEvent.change(screen.getByLabelText("Field for Notes"), { target: { value: "title" } });
    fireEvent.change(screen.getByLabelText("Field for Task"), { target: { value: "description" } });
    fireEvent.change(screen.getByLabelText("Status for To do"), { target: { value: "working-on" } });
    await waitFor(() => expect(screen.getByLabelText<HTMLSelectElement>("Field for Task").value).toBe("description"));
    expect((await screen.findByRole<HTMLButtonElement>("button", { name: "Please wait" })).disabled).toBe(true);
    answer?.();
    await waitFor(() => expect(continues()).toBeTruthy());
    const sent = mappings(server);
    expect(sent.map(({ version }) => version)).toEqual([1, 2, 3]);
    expect(sent[2]).toEqual({
      version: 3,
      fields: ["description", "status", "assignee", "title"],
      statuses: [{ value: "Backlog", status_id: "backlog" }, { value: "To do", status_id: "working-on" }],
      // Budi may get an account before the import, so nobody decides for him.
      people: [],
    });
  });

  test("cannot go on without a title, or with a status without a counterpart", async () => {
    const { app } = start(draft({ mapping: mapping({ missing: ["statuses"], statuses: [{ value: "Someday", rows: 4 }] }) }), `${page}/i1?step=preview`);
    // The preview has to wait.
    await heading("Status mapping");
    expect(continues().hasAttribute("disabled")).toBe(true);
    expect(screen.getByText(/Some values need a status of the project/)).toBeTruthy();
    await screen.findByRole("option", { name: "Working on" });
    await pick("Status for Someday", "working-on");
    await waitFor(() => expect(screen.queryByText(/Some values need a status/)).toBeNull());
    await userEvent.click(await screen.findByRole("link", { name: "Import & export" }));
    expect(app.path()).toBe(page);
  });

  test("asks who is meant when several people have the name", async () => {
    const rafis = [{ user_id: rafi.id, name: rafi.name, email: rafi.email }, { user_id: "u9", name: rafi.name, email: "rafi@agency.co" }];
    const { server } = start(draft({ mapping: mapping({ missing: ["people"], people: [{ value: "rafi pratama", rows: 2, decided: false, candidates: rafis }, { value: "Budi", rows: 6, decided: true, candidates: [] }] }) }));
    await heading("People");
    expect(continues().hasAttribute("disabled")).toBe(true);
    await pick("Person for rafi pratama", "Rafi Pratama (rafi@company.com)");
    await waitFor(() => expect(continues().hasAttribute("disabled")).toBe(false));
    await screen.findAllByRole("option", { name: "Maya Sari" });
    await pick("Person for Budi", "Maya Sari");
    await waitFor(() => expect(mappings(server).at(-1)?.people).toEqual([{ value: "rafi pratama", user_id: rafi.id }, { value: "Budi", user_id: maya.id }]));
    await waitFor(() => expect(continues()).toBeTruthy());
    await pick("Person for rafi pratama", "text");
    await waitFor(() => expect(mappings(server).at(-1)?.people[0]).toEqual({ value: "rafi pratama", user_id: null }));
    // The server keeps choices that it hears nothing about.
    await pick("Person for Budi", "text");
    await waitFor(() => expect(mappings(server).at(-1)?.people).toEqual([{ value: "rafi pratama", user_id: null }, { value: "Budi", user_id: null }]));
  });

  test("never overwrites what someone else has decided", async () => {
    const { state, server } = start(draft());
    await heading("Field mapping");
    state.stored = draft({ version: 5, mapping: mapping({ statuses: [{ value: "Backlog", rows: 2, status_id: "completed" }] }) });
    await pick("Field for Notes", "description");
    expect(await screen.findByText("Someone else changed this import")).toBeTruthy();
    await waitFor(() => expect(screen.getByLabelText<HTMLSelectElement>("Status for Backlog").value).toBe("completed"));
    expect(screen.getByLabelText<HTMLSelectElement>("Field for Notes").value).toBe("");
    await pick("Field for Notes", "description");
    await waitFor(() => expect(mappings(server).at(-1)).toMatchObject({ version: 5, statuses: [{ value: "Backlog", status_id: "completed" }] }));
  });
});

describe("the preview", () => {
  test("shows what will happen, and starts it once", async () => {
    const { server, state } = start(draft(), `${page}/i1?step=preview`);
    server.on(`POST ${path}/start`, () => {
      state.stored = ended({ state: "running", created_count: 0, left_out_count: 0, can_download: false });
      return { status: 202, body: state.stored };
    });
    const items = within(await screen.findByRole("table", { name: "First 1 of 128 rows" }));
    expect(items.getByRole("row", { name: "Homepage copy Not started Budi (as text) 12 Jan 2027 Design" })).toBeTruthy();
    const problems = within(await screen.findByRole("table", { name: "Rows that cannot be imported" }));
    expect(problems.getByRole("row", { name: "Row 77 The title is empty —" })).toBeTruthy();
    expect(screen.getByText("2 rows will be left out")).toBeTruthy();
    expect(screen.getByText("Budi appears on 6 rows. Their name is kept on the work item as text.")).toBeTruthy();
    await userEvent.dblClick(screen.getByRole("button", { name: "Import 128 work items" }));
    await heading("Importing into Website");
    expect(server.sent(`POST ${path}/start`)).toEqual([{ version: 1, basis: "abc" }]);
  });

  // E06-REQ-12
  test("shows the cycles, and says which names lead to none", async () => {
    const { server } = start(draft(), `${page}/i1?step=preview`);
    server.on(`GET ${path}/preview`, () => ({
      body: preview({ items: [{ row: 2, title: "Homepage copy", status: "Not started", status_id: "not-started", cycle: "Sprint 14", labels: [] }], unknown_cycles: [{ name: "Sprint 9", rows: 3 }, { name: "Q1", rows: 1 }], unknown_cycle_count: 2 }),
    }));
    expect(await screen.findByRole("columnheader", { name: "Cycle" })).toBeTruthy();
    expect(screen.getByRole("cell", { name: "Sprint 14" })).toBeTruthy();
    expect(screen.getByText("2 cycles are not there")).toBeTruthy();
    expect(screen.getByText("Sprint 9 (3 rows), Q1 (1 row). Website has no cycle with these names, or it is completed. The work items are imported without a cycle.")).toBeTruthy();
  });

  test("leads back to the mapping when the project has changed", async () => {
    const { server, state } = start(draft(), `${page}/i1?step=preview`);
    server.on(`POST ${path}/start`, () => {
      state.stored = draft({ mapping: mapping({ missing: ["statuses"], statuses: [{ value: "Backlog", rows: 2 }] }) });
      return problem(409, "import_project_changed", "The project has changed.");
    });
    await userEvent.click(await screen.findByRole("button", { name: "Import 128 work items" }));
    expect(await screen.findByText("The project has changed since this preview")).toBeTruthy();
    expect(screen.getByLabelText<HTMLSelectElement>("Status for Backlog").value).toBe("");
    expect(continues().hasAttribute("disabled")).toBe(true);
  });

  test("cannot import nothing", async () => {
    const { server } = start(draft());
    server.on(`GET ${path}/preview`, () => ({ body: preview({ create_count: 0, problem_count: 130, items: [], kept_names: [], kept_name_count: 0 }) }));
    await userEvent.click(await screen.findByRole("button", { name: "Continue to preview" }));
    expect(await screen.findByText("No row can be imported")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Import 0 work items" }).hasAttribute("disabled")).toBe(true);
  });
});

describe("the import", () => {
  test("goes on without the page, which catches up", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const { state } = start(ended({ state: "running", created_count: 98, left_out_count: 2, can_download: false }));
      await heading("Importing into Website");
      expect(screen.getByText(/^100 of 130 rows done\./)).toBeTruthy();
      expect(screen.getByRole<HTMLProgressElement>("progressbar", { name: "Rows done" }).value).toBe(100);
      state.stored = ended();
      await act(() => vi.advanceTimersByTimeAsync(1100));
      await heading("128 work items are in Website");
      expect(screen.getByRole("link", { name: "Download the 2 rows" }).getAttribute("href")).toBe(`${path}/left-out-rows`);
      expect(screen.getByRole("link", { name: "Open work items" }).getAttribute("href")).toBe("/acme/projects/WEB/work-items");
    } finally {
      vi.useRealTimers();
    }
  });

  test.each([
    [ended({ left_out_count: 0, can_download: false }), "Every row of the file became a work item."],
    [ended({ can_download: false }), "2 rows were left out. The file with these rows was deleted 7 days after the import."],
    [
      ended({ state: "failed", failure: "internal", created_count: 98, left_out_count: 32 }),
      "Something went wrong on the server. 98 work items are in Website, and they stay there. 32 rows were left out. Download them, fix them and import that file again.",
    ],
    [
      ended({ state: "failed", failure: "access_lost", created_count: 0, left_out_count: 130 }),
      "Rafi Pratama may no longer import into Website. It created no work items. 130 rows were left out. Download them, fix them and import that file again.",
    ],
  ])("says what became of every row (%#)", async (stored, text) => {
    start(stored);
    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.queryByRole("link", { name: /^Download/ }) !== null).toBe(stored.can_download);
  });
});

test("a name without an account stays on the work item until somebody takes over", async () => {
  const { server } = start(draft(), "/acme/projects/WEB/work-items", { workItems: [workItem("WEB-1", "Contact form", { assignee_text: "Budi" })] });
  const button = await screen.findByRole("button", { name: "Assignee of WEB-1: Budi (no account)" });
  expect(button.textContent).toBe("B");
  // Another change leaves the name alone.
  await userEvent.click(screen.getByRole("button", { name: "Priority of WEB-1: No priority" }));
  await userEvent.click(await screen.findByRole("button", { name: "High" }));
  expect(await screen.findByRole("button", { name: "Priority of WEB-1: High" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Assignee of WEB-1: Budi (no account)" })).toBeTruthy();
  await userEvent.click(button);
  const panel = within(document.getElementById(button.getAttribute("popovertarget")!)!);
  expect(panel.getByText("Budi")).toBeTruthy();
  await userEvent.click(await panel.findByRole("button", { name: "Maya Sari" }));
  expect(await screen.findByRole("button", { name: "Assignee of WEB-1: Maya Sari" })).toBeTruthy();
  expect(server.state.workItems[0]).not.toHaveProperty("assignee_text");
});
