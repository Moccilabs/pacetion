import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import { parseSearch, searchOf, shortDate, today, viewOf } from "./screens/work-items/view";
import { heading, open, press } from "./test/open";
import { label, project } from "./test/projects";
import { acme, acmeAs, fakeServer, member, problem, rafi } from "./test/server";
import { workItem } from "./test/work-items";

const maya = { id: "u2", name: "Maya Sari", email: "maya@company.com" };
const mayas = { user_id: maya.id, name: maya.name };
const base = "/api/v1/workspaces/acme";
const web = `${base}/projects/project-WEB`;
const dialog = () => within(screen.getByRole("dialog", { name: "New work item" }));
const table = () => within(screen.getByRole("table", { name: "Work items" }));
const rowOf = (code: string) => screen.getByText(code).closest("tr")!;
const codes = () => [...screen.getByRole("table", { name: "Work items" }).querySelectorAll("td.font-mono")].map((cell) => cell.textContent);
const groups = () => table().getAllByRole("rowheader").map((row) => row.textContent);
const choose = async (button: string | RegExp, choice: string) => {
  const trigger = screen.getByRole("button", { name: button });
  await userEvent.click(trigger);
  const panel = document.getElementById(trigger.getAttribute("popovertarget")!)!;
  await userEvent.click(await within(panel).findByRole("button", { name: choice }));
};

/** Holds answers back until it is opened. */
function gate() {
  let release: (() => void) | undefined;
  const opened = new Promise<void>((resolve) => (release = resolve));
  return { opened, open: () => release?.() };
}

const items = () => [
  workItem("WEB-1", "Fix the header", { due_date: "2026-01-02", priority: "high", assignee: mayas, label_ids: ["label-Bug"] }),
  workItem("WEB-2", "Write the docs", { due_date: "2026-01-01" }),
  workItem("WEB-3", "Ship it", { status_id: "completed", priority: "low" }),
];
const start = async (initial: Parameters<typeof fakeServer>[0] = {}, path = "/acme/projects/WEB/work-items") => {
  const server = fakeServer({
    user: { ...rafi, timezone: "UTC" },
    workspaces: [acme],
    members: [member(rafi, "owner"), member(maya, "member")],
    projects: [project("WEB", "Website")],
    labels: [label("type", "Bug"), label("type", "Feature"), label("area", "Docs")],
    workItems: items(),
    ...initial,
  });
  const app = open(path);
  await heading("Work items");
  return { server, app };
};

test("the URL keeps only what the page could have put there", () => {
  const search = { group: "assignee", sort: "priority", status: "a,b,a,,c d", priority: "high,highest", assignee: "none", title: 12, completed: false, page: 2 };
  expect(parseSearch(search)).toEqual({ group: "assignee", sort: "priority", status: "a,b", priority: "high", assignee: "none", title: "12", completed: false });
  expect(parseSearch({ group: "size", sort: "due_date", status: ["a"], priority: "x", completed: "no", title: " " })).toEqual({});
  expect(searchOf(viewOf(parseSearch(search)))).toEqual(parseSearch(search));
  expect(searchOf(viewOf({}))).toEqual({});
});

test("a day is the same everywhere, but today is not", () => {
  const now = new Date("2026-11-11T20:00:00Z");
  expect(today("Asia/Jakarta", now)).toBe("2026-11-12");
  expect(today("UTC", now)).toBe("2026-11-11");
  expect(shortDate("2026-11-02", "2026-01-01")).toBe("02 Nov");
  expect(shortDate("2027-11-02", "2026-01-01")).toBe("02 Nov ’27");
});

describe("the list", () => {
  test("shows groups with their counts, and hides the rows of a closed one", async () => {
    await start();
    await screen.findByText("WEB-3");
    expect(groups()).toEqual(["Backlog2", "Completed1"]);
    expect(codes()).toEqual(["WEB-2", "WEB-1", "WEB-3"]);
    expect(within(rowOf("WEB-1")).getByText("Bug")).toBeTruthy();
    // Late only counts for what is not done yet.
    expect(within(rowOf("WEB-1")).getByText(/02 Jan/).className).toContain("destructive");
    await userEvent.click(screen.getByRole("button", { name: "Backlog2" }));
    expect(codes()).toEqual(["WEB-3"]);
    expect(groups()).toEqual(["Backlog2", "Completed1"]);
  });

  test("loads further pages at the end of a group", async () => {
    const many = Array.from({ length: 120 }, (_, n) => workItem(`WEB-${n + 1}`, `Item ${n + 1}`));
    const { server } = await start({ workItems: many });
    await waitFor(() => expect(codes()).toHaveLength(120), { timeout: 20_000 });
    expect(groups()).toEqual(["Backlog120"]);
    expect(server.asked(`GET ${web}/work-items`).map((query) => /cursor=(\d+)/.exec(query)?.[1])).toEqual([undefined, "50", "100"]);
  });

  test("filters, groups and orders in the URL", async () => {
    const { app, server } = await start();
    await screen.findByText("WEB-3");
    await userEvent.click(screen.getByRole("button", { name: "Filter by status" }));
    const backlog = await screen.findByRole("checkbox", { name: "Backlog" });
    await waitFor(() => expect(backlog.closest("li")!.textContent).toBe("Backlog2"));
    await userEvent.click(backlog);
    await waitFor(() => expect(codes()).toEqual(["WEB-2", "WEB-1"]));
    expect(app.search()).toBe("?status=backlog");
    // The numbers next to the choices do not depend on the choice itself.
    expect(screen.getByRole("checkbox", { name: "Completed" }).closest("li")!.textContent).toBe("Completed1");
    await userEvent.click(screen.getByRole("button", { name: "Clear" }));
    await waitFor(() => expect(codes()).toHaveLength(3));

    await userEvent.click(screen.getByRole("button", { name: "Display" }));
    await userEvent.selectOptions(screen.getByLabelText("Group by"), "Assignee");
    await waitFor(() => expect(groups()).toEqual(["MSMaya Sari1", "Nobody2"]));
    await userEvent.selectOptions(screen.getByLabelText("Order by"), "Priority");
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-3", "WEB-2"]));
    await userEvent.click(screen.getByRole("switch", { name: "Show completed" }));
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-2"]));
    await userEvent.type(screen.getByLabelText("Filter by title"), "docs");
    await waitFor(() => expect(codes()).toEqual(["WEB-2"]));
    expect(app.search()).toBe("?group=assignee&sort=priority&title=docs&completed=false");
    expect(server.asked(`GET ${web}/work-items`).at(-1)).toBe("?title=docs&completed=false&group_by=assignee&group=none&sort=priority&limit=50");

    await userEvent.type(screen.getByLabelText("Filter by title"), "x");
    await screen.findByText("No work item matches these filters.");
    await press("Clear filters");
    await waitFor(() => expect(codes()).toHaveLength(3));
    expect(screen.getByLabelText("Filter by title")).toHaveProperty("value", "");
  });

  test("two quick clicks on a filter both count", async () => {
    const { app } = await start({}, "/acme/projects/WEB?status=cancelled");
    await userEvent.click(screen.getByRole("button", { name: "Filter by status: 1 chosen" }));
    const backlog = await screen.findByRole("checkbox", { name: "Backlog" });
    // Both before the page has drawn the first.
    act(() => {
      backlog.click();
      screen.getByRole("checkbox", { name: "Completed" }).click();
    });
    await waitFor(() => expect(codes()).toHaveLength(3));
    expect(app.search()).toBe("?status=cancelled%2Cbacklog%2Ccompleted");
  });

  test("a copied URL shows the same", async () => {
    await start({}, "/acme/projects/WEB/work-items?priority=high,low&sort=priority&group=priority");
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-3"]));
    expect(groups()).toEqual(["High1", "Low1"]);
    expect(screen.getByRole("button", { name: "Filter by priority: 2 chosen" })).toBeTruthy();
  });

  test("offers the first work item", async () => {
    await start({ workItems: [] });
    await screen.findByText("Work items track everything your team is doing.");
    expect(screen.queryByRole("table")).toBeNull();
  });

  test("explains a failure, and tries again", async () => {
    const { server } = await start({ workItems: [] });
    await screen.findByText("No work items yet");
    server.on(`GET ${web}/work-item-groups`, () => problem(500, "internal_error", "It broke."));
    document.body.replaceChildren();
    open("/acme/projects/WEB/work-items");
    await screen.findByText("Couldn't load work items");
    server.on(`GET ${web}/work-item-groups`, () => ({ body: { groups: [], total: 0 } }));
    await press("Try again");
    await screen.findByText("No work items yet");
  });
});

describe("changing from the list", () => {
  test("saves at once and leaves the row where it is", async () => {
    const { server } = await start();
    await screen.findByText("WEB-3");
    await choose("Status of WEB-2: Backlog", "Completed");
    await screen.findByRole("button", { name: "Status of WEB-2: Completed" });
    await waitFor(() => expect(server.state.workItems[1]).toMatchObject({ status_id: "completed", version: 2 }));
    await choose("Assignee of WEB-2: nobody", "Maya Sari");
    await choose("Assignee of WEB-1: Maya Sari", "Nobody");
    await choose("Priority of WEB-2: No priority", "Urgent");
    await waitFor(() => expect(server.state.workItems[1]).toMatchObject({ assignee: mayas, priority: "urgent", version: 4 }));
    await waitFor(() => expect(server.state.workItems[0]!.assignee).toBeUndefined());
    expect(codes()).toEqual(["WEB-2", "WEB-1", "WEB-3"]);
    expect(groups()).toEqual(["Backlog2", "Completed1"]);
    expect(server.sent(`PATCH ${base}/work-items/item-WEB-2`)).toEqual([
      { version: 1, status_id: "completed" },
      { version: 2, assignee_id: "u2" },
      { version: 3, priority: "urgent" },
    ]);
  });

  test("a due date can be set and removed, and one type replaces the other", async () => {
    const { server } = await start();
    await screen.findByText("WEB-3");
    await userEvent.click(screen.getByRole("button", { name: "Due date of WEB-3: none" }));
    await userEvent.type(screen.getByLabelText("Due date"), "2026-05-04");
    await press("Set date");
    await waitFor(() => expect(server.state.workItems[2]!.due_date).toBe("2026-05-04"));
    await userEvent.click(await screen.findByRole("button", { name: /^Due date of WEB-3: 04 May/ }));
    await press("Remove");
    await waitFor(() => expect(server.state.workItems[2]!.due_date).toBeUndefined());

    await userEvent.click(screen.getByRole("button", { name: "Labels of WEB-1: Bug" }));
    await userEvent.click(await screen.findByRole("checkbox", { name: "Docs" }));
    await userEvent.click(screen.getByRole("checkbox", { name: "Feature" }));
    await waitFor(() => expect(server.state.workItems[0]!.label_ids).toEqual(["label-Docs", "label-Feature"]));
    expect(screen.getByRole("checkbox", { name: "Bug" })).toHaveProperty("checked", false);
  });

  test("a refused change goes back to the old value with a notice", async () => {
    const { server } = await start();
    await screen.findByText("WEB-3");
    server.on(`PATCH ${base}/work-items/item-WEB-1`, () =>
      problem(422, "validation_failed", "Check the highlighted fields.", { errors: [{ location: "body.assignee_id", message: "choose someone who can see this project" }] }),
    );
    await choose("Assignee of WEB-1: Maya Sari", "Rafi Pratama");
    await screen.findByText("Couldn't save WEB-1");
    expect(screen.getByText("choose someone who can see this project")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Assignee of WEB-1: Maya Sari" })).toBeTruthy();
  });

  test("a conflict shows what the other one saved", async () => {
    const { server } = await start();
    await screen.findByText("WEB-3");
    Object.assign(server.state.workItems[0]!, { priority: "urgent", title: "Fix the whole header", version: 2 });
    await choose("Priority of WEB-1: High", "Low");
    await screen.findByText("WEB-1 was changed by someone else");
    expect(screen.getByRole("button", { name: "Priority of WEB-1: Urgent" })).toBeTruthy();
    expect(screen.getByText("Fix the whole header")).toBeTruthy();
    await choose("Priority of WEB-1: Urgent", "Low");
    await waitFor(() => expect(server.state.workItems[0]!.priority).toBe("low"));
  });

  test("a second change does not hide what someone else did before the first", async () => {
    const { server } = await start();
    await screen.findByText("WEB-3");
    // Someone else already changed the priority. Like the server, this only refuses a field that changed since.
    const stored = Object.assign(server.state.workItems[0]!, { priority: "urgent" as const, version: 2 });
    const { opened, open: answer } = gate();
    server.on(`PATCH ${base}/work-items/item-WEB-1`, async ({ body }) => {
      await opened;
      const { version, ...fields } = body as { version: number; priority?: string };
      if (fields.priority && version < 2) return problem(409, "version_conflict", "", { current: { ...stored } });
      Object.assign(stored, fields, { version: stored.version + 1 });
      return { body: { ...stored } };
    });
    await choose("Status of WEB-1: Backlog", "Completed");
    await choose("Priority of WEB-1: High", "Low");
    answer();
    await screen.findByText("WEB-1 was changed by someone else");
    expect(server.sent(`PATCH ${base}/work-items/item-WEB-1`)).toEqual([
      { version: 1, status_id: "completed" },
      { version: 1, priority: "low" },
    ]);
    expect(stored.priority).toBe("urgent");
    expect(screen.getByRole("button", { name: "Priority of WEB-1: Urgent" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Status of WEB-1: Completed" })).toBeTruthy();
  });

  test("two changes in a row do not conflict with each other, and leave nothing behind when both fail", async () => {
    const { server } = await start();
    await screen.findByText("WEB-3");
    await userEvent.click(screen.getByRole("button", { name: "Labels of WEB-2: none" }));
    const docs = await screen.findByRole("checkbox", { name: "Docs" });
    await userEvent.click(docs);
    await userEvent.click(screen.getByRole("checkbox", { name: "Bug" }));
    await waitFor(() => expect(server.state.workItems[1]).toMatchObject({ label_ids: ["label-Docs", "label-Bug"], version: 3 }));
    await screen.findByRole("button", { name: "Labels of WEB-2: Docs, Bug" });

    const { opened, open: answer } = gate();
    server.on(`PATCH ${base}/work-items/item-WEB-2`, async () => {
      await opened;
      return problem(500, "internal_error", "It broke.");
    });
    await userEvent.click(docs);
    await userEvent.click(screen.getByRole("checkbox", { name: "Bug" }));
    await screen.findByRole("button", { name: "Labels of WEB-2: none" });
    answer();
    await waitFor(() => expect(screen.getAllByText("Couldn't save WEB-2")).toHaveLength(2));
    await screen.findByRole("button", { name: "Labels of WEB-2: Docs, Bug" });
  });

  test("a deleted label does not get in the way", async () => {
    const { server } = await start({ workItems: [workItem("WEB-1", "Fix it", { label_ids: ["label-Gone", "label-Docs"] })] });
    await userEvent.click(await screen.findByRole("button", { name: "Labels of WEB-1: Docs" }));
    await userEvent.click(await screen.findByRole("checkbox", { name: "Bug" }));
    await waitFor(() => expect(server.state.workItems[0]!.label_ids).toEqual(["label-Docs", "label-Bug"]));

    // Now one that this page still shows.
    server.state.labels = server.state.labels.filter(({ name }) => name !== "Docs");
    server.state.workItems[0]!.label_ids = ["label-Bug"];
    server.on(`PATCH ${base}/work-items/item-WEB-1`, () => problem(422, "validation_failed", "", { errors: [{ location: "body.label_ids", message: "choose labels of this workspace" }] }));
    await userEvent.click(screen.getByRole("checkbox", { name: "Feature" }));
    await screen.findByText("Couldn't save WEB-1");
    await waitFor(() => expect(screen.queryByRole("checkbox", { name: "Docs" })).toBeNull());
    await screen.findByRole("button", { name: "Labels of WEB-1: Bug" });
  });

  test("archiving can be undone", async () => {
    const { server } = await start({ workItems: [...items(), workItem("WEB-4", "Not mine", { can_archive: false })] });
    await screen.findByText("WEB-4");
    await userEvent.click(screen.getByRole("button", { name: "Actions for WEB-4" }));
    expect(screen.queryByRole("button", { name: "Archive" })).toBeNull();
    await userEvent.keyboard("{Escape}");
    await choose("Actions for WEB-1", "Archive");
    await waitFor(() => expect(codes()).toEqual(["WEB-2", "WEB-4", "WEB-3"]));
    expect(groups()[0]).toBe("Backlog2");
    await press("Undo");
    await waitFor(() => expect(codes()).toHaveLength(4));
    expect(server.sent(`POST ${base}/work-items/restore`)).toEqual([{ ids: ["item-WEB-1"] }]);
  });
});

describe("changing several", () => {
  test("gives all selected ones the same value", async () => {
    const { server } = await start();
    await screen.findByText("WEB-3");
    await userEvent.click(screen.getByRole("checkbox", { name: "Select all" }));
    const bar = within(screen.getByRole("toolbar", { name: "Selected work items" }));
    expect(bar.getByText("3 selected")).toBeTruthy();
    await userEvent.click(screen.getByRole("checkbox", { name: "Select WEB-2" }));
    expect(bar.getByText("2 selected")).toBeTruthy();
    await choose("Priority of the selected work items", "Medium");
    await waitFor(() => expect(server.state.workItems.map((item) => item.priority)).toEqual(["medium", "none", "medium"]));
    // They stay selected with their new versions.
    await choose("Status of the selected work items", "Working on");
    await waitFor(() => expect(server.state.workItems.map((item) => item.version)).toEqual([3, 1, 3]));
    await userEvent.click(bar.getByRole("button", { name: "Archive" }));
    await screen.findByText("2 work items archived");
    await waitFor(() => expect(codes()).toEqual(["WEB-2"]));
    expect(screen.queryByRole("toolbar", { name: "Selected work items" })).toBeNull();
  });

  test("closing a group deselects its rows", async () => {
    await start();
    await screen.findByText("WEB-3");
    await userEvent.click(screen.getByRole("checkbox", { name: "Select all" }));
    await userEvent.click(screen.getByRole("button", { name: "Backlog2" }));
    expect(screen.getByText("1 selected")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Backlog2" }));
    await waitFor(() => expect(codes()).toHaveLength(3));
    expect(screen.getByText("1 selected")).toBeTruthy();
  });

  test("a filter deselects the rows that it may hide", async () => {
    await start();
    await screen.findByText("WEB-3");
    await userEvent.click(screen.getByRole("checkbox", { name: "Select all" }));
    expect(screen.getByText("3 selected")).toBeTruthy();
    await userEvent.type(screen.getByLabelText("Filter by title"), "x");
    await waitFor(() => expect(screen.queryByRole("toolbar", { name: "Selected work items" })).toBeNull());
  });

  test("a work item that moved to another group is there once", async () => {
    const { server } = await start();
    await screen.findByText("WEB-3");
    await userEvent.click(screen.getByRole("button", { name: "Completed1" }));
    await choose("Status of WEB-2: Backlog", "Completed");
    await waitFor(() => expect(server.state.workItems[1]!.version).toBe(2));
    await userEvent.click(screen.getByRole("checkbox", { name: "Select WEB-2" }));
    await userEvent.click(screen.getByRole("button", { name: "Completed1" }));
    await waitFor(() => expect(groups()).toEqual(["Backlog1", "Completed2"]));
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-2", "WEB-3"]));
    expect(screen.getByText("1 selected")).toBeTruthy();
    await choose("Priority of the selected work items", "Low");
    await waitFor(() => expect(server.sent(`PATCH ${base}/work-items`)).toEqual([{ items: [{ id: "item-WEB-2", version: 2 }], priority: "low" }]));
  });

  test("says which one stopped the others", async () => {
    const { server } = await start();
    await screen.findByText("WEB-3");
    await userEvent.click(screen.getByRole("checkbox", { name: "Select all" }));
    Object.assign(server.state.workItems[1]!, { priority: "urgent", version: 2 });
    await choose("Priority of the selected work items", "Low");
    await screen.findByText(/^Someone else changed WEB-2 in the meantime/);
    expect(screen.getByRole("button", { name: "Priority of WEB-2: Urgent" })).toBeTruthy();
    server.on(`PATCH ${base}/work-items`, () =>
      problem(404, "not_found", "Not found.", { errors: [{ location: "body.items[0]", message: "there is no such work item" }] }),
    );
    await choose("Priority of the selected work items", "Low");
    await screen.findByText("WEB-2: there is no such work item.");
  });
});

describe("a new work item", () => {
  test("needs no pointer", async () => {
    const { server } = await start();
    await screen.findByText("WEB-3");
    await userEvent.keyboard("c");
    expect(dialog().getByText("Website · WEB")).toBeTruthy();
    expect(document.activeElement).toBe(dialog().getByLabelText("Title"));
    await userEvent.keyboard("Check the footer{Control>}{Enter}{/Control}");
    await screen.findByText("WEB-4 was added to Backlog.");
    expect(screen.queryByRole("dialog", { name: "New work item" })).toBeNull();
    expect(server.state.workItems.at(-1)).toMatchObject({ title: "Check the footer", status_id: "backlog", priority: "none" });
    await waitFor(() => expect(codes()).toContain("WEB-4"));
    // A checkbox takes no text.
    screen.getByRole("checkbox", { name: "Select all" }).focus();
    await userEvent.keyboard("c");
    await userEvent.click(dialog().getByRole("button", { name: "Cancel" }));
    // Not while someone types.
    screen.getByLabelText("Filter by title").focus();
    await userEvent.keyboard("c");
    expect(screen.queryByRole("dialog", { name: "New work item" })).toBeNull();
  });

  test("takes all fields, and can be followed by another one", async () => {
    const { server } = await start();
    await userEvent.click(await screen.findByRole("button", { name: "New work item: Completed" }));
    await press("Create work item");
    expect(dialog().getByText("Enter a title.")).toBeTruthy();
    await userEvent.type(dialog().getByLabelText("Title"), "All of it");
    await userEvent.type(dialog().getByLabelText("Description"), "One{Enter}two");
    await choose("Priority: No priority", "High");
    await choose("Assignee: nobody", "Maya Sari");
    await userEvent.click(dialog().getByRole("button", { name: "Labels: 0" }));
    await userEvent.click(await dialog().findByRole("checkbox", { name: "Bug" }));
    await userEvent.click(dialog().getByRole("button", { name: "Due date: none" }));
    await userEvent.type(dialog().getByLabelText("Due date"), "2026-05-04{Enter}");
    await userEvent.click(dialog().getByRole("switch", { name: "Create another after this one" }));
    await press("Create work item");
    await screen.findByText("WEB-4 was added to Completed.");
    expect(server.sent(`POST ${web}/work-items`)).toEqual([
      { title: "All of it", description: "One\ntwo", status_id: "completed", priority: "high", assignee_id: "u2", label_ids: ["label-Bug"], due_date: "2026-05-04" },
    ]);
    expect(dialog().getByLabelText("Title")).toHaveProperty("value", "");
    expect(document.activeElement).toBe(dialog().getByLabelText("Title"));
    await userEvent.keyboard("Next{Meta>}{Enter}{/Meta}");
    await screen.findByText("WEB-5 was added to Completed.");
  });

  test("goes to a project of choice from other pages", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acmeAs("member")], projects: [project("WEB", "Website"), project("OPS", "Operations")] });
    open("/acme/projects");
    await userEvent.click((await screen.findAllByRole("button", { name: "New work item" }))[0]!);
    await userEvent.type(dialog().getByLabelText("Title"), "Elsewhere");
    await choose("Project: Website", "Operations");
    await press("Create work item");
    await screen.findByText("OPS-1 was added to Backlog.");
    expect(server.state.workItems[0]!.project).toBe("project-OPS");
  });

  test("keeps what was typed when the server refuses it", async () => {
    const { server } = await start();
    server.on(`POST ${web}/work-items`, () => problem(422, "validation_failed", "Check the fields.", { errors: [{ location: "body.label_ids", message: "choose labels of this workspace" }] }));
    await screen.findByText("WEB-3");
    await userEvent.keyboard("c");
    await userEvent.type(dialog().getByLabelText("Title"), "Refused");
    await press("Create work item");
    await screen.findByText("choose labels of this workspace");
    expect(dialog().getByLabelText("Title")).toHaveProperty("value", "Refused");
  });

  test("is not offered without a project", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("guest")] });
    open("/acme");
    await screen.findByText("Projects show up here once someone shares one with you.");
    expect(screen.queryByRole("button", { name: "New work item" })).toBeNull();
    await userEvent.keyboard("c");
    expect(screen.queryByRole("dialog", { name: "New work item" })).toBeNull();
  });
});
