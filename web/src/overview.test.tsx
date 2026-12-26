import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import { heading, open, press } from "./test/open";
import { project, status } from "./test/projects";
import { acme, acmeAs, fakeServer, member, problem, rafi } from "./test/server";
import { streams } from "./test/stream";
import { workItem } from "./test/work-items";

const base = "/api/v1/workspaces/acme";
const dina = { id: "u2", name: "Dina Kusuma", email: "dina@company.com" };
const lead = { user_id: rafi.id, name: rafi.name };
const website = (change = {}) => project("WEB", "Website", { lead, description: "The new site", ...change });
const progress = async () => within(await screen.findByRole("region", { name: "Progress" }));
const numbers = async () => (await progress()).getAllByRole("definition").map((part) => `${part.previousSibling!.textContent} ${part.textContent}`);

const items = [
  workItem("WEB-1", "Done", { status_id: "completed", due_date: "2026-01-01" }),
  workItem("WEB-2", "Late", { status_id: "working-on", due_date: "2026-01-01" }),
  workItem("WEB-3", "Going on", { status_id: "working-on" }),
  workItem("WEB-4", "Later", { due_date: "2999-01-01" }),
  workItem("WEB-5", "Gone", { archived: true }),
];

describe("the overview of a project", () => {
  // E02-REQ-34
  test("shows how far it is, who leads it and who belongs to it", async () => {
    fakeServer({ user: rafi, workspaces: [acme], members: [member(dina, "member"), member(rafi, "owner")], projects: [website()], workItems: items });
    open("/acme/projects/WEB");
    await heading("Website");
    expect(screen.getByText("The new site")).toBeTruthy();
    expect(await numbers()).toEqual(["Completed 1 25%", "In progress 1 25%", "Not started 1 25%", "Overdue 1 25%"]);
    expect((await progress()).getByText("1 of 4 work items")).toBeTruthy();
    const people = within(screen.getByRole("region", { name: "Members · 2" }));
    expect(people.getAllByRole("listitem").map((person) => person.textContent)).toEqual([expect.stringMatching(/Rafi PratamaLead$/), expect.stringMatching(/Dina Kusuma$/)]);
    const pages = within(screen.getByRole("navigation", { name: "Project" }));
    expect(pages.getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual(["/acme/projects/WEB", "/acme/projects/WEB/work-items", "/acme/projects/WEB/cycles", "/acme/projects/WEB/views", "/acme/projects/WEB/pages", "/acme/settings/projects/WEB"]);
    expect(document.title).toBe("Website · Pacetion");
  });

  test("without work items it offers to create one, and shows it right away", async () => {
    const { state } = fakeServer({ user: rafi, workspaces: [acme], projects: [website({ statuses: [status("todo", "To do", "open")] })] });
    open("/acme/projects/WEB");
    const empty = (await screen.findByText("No work items yet")).closest("div")!.parentElement!;
    expect(screen.queryByRole("region", { name: "Progress" })).toBeNull();
    await userEvent.click(within(empty).getByRole("button", { name: "New work item" }));
    const dialog = within(await screen.findByRole("dialog"));
    await userEvent.type(dialog.getByLabelText("Title"), "The first");
    await userEvent.click(dialog.getByRole("button", { name: /^Create/ }));
    await waitFor(() => expect(state.workItems).toHaveLength(1));
    expect(await numbers()).toEqual(["Completed 0 0%", "In progress 0 0%", "Not started 1 100%", "Overdue 0 0%"]);
  });

  test("follows what someone else changes", async () => {
    const { state } = fakeServer({ user: rafi, workspaces: [acme], projects: [website()], workItems: items.map((item) => ({ ...item })) });
    open("/acme/projects/WEB");
    await progress();
    await waitFor(() => expect(streams).toHaveLength(1));
    state.workItems[2]!.status_id = "completed";
    act(() => streams[0]!.signal("work_item.updated"));
    await waitFor(async () => expect((await numbers())[0]).toBe("Completed 2 50%"));
  });

  test("offers what may be done: whoever cannot manage it gets no settings, no archive and no way to add people", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("member")], projects: [website({ permissions: ["project.view"], lead: undefined })], workItems: items });
    open("/acme/projects/WEB");
    await progress();
    expect(screen.getAllByText("Nobody")).toHaveLength(2);
    expect(within(screen.getByRole("navigation", { name: "Project" })).queryByRole("link", { name: "Settings" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Actions for Website" })).toBeNull();
    expect(screen.queryByRole("link", { name: "Add people" })).toBeNull();
  });

  test("archives the project, and brings it back", async () => {
    const { state } = fakeServer({ user: rafi, workspaces: [acme], projects: [website()], workItems: items });
    const app = open("/acme/projects/WEB");
    await progress();
    await press("Actions for Website");
    await userEvent.click(await screen.findByRole("button", { name: "Archive project", hidden: true }));
    await screen.findByText("Website is archived");
    expect(app.path()).toBe("/acme/projects");
    expect(state.projects[0]!.archived).toBe(true);
    await press("Undo");
    await screen.findByText("Website is back");
    expect(state.projects[0]!.archived).toBe(false);
  });

  test("says when it cannot be loaded, and tries again", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], projects: [website()], workItems: items });
    server.on(`GET ${base}/projects/project-WEB/overview`, () => problem(500, "internal", "It broke."));
    open("/acme/projects/WEB");
    await screen.findByText("Couldn't load the overview");
    server.on(`GET ${base}/projects/project-WEB/overview`, () => ({
      body: { total: 1, completed: { count: 1, percent: 100 }, in_progress: { count: 0, percent: 0 }, not_started: { count: 0, percent: 0 }, overdue: { count: 0, percent: 0 }, members: [], member_total: 0 },
    }));
    await press("Try again");
    expect((await progress()).getByText("1 of 1 work item")).toBeTruthy();
  });
});
