import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vitest";
import type { Delivery, GitHub, Instance, PullRequest, Repository, StatusChanges } from "./api/client";
import * as elsewhere from "./leave";
import { outdatedBy } from "./live/signals";
import { notification } from "./test/inbox";
import { heading, open, press } from "./test/open";
import { project } from "./test/projects";
import { acme, acmeAs, fakeServer, member, problem, rafi } from "./test/server";
import { workItem } from "./test/work-items";

vi.mock("./leave", () => ({ leave: vi.fn() }));
beforeEach(() => void vi.mocked(elsewhere.leave).mockReset());

const base = "/api/v1/workspaces/acme";
const path = `${base}/integrations/github`;
const page = "/acme/settings/integrations/github";
const user = { ...rafi, timezone: "UTC" };
const key = "-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----";

const draft = (change: Partial<GitHub> = {}): GitHub => ({
  state: "draft",
  version: 1,
  connection_id: "c1",
  webhook_url: "https://pacetion.acme.com/api/v1/hooks/github/c1",
  setup_url: "https://pacetion.acme.com/acme/settings/integrations/github",
  app_id: "",
  secrets: "missing",
  account: "",
  installation_url: "",
  connected_by: "",
  is_loaded: false,
  ...change,
});
const connected = (change: Partial<GitHub> = {}): GitHub =>
  draft({
    state: "connected",
    version: 4,
    app_id: "1048576",
    secrets: "saved",
    account: "acme-labs",
    installation_url: "https://github.com/organizations/acme-labs/settings/installations/7001",
    connected_by: "Rafi Pratama",
    connected_at: "2026-03-12T10:00:00Z",
    is_loaded: true,
    ...change,
  });
const repository = (id: string, name: string, change: Partial<Repository> = {}): Repository => ({
  id,
  full_name: name,
  default_branch: "main",
  shared: true,
  linked_item_count: 0,
  version: 1,
  ...change,
});
const delivery = (id: string, change: Partial<Delivery> = {}): Delivery => ({
  id,
  received_at: new Date(Date.now() - 2.5 * 60_000).toISOString(),
  event: "pull_request.closed",
  repository: "acme-labs/web",
  number: 412,
  state: "done",
  outcome: "completed",
  codes: ["WEB-41"],
  ...change,
});

type Stored = { github: GitHub | undefined; repositories: Repository[]; changes: StatusChanges[]; deliveries: Delivery[] };

/** A server with the connection as the test wants it. Like the real one, it refuses old versions. */
function start(github: GitHub | undefined, at = page, initial: Partial<Stored> = {}, other: Parameters<typeof fakeServer>[0] = {}) {
  const server = fakeServer({ user, workspaces: [acme], members: [member(rafi, "owner")], projects: [project("WEB", "Website"), project("API", "Backend")], ...other });
  const stored: Stored = {
    github,
    repositories: [repository("r1", "acme-labs/web", { project_id: "project-WEB", linked_item_count: 142 }), repository("r2", "acme-labs/api", { linked_item_count: 1 }), repository("r3", "acme-labs/tokens", { shared: false })],
    changes: [{ project_id: "project-WEB", merged_status_id: "completed", version: 0 }],
    deliveries: [],
    ...initial,
  };
  server.on(`GET ${base}/integrations`, () => ({ body: { items: [{ provider: "github", state: stored.github?.state ?? "draft" }] } }));
  server.on(`GET ${path}`, () => (stored.github ? { body: stored.github } : problem(404, "not_found", "Not found.")));
  server.on(`PUT ${path}`, () => ({ body: (stored.github ??= draft()) }));
  server.on(`DELETE ${path}`, () => {
    stored.github = undefined;
    return { status: 204 };
  });
  server.on(`GET ${path}/repositories`, () => ({ body: { items: stored.repositories } }));
  for (const { id } of stored.repositories) {
    server.on(`PATCH ${path}/repositories/${id}`, ({ body }) => {
      const { project_id: next, version } = body as { project_id: string | null; version: number };
      const found = stored.repositories.find((r) => r.id === id)!;
      if (found.version !== version) return problem(409, "version_conflict", "Someone else changed this in the meantime.");
      const { project_id: _, ...rest } = found;
      const saved = { ...rest, version: version + 1, ...(next && { project_id: next }) };
      stored.repositories = stored.repositories.map((r) => (r.id === id ? saved : r));
      return { body: saved };
    });
  }
  server.on(`GET ${path}/status-changes`, () => ({ body: { items: stored.changes } }));
  for (const { project_id: id } of stored.changes) {
    server.on(`PATCH ${path}/status-changes/${id}`, ({ body }) => {
      const { version, ...next } = { ...stored.changes.find((c) => c.project_id === id), ...(body as StatusChanges) };
      const saved = { project_id: id, version: version + 1, ...Object.fromEntries(Object.entries(next).filter(([, value]) => value)) };
      stored.changes = stored.changes.map((c) => (c.project_id === id ? saved : c));
      return { body: saved };
    });
  }
  server.on(`GET ${path}/deliveries`, () => ({ body: { items: stored.deliveries } }));
  return { server, stored, app: open(at) };
}

const field = (name: string) => screen.getByLabelText<HTMLInputElement>(name);
const fill = (values: Record<string, string>) => {
  for (const [name, value] of Object.entries(values)) fireEvent.change(field(name), { target: { value } });
};
const options = (name: string) => [...screen.getByLabelText<HTMLSelectElement>(name).options].map((option) => option.text);
const chosen = (name: string) => screen.getByLabelText<HTMLSelectElement>(name).selectedOptions[0]?.text;
const card = (name: string) => screen.findByRole("region", { name });

describe("the integrations", () => {
  test.each([
    [undefined, "Connect GitHub", undefined],
    [connected(), "Configure GitHub", "Connected"],
    [connected({ state: "reconnect", problem: "installation_gone" }), "Configure GitHub", "Reconnect needed"],
  ])("say how GitHub is doing (%#)", async (github, link, state) => {
    start(github, "/acme/settings/integrations");
    const list = await screen.findByRole("list", { name: "Integrations" });
    expect(within(list).getByRole("link", { name: link }).getAttribute("href")).toBe(page);
    expect(within(list).queryAllByText(/^(Connected|Reconnect needed)$/).map((node) => node.textContent)).toEqual(state ? [state] : []);
    expect(screen.getAllByRole("link", { name: "Integrations", hidden: true })[0]!.getAttribute("aria-current")).toBe("page");
  });

  test.each(["/acme/settings/integrations", page])("%s is only for those who manage the workspace", async (at) => {
    start(undefined, at, {}, { workspaces: [acmeAs("member")] });
    await heading("This page wandered off");
    expect(screen.queryByRole("link", { name: "Integrations", hidden: true })).toBeNull();
  });

  test("a demo has none", async () => {
    const { server } = start(undefined, "/acme");
    await heading("Welcome to Acme");
    cleanup();
    const demo: Instance = { version: "0.1.0", edition: "core", features: ["demo"], setup_required: false, max_file_bytes: 1 };
    server.on("GET /api/v1/instance", () => ({ body: demo }));
    server.on("GET /api/v1/demo", () => ({ body: { expires_at: new Date(Date.now() + 3_600_000).toISOString() } }));
    open("/acme/settings/profile");
    await heading("Profile");
    expect(screen.queryByRole("link", { name: "Integrations", hidden: true })).toBeNull();
    cleanup();
    open(page);
    await heading("This page wandered off");
  });
});

// E12-REQ-01
describe("connecting", () => {
  test("gives the addresses, saves the app and opens the page of GitHub", async () => {
    const { server } = start(undefined);
    await card("1. Create a GitHub App");
    expect(field("Webhook URL").value).toBe("https://pacetion.acme.com/api/v1/hooks/github/c1");
    expect(field("Setup URL").value).toBe("https://pacetion.acme.com/acme/settings/integrations/github");
    expect(server.sent(`PUT ${path}`)).toHaveLength(1);
    await press("Save and install");
    expect(server.sent(`PUT ${path}/app`)).toEqual([]);
    expect(screen.getByText("Enter the App ID from the page of your app.")).toBeTruthy();
    expect(document.activeElement).toBe(field("App ID"));

    fill({ "App ID": "1048576", "Webhook secret": "secret", "Private key": key });
    server.on(`PUT ${path}/app`, () => ({ body: { connection: draft({ version: 2 }), install_url: "https://github.com/apps/pacetion-acme/installations/new?state=s" } }));
    await press("Save and install");
    await waitFor(() => expect(elsewhere.leave).toHaveBeenCalledWith("https://github.com/apps/pacetion-acme/installations/new?state=s"));
    expect(server.sent(`PUT ${path}/app`)).toEqual([{ app_id: "1048576", private_key: key, webhook_secret: "secret", version: 1, connection_id: "c1" }]);
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "Please wait" }).disabled).toBe(true);
  });

  test("a wrong key stands at its field, and GitHub that does not answer above the form", async () => {
    const { server } = start(draft());
    await card("2. Enter its details");
    fill({ "App ID": "1", "Webhook secret": "secret", "Private key": key });
    server.on(`PUT ${path}/app`, () => problem(422, "validation_failed", "", { errors: [{ location: "body.private_key", message: "GitHub doesn't accept this key for the app" }] }));
    await press("Save and install");
    await screen.findByText("GitHub doesn't accept this key for the app");
    expect(field("Private key").getAttribute("aria-invalid")).toBe("true");
    server.on(`PUT ${path}/app`, () => problem(503, "github_unreachable", "GitHub doesn't answer. Nothing was saved."));
    await press("Save and install");
    expect((await screen.findByRole("alert")).textContent).toContain("GitHub doesn't answer. Nothing was saved.");
    expect([field("App ID").value, field("Webhook secret").value, field("Private key").value]).toEqual(["1", "secret", key]);
    expect(elsewhere.leave).not.toHaveBeenCalled();
  });

  // INV-5
  test("a change by somebody else is shown before the next try", async () => {
    const { server, stored } = start(draft());
    await card("2. Enter its details");
    fill({ "App ID": "1", "Webhook secret": "secret", "Private key": key });
    server.on(`PUT ${path}/app`, () => problem(409, "version_conflict", "Someone else changed this in the meantime."));
    stored.github = draft({ version: 7, app_id: "22" });
    await press("Save and install");
    await screen.findByText("Someone else changed this in the meantime.");
    await waitFor(() => expect(server.asked(`GET ${path}`)).toHaveLength(2));
    await screen.findByRole("button", { name: "Save and install" });
    await press("Save and install");
    await waitFor(() => expect(server.sent(`PUT ${path}/app`).map((body) => (body as GitHub).version)).toEqual([1, 7]));
    expect(field("App ID").value).toBe("1");
  });

  test("another connection made meanwhile gets a form of its own, and the page says why", async () => {
    const { server, stored } = start(draft());
    await card("2. Enter its details");
    fill({ "App ID": "1", "Webhook secret": "secret", "Private key": key });
    server.on(`PUT ${path}/app`, () => problem(409, "version_conflict", "Someone else changed this in the meantime."));
    stored.github = draft({ connection_id: "c2", webhook_url: "https://pacetion.acme.com/api/v1/hooks/github/c2" });
    await press("Save and install");
    await screen.findByText("Someone else changed this in the meantime.");
    await waitFor(() => expect(field("Webhook URL").value).toMatch(/c2$/));
    expect(field("App ID").value).toBe("");
  });

  test("finishes when GitHub sends the person back, and only once", async () => {
    const { server, stored, app } = start(draft({ version: 2, app_id: "1048576", secrets: "saved" }), `${page}?installation_id=7001&setup_action=install&state=abc.def`);
    server.on(`POST ${path}/installation`, () => ({ body: (stored.github = connected()) }));
    await screen.findByText("Connected to acme-labs by Rafi Pratama · 12 Mar 2026");
    expect(server.sent(`POST ${path}/installation`)).toEqual([{ installation_id: 7001, state: "abc.def" }]);
    expect([app.path(), app.search()]).toEqual([page, ""]);
    expect(screen.queryByLabelText("Private key")).toBeNull();
  });

  test("a refused return says so and keeps the form", async () => {
    const { server } = start(draft({ version: 2 }), `${page}?installation_id=7001&state=other`);
    server.on(`POST ${path}/installation`, () => problem(403, "github_state_refused", "This installation was not started from here, or it took too long. Start again."));
    expect((await screen.findByRole("alert")).textContent).toContain("This installation was not started from here");
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
    await card("2. Enter its details");
  });

  test("can be finished again when GitHub did not answer", async () => {
    const { server, stored } = start(draft({ version: 2 }), `${page}?installation_id=7001&state=s`);
    server.on(`POST ${path}/installation`, () => problem(503, "github_unreachable", "GitHub doesn't answer."));
    await screen.findByText("GitHub doesn't answer.");
    server.on(`POST ${path}/installation`, () => ({ body: (stored.github = connected()) }));
    await press("Try again");
    await screen.findByText("Connected to acme-labs by Rafi Pratama · 12 Mar 2026");
    expect(server.sent(`POST ${path}/installation`)[1]).toEqual({ installation_id: 7001, state: "s" });
  });

  test("says that an owner of the organization has to approve the app", async () => {
    const { server } = start(draft({ version: 2 }), `${page}?setup_action=request&state=s`);
    await screen.findByText("An owner has to approve the app");
    expect(server.sent(`POST ${path}/installation`)).toEqual([]);
  });
});

describe("a connection", () => {
  // E12-REQ-03
  test("shows the repositories and gives them a project", async () => {
    const { server, stored } = start(connected());
    const list = await screen.findByRole("list", { name: "Repositories" });
    await waitFor(() => expect(options("Project of acme-labs/web")).toEqual(["No project", "Website", "Backend"]));
    expect(within(list).getAllByRole("listitem").map((row) => [...row.querySelectorAll("p")].map((p) => p.textContent))).toEqual([
      ["acme-labs/web", "main · 142 linked work items"],
      ["acme-labs/api", "main · 1 linked work item"],
      ["acme-labs/tokens", "No longer shared with Pacetion"],
    ]);
    expect([chosen("Project of acme-labs/web"), chosen("Project of acme-labs/api")]).toEqual(["Website", "No project"]);
    await userEvent.selectOptions(screen.getByLabelText("Project of acme-labs/api"), "Backend");
    // Right after the first one: it builds on the version of that.
    await userEvent.selectOptions(screen.getByLabelText("Project of acme-labs/api"), "Website");
    await waitFor(() => expect(stored.repositories[1]!.project_id).toBe("project-WEB"));
    await userEvent.selectOptions(screen.getByLabelText("Project of acme-labs/web"), "No project");
    await waitFor(() => expect(stored.repositories[0]!.project_id).toBeUndefined());
    expect(server.sent(`PATCH ${path}/repositories/r2`)).toEqual([{ project_id: "project-API", version: 1 }, { project_id: "project-WEB", version: 2 }]);
    expect(screen.getByRole("link", { name: "Open GitHub" }).getAttribute("href")).toBe("https://github.com/organizations/acme-labs/settings/installations/7001");
  });

  test("a conflict shows what is stored now", async () => {
    const { stored } = start(connected());
    await screen.findByLabelText("Project of acme-labs/api");
    await waitFor(() => expect(options("Project of acme-labs/api")).toHaveLength(3));
    stored.repositories = stored.repositories.map((r) => (r.id === "r2" ? { ...r, version: 5, project_id: "project-WEB" } : r));
    await userEvent.selectOptions(screen.getByLabelText("Project of acme-labs/api"), "Backend");
    await screen.findByText("Couldn't change acme-labs/api");
    await waitFor(() => expect(chosen("Project of acme-labs/api")).toBe("Website"));
  });

  test("waits for the repositories", async () => {
    const { stored } = start(connected({ is_loaded: false }), page, { repositories: [] });
    await screen.findByText("Loading the repositories from GitHub…");
    // No signal tells of it.
    stored.github = connected();
    stored.repositories = [repository("r1", "acme-labs/web")];
    await screen.findByLabelText("Project of acme-labs/web", {}, { timeout: 4000 });
    expect(screen.queryByText("Loading the repositories from GitHub…")).toBeNull();
  });

  test("says when GitHub shares no repository", async () => {
    start(connected(), page, { repositories: [] });
    await screen.findByText("GitHub shares no repository with Pacetion.");
  });

  // E12-REQ-06
  test("says what pull requests do to work items, for each project", async () => {
    const { server } = start(connected(), page, { changes: [{ project_id: "project-WEB", merged_status_id: "completed", version: 0 }, { project_id: "project-API", merged_status_id: "completed", opened_status_id: "backlog", version: 3 }] });
    const changes = await card("Status changes");
    await waitFor(() => expect(options("Pull request opened")).toEqual(["No change", "Backlog", "Not started", "Working on", "Completed"]));
    expect(options("Merged into the main branch")).toEqual(["Completed"]);
    expect([chosen("Pull request opened"), chosen("Merged into the main branch"), chosen("Closed without merging")]).toEqual(["No change", "Completed", "No change"]);
    await userEvent.selectOptions(screen.getByLabelText("Pull request opened"), "Working on");
    await userEvent.selectOptions(screen.getByLabelText("Closed without merging"), "Backlog");
    // Only what was changed: the default for merges stays one.
    await waitFor(() => expect(server.sent(`PATCH ${path}/status-changes/project-WEB`)).toEqual([{ opened_status_id: "working-on", version: 0 }, { closed_status_id: "backlog", version: 1 }]));
    await userEvent.selectOptions(within(changes).getByLabelText("Project"), "Backend");
    await waitFor(() => expect(chosen("Pull request opened")).toBe("Backlog"));
  });

  test("without a project there is nothing to choose", async () => {
    start(connected(), page, { changes: [] });
    await within(await card("Status changes")).findByText("First, give a repository its project.");
  });

  // E12-REQ-10
  test("shows what became of webhooks, and processes a failed one again", async () => {
    const { server, stored } = start(connected(), page, {
      deliveries: [
        delivery("d1"),
        delivery("d2", { event: "pull_request.opened", state: "failed", number: 418, codes: [] }),
        delivery("d3", { outcome: "none", codes: [] }),
        delivery("d4", { outcome: "linked", codes: ["WEB-1", "WEB-2"] }),
        delivery("d5", { event: "installation_repositories.added", repository: "", number: 0, outcome: "repositories", codes: [] }),
      ],
    });
    const list = await screen.findByRole("list", { name: "Webhook deliveries" });
    await within(list).findByText("Failed");
    expect(within(list).getAllByRole("listitem").map((row) => [...row.querySelectorAll("time, span")].map((node) => node.textContent))).toEqual([
      ["2m ago", "pull_request.closed", "acme-labs/web #412", "WEB-41 completed"],
      ["2m ago", "pull_request.opened", "acme-labs/web #418", "Failed"],
      ["2m ago", "pull_request.closed", "acme-labs/web #412", "No work item named"],
      ["2m ago", "pull_request.closed", "acme-labs/web #412", "WEB-1, WEB-2 linked"],
      ["2m ago", "installation_repositories.added", "", "Repositories loaded"],
    ]);
    server.on(`POST ${path}/deliveries/d2/process`, () => {
      stored.deliveries = stored.deliveries.map((d) => (d.id === "d2" ? { ...d, state: "waiting" as const } : d));
      return { status: 202 };
    });
    await userEvent.click(within(list).getByRole("button", { name: "Process acme-labs/web #418 again" }));
    await within(list).findByText("Waiting");
    expect(within(list).queryByRole("button")).toBeNull();
  });

  // E12-REQ-02
  test("replaces the secrets without showing them", async () => {
    const { server, stored } = start(connected());
    const about = await card("Connection");
    expect(about.textContent).toContain("App ID 1048576");
    expect(about.textContent).toContain("Key and secret Saved");
    await press("Replace secrets");
    expect([field("App ID").value, field("Webhook secret").value, field("Private key").value]).toEqual(["1048576", "", ""]);
    await press("Cancel");
    expect(screen.queryByLabelText("Private key")).toBeNull();
    await press("Replace secrets");
    fill({ "Webhook secret": "new", "Private key": key });
    server.on(`PUT ${path}/app`, () => ({ body: { connection: (stored.github = connected({ version: 5 })) } }));
    await press("Save");
    await screen.findByText("Secrets saved");
    expect(screen.queryByLabelText("Private key")).toBeNull();
    expect(elsewhere.leave).not.toHaveBeenCalled();
  });

  test.each([
    ["secrets_unreadable", "another PACETION_SECRET_KEY"],
    ["credentials_refused", "no longer accepts the private key"],
    ["installation_gone", "no longer installed"],
  ] as const)("asks to connect again: %s", async (reason, text) => {
    start(connected({ state: "reconnect", problem: reason, secrets: reason === "secrets_unreadable" ? "missing" : "saved" }));
    expect((await screen.findByRole("alert")).textContent).toContain(text);
    expect(screen.getByRole("button", { name: "Connect again" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Replace secrets" })).toBeNull();
    await screen.findByLabelText("Project of acme-labs/web"); // the rest of the page is still there
  });

  test("a draft with saved secrets says so, and can delete them", async () => {
    const { server } = start(draft({ version: 2, app_id: "1048576", secrets: "saved" }));
    expect((await card("Connection")).textContent).toContain("Key and secret Saved");
    expect(screen.queryByRole("button", { name: "Replace secrets" })).toBeNull(); // the form is there already
    await press("Disconnect");
    await userEvent.click(within(screen.getByRole("dialog", { name: "Disconnect GitHub?" })).getByRole("button", { name: "Disconnect" }));
    await screen.findByRole("link", { name: "Connect GitHub" });
    expect(server.asked(`DELETE ${path}`)).toHaveLength(1);
  });

  // E12-REQ-11
  test("disconnects after a question", async () => {
    const { server, app } = start(connected());
    await card("Connection");
    await press("Disconnect");
    const dialog = screen.getByRole("dialog", { name: "Disconnect GitHub?" });
    expect(dialog.textContent).toContain("Pull requests that are already linked stay on their work items.");
    server.on(`DELETE ${path}`, () => problem(500, "internal_error", "Something broke."));
    await userEvent.click(within(dialog).getByRole("button", { name: "Disconnect" }));
    await within(dialog).findByText("Something broke.");
    server.on(`DELETE ${path}`, () => {
      server.on(`GET ${base}/integrations`, () => ({ body: { items: [{ provider: "github", state: "draft" }] } }));
      return { status: 204 };
    });
    await userEvent.click(within(dialog).getByRole("button", { name: "Disconnect" }));
    await screen.findByRole("link", { name: "Connect GitHub" });
    expect(app.path()).toBe("/acme/settings/integrations");
    expect(server.sent(`PUT ${path}`)).toEqual([]); // no new connection
  });
});

const pullRequest = (number: number, change: Partial<PullRequest> = {}): PullRequest => ({
  id: `pr-${number}`,
  repository: "acme-labs/web",
  number,
  title: "Add skeletons",
  state: "merged",
  author: "priya",
  url: `https://github.com/acme-labs/web/pull/${number}`,
  updated_at: new Date(Date.now() - 2.5 * 3_600_000).toISOString(),
  completes: true,
  ...change,
});

const startItem = (pullRequests: PullRequest[]) =>
  start(undefined, "/acme/work-items/WEB-1", {}, {
    workItems: [workItem("WEB-1", "Fix the header")],
    pages: {
      "item-WEB-1": {
        pullRequests,
        activity: [{ id: "e1", type: "work_item.updated", at: "2026-12-20T00:00:00Z", integration: "github", changes: [{ field: "status", from: ["Backlog"], to: ["Completed"] }] }],
      },
    },
  });

// E12-REQ-04, E12-REQ-05
describe("on a work item", () => {
  test("there are its pull requests, and the history names GitHub", async () => {
    startItem([pullRequest(412), pullRequest(418, { state: "open", title: "Retry", author: "" }), pullRequest(419, { state: "closed" })]);
    const list = await screen.findByRole("list", { name: "Pull requests" });
    expect(within(list).getAllByRole("listitem").map((row) => row.textContent)).toEqual([
      "#412Add skeletonsacme-labs/web · priya · 2h agoMerged",
      "#418Retryacme-labs/web · 2h agoOpen",
      "#419Add skeletonsacme-labs/web · priya · 2h agoClosed",
    ]);
    const link = within(list).getByRole("link", { name: "Retry" });
    expect([link.getAttribute("href"), link.getAttribute("rel")]).toEqual(["https://github.com/acme-labs/web/pull/418", "noreferrer"]);
    await waitFor(() => expect(screen.getByRole("list", { name: "Activity" }).textContent).toContain("GitHub changed status from Backlog to Completed"));
  });

  test("without one, nothing is there", async () => {
    startItem([]);
    await screen.findByRole("list", { name: "Activity" });
    expect(screen.queryByText("Pull requests")).toBeNull();
  });
});

test("the inbox names GitHub", async () => {
  const item = notification("n1", { reason: "status", actor: undefined, integration: "github", comment: undefined, status: { from: "Backlog", to: "Completed", completed: true } });
  start(undefined, "/acme/inbox", {}, { inbox: [item] });
  const row = await screen.findByRole("link", { name: /Fix the header/ });
  expect(row.textContent).toContain("GitHubcompleted");
});

const keys = (type: string) => outdatedBy({ id: "", type, subject_id: "" }, "acme").queries.map((names) => names.slice(1).join(" "));

test("live updates load what they are about", () => {
  expect(keys("integration.synced")).toEqual(["integrations acme"]);
  expect(keys("pull_request.linked")).toEqual(["work-item acme"]);
});
