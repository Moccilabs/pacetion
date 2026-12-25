import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { suggestIdentifier } from "./screens/projects/identifier";
import { heading, open, press } from "./test/open";
import { label, project } from "./test/projects";
import { acme, acmeAs, fakeServer, member, problem, rafi } from "./test/server";
import { streams } from "./test/stream";

const dina = member({ id: "u2", name: "Dina Kusuma", email: "dina@company.com" }, "member");
const ben = member({ id: "u3", name: "Ben Kusuma", email: "ben@agency.co" }, "guest");
const everyone = [member(rafi, "owner"), dina, ben];
const lead = { user_id: rafi.id, name: rafi.name };
const dialog = () => within(screen.getByRole("dialog", { name: /./ }));
const card = async (name: string) => within(await screen.findByRole("region", { name }));
const base = "/api/v1/workspaces/acme";
const openMenu = async (of: string, item: string) => {
  await userEvent.click(await screen.findByRole("button", { name: `Actions for ${of}` }));
  // jsdom has no popovers, so the content of every menu is there. The button controls its own.
  const menu = document.getElementById(screen.getByRole("button", { name: `Actions for ${of}` }).getAttribute("popovertarget")!)!;
  await userEvent.click(within(menu).getByRole("button", { name: item, hidden: true }));
};

afterEach(() => void vi.useRealTimers());

test.each([
  ["Website redesign", "WEB"],
  ["OKRs Q4", "OKR"],
  ["2027 plans", "PLA"],
  ["Q4", "Q4"],
  ["Élan vital", "ELA"],
  ["A big one", "ABI"],
  ["日本語", ""],
  ["X", ""],
])("suggests an identifier for %s", (name, identifier) => expect(suggestIdentifier(name)).toBe(identifier));

describe("creating a project", () => {
  test("the identifier follows the name until someone edits it", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], members: everyone });
    const app = open("/acme/onboarding/start");
    await heading("Acme is ready");
    await userEvent.click(screen.getByRole("button", { name: /^Create your first project/ }));
    const name = dialog().getByLabelText("Project name");
    const identifier = dialog().getByLabelText("Identifier");
    await userEvent.type(name, "Website redesign");
    expect(identifier).toHaveProperty("value", "WEB");
    expect(dialog().getByText(/Work items get codes like WEB-1\./)).toBeTruthy();
    await userEvent.clear(identifier);
    await userEvent.type(identifier, "si-te2longer");
    expect(identifier).toHaveProperty("value", "SITE2L");
    await userEvent.type(name, " and more");
    expect(identifier).toHaveProperty("value", "SITE2L");
    // Guests cannot lead.
    await waitFor(() => expect(within(dialog().getByLabelText("Lead")).getAllByRole("option").map((o) => o.textContent)).toEqual(["No lead", "Rafi Pratama", "Dina Kusuma"]));

    await press("Create project");
    await heading("Website redesign and more");
    expect(app.path()).toBe("/acme/projects/SITE2L");
    expect(server.sent(`POST ${base}/projects`)).toEqual([
      { name: "Website redesign and more", identifier: "SITE2L", description: "", visibility: "workspace", lead_id: "u1" },
    ]);
    await screen.findByText("No work items yet");
  });

  test("a taken identifier is explained at its field", async () => {
    fakeServer({ user: rafi, workspaces: [acme], projects: [project("SITE", "Site", { former: ["WEB"] })] });
    open("/acme/projects");
    await userEvent.click((await screen.findAllByRole("button", { name: "New project" }))[0]!);
    await press("Create project");
    expect(dialog().getByText("Enter a name.")).toBeTruthy();
    expect(document.activeElement).toBe(dialog().getByLabelText("Project name"));
    await userEvent.type(dialog().getByLabelText("Project name"), "Web");
    await press("Create project");
    await dialog().findByText("Another project uses or used it.");
    expect(dialog().getByLabelText("Identifier").getAttribute("aria-invalid")).toBe("true");
  });

  test("the empty home offers it, except to guests", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("member")] });
    open("/acme");
    await userEvent.click(await screen.findByRole("button", { name: "Create your first project" }));
    expect(dialog().getByLabelText("Project name")).toBeTruthy();
  });

  test("the home names no project until it knows whether there is one", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    let answer!: (response: ReturnType<typeof problem>) => void;
    server.on(`GET ${base}/projects`, () => new Promise((resolve) => (answer = resolve)));
    open("/acme");
    await heading("Welcome to Acme");
    expect(screen.getByText("Your workspace is ready.")).toBeTruthy();
    answer(problem(500, "internal_error", "It broke."));
    await screen.findByText("It broke.");
    expect(screen.getByText("Your workspace is ready.")).toBeTruthy();

    await press("Try again");
    answer({ body: { items: [], total: 0, leads: [] } });
    await screen.findByRole("button", { name: "Create your first project" });
    expect(screen.queryByText("It broke.")).toBeNull();
  });

  test("guests see what is missing", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("guest")] });
    open("/acme");
    await screen.findByText("Projects show up here once someone shares one with you.");
    expect(screen.queryByRole("button", { name: "Create your first project" })).toBeNull();
  });
});

/** The sidebar of the page that is shown now. */
const sidebar = async () => within(await screen.findByRole("navigation", { name: "Acme" }));

describe("the projects page", () => {
  const projects = [
    project("WEB", "Website", { lead }),
    project("OPS", "Operations", { visibility: "private", permissions: ["project.view"] }),
  ];

  test("lists projects, finds them and filters by lead", async () => {
    fakeServer({ user: rafi, workspaces: [acme], projects });
    open("/acme/projects");
    const list = await screen.findByRole("list", { name: "Projects" });
    expect(within(list).getAllByRole("listitem").map((item) => item.textContent)).toEqual([
      expect.stringMatching(/^WebsiteWEB · 0 work items0%RPLead · Rafi PratamaUpdated /),
      expect.stringMatching(/^OperationsOPS · 0 work items · Private0%No leadUpdated /),
    ]);
    await userEvent.type(screen.getByLabelText("Search projects"), "ops");
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Projects" })).queryByText("Website")).toBeNull());
    await userEvent.type(screen.getByLabelText("Search projects"), "x");
    await screen.findByText("No project matches this search.");
    await userEvent.clear(screen.getByLabelText("Search projects"));
    await userEvent.selectOptions(screen.getByLabelText("Filter by lead"), "Rafi Pratama");
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Projects" })).queryByText("Operations")).toBeNull());
    expect(screen.getByText("Lead: Rafi Pratama")).toBeTruthy();
  });

  test("the sidebar leads to the projects, and in the settings only to those the user may change", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("member")], projects });
    const app = open("/acme");
    await userEvent.click(await (await sidebar()).findByRole("link", { name: "Operations" }));
    await heading("Operations");
    expect(app.path()).toBe("/acme/projects/OPS");
    expect((await (await sidebar()).findByRole("link", { name: "Overview" })).getAttribute("aria-current")).toBe("page");
    await userEvent.click((await sidebar()).getByRole("link", { name: /^Work items/ }));
    await heading("Work items");
    expect(app.path()).toBe("/acme/projects/OPS/work-items");
    expect((await sidebar()).getByRole("link", { name: /^Work items/ }).getAttribute("aria-current")).toBe("page");
    expect((await sidebar()).getByRole("link", { name: "Overview" }).getAttribute("aria-current")).toBeNull();
    await userEvent.click(screen.getAllByRole("link", { name: "Settings" })[0]!);
    const settings = within(await screen.findByRole("navigation", { name: "Settings" }));
    expect((await settings.findByRole("link", { name: "Website" })).getAttribute("href")).toBe("/acme/settings/projects/WEB");
    expect(settings.queryByRole("link", { name: "Operations" })).toBeNull();
  });
});

describe("one project", () => {
  test("a former identifier leads to the project", async () => {
    fakeServer({ user: rafi, workspaces: [acme], projects: [project("SITE", "Website", { former: ["WEB"] })] });
    const app = open("/acme/projects/WEB/work-items?sort=priority");
    await heading("Work items");
    expect(app.path()).toBe("/acme/projects/SITE/work-items");
    expect(app.search()).toBe("?sort=priority");
  });

  test("links to its list from before it had an overview still lead there", async () => {
    fakeServer({ user: rafi, workspaces: [acme], projects: [project("SITE", "Website", { former: ["WEB"] })] });
    const app = open("/acme/projects/WEB?layout=board");
    await heading("Work items");
    expect(app.path()).toBe("/acme/projects/SITE/work-items");
    expect(app.search()).toBe("?layout=board");
  });

  test("without the permission there is no way to the settings", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("member")], projects: [project("OPS", "Operations", { permissions: ["project.view"] })] });
    open("/acme/projects/OPS");
    await heading("Operations");
    expect(document.querySelector('a[href="/acme/settings/projects/OPS"]')).toBeNull();
  });

  test.each(["/acme/projects/NOPE", "/acme/settings/projects/NOPE", "/acme/settings/projects/OPS"])("%s is not there", async (path) => {
    fakeServer({ user: rafi, workspaces: [acmeAs("member")], projects: [project("OPS", "Operations", { permissions: ["project.view"] })] });
    open(path);
    await heading("This page wandered off");
  });
});

const openSettings = (change = {}) => {
  const server = fakeServer({ user: rafi, workspaces: [acme], members: everyone, projects: [project("WEB", "Website", { lead, ...change })] });
  return { server, app: open("/acme/settings/projects/WEB"), web: server.state.projects[0]! };
};

describe("project settings", () => {
  test("saves the changes, and moves to the new address", async () => {
    const { server, app } = openSettings();
    const identifier = await screen.findByLabelText("Identifier");
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
    await userEvent.clear(identifier);
    await press("Save changes");
    await screen.findByText("Use 2 to 6 letters and numbers, starting with a letter.");
    await userEvent.type(identifier, "site");
    expect(screen.getByText("Links with WEB still lead to this project.")).toBeTruthy();
    await userEvent.selectOptions(screen.getByLabelText("Lead"), "No lead");
    await press("Save changes");
    await screen.findByText("Saved.");
    expect(server.sent(`PATCH ${base}/projects/project-WEB`)).toEqual([
      { name: "Website", identifier: "SITE", description: "", visibility: "workspace", lead_id: null, version: 1 },
    ]);
    await waitFor(() => expect(app.path()).toBe("/acme/settings/projects/SITE"));
    await screen.findByText("Project settings · SITE");
  });

  test("a conflict keeps what was typed until the user loads the latest version", async () => {
    const { web, server } = openSettings();
    const name = await screen.findByLabelText("Project name");
    await userEvent.type(name, "!");
    Object.assign(web, { name: "Site", version: 2 });
    await press("Save changes");
    await screen.findByText("Someone else changed these settings");
    expect(name).toHaveProperty("value", "Website!");
    expect(server.state.projects[0]!.name).toBe("Site");
    await press("Load latest");
    await waitFor(() => expect(name).toHaveProperty("value", "Site"));
    expect(screen.queryByText("Someone else changed these settings")).toBeNull();
  });

  test("whoever hands over the lead leaves the settings", async () => {
    const { server, app } = openSettings({ permissions: ["project.view", "project.manage"] });
    server.on(`PATCH ${base}/projects/project-WEB`, () => {
      Object.assign(server.state.projects[0]!, { permissions: ["project.view"], lead: { user_id: dina.user_id, name: dina.name } });
      return { body: server.state.projects[0] };
    });
    await userEvent.selectOptions(await screen.findByLabelText("Lead"), await screen.findByRole("option", { name: "Dina Kusuma" }));
    await press("Save changes");
    await waitFor(() => expect(app.path()).toBe("/acme/projects/WEB"));
    await heading("Website");
  });

  test("statuses can be added, changed and moved without a pointer", async () => {
    const { server } = openSettings();
    const statuses = await card("Statuses");
    const names = () => statuses.getAllByRole("listitem").map((item) => item.querySelector("span.font-medium")!.textContent);
    await statuses.findByText("Backlog");
    await openMenu("Working on", "Move up");
    await waitFor(() => expect(names()).toEqual(["Backlog", "Working on", "Not started", "Completed"]));
    expect(server.sent(`PUT ${base}/projects/project-WEB/status-order`)).toEqual([
      { status_ids: ["backlog", "working-on", "not-started", "completed"], order_version: 1 },
    ]);
    await openMenu("Backlog", "Move down");
    await waitFor(() => expect(names()).toEqual(["Working on", "Backlog", "Not started", "Completed"]));

    await userEvent.click(statuses.getByRole("button", { name: "Add status" }));
    await userEvent.type(dialog().getByLabelText("Name"), "In review");
    await userEvent.selectOptions(dialog().getByLabelText("Category"), "In progress");
    await userEvent.click(dialog().getByLabelText("Violet"));
    await userEvent.click(dialog().getByRole("button", { name: "Add status" }));
    await statuses.findByText("In review");
    expect(server.sent(`POST ${base}/projects/project-WEB/statuses`)).toEqual([{ name: "In review", category: "in_progress", color: "chart-5" }]);

    await openMenu("Backlog", "Edit");
    await userEvent.type(dialog().getByLabelText("Name"), "s");
    server.state.projects[0]!.statuses.find((s) => s.id === "backlog")!.version = 2;
    await press("Save changes");
    await dialog().findByText("Someone else changed this status");
    await press("Load latest");
    await waitFor(() => expect(dialog().getByLabelText("Name")).toHaveProperty("value", "Backlog"));
    await userEvent.type(dialog().getByLabelText("Name"), "s");
    await press("Save changes");
    await statuses.findByText("Backlogs");
  });

  test("a refused order shows the one that holds", async () => {
    const { server } = openSettings();
    server.on(`PUT ${base}/projects/project-WEB/status-order`, () => problem(409, "version_conflict", "Someone else changed the statuses."));
    const statuses = await card("Statuses");
    await statuses.findByText("Backlog");
    await openMenu("Backlog", "Move down");
    await statuses.findByText("Someone else changed the statuses.");
    expect(statuses.getAllByRole("listitem")[0]!.textContent).toContain("Backlog");
  });

  test("deleting a status that is in use asks for another one", async () => {
    const { server } = openSettings();
    let replacement: string | null = null;
    server.on(`DELETE ${base}/projects/project-WEB/statuses/backlog`, ({ url }) => {
      replacement = url.searchParams.get("replacement");
      if (!replacement) return problem(409, "status_in_use", "3 work items have this status. Choose the status they get instead.");
      server.state.projects[0]!.statuses.shift();
      return { status: 204 };
    });
    await openMenu("Backlog", "Delete");
    await press("Delete status");
    await dialog().findByText(/3 work items have this status/);
    expect(dialog().getByRole("button", { name: "Delete status" })).toHaveProperty("disabled", true);
    await userEvent.selectOptions(dialog().getByLabelText("Move the work items to"), "Not started");
    await press("Delete status");
    await waitFor(() => expect(screen.queryByText("Backlog")).toBeNull());
    expect(replacement).toBe("not-started");
  });

  test("shares the project with a guest, and stops it", async () => {
    const { server } = openSettings();
    const access = await card("Guest access");
    await access.findByText("This project isn't shared with any guest.");
    await userEvent.click(access.getByRole("button", { name: "Share with a guest" }));
    await dialog().findByRole("option", { name: "Ben Kusuma (ben@agency.co) · Guest" });
    expect(dialog().queryByRole("option", { name: /Dina/ })).toBeNull();
    await userEvent.selectOptions(dialog().getByLabelText("Guest"), "u3");
    await press("Share");
    await userEvent.click(await access.findByRole("button", { name: "Stop sharing: Ben Kusuma" }));
    await access.findByText("This project isn't shared with any guest.");
    expect(server.calls.map((call) => call.operation).filter((operation) => operation.endsWith("members/u3"))).toEqual([
      `PUT ${base}/projects/project-WEB/members/u3`,
      `DELETE ${base}/projects/project-WEB/members/u3`,
    ]);
  });

  test("an open form survives when someone else changes who sees the project", async () => {
    const { web } = openSettings();
    const access = await card("Guest access");
    await userEvent.click(access.getByRole("button", { name: "Share with a guest" }));
    await dialog().findByRole("option", { name: /Ben/ });
    await userEvent.selectOptions(dialog().getByLabelText("Guest"), "u3");
    Object.assign(web, { visibility: "private", version: 2 });
    act(() => streams[0]!.signal("project.updated"));
    expect(await dialog().findByLabelText("Member or guest")).toHaveProperty("value", "u3");
    // Members see the project anyway once it is open to the workspace again.
    await userEvent.selectOptions(dialog().getByLabelText("Member or guest"), "u2");
    Object.assign(web, { visibility: "workspace", version: 3 });
    act(() => streams[0]!.signal("project.updated"));
    expect(await dialog().findByLabelText("Guest")).toHaveProperty("value", "");
    expect(dialog().getByRole("button", { name: "Share" })).toHaveProperty("disabled", true);
  });

  test("a private project lists its people, and its lead cannot be removed", async () => {
    openSettings({ visibility: "private", people: [{ ...everyone[0]!, is_lead: true }, { ...ben, is_lead: false }] });
    const people = await card("Members");
    await people.findByText("Lead");
    expect(people.getAllByRole("button", { name: /^Remove:/ })).toHaveLength(1);
    await userEvent.click(people.getByRole("button", { name: "Add a member" }));
    await dialog().findByRole("option", { name: "Dina Kusuma (dina@company.com) · Member" });
  });

  test("the people of a private project follow a new lead", async () => {
    openSettings({ visibility: "private", people: [{ ...everyone[0]!, is_lead: true }] });
    const people = await card("Members");
    await people.findByText("Lead");
    await userEvent.selectOptions(screen.getByLabelText("Lead"), await screen.findByRole("option", { name: "Dina Kusuma" }));
    await press("Save changes");
    await people.findByRole("button", { name: "Remove: Rafi Pratama" });
    expect(within(people.getByText("Dina Kusuma").closest("li")!).getByText("Lead")).toBeTruthy();
    expect(people.queryByRole("button", { name: "Remove: Dina Kusuma" })).toBeNull();
  });

  test("archiving can be undone for at least 8 seconds, longer while the notice is in use", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { server, app } = openSettings();
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(await screen.findByRole("button", { name: "Archive" }));
    await waitFor(() => expect(app.path()).toBe("/acme/projects"));
    await heading("No projects yet");
    expect(server.state.projects[0]!.archived).toBe(true);
    await vi.advanceTimersByTimeAsync(8_000);
    const undo = screen.getByRole("button", { name: "Undo" });
    fireEvent.focus(undo);
    await vi.advanceTimersByTimeAsync(30_000);
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    await screen.findByRole("list", { name: "Projects" });
    expect(server.state.projects[0]!.archived).toBe(false);
    await screen.findByText("Website is back");
    await vi.advanceTimersByTimeAsync(10_500);
    await waitFor(() => expect(screen.queryByText("Website is back")).toBeNull());
  });
});

const labels = () => [label("type", "Bug", { description: "Something isn't working" }), label("area", "Design")];

describe("labels", () => {
  test("are created in a group", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], labels: labels() });
    open("/acme/settings/labels");
    const type = await card("Type");
    await type.findByText("Something isn't working");
    await press("New label");
    await userEvent.type(dialog().getByLabelText("Name"), "bug");
    await press("Create label");
    await dialog().findByText("This group already has a label with this name.");
    await userEvent.clear(dialog().getByLabelText("Name"));
    await userEvent.type(dialog().getByLabelText("Name"), "Security");
    await userEvent.type(dialog().getByLabelText("Description"), "Data safety");
    await userEvent.selectOptions(dialog().getByLabelText("Group"), "Area");
    await userEvent.click(dialog().getByLabelText("Green"));
    await press("Create label");
    await (await card("Area")).findByText("Security");
    expect(server.sent(`POST ${base}/labels`).at(-1)).toEqual({ name: "Security", description: "Data safety", color: "chart-3", group: "area" });
  });

  test("are changed and deleted", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], labels: labels() });
    open("/acme/settings/labels");
    await openMenu("Bug", "Edit");
    expect(dialog().queryByLabelText("Group")).toBeNull();
    await userEvent.type(dialog().getByLabelText("Name"), "s");
    Object.assign(server.state.labels[0]!, { name: "Defect", version: 2 });
    await press("Save changes");
    await dialog().findByText("Someone else changed this label");
    await press("Load latest");
    await waitFor(() => expect(dialog().getByLabelText("Name")).toHaveProperty("value", "Defect"));
    await press("Cancel");
    await openMenu("Defect", "Delete");
    await press("Delete label");
    await (await card("Type")).findByText("No labels in this group yet.");
  });

  test("can only be looked at by members", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("member")], labels: labels() });
    open("/acme/settings/labels");
    await (await card("Type")).findByText("Bug");
    expect(screen.queryByRole("button", { name: "New label" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Actions for Bug" })).toBeNull();
  });
});
