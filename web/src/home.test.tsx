import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vitest";
import type { FakeWorkItem } from "./test/work-items";
import { inDays, latest } from "./test/home";
import { jon, maya } from "./test/inbox";
import { heading, open, press } from "./test/open";
import { project, label } from "./test/projects";
import { acme, acmeAs, fakeServer, problem, rafi } from "./test/server";
import { cycle } from "./test/cycles";
import { streams } from "./test/stream";
import { workItem } from "./test/work-items";

const me = { user_id: rafi.id, name: rafi.name };
const now = new Date().toISOString();
const old = new Date(Date.now() - 20 * 86_400_000).toISOString();
const mine = (code: string, title: string, fields: Partial<FakeWorkItem> = {}) => workItem(code, title, { assignee: me, created_by: jon, created_at: now, ...fields });

/** Rafi has work in two projects. */
const busy = () => ({
  user: { ...rafi, title: "Product manager", timezone: "UTC" },
  workspaces: [acme],
  projects: [project("WEB", "Website"), project("HIR", "Hiring")],
  labels: [label("type", "Bug")],
  workItems: [
    mine("WEB-1", "Late", { due_date: inDays(-1), priority: "high" }),
    mine("HIR-1", "For today", { due_date: inDays(0), status_id: "working-on", created_by: maya }),
    mine("WEB-2", "Soon", { due_date: inDays(2) }),
    mine("WEB-3", "Much later", { due_date: inDays(30) }),
    mine("HIR-2", "Some day", { created_at: old }),
    mine("WEB-4", "Finished", { status_id: "completed", due_date: inDays(-3) }),
    workItem("WEB-5", "By Rafi for Jon", { created_by: me, assignee: jon, created_at: now }),
  ],
});

const card = (name: string) => screen.findByRole("region", { name });
const rowsOf = async (group: string) => {
  const head = await screen.findByRole("rowheader", { name: new RegExp(`^${group}`) });
  const body = head.closest("tbody")!;
  await waitFor(() => expect(within(body).getAllByRole("link").length).toBeGreaterThan(0));
  return within(body).getAllByRole("link").map((link) => link.textContent);
};
/** The bar is another one when the selection covers several projects. */
const selection = () => within(screen.getByRole("toolbar", { name: "Selected work items" }));
const groups = () => screen.getAllByRole("rowheader").map((head) => head.textContent);

/** Rafi assigned a work item to somebody who is called the same. */
const toRafi = (id: string, to: string) => latest(id, { type: "work_item.updated", actor: me, changes: [{ field: "assignee", from: [], to: [rafi.name], to_user_id: to }] });

beforeEach(() => vi.stubGlobal("innerWidth", 1440));

describe("home", () => {
  // E07-REQ-01, E07-REQ-02
  test("numbers lead to lists with as many work items", async () => {
    const server = fakeServer(busy());
    const page = open("/acme");
    const assigned = await screen.findByRole("link", { name: "Work items assigned: 5" });
    // OKR-5: the sidebar needs its own, whatever the page is. The inbox may have changed before the
    // stream opened, and then again, but that is no reason to load the numbers once more.
    streams[0]!.connect();
    const inbox = () => server.asked("GET /api/v1/workspaces/acme/inbox/counts").length;
    await waitFor(() => expect(inbox()).toBe(2));
    streams[0]!.signal("inbox.changed", "");
    await waitFor(() => expect(inbox()).toBe(3));
    const loaded = server.calls.map(({ operation }) => operation.split("/acme")[1] ?? "").filter((path) => /^\/(home|your-work)/.test(path));
    expect(loaded.toSorted()).toEqual(["/home", "/home/activity", "/home/team", "/your-work/groups"]);
    await userEvent.click(assigned);
    await screen.findByRole("heading", { name: "Your work" });
    expect(page.path()).toBe("/acme/your-work");
    expect(page.search()).toBe("?completed=true&within=last_7_days");
    await waitFor(() => expect(groups()).toEqual(["Overdue1", "Today1", "This week1", "Later1", "Completed1"]));
    expect(screen.getByRole("list", { name: "Filters" }).textContent).toBe("Assigned in the last 7 daysWith completed ones");
  });

  test("the comparison of each number leads to its own list", async () => {
    fakeServer(busy());
    const page = open("/acme");
    await userEvent.click(await within(await card("Work items assigned")).findByRole("link", { name: "1 due today" }));
    expect(await rowsOf("Today")).toEqual(["For today"]);
    expect(page.search()).toBe("?completed=true&within=last_7_days&due=today");
    expect(screen.getAllByRole("rowheader")).toHaveLength(1);
  });

  test("another period stands in the URL and counts for the numbers and the team", async () => {
    const server = fakeServer(busy());
    const page = open("/acme");
    await screen.findByRole("link", { name: "Work items assigned: 5" });
    await userEvent.selectOptions(screen.getByLabelText("Period"), "Last 30 days");
    await screen.findByRole("link", { name: "Work items assigned: 6" });
    expect(page.search()).toBe("?within=last_30_days");
    expect(server.asked("GET /api/v1/workspaces/acme/home/team").at(-1)).toContain("within=last_30_days");
  });

  // E07-REQ-03
  test("the workload counts by the category of the status, with the nearest due date", async () => {
    fakeServer(busy());
    open("/acme");
    const workload = within(await screen.findByRole("region", { name: "Workload" }));
    expect(await workload.findByText("5 open items")).toBeTruthy();
    expect(workload.getAllByRole("listitem").map((part) => within(part).getByRole("link").getAttribute("aria-label"))).toEqual(["Not started: 4 work items", "In progress: 1 work item", "Completed: 1 work item"]);
    await userEvent.click(workload.getByRole("link", { name: "In progress: 1 work item" }));
    expect(await rowsOf("Today")).toEqual(["For today"]);
  });

  // E07-REQ-05
  test("the team of a chosen project is compared", async () => {
    const server = fakeServer(busy());
    const page = open("/acme");
    const team = within(await screen.findByRole("region", { name: "Team performance" }));
    expect(await team.findByText("Rafi Pratama: 1 of 4 completed, 25%")).toBeTruthy();
    expect(team.getByText("Jon Dimas: 0 of 1 completed, 0%")).toBeTruthy();
    await userEvent.selectOptions(team.getByLabelText("Project"), "Hiring");
    expect(await team.findByText("Rafi Pratama: 0 of 2 completed, 0%")).toBeTruthy();
    expect(page.search()).toBe("?team=HIR");

    // Meanwhile the project was hidden from Rafi.
    server.state.projects[1]!.archived = true;
    streams[0]!.connect();
    streams[0]!.signal("project.archived", "project-HIR");
    await team.findByText("This project is gone, or you no longer see it");
    await press("Show another project");
    expect(await team.findByText("Rafi Pratama: 1 of 4 completed, 25%")).toBeTruthy();
  });

  // E07-REQ-06
  test("the latest activity says who did what, and can be filtered", async () => {
    const item = { id: "item-WEB-2", code: "WEB-2", title: "Soon" };
    fakeServer({
      ...busy(),
      latest: [
        latest("1", { type: "work_item.updated", actor: me, changes: [{ field: "assignee", from: [], to: ["Jon Dimas"] }], work_item: item }),
        latest("2", { excerpt: "@Rafi Pratama have a look" }),
        latest("3", { type: "work_item.updated", changes: [{ field: "status", from: ["Backlog"], to: ["Completed"] }], completed: true }),
        latest("4", { type: "work_item.updated", changes: [{ field: "due_date", from: [], to: ["2026-12-28"] }] }),
        latest("5", { type: "work_item.linked", other: item }),
        latest("6", { type: "work_item.renumbered" }),
        latest("7", {}),
      ],
    });
    open("/acme");
    const region = await screen.findByRole("region", { name: "Recent activity" });
    const said = () => within(region).queryAllByRole("listitem").map((entry) => entry.querySelector("p")!.textContent);
    await waitFor(() =>
      expect(said()).toEqual([
        "You assigned Jon Dimas to WEB-2 Soon",
        "Jon Dimas commented on WEB-1 Fix the header",
        "Jon Dimas completed WEB-1 Fix the header",
        "Jon Dimas set the due date of WEB-1 Fix the header to 28 Dec 2026",
        "Jon Dimas linked WEB-1 Fix the header to WEB-2 Soon",
      ]),
    );
    await press("Mentions");
    await waitFor(() => expect(said()).toEqual(["Jon Dimas commented on WEB-1 Fix the header"]));
    await userEvent.click(screen.getByRole("link", { name: "View all" }));
    expect((await screen.findByRole("tab", { name: "Activity" })).getAttribute("aria-selected")).toBe("true");
    expect(await screen.findByText("@Rafi Pratama have a look")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Mentions", pressed: true })).toBeTruthy();
  });

  test("the latest activity names the service that did something", async () => {
    const { actor: _, ...byGitHub } = latest("1", { type: "work_item.updated", integration: "github", changes: [{ field: "status", from: ["In review"], to: ["Completed"] }], completed: true });
    fakeServer({ ...busy(), latest: [byGitHub] });
    open("/acme/your-work?tab=activity");
    expect(await screen.findByText(/^GitHub completed/)).toBeTruthy();
  });

  test("an assignment to somebody with the same name is not one to oneself", async () => {
    fakeServer({ ...busy(), latest: [toRafi("1", "another-rafi"), toRafi("2", rafi.id), { ...toRafi("3", jon.user_id), actor: jon }] });
    open("/acme/your-work?tab=activity");
    await screen.findByText(/^You assigned yourself/);
    expect(screen.getAllByText(/assigned/, { selector: "p" }).map((entry) => entry.textContent)).toEqual([
      "You assigned Rafi Pratama to WEB-1 Fix the header",
      "You assigned yourself to WEB-1 Fix the header",
      "Jon Dimas assigned themselves to WEB-1 Fix the header",
    ]);
  });

  test("further pages of the activity", async () => {
    fakeServer({ ...busy(), latest: Array.from({ length: 35 }, (_, n) => latest(String(n), { excerpt: `Comment ${n}` })) });
    open("/acme/your-work?tab=activity");
    await screen.findByText("Comment 29");
    expect(screen.queryByText("Comment 30")).toBeNull();
    await press("Show more");
    await screen.findByText("Comment 34");
  });

  // E07-REQ-08
  test("the profile shows active cycles only if there are any", async () => {
    const data = busy();
    const server = fakeServer(data);
    open("/acme");
    const profile = within(await screen.findByRole("complementary", { name: "Your profile" }));
    expect(profile.getByText("Product manager")).toBeTruthy();
    expect(await profile.findByText("Aug 20, 2026")).toBeTruthy();
    expect(profile.getByText(/^\d\d:\d\d UTC$/)).toBeTruthy();
    expect(profile.queryByRole("link")).toBeNull();
    server.state.cycles.push(cycle("Sprint 14", "2026-11-04", "2026-11-17"));
    server.state.workItems[0]!.cycle_id = server.state.cycles[0]!.id;
    server.state.workItems[5]!.cycle_id = server.state.cycles[0]!.id;
    streams[0]!.connect();
    streams[0]!.signal("work_item.updated");
    const line = await profile.findByRole("link");
    expect(line.textContent).toBe("Sprint 14 progress50%");
    expect(line.getAttribute("href")).toBe("/acme/projects/WEB/cycles");
  });

  // E07-REQ-01: somebody new.
  test.each([
    ["owner", 0, ["Create your first project", "Invite members"], []],
    ["guest", 0, [], []],
    ["member", 1, [], ["Go to projects"]],
  ] as const)("a new %s with %i projects gets the next steps that they can take", async (role, count, buttons, links) => {
    fakeServer({ user: rafi, workspaces: [acmeAs(role)], projects: count ? [project("WEB", "Website")] : [] });
    open("/acme");
    const state = (await heading("Welcome to Acme")).closest("main")!;
    for (const name of buttons) expect(await within(state).findByRole("button", { name })).toBeTruthy();
    for (const name of links) expect(await within(state).findByRole("link", { name })).toBeTruthy();
    expect(within(state).queryByRole("button", { name: "Invite members" }) !== null).toBe(role === "owner");
    expect(screen.queryByText("Overview")).toBeNull();
    // Whoever is new still sees what the others do.
    expect(screen.queryByRole("region", { name: "Recent activity" }) !== null).toBe(count > 0);
  });

  // E07-REQ-09
  test("changes elsewhere bring new numbers", async () => {
    const server = fakeServer(busy());
    open("/acme");
    await screen.findByRole("link", { name: "Work items assigned: 5" });
    streams[0]!.connect();
    server.state.workItems.push(mine("WEB-9", "New"));
    streams[0]!.signal("work_item.created");
    await screen.findByRole("link", { name: "Work items assigned: 6" });
    expect(within(screen.getByRole("navigation", { name: "Acme" })).getByRole("link", { name: /^Your work\s?, 6 open$/ })).toBeTruthy();
    // Following is private, so it has a signal of its own.
    server.state.following["item-WEB-9"] = false;
    streams[0]!.signal("subscription.changed", "");
    await screen.findByRole("link", { name: "Work items subscribed: 6" });
  });

  test("a failure can be tried again", async () => {
    const server = fakeServer(busy());
    let broken = true;
    server.on("GET /api/v1/workspaces/acme/home", () => (broken ? problem(500, "internal_error", "It broke.") : { body: { joined_at: now, empty: true, created: {}, assigned: {}, subscribed: {}, workload: { open: 0, parts: [] }, cycles: [] } }));
    open("/acme");
    expect((await screen.findByText("It broke.")).closest("[role=alert]")!.textContent).toContain("Couldn't load your numbers");
    broken = false;
    await press("Try again");
    await heading("Welcome to Acme");
  });
});

describe("your work", () => {
  // E07-REQ-04
  test("open work items of all projects stand in groups by due date", async () => {
    fakeServer(busy());
    open("/acme/your-work");
    await waitFor(() => expect(groups()).toEqual(["Overdue1", "Today1", "This week1", "Later1", "No due date1"]));
    expect(await rowsOf("Overdue")).toEqual(["Late"]);
    expect(await rowsOf("No due date")).toEqual(["Some day"]);
    await userEvent.click(screen.getByRole("tab", { name: /^Created/ }));
    expect(await rowsOf("No due date")).toEqual(["By Rafi for Jon"]);
    expect(groups()).toEqual(["No due date1"]);
  });

  test.each([
    ["a computer", true, ["assigned ever"]],
    ["a phone", false, ["assigned ever", "assigned this_week", "created ever", "subscribed ever"]],
  ])("%s asks only for the numbers that it shows", async (_, matches, wanted) => {
    vi.spyOn(window, "matchMedia").mockReturnValue(Object.assign(new EventTarget(), { matches }) as unknown as MediaQueryList);
    const server = fakeServer(busy());
    open("/acme/your-work");
    await rowsOf("Overdue");
    if (!matches) {
      expect((await screen.findByText("Due this week")).closest("div")!.textContent).toContain("1 due today");
      expect((await screen.findByRole("tab", { name: /^Created/ })).textContent).toContain("· 1");
    }
    expect(screen.queryByText("Due this week") === null).toBe(matches);
    const asked = server.asked("GET /api/v1/workspaces/acme/your-work/groups").map((query) => new URLSearchParams(query));
    expect(asked.map((query) => `${query.get("list")} ${query.get("within") ?? "ever"}`).toSorted()).toEqual(wanted);
  });

  test("a field is changed where it stands, with what its own project offers", async () => {
    const server = fakeServer(busy());
    server.state.projects[1]!.statuses = [...server.state.projects[1]!.statuses, { id: "interview", name: "Interview", category: "in_progress", color: "chart-5", version: 1 }];
    open("/acme/your-work");
    await rowsOf("Today");
    await userEvent.click(await screen.findByRole("button", { name: "Status of HIR-1: Working on" }));
    await userEvent.click(await screen.findByRole("button", { name: "Interview" }));
    await screen.findByRole("button", { name: "Status of HIR-1: Interview" });
    expect(server.sent("PATCH /api/v1/workspaces/acme/work-items/item-HIR-1")).toEqual([{ version: 1, status_id: "interview" }]);
  });

  test("a conflict shows what somebody else saved", async () => {
    const server = fakeServer(busy());
    open("/acme/your-work");
    await rowsOf("Overdue");
    Object.assign(server.state.workItems[0]!, { version: 5, priority: "urgent" });
    await userEvent.click(screen.getByRole("button", { name: "Priority of WEB-1: High" }));
    await userEvent.click(await screen.findByRole("button", { name: "Low" }));
    await screen.findByText("WEB-1 was changed by someone else");
    await screen.findByRole("button", { name: "Priority of WEB-1: Urgent" });
    expect(server.state.workItems[0]!.priority).toBe("urgent");
  });

  test("work items of several projects only get what these have in common", async () => {
    const server = fakeServer(busy());
    open("/acme/your-work");
    await rowsOf("Overdue");
    await rowsOf("Today");
    await userEvent.click(screen.getByLabelText("Select WEB-1"));
    await screen.findByRole("toolbar", { name: "Selected work items" });
    const names = () => selection().getAllByRole("button").map((button) => button.textContent);
    expect(names()).toEqual(["Status", "Priority", "Assignee", "Labels", "Due date", "Cycle", "Archive", "Clear"]);
    await userEvent.click(screen.getByLabelText("Select HIR-1"));
    expect(names()).toEqual(["Priority", "Labels", "Due date", "Archive", "Clear"]);
    await userEvent.click(selection().getByRole("button", { name: "Priority of the selected work items" }));
    await userEvent.click(await screen.findByRole("button", { name: "Urgent" }));
    await screen.findByRole("button", { name: "Priority of HIR-1: Urgent" });
    expect(server.state.workItems.slice(0, 2).map(({ priority }) => priority)).toEqual(["urgent", "urgent"]);
  });

  test("filters can be taken away one by one", async () => {
    fakeServer(busy());
    const page = open("/acme/your-work?within=last_7_days&category=in_progress&nonsense=1");
    expect(await rowsOf("Today")).toEqual(["For today"]);
    await press("Remove the filter: In progress");
    await waitFor(() => expect(groups()).toHaveLength(4));
    expect(page.search()).toBe("?within=last_7_days");
    await press("Clear filters");
    await waitFor(() => expect(groups()).toHaveLength(5));
    expect(page.search()).toBe("");
  });

  test("without work there is a way to the projects", async () => {
    fakeServer({ user: rafi, workspaces: [acme], projects: [project("WEB", "Website")] });
    open("/acme/your-work");
    await heading("Nothing is assigned to you");
    expect(screen.getByRole("link", { name: "Browse projects" }).getAttribute("href")).toBe("/acme/projects");
    await userEvent.click(screen.getByRole("tab", { name: /^Subscribed/ }));
    await heading("You follow nothing that is open");
    expect(screen.queryByRole("list", { name: "Filters" })).toBeNull();
  });

  test("the summary is the home page", async () => {
    fakeServer(busy());
    const page = open("/acme/your-work?tab=summary");
    await screen.findByRole("link", { name: "Work items assigned: 5" });
    await userEvent.selectOptions(screen.getByLabelText("Period"), "All time");
    await screen.findByRole("link", { name: "Work items assigned: 6" });
    expect(page.search()).toBe("?tab=summary&within=all_time");
  });
});
