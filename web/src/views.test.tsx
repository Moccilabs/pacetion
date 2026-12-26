import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";
import { outdatedBy } from "./live/signals";
import { builtIn, changedSheet, isSame, parseViewSearch, searchOfSheet, settingsOf, sheetOf } from "./screens/views/settings";
import { neutralize, toTsv } from "./screens/views/tsv";
import { cycle } from "./test/cycles";
import { open, press } from "./test/open";
import { label, project } from "./test/projects";
import { acme, acmeAs, fakeServer, member, problem, rafi } from "./test/server";
import { streams } from "./test/stream";
import { type FakeView, savedView } from "./test/views";
import { workItem } from "./test/work-items";

const maya = { id: "u2", name: "Maya Sari", email: "maya@company.com" };
const mayas = { user_id: maya.id, name: maya.name };
const rafis = { user_id: rafi.id, name: rafi.name };
const web = "/api/v1/workspaces/acme/projects/project-WEB";

const items = () => [
  workItem("WEB-1", "Fix the header", { status_id: "working-on", priority: "urgent", assignee: rafis, label_ids: ["label-Bug"], estimate: 3, due_date: "2026-11-02" }),
  workItem("WEB-2", "Write the docs", { priority: "high", assignee: mayas, estimate: 5, due_date: "2026-11-03" }),
  workItem("WEB-3", "=Ship it", { status_id: "completed", assignee: rafis, estimate: 1, due_date: "2026-11-04", cycle_id: "cycle-Sprint-14" }),
];

const start = async (initial: Parameters<typeof fakeServer>[0] = {}, path = "/acme/projects/WEB/views/all-work") => {
  const server = fakeServer({
    user: { ...rafi, timezone: "UTC" },
    workspaces: [acme],
    members: [member(rafi, "owner"), member(maya, "member")],
    projects: [project("WEB", "Website")],
    labels: [label("type", "Bug"), label("area", "Design")],
    cycles: [cycle("Sprint 14", "2026-11-09", "2026-11-13")],
    workItems: items(),
    ...initial,
  });
  const page = open(path);
  await screen.findByRole("grid");
  return { server, page };
};
const row = (code: string) => screen.getByRole("link", { name: code }).closest("tr") as HTMLTableRowElement;
/** The cell of a work item in the column with this heading. */
const cell = (code: string, name: string) => row(code).cells[headings().indexOf(name)]!;
const headings = () => screen.getAllByRole("columnheader").map((heading) => heading.textContent);
const codes = () => screen.queryAllByRole("link", { name: /^WEB-\d+$/ }).map((link) => link.textContent);
const tabs = () => within(screen.getByRole("navigation", { name: "Views" }));
/** The popover that is open. */
const panel = () => within(document.querySelector<HTMLElement>("section[data-open]")!);
const dialog = () => within(screen.getByRole("dialog"));
const focused = () => document.activeElement as HTMLElement;
const openMenu = async (item: string) => {
  await userEvent.click(await screen.findByRole("button", { name: /^Actions for / }));
  await userEvent.click(screen.getByRole("button", { name: item }));
};
const selectTwo = async () => {
  await waitFor(() => expect(codes()).toHaveLength(3));
  await userEvent.click(screen.getByRole("checkbox", { name: "Select WEB-1" }));
  await userEvent.click(screen.getByRole("checkbox", { name: "Select WEB-3" }));
};
const shared = (name: string, change: Parameters<typeof savedView>[1] = {}): FakeView => savedView(name, { visibility: "shared", ...change });

describe("settings of a view", () => {
  test("survive the way through the URL", () => {
    const sheet = { ...builtIn["my-open"].sheet, due: ["overdue"], title: "0042", group: "cycle" as const, sort: "updated" as const, order: "asc" as const, columns: [] };
    const search = searchOfSheet(sheet, 3);
    expect(search).toEqual({ from: 3, assignee: "me", due: "overdue", title: "0042", completed: false, group: "cycle", sort: "updated", order: "asc", columns: "none" });
    expect(changedSheet(search)).toEqual(sheet);
    expect(sheetOf(settingsOf(sheet))).toEqual(sheet);
  });

  test("leave out what nobody could have chosen", () => {
    expect(parseViewSearch({ status: "backlog" })).toEqual({});
    expect(parseViewSearch({ from: -1 })).toEqual({});
    expect(parseViewSearch({ from: 0, columns: "cycle,secret,cycle", sort: "secret", group: "label", due: "never", order: "up" })).toEqual({ from: 0, columns: "cycle" });
  });

  test("are the same with filters in another order, but not with columns in another order", () => {
    const { sheet } = builtIn["high-priority"];
    expect(isSame(sheet, { ...sheet, priority: ["high", "urgent"] })).toBe(true);
    expect(isSame(sheet, { ...sheet, columns: sheet.columns.toReversed() })).toBe(false);
  });
});

test("cells for a spreadsheet are no formulas and stay in their cell", () => {
  expect(["=1+1", "+1", "-1", "@a", "'=1", "a=1", "'a", ""].map(neutralize)).toEqual(["'=1+1", "'+1", "'-1", "'@a", "''=1", "a=1", "'a", ""]);
  expect(toTsv([["a\tb", '"quoted" text'], ["=1", ""]])).toBe('a b\t"""quoted"" text"\n\'=1\t');
});

describe("the table", () => {
  test("is where the link of the sidebar leads, and sums up what is in it", async () => {
    const { page } = await start({}, "/acme/projects/WEB/views");
    expect(page.path()).toBe("/acme/projects/WEB/views/all-work");
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-2", "WEB-3"]));
    expect(headings()).toEqual(["Select all", "ID", "Title", "Status", "Priority", "Assignee", "Labels", "Est.", "Due"]);
    expect(row("WEB-1").textContent).toBe("Select WEB-1WEB-1Fix the headerWorking onUrgentRPRafi PratamaBug302 Nov");
    expect(screen.getByText("3 items")).toBeDefined();
    expect(screen.getByText("Σ Est. 9 pts")).toBeDefined();
    const sidebar = within(screen.getByRole("navigation", { name: "Acme" }));
    expect(sidebar.getByRole("link", { name: "Views" }).getAttribute("href")).toBe("/acme/projects/WEB/views");
    expect(sidebar.getByRole("link", { name: /Work items/ }).className).not.toContain("bg-muted font-medium");
  });

  test("shows only what each built-in view is about", async () => {
    const { server } = await start();
    await userEvent.click(tabs().getByRole("link", { name: "My open" }));
    await waitFor(() => expect(codes()).toEqual(["WEB-1"]));
    expect(server.asked(`GET ${web}/work-items`).at(-1)).toContain("assignee=me&completed=false");
    await userEvent.click(tabs().getByRole("link", { name: "High priority" }));
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-2"]));
    await userEvent.click(tabs().getByRole("link", { name: "Due this week" }));
    expect(await screen.findByText("No work item matches these filters.")).toBeDefined();
    expect(screen.getByText("0 items")).toBeDefined();
  });

  test("is one stop for the Tab key, and the arrow keys go through it", async () => {
    await start();
    await waitFor(() => expect(codes()).toHaveLength(3));
    const grid = screen.getByRole("grid");
    const stops = () => grid.querySelectorAll('[tabindex="0"]');
    expect(stops()).toHaveLength(1);
    act(() => (stops()[0] as HTMLElement).focus());
    expect(focused().textContent).toBe("ID");
    await userEvent.keyboard("{ArrowRight}{ArrowDown}");
    expect(focused()).toBe(cell("WEB-1", "Title"));
    expect([...stops()]).toEqual([focused()]);
    await userEvent.keyboard("{End}{ArrowRight}");
    expect(focused()).toBe(cell("WEB-1", "Due"));
    await userEvent.keyboard("{Control>}{End}{/Control}");
    expect(focused()).toBe(cell("WEB-3", "Due"));
    await userEvent.keyboard("{Home}");
    expect(focused()).toBe(screen.getByRole("checkbox", { name: "Select WEB-3" }));
    await userEvent.keyboard("{ArrowUp}{ArrowRight}{ArrowRight} ");
    expect(focused()).toBe(cell("WEB-2", "Title"));
    expect(row("WEB-2").getAttribute("aria-selected")).toBe("true");
    expect(screen.getByText("3 items · 1 selected")).toBeDefined();
  });

  test("changes a status with the menu, and Escape leaves it as it is", async () => {
    const { server } = await start();
    await waitFor(() => expect(codes()).toHaveLength(3));
    await userEvent.dblClick(cell("WEB-2", "Status"));
    expect(focused()).toBe(screen.getByRole("textbox", { name: "Change status…" }));
    act(() => focused().closest<HTMLElement>("[popover]")!.hidePopover());
    expect(screen.queryByRole("textbox", { name: "Change status…" })).toBeNull();
    expect(focused()).toBe(cell("WEB-2", "Status"));

    await userEvent.keyboard("{Enter}3");
    expect(cell("WEB-2", "Status").textContent).toBe("Working on");
    expect(focused()).toBe(cell("WEB-2", "Status"));
    await waitFor(() => expect(server.sent("PATCH /api/v1/workspaces/acme/work-items/item-WEB-2")).toEqual([{ version: 1, status_id: "working-on" }]));

    // Typing opens it too, and finds a choice.
    await userEvent.keyboard("{ArrowRight}med{Enter}");
    expect(cell("WEB-2", "Priority").textContent).toBe("Medium");
    await waitFor(() => expect(server.sent("PATCH /api/v1/workspaces/acme/work-items/item-WEB-2")).toHaveLength(2));
    expect(server.sent("PATCH /api/v1/workspaces/acme/work-items/item-WEB-2")[1]).toEqual({ version: 2, priority: "medium" });
  });

  test("changes a title and an estimate in their cells", async () => {
    const { server } = await start();
    await waitFor(() => expect(codes()).toHaveLength(3));
    act(() => cell("WEB-1", "Title").focus());
    await userEvent.keyboard("{F2}{Escape}");
    expect(focused()).toBe(cell("WEB-1", "Title"));
    await userEvent.keyboard("New name{Escape}");
    expect(cell("WEB-1", "Title").textContent).toBe("Fix the header");
    await userEvent.keyboard("{Enter}{End}!{Enter}");
    expect(cell("WEB-1", "Title").textContent).toBe("Fix the header!");
    act(() => cell("WEB-1", "Est.").focus());
    // Only a number up to 100 fits.
    await userEvent.keyboard("x800{Enter}");
    expect(cell("WEB-1", "Est.").textContent).toBe("80");
    await userEvent.keyboard("{Enter}{Backspace}{Enter}");
    expect(cell("WEB-1", "Est.").textContent).toBe("");
    await waitFor(() =>
      expect(server.sent("PATCH /api/v1/workspaces/acme/work-items/item-WEB-1")).toEqual([
        { version: 1, title: "Fix the header!" },
        { version: 2, estimate: 80 },
        { version: 3, estimate: null },
      ]),
    );
  });

  test("does not overwrite a cell that somebody else has changed", async () => {
    const { server } = await start();
    await waitFor(() => expect(codes()).toHaveLength(3));
    Object.assign(server.state.workItems[0]!, { title: "Theirs", version: 2 });
    await userEvent.dblClick(cell("WEB-1", "Title"));
    await userEvent.keyboard("Mine{Enter}");
    expect(await screen.findByText("WEB-1 was changed by someone else")).toBeDefined();
    expect(cell("WEB-1", "Title").textContent).toBe("Theirs");
    expect(server.state.workItems[0]!.title).toBe("Theirs");
  });

  test("sorts by a column, groups, and shows other columns in another order", async () => {
    const { server, page } = await start();
    await waitFor(() => expect(codes()).toHaveLength(3));
    await userEvent.click(screen.getByRole("button", { name: "Title" }));
    await waitFor(() => expect(codes()).toEqual(["WEB-3", "WEB-1", "WEB-2"]));
    await userEvent.click(screen.getByRole("button", { name: "Title" }));
    await waitFor(() => expect(codes()).toEqual(["WEB-2", "WEB-1", "WEB-3"]));
    expect(screen.getByRole("columnheader", { name: "Title" }).getAttribute("aria-sort")).toBe("descending");

    await press("Columns");
    await userEvent.click(screen.getByRole("checkbox", { name: "Labels" }));
    await userEvent.click(screen.getByRole("checkbox", { name: "Cycle" }));
    screen.getByRole("button", { name: "Move Cycle" }).focus();
    await userEvent.keyboard("{ArrowUp}{ArrowUp}");
    expect(focused()).toBe(screen.getByRole("button", { name: "Move Cycle" }));
    expect(screen.getByText("Cycle is number 5 of 9.")).toBeDefined();
    await waitFor(() => expect(headings()).toEqual(["Select all", "ID", "Title", "Status", "Priority", "Assignee", "Cycle", "Est.", "Due"]));
    expect(cell("WEB-3", "Cycle").textContent).toBe("Sprint 14");

    await userEvent.click(screen.getByRole("button", { name: "Group: None" }));
    await userEvent.click(panel().getByRole("button", { name: "Status" }));
    const head = await screen.findByRole("button", { name: /^Backlog/, expanded: true });
    await waitFor(() => expect(codes()).toHaveLength(3));
    await userEvent.click(head);
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-3"]));
    expect(server.asked(`GET ${web}/work-items`).at(-1)).toContain("group_by=status");
    expect(page.search()).toContain("group=status");
  });
});

describe("filters", () => {
  test("that are changed stand in the URL until they are reset", async () => {
    const { page } = await start();
    await waitFor(() => expect(codes()).toHaveLength(3));
    await press("Filter");
    await userEvent.click(panel().getByRole("button", { name: "Priority" }));
    // Two quick clicks both count.
    await userEvent.click(screen.getByRole("checkbox", { name: /Urgent/ }));
    await userEvent.click(screen.getByRole("checkbox", { name: /High/ }));
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-2"]));
    expect(screen.getByText("Unsaved changes")).toBeDefined();
    expect(new URLSearchParams(page.search()).get("priority")).toBe("urgent,high");
    expect(new URLSearchParams(page.search()).get("from")).toBe("0");
    await press("Reset");
    await waitFor(() => expect(codes()).toHaveLength(3));
    expect(page.search()).toBe("");
    expect(screen.queryByText("Unsaved changes")).toBeNull();
  });

  test("survive a reload, and go away one by one", async () => {
    const { page } = await start({}, "/acme/projects/WEB/views/my-open?from=0&assignee=me&title=header&due=overdue");
    await waitFor(() => expect(codes()).toEqual(["WEB-1"]));
    expect(screen.getByText("Unsaved changes")).toBeDefined();
    expect(screen.getByRole("button", { name: "Assignee is: Me" })).toBeDefined();
    await press("Remove the filter: Title has header");
    await press("Remove the filter: Due is Overdue");
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-3"]));
    await press("Filter");
    await userEvent.click(screen.getByRole("switch", { name: "Show completed" }));
    // Now it is what the view is about.
    await waitFor(() => expect(page.search()).toBe(""));
    expect(screen.queryByText("Unsaved changes")).toBeNull();
  });

  test("that stand for nothing any more say so, and show nothing instead of more", async () => {
    const view = shared("Old", { settings: { status: ["gone"], assignee: ["u9"] } });
    await start({ views: [view] }, `/acme/projects/WEB/views/${view.id}`);
    expect(await screen.findByRole("heading", { name: "A filter of this view no longer exists" })).toBeDefined();
    expect(screen.getByText("Its status was deleted, so nothing matches it. Remove the filter to see the other work items.")).toBeDefined();
    expect(screen.getByText("Deleted status")).toBeDefined();
    expect(screen.getByText("Unavailable person")).toBeDefined();
    expect(codes()).toEqual([]);
    expect(screen.queryByText("Unsaved changes")).toBeNull();
    await press("Remove the filter");
    await screen.findByRole("heading", { name: "A filter of this view finds nobody" });
    await press("Remove the filter");
    await waitFor(() => expect(codes()).toHaveLength(3));
    expect(screen.getByText("Unsaved changes")).toBeDefined();
  });
});

describe("saving", () => {
  test("a built-in view that was changed makes a new one", async () => {
    const { server, page } = await start({}, "/acme/projects/WEB/views/due-this-week?from=0&due=this_week");
    await userEvent.click(await screen.findByRole("button", { name: "Save view" }));
    await userEvent.click(dialog().getByRole("button", { name: "Save view" }));
    expect(dialog().getByText("Enter a name.")).toBeDefined();
    await userEvent.type(dialog().getByRole("textbox", { name: "Name" }), "Our week");
    await userEvent.click(dialog().getByRole("radio", { name: /Everyone who can see Website/ }));
    await userEvent.click(dialog().getByRole("button", { name: "Save view" }));
    await waitFor(() => expect(page.path()).toBe("/acme/projects/WEB/views/view-Our-week"));
    expect(server.sent(`POST ${web}/views`)).toEqual([
      {
        name: "Our week",
        visibility: "shared",
        settings: { format: 1, due: ["this_week"], completed: true, group_by: "none", sort: "due_date", order: "asc", columns: ["status", "priority", "assignee", "labels", "estimate", "due_date"] },
      },
    ]);
    await waitFor(() => expect(tabs().getByRole("link", { name: "Our week (shared)" }).getAttribute("aria-current")).toBe("page"));
    expect(page.search()).toBe("");
  });

  test("shows what the server has against a name, and guests cannot share", async () => {
    const guests = project("WEB", "Website", { permissions: ["project.view"] });
    const { server } = await start({ workspaces: [acmeAs("guest")], projects: [guests] });
    server.on(`POST ${web}/views`, () => problem(422, "invalid_request", "", { errors: [{ location: "body.name", message: "expected text on one line" }] }));
    await userEvent.click(await screen.findByRole("button", { name: "New view" }));
    expect(dialog().queryByRole("radio")).toBeNull();
    await userEvent.type(dialog().getByRole("textbox", { name: "Name" }), "Mine");
    await userEvent.click(dialog().getByRole("button", { name: "Save view" }));
    expect(await dialog().findByText("expected text on one line")).toBeDefined();
  });

  test("a view of one's own keeps its tab", async () => {
    const view = savedView("Mine");
    const { server, page } = await start({ views: [view] }, `/acme/projects/WEB/views/${view.id}`);
    await waitFor(() => expect(codes()).toHaveLength(3));
    await userEvent.click(screen.getByRole("button", { name: "Title" }));
    await userEvent.click(await screen.findByRole("button", { name: "Save view" }));
    await waitFor(() => expect(page.search()).toBe(""));
    expect(server.state.views[0]).toMatchObject({ version: 2, name: "Mine", settings: { sort: "title", order: "asc" } });
    expect(screen.queryByText("Unsaved changes")).toBeNull();
    expect(codes()).toEqual(["WEB-3", "WEB-1", "WEB-2"]);
  });

  test("leaves another view alone that was opened meanwhile", async () => {
    const [mine, other] = [savedView("Mine"), savedView("Other", { settings: { sort: "priority", order: "desc" } })];
    const { server, page } = await start({ views: [mine, other] }, `/acme/projects/WEB/views/${mine.id}?from=1&title=docs`);
    let answer!: () => void;
    server.on(`PATCH ${web}/views/${mine.id}`, () => new Promise((resolve) => (answer = () => resolve({ body: { ...mine, version: 2, settings: { ...mine.settings, title: "docs" } } }))));
    await userEvent.click(await screen.findByRole("button", { name: "Save view" }));
    await userEvent.click(tabs().getByRole("link", { name: "Other (personal)" }));
    await waitFor(() => expect(page.path()).toBe(`/acme/projects/WEB/views/${other.id}`));
    await waitFor(() => expect(codes()).toHaveLength(3));
    act(() => answer());
    expect(await screen.findByText("View saved")).toBeDefined();
    expect(page.path()).toBe(`/acme/projects/WEB/views/${other.id}`);
    expect(page.search()).toBe("");
    expect(screen.queryByText("Unsaved changes")).toBeNull();
  });

  test("does not overwrite what somebody else has saved", async () => {
    const view = shared("Ours");
    const { server, page } = await start({ views: [view] }, `/acme/projects/WEB/views/${view.id}`);
    await waitFor(() => expect(codes()).toHaveLength(3));
    await userEvent.click(screen.getByRole("button", { name: "Title" }));
    await screen.findByText("Unsaved changes");
    server.state.views = [{ ...view, version: 2, updated_by: mayas, settings: { ...view.settings, completed: false } }];
    await press("Save view");
    expect(await screen.findByText("Maya Sari changed this view while you were working on it. Your changes are still here.")).toBeDefined();
    expect(server.state.views[0]).toMatchObject({ version: 2, settings: { sort: "due_date" } });
    expect(page.search()).toContain("sort=title");
    expect(codes()).toEqual(["WEB-3", "WEB-1", "WEB-2"]);
    await press("Load latest");
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-2"]));
    expect(page.search()).toBe("");
    expect(screen.queryByText(/changed this view while/)).toBeNull();
  });

  test("hears of it while the page is open", async () => {
    const view = shared("Ours", { can_edit: false, author: mayas });
    const { server } = await start({ views: [view] }, `/acme/projects/WEB/views/${view.id}?from=1&title=docs`);
    await waitFor(() => expect(codes()).toEqual(["WEB-2"]));
    // Somebody who may not change it can only save another one.
    expect(screen.getByRole("button", { name: "Save as new view" })).toBeDefined();
    expect(screen.queryByRole("button", { name: "Actions for Ours" })).toBeNull();
    server.state.views = [{ ...view, version: 2, name: "Theirs", updated_by: mayas }];
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]!.signal("view.updated"));
    expect(await screen.findByText(/^Maya Sari changed this view/)).toBeDefined();
    expect(await tabs().findByRole("link", { name: "Theirs (shared)" })).toBeDefined();
    expect(screen.getAllByRole("button", { name: "Save as new view" })).toHaveLength(1);
  });

  test("a signal about a view loads the views of its project", () => {
    expect(outdatedBy({ id: "1", type: "view.created", subject_id: "v", project_id: "p" }, "acme")).toEqual({ queries: [["workspaces", "views", "acme", "p"]] });
  });
});

describe("the menu of a view", () => {
  test("renames and shares it without a conflict with what is not saved", async () => {
    const view = savedView("Mine");
    const { server, page } = await start({ views: [view] }, `/acme/projects/WEB/views/${view.id}?from=1&title=docs`);
    await openMenu("Rename…");
    const name = dialog().getByRole("textbox", { name: "Name" });
    await userEvent.clear(name);
    await userEvent.type(name, "Docs");
    await press("Rename");
    expect(await tabs().findByRole("link", { name: "Docs (personal)" })).toBeDefined();
    await waitFor(() => expect(page.search()).toContain("from=2"));
    await openMenu("Share with the project");
    expect(await screen.findByText("View shared")).toBeDefined();
    await waitFor(() => expect(page.search()).toContain("from=3"));
    expect(server.state.views[0]).toMatchObject({ name: "Docs", visibility: "shared", version: 3 });
    expect(screen.queryByText(/changed this view/)).toBeNull();
    // It is one's own, so there is nothing to ask.
    await openMenu("Make personal");
    await waitFor(() => expect(server.state.views[0]).toMatchObject({ visibility: "personal", version: 4 }));
  });

  test("asks before it gives a view back to its author, or deletes it", async () => {
    const [theirs, other] = [shared("Theirs", { author: mayas }), shared("Other")];
    const { server, page } = await start({ views: [theirs, other] }, `/acme/projects/WEB/views/${theirs.id}`);
    await openMenu("Make personal");
    expect(dialog().getByText("Only Maya Sari, who made it, can open it then. Nobody else can, and neither can you.")).toBeDefined();
    await userEvent.click(dialog().getByRole("button", { name: "Make personal" }));
    await waitFor(() => expect(page.path()).toBe("/acme/projects/WEB/views/all-work"));
    expect(server.state.views[0]).toMatchObject({ visibility: "personal" });
    await waitFor(() => expect(tabs().queryByRole("link", { name: /Theirs/ })).toBeNull());

    await userEvent.click(tabs().getByRole("link", { name: "Other (shared)" }));
    await openMenu("Delete view");
    await userEvent.click(dialog().getByRole("button", { name: "Delete view" }));
    await waitFor(() => expect(page.path()).toBe("/acme/projects/WEB/views/all-work"));
    expect(server.state.views).toHaveLength(1);
  });

  test("offers to make a view personal only when its author can have it", async () => {
    const view = shared("Theirs", { author: mayas, can_make_personal: false });
    await start({ views: [view] }, `/acme/projects/WEB/views/${view.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Actions for Theirs" }));
    expect(screen.getByRole("button", { name: "Delete view" })).toBeDefined();
    expect(screen.queryByRole("button", { name: "Make personal" })).toBeNull();
  });

  test("is not there for a built-in view, and a view that is gone is not found", async () => {
    await start();
    expect(screen.queryByRole("button", { name: /^Actions for/ })).toBeNull();
    open("/acme/projects/WEB/views/secret");
    expect(await screen.findByRole("heading", { name: "This page wandered off" })).toBeDefined();
  });
});

describe("copying rows", () => {
  test("gives a spreadsheet a heading and cells that are no formulas", async () => {
    await start();
    const user = userEvent.setup();
    const write = vi.spyOn(navigator.clipboard, "writeText");
    await selectTwo();
    await user.keyboard("{Control>}c{/Control}");
    expect(await screen.findByText("2 rows copied")).toBeDefined();
    expect(write.mock.calls).toEqual([
      [
        [
          ["ID", "Title", "Status", "Priority", "Assignee", "Labels", "Estimate", "Due date"],
          ["WEB-1", "Fix the header", "Working on", "Urgent", "Rafi Pratama", "Bug", "3", "2026-11-02"],
          ["WEB-3", "'=Ship it", "Completed", "", "Rafi Pratama", "", "1", "2026-11-04"],
        ]
          .map((cells) => cells.join("\t"))
          .join("\n"),
      ],
    ]);
  });

  test("keeps the order of the table when a group comes later", async () => {
    const [header, docs, ship] = items();
    const { server } = await start({ workItems: [header!, ship!] }, "/acme/projects/WEB/views/all-work?from=0&group=status");
    const user = userEvent.setup();
    const write = vi.spyOn(navigator.clipboard, "writeText");
    await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-3"]));
    await waitFor(() => expect(streams).toHaveLength(1));
    server.state.workItems = [header!, docs!, ship!];
    act(() => streams[0]!.signal("work_item.created"));
    await waitFor(() => expect(codes()).toEqual(["WEB-2", "WEB-1", "WEB-3"]));
    await user.click(screen.getByRole("checkbox", { name: "Select all" }));
    await user.keyboard("{Control>}c{/Control}");
    expect(await screen.findByText("3 rows copied")).toBeDefined();
    expect(write.mock.calls[0]![0].split("\n").map((line) => line.split("\t")[0])).toEqual(["ID", "WEB-2", "WEB-1", "WEB-3"]);
  });

  test("says so when the browser refuses", async () => {
    await start();
    const user = userEvent.setup();
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new DOMException("denied", "NotAllowedError"));
    await selectTwo();
    await user.keyboard("{Meta>}c{/Meta}");
    expect(await screen.findByText("Couldn't copy 2 rows")).toBeDefined();
  });
});

test("a work item leads back to the view, and to the ones next to it there", async () => {
  const { server, page } = await start({}, "/acme/projects/WEB/views/my-open?from=0&assignee=me&group=status");
  await waitFor(() => expect(codes()).toEqual(["WEB-1", "WEB-3"]));
  await userEvent.click(screen.getByRole("link", { name: "WEB-3" }));
  await waitFor(() => expect(server.asked("GET /api/v1/workspaces/acme/work-items/item-WEB-3/neighbors")).toHaveLength(1));
  expect(server.asked("GET /api/v1/workspaces/acme/work-items/item-WEB-3/neighbors")[0]).toBe("?assignee=me&group_by=status&sort=due_date&order=asc");
  await userEvent.click(screen.getAllByRole("link", { name: "Views" }).find((link) => link.getAttribute("href")!.includes("my-open"))!);
  await waitFor(() => expect(page.path()).toBe("/acme/projects/WEB/views/my-open"));
  expect(page.search()).toContain("group=status");
});
