import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import { outdatedBy } from "./live/signals";
import { labelledDays } from "./screens/cycles/burndown";
import { checkCycle } from "./screens/cycles/cycle-modal";
import { daysOf, timeOf } from "./screens/cycles/days";
import { filtersOf, parseSearch, viewOf } from "./screens/work-items/view";
import { cycle } from "./test/cycles";
import { heading, open, press } from "./test/open";
import { project } from "./test/projects";
import { acme, acmeAs, fakeServer, member, problem, rafi } from "./test/server";
import { streams } from "./test/stream";
import { workItem } from "./test/work-items";

const maya = { id: "u2", name: "Maya Sari", email: "maya@company.com" };
const mayas = { user_id: maya.id, name: maya.name };
const rafis = { user_id: rafi.id, name: rafi.name };
const web = "/api/v1/workspaces/acme/projects/project-WEB";
const dialog = () => within(screen.getByRole("dialog"));

const sprint13 = () => cycle("Sprint 13", "2026-10-21", "2026-11-03", { state: "completed" });
const sprint14 = () =>
  cycle("Sprint 14", "2026-11-09", "2026-11-13", {
    lead: rafis,
    burndown: {
      unit: "points",
      scope: 8,
      days: [
        { day: "2026-11-09", ideal: 8, remaining: 9 },
        { day: "2026-11-10", ideal: 6, remaining: 8 },
        { day: "2026-11-11", ideal: 4, remaining: 3 },
        { day: "2026-11-12", ideal: 2 },
        { day: "2026-11-13", ideal: 0 },
      ],
    },
    scope_changes: { added: 1, carried_over: [{ from: { id: "cycle-Sprint-13", name: "Sprint 13" }, count: 2 }] },
  });
const sprint15 = () => cycle("Sprint 15", "2026-11-18", "2026-12-01");
const cycles = () => [sprint13(), sprint14(), sprint15()];
const items = () => [
  workItem("WEB-1", "Fix the header", { cycle_id: "cycle-Sprint-14", status_id: "completed", assignee: mayas }),
  workItem("WEB-2", "Write the docs", { cycle_id: "cycle-Sprint-14", status_id: "working-on", assignee: mayas }),
  workItem("WEB-3", "Ship it", { cycle_id: "cycle-Sprint-14" }),
  workItem("WEB-4", "Later", { cycle_id: "cycle-Sprint-15" }),
  workItem("WEB-5", "Some day"),
  workItem("WEB-6", "Shipped", { cycle_id: "cycle-Sprint-13", status_id: "completed" }),
];

const start = async (initial: Parameters<typeof fakeServer>[0] = {}, path = "/acme/projects/WEB/cycles", title = "Cycles") => {
  const server = fakeServer({
    user: { ...rafi, timezone: "UTC" },
    workspaces: [acme],
    members: [member(rafi, "owner"), member(maya, "member")],
    projects: [project("WEB", "Website")],
    cycles: cycles(),
    workItems: items(),
    ...initial,
  });
  const app = open(path);
  await heading(title);
  return { server, app };
};
const card = async (name = "Sprint 14") => within(await screen.findByRole("article", { name }));
const rowOf = (name: string) => screen.getByRole("button", { name }).closest("li")!;

/** The first day that a new cycle would get. */
const startsOn = async () => {
  await press("New cycle");
  const { value } = (await screen.findByLabelText("Starts")) as HTMLInputElement;
  await userEvent.click(dialog().getByRole("button", { name: "Cancel" }));
  return value;
};

const codes = () => [...screen.getByRole("table", { name: "Work items" }).querySelectorAll("td.font-mono")].map((cell) => cell.textContent);
/** Something that a button opens. */
const panelOf = (name: string | RegExp) => {
  const trigger = screen.getByRole("button", { name });
  return { trigger, panel: () => within(document.getElementById(trigger.getAttribute("popovertarget")!)!) };
};
/** What an event outdates, without the first part that all keys have. */
const keys = (type: string) => outdatedBy({ type, project_id: "p1" } as Parameters<typeof outdatedBy>[0], "acme").queries.map((key) => key.slice(1).join(" "));

describe("the words for days", () => {
  test("name each year once, unless there are two", () => {
    expect(daysOf({ starts_on: "2026-11-04", ends_on: "2026-11-17" })).toBe("4 Nov – 17 Nov 2026");
    expect(daysOf({ starts_on: "2026-12-23", ends_on: "2027-01-05" })).toBe("23 Dec 2026 – 5 Jan 2027");
    expect(daysOf({ starts_on: "2026-11-04", ends_on: "2026-11-04" })).toBe("4 Nov 2026");
  });

  // E06-REQ-03
  test("say where today is", () => {
    const days = { starts_on: "2026-11-04", ends_on: "2026-11-17" };
    const said = ["2026-11-03", "2026-11-11", "2026-11-16", "2026-11-17", "2026-11-18", "2026-11-19"].map((today) => timeOf(days, today));
    expect(said).toEqual(["Starts in 1 day", "6 days left", "1 day left", "Last day", "Ended 1 day ago", "Ended 2 days ago"]);
  });

  test("a long cycle gets fewer dates below the chart, and always today's", () => {
    expect(labelledDays(14, 7).size).toBe(14);
    expect([...labelledDays(20, 5)]).toEqual([0, 2, 8, 10, 12, 14, 16, 18, 5].toSorted((a, b) => Number(a === 5) - Number(b === 5)));
    const year = labelledDays(366, 100);
    expect(year.has(100)).toBe(true);
    expect(year.size).toBeLessThanOrEqual(9);
  });

  // E06-REQ-01
  test("a cycle has a name and up to 366 days", () => {
    expect(checkCycle({ name: " ", starts_on: "", ends_on: "" })).toEqual({ name: "Enter a name.", starts_on: "Choose the first day.", ends_on: "Choose the last day." });
    expect(checkCycle({ name: "a", starts_on: "2026-11-04", ends_on: "2026-11-03" })).toEqual({ ends_on: "The end can't be before the start." });
    expect(checkCycle({ name: "a", starts_on: "2027-01-01", ends_on: "2028-01-01" })).toEqual({});
    expect(checkCycle({ name: "a", starts_on: "2027-01-01", ends_on: "2028-01-02" })).toEqual({ ends_on: "A cycle has up to 366 days." });
  });
});

describe("the page", () => {
  // E06-REQ-05
  test("shows the numbers of the active cycle, and whose they are", async () => {
    await start();
    const active = await card();
    await active.findByText("2 days left");
    expect(active.getByText(/9 Nov – 13 Nov 2026/).textContent).toBe("9 Nov – 13 Nov 2026· 2 days left· Lead: Rafi Pratama");
    expect(active.getAllByRole("definition").map((part) => `${part.previousSibling!.textContent} ${part.textContent}`)).toEqual(["Scope 3 items", "Completed 1 33%", "In progress 1 33%", "Not started 1 33%"]);
    const people = within(active.getByRole("region", { name: "Assignees" }));
    expect(people.getAllByRole("listitem").map((row) => row.textContent)).toEqual([expect.stringMatching(/Maya Sari.*1 of 2 completed$/), expect.stringMatching(/Unassigned.*0 of 1 completed$/)]);
  });

  // E06-REQ-06
  test("the burndown says the same in words", async () => {
    await start();
    const active = await card();
    const chart = within(await active.findByRole("figure", { name: "Burndown" }));
    expect(chart.getByText("in points")).toBeTruthy();
    const table = chart.getByRole("table");
    expect(table.querySelector("caption")!.textContent).toContain("8 points in total");
    expect([...table.querySelectorAll("tbody tr")].map((row) => [...row.children].map((cell) => cell.textContent))).toEqual([
      ["9 Nov 2026", "9", "8"],
      ["10 Nov 2026", "8", "6"],
      ["11 Nov 2026, today", "3", "4"],
      ["12 Nov 2026", "Not yet known", "2"],
      ["13 Nov 2026", "Not yet known", "0"],
    ]);
    // More than the scope remained on the first day, so that day is the highest.
    expect(chart.getByTitle("9 Nov 2026: 9 points remaining, ideal 8").firstElementChild!.getAttribute("style")).toBe("height: 160px;");
    expect(chart.getByTitle("12 Nov 2026: ideal 2").childElementCount).toBe(0);
    expect(chart.getByText("Today")).toBeTruthy();
  });

  // E06-REQ-07
  test("changes of the scope lead to their work items", async () => {
    await start();
    const changes = within(await (await card()).findByRole("region", { name: "Scope changes" }));
    expect(changes.getAllByRole("link").map((link) => [link.textContent, link.getAttribute("href")])).toEqual([
      ["1 item added after start", "/acme/projects/WEB/work-items?cycle=cycle-Sprint-14&scope=added"],
      ["2 items carried over from Sprint 13", "/acme/projects/WEB/work-items?cycle=cycle-Sprint-14&scope=cycle-Sprint-13"],
    ]);
  });

  // E06-REQ-03
  test("a cycle that is over stays active until someone completes it, without a line for today", async () => {
    await start({ cycles: [cycle("Sprint 14", "2026-11-01", "2026-11-09")] });
    const active = await card();
    expect(await active.findByText(/Ended 2 days ago/)).toBeTruthy();
    expect(await active.findByRole("figure", { name: "Burndown" })).toBeTruthy();
    expect(active.queryByText("Today")).toBeNull();
  });

  test("lists what comes next and what was, and opens how far they are", async () => {
    await start();
    await card();
    expect(rowOf("Sprint 15").textContent).toContain("1 item planned");
    expect(rowOf("Sprint 13").textContent).toContain("1 / 1 item");
    await press("Sprint 15");
    const row = within(rowOf("Sprint 15"));
    expect(await row.findByRole("figure", { name: "Burndown" })).toBeTruthy();
    expect(row.queryByRole("region", { name: "Scope changes" })).toBeNull();
  });

  test("has a tab for each state, and a search", async () => {
    const { app, server } = await start();
    await card();
    expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual(["All3", "Active1", "Upcoming1", "Completed1"]);
    await userEvent.click(screen.getByRole("tab", { name: /^Completed/ }));
    await waitFor(() => expect(screen.queryByRole("article")).toBeNull());
    expect(app.search()).toBe("?state=completed");
    expect(rowOf("Sprint 13")).toBeTruthy();
    await userEvent.click(screen.getByRole("tab", { name: /^All/ }));
    await userEvent.type(screen.getByRole("searchbox", { name: "Search cycles" }), "15");
    await waitFor(() => expect(screen.queryByRole("button", { name: "Sprint 13" })).toBeNull());
    expect(rowOf("Sprint 15")).toBeTruthy();
    expect(server.asked(`GET ${web}/cycles`)).toContain("?limit=50&search=15");
    await userEvent.type(screen.getByRole("searchbox", { name: "Search cycles" }), "0");
    expect(await screen.findByText("No cycle matches this search.")).toBeTruthy();
  });

  test("explains a cycle without work items, and where to choose them", async () => {
    await start({ workItems: [] });
    const active = await card();
    expect(await active.findByText("No work items in this cycle yet")).toBeTruthy();
    expect(active.getByRole("link", { name: "Choose work items" }).getAttribute("href")).toBe("/acme/projects/WEB/work-items?cycle=none");
    await userEvent.click(active.getByRole("button", { name: "New work item" }));
    expect(await dialog().findByRole("button", { name: "Cycle: Sprint 14" })).toBeTruthy();
  });

  test("follows what someone else changes", async () => {
    const { server } = await start();
    const active = await card();
    await active.findByText("33%", { selector: "dl > div:nth-child(2) *" });
    await waitFor(() => expect(streams).toHaveLength(1));
    server.state.workItems[1]!.status_id = "completed";
    act(() => streams[0]!.signal("work_item.updated"));
    expect(await active.findByText("67%")).toBeTruthy();
    server.state.cycles[1]!.name = "Sprint fourteen";
    act(() => streams[0]!.signal("cycle.updated"));
    expect(await screen.findByRole("article", { name: "Sprint fourteen" })).toBeTruthy();
  });

  test("explains a failure", async () => {
    const { server } = await start();
    await card();
    server.on(`GET ${web}/cycles/cycle-Sprint-15/progress`, () => problem(500, "internal", "Something broke."));
    await press("Sprint 15");
    expect(await screen.findByText("Something broke.")).toBeTruthy();
  });

  // E06-REQ-01
  test("a guest sees everything, but plans nothing", async () => {
    await start({ workspaces: [acmeAs("guest")], projects: [project("WEB", "Website", { permissions: ["project.view"] })] });
    await card();
    expect(screen.queryByRole("button", { name: "New cycle" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Actions for Sprint 14" })).toBeNull();
    const menu = document.getElementById(screen.getByRole("button", { name: "Actions for Sprint 15" }).getAttribute("popovertarget")!)!;
    expect(menu.textContent).toBe("View work items");
  });
});

describe("planning", () => {
  // E06-REQ-01
  test("the first cycle", async () => {
    const { server } = await start({ cycles: [], workItems: [] });
    await heading("Plan your first cycle");
    await userEvent.click(screen.getAllByRole("button", { name: "New cycle" })[1]!);
    expect(dialog().getByText("A cycle is a fixed period of work in Website.")).toBeTruthy();
    // Two weeks from today on.
    expect([dialog().getByLabelText("Starts"), dialog().getByLabelText("Ends")].map((input) => (input as HTMLInputElement).value)).toEqual(["2026-11-11", "2026-11-24"]);
    await userEvent.click(dialog().getByRole("button", { name: "Create cycle" }));
    expect(dialog().getByText("Enter a name.")).toBeTruthy();
    await userEvent.type(dialog().getByLabelText("Name"), " Sprint 1 ");
    await userEvent.selectOptions(await dialog().findByLabelText("Lead"), await dialog().findByRole("option", { name: "Maya Sari" }));
    await userEvent.click(dialog().getByRole("button", { name: "Create cycle" }));
    await screen.findByRole("article", { name: "Sprint 1" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(server.sent(`POST ${web}/cycles`)).toEqual([{ name: "Sprint 1", description: "", starts_on: "2026-11-11", ends_on: "2026-11-24", lead_id: maya.id }]);
  });

  // E06-REQ-02
  test("the days follow the last cycle, and an overlap names the other one", async () => {
    await start();
    await card();
    await press("New cycle");
    const starts = dialog().getByLabelText("Starts") as HTMLInputElement;
    expect([starts.value, (dialog().getByLabelText("Ends") as HTMLInputElement).value]).toEqual(["2026-12-02", "2026-12-15"]);
    await userEvent.type(dialog().getByLabelText("Name"), "Sprint 16");
    await userEvent.clear(starts);
    await userEvent.type(starts, "2026-12-01");
    await userEvent.click(dialog().getByRole("button", { name: "Create cycle" }));
    expect(await dialog().findByText("These days overlap with Sprint 15.")).toBeTruthy();
    expect((dialog().getByLabelText("Name") as HTMLInputElement).value).toBe("Sprint 16");
  });

  test("the days follow the last cycle of all, whatever the tab and the search show", async () => {
    await start({}, "/acme/projects/WEB/cycles?state=completed");
    await screen.findByRole("button", { name: "Sprint 13" });
    expect(await startsOn()).toBe("2026-12-02");
    await userEvent.type(screen.getByRole("searchbox", { name: "Search cycles" }), "nothing");
    await screen.findByText("No cycle matches this search.");
    expect(await startsOn()).toBe("2026-12-02");
  });

  // INV-5
  test("someone else was faster: the form keeps what was typed until the latest version is asked for", async () => {
    const { server } = await start();
    await card();
    await press("Actions for Sprint 15");
    await userEvent.click(within(rowOf("Sprint 15")).getByText("Edit"));
    const ends = dialog().getByLabelText("Ends") as HTMLInputElement;
    await userEvent.clear(ends);
    await userEvent.type(ends, "2026-12-02");
    Object.assign(server.state.cycles[2]!, { ends_on: "2026-12-05", version: 2 });
    await userEvent.click(dialog().getByRole("button", { name: "Save changes" }));
    expect(await dialog().findByText("Someone else changed this cycle")).toBeTruthy();
    expect(ends.value).toBe("2026-12-02");
    await userEvent.click(dialog().getByRole("button", { name: "Load latest" }));
    await waitFor(() => expect(ends.value).toBe("2026-12-05"));
    await userEvent.type(dialog().getByLabelText("Name"), "b");
    await userEvent.click(dialog().getByRole("button", { name: "Save changes" }));
    expect(await screen.findByRole("button", { name: "Sprint 15b" })).toBeTruthy();
    expect(server.state.cycles[2]).toMatchObject({ ends_on: "2026-12-05", version: 3 });
  });

  // E06-REQ-01
  test("deleting one keeps its work items", async () => {
    const { server } = await start();
    await card();
    await press("Actions for Sprint 15");
    await userEvent.click(within(rowOf("Sprint 15")).getByText("Delete"));
    expect(dialog().getByText("Its 1 work item stays in the project, without a cycle. This can't be undone.")).toBeTruthy();
    await userEvent.click(dialog().getByRole("button", { name: "Delete cycle" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Sprint 15" })).toBeNull());
    expect(server.state.workItems).toHaveLength(6);
    expect(server.state.workItems[3]!.cycle_id).toBeUndefined();
  });

  test("nothing of a completed one can be changed", async () => {
    await start();
    await card();
    const menu = within(rowOf("Sprint 13"));
    expect(menu.getByText("View work items")).toBeTruthy();
    expect(menu.queryByText("Edit")).toBeNull();
    expect(menu.queryByText("Delete")).toBeNull();
  });
});

// E06-REQ-04
describe("cycles of work items", () => {
  const list = "/acme/projects/WEB/work-items";
  test("the scope only goes with a single cycle", () => {
    expect(parseSearch({ cycle: "a", scope: "added" })).toEqual({ cycle: "a", scope: "added" });
    for (const cycleIds of [undefined, "a,b", "none", "active"]) expect(parseSearch({ cycle: cycleIds, scope: "added" })).not.toHaveProperty("scope");
    expect(filtersOf(viewOf({ cycle: "a", scope: "b" }))).toEqual({ cycle: ["a"], scope: "b" });
  });

  test("the list filters by a cycle, by the active one and by none", async () => {
    const { app } = await start({}, list, "Work items");
    await screen.findByText("WEB-6");
    const { trigger, panel } = panelOf("Filter by cycle");
    await userEvent.click(trigger);
    const active = await panel().findByRole("checkbox", { name: "Active cycle" });
    await waitFor(() => expect(panel().getAllByRole("listitem").map((row) => row.textContent)).toEqual(["Active cycle3", "No cycle1", "Sprint 143", "Sprint 151", "Sprint 131"]));
    await userEvent.click(active);
    await waitFor(() => expect(codes().toSorted()).toEqual(["WEB-1", "WEB-2", "WEB-3"]));
    // Both count, also before the page shows the first one.
    act(() => {
      panel().getByRole("checkbox", { name: "No cycle" }).click();
      panel().getByRole("checkbox", { name: "Sprint 15" }).click();
    });
    await waitFor(() => expect(codes()).toHaveLength(5));
    expect(app.search()).toBe("?cycle=active%2Cnone%2Ccycle-Sprint-15");
  });

  test("the list groups by cycle, and adds to the ones that are not completed", async () => {
    await start({}, `${list}?group=cycle`, "Work items");
    await waitFor(() => expect(screen.getAllByRole("rowheader").map((row) => row.textContent)).toContain("No cycle1"));
    expect(await screen.findByRole("button", { name: "New work item: Sprint 14" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "New work item: No cycle" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "New work item: Sprint 13" })).toBeNull();
    await press("New work item: Sprint 15");
    expect(await dialog().findByRole("button", { name: "Cycle: Sprint 15" })).toBeTruthy();
  });

  test("says that only a change of the scope is listed, until it is closed", async () => {
    const { app } = await start({}, `${list}?cycle=cycle-Sprint-14&scope=cycle-Sprint-13`, "Work items");
    await userEvent.click(await screen.findByRole("button", { name: "Remove the filter: Carried over from Sprint 13" }));
    await waitFor(() => expect(app.search()).toBe("?cycle=cycle-Sprint-14"));
    expect(screen.queryByText(/Carried over/)).toBeNull();
  });

  test("several get the same cycle, and none is a choice", async () => {
    const { server } = await start({}, list, "Work items");
    await screen.findByText("WEB-6");
    await userEvent.click(screen.getByRole("checkbox", { name: "Select WEB-4" }));
    await userEvent.click(screen.getByRole("checkbox", { name: "Select WEB-5" }));
    const { trigger, panel } = panelOf("Cycle of the selected work items");
    await userEvent.click(trigger);
    // Nothing can be added to a completed one.
    await panel().findByRole("button", { name: "Sprint 14" });
    expect(panel().getAllByRole("listitem").map((row) => row.textContent)).toEqual(["No cycle", "Sprint 14", "Sprint 15"]);
    await userEvent.click(panel().getByRole("button", { name: "Sprint 14" }));
    await waitFor(() => expect(server.state.workItems.filter((item) => item.cycle_id === "cycle-Sprint-14")).toHaveLength(5));
    await userEvent.click(trigger);
    await userEvent.click(await panel().findByRole("button", { name: "No cycle" }));
    await waitFor(() => expect(server.sent("PATCH /api/v1/workspaces/acme/work-items").at(-1)).toMatchObject({ cycle_id: null }));
  });

  test("the menu of a row and the page of a work item move it", async () => {
    const { server } = await start({}, list, "Work items");
    await screen.findByText("WEB-5");
    const { trigger, panel } = panelOf("Actions for WEB-5");
    await userEvent.click(trigger);
    await userEvent.click(panel().getByRole("button", { name: "Cycle" }));
    await userEvent.click(await panel().findByRole("button", { name: "Sprint 15" }));
    await waitFor(() => expect(server.state.workItems[4]!.cycle_id).toBe("cycle-Sprint-15"));
    await userEvent.click(screen.getByRole("link", { name: "Some day" }));
    const property = await screen.findByRole("button", { name: "Cycle: Sprint 15" });
    await userEvent.click(property);
    const choices = within(document.getElementById(property.getAttribute("popovertarget")!)!);
    await userEvent.click(await choices.findByRole("button", { name: "Sprint 14" }));
    expect(await screen.findByRole("button", { name: "Cycle: Sprint 14" })).toBeTruthy();
    await waitFor(() => expect(server.state.workItems[4]!.cycle_id).toBe("cycle-Sprint-14"));
  });

  test("a cycle that was deleted meanwhile does not get in the way", async () => {
    const { server } = await start({}, list, "Work items");
    await screen.findByText("WEB-5");
    server.on("PATCH /api/v1/workspaces/acme/work-items/item-WEB-5", () =>
      problem(422, "validation_failed", "Some fields are wrong.", { errors: [{ location: "body.cycle_id", message: "This cycle doesn't exist any more." }] }),
    );
    const { trigger, panel } = panelOf("Actions for WEB-5");
    await userEvent.click(trigger);
    await userEvent.click(panel().getByRole("button", { name: "Cycle" }));
    const before = server.asked(`GET ${web}/cycles`).length;
    await userEvent.click(await panel().findByRole("button", { name: "Sprint 15" }));
    expect(await screen.findByText("This cycle doesn't exist any more.")).toBeTruthy();
    await userEvent.click(trigger);
    await userEvent.click(panel().getByRole("button", { name: "Cycle" }));
    await waitFor(() => expect(server.asked(`GET ${web}/cycles`).length).toBeGreaterThan(before));
  });

  test.each([
    ["deleted", (state: Awaited<ReturnType<typeof start>>["server"]["state"]) => state.cycles.pop()],
    ["completed", (state: Awaited<ReturnType<typeof start>>["server"]["state"]) => (state.cycles[2]!.state = "completed")],
  ])("a new work item does without a cycle that was %s meanwhile", async (what, change) => {
    const { server } = await start({}, list, "Work items");
    await waitFor(() => expect(streams).toHaveLength(1));
    await userEvent.click(screen.getAllByRole("button", { name: "New work item" })[0]!);
    const { trigger, panel } = panelOf("Cycle: none");
    await userEvent.click(trigger);
    await userEvent.click(await panel().findByRole("button", { name: "Sprint 15" }));
    expect(trigger.getAttribute("aria-label")).toBe("Cycle: Sprint 15");
    change(server.state);
    act(() => streams[0]!.signal(what === "deleted" ? "cycle.deleted" : "cycle.updated"));
    await waitFor(() => expect(trigger.getAttribute("aria-label")).toBe("Cycle: none"));
    await userEvent.type(dialog().getByLabelText("Title"), "Next");
    await userEvent.click(dialog().getByRole("button", { name: "Create work item" }));
    await waitFor(() => expect(server.sent("POST /api/v1/workspaces/acme/projects/project-WEB/work-items")).toHaveLength(1));
    expect(server.sent("POST /api/v1/workspaces/acme/projects/project-WEB/work-items")[0]).not.toHaveProperty("cycle_id");
  });
});

test("an event about a cycle also outdates the work items of its project, and the other way round", () => {
  expect(keys("cycle.deleted")).toEqual(["cycles acme p1", "work-items acme p1", "work-item acme", "home acme", "your-work acme"]);
  for (const type of ["work_item.updated", "project_status.updated", "project.updated", "project_member.removed"]) expect(keys(type)).toContain("cycles acme p1");
  expect(keys("member.updated")).toContain("cycles acme");
});
