import { expect, type Page, test } from "@playwright/test";
import { capture, heading, runInOrder, secondBrowser, signIn } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const priya = "priya@company.com";
const ben = "ben@agency.co";
const api = "/api/v1/workspaces/acme-corp";

type Saved = { id: string; version: number };
const send = async (page: Page, method: "post" | "patch" | "put", path: string, data?: object) => {
  const answer = await page.request[method](api + path, { data });
  expect(answer.ok(), await answer.text()).toBe(true);
  return (answer.status() === 204 ? undefined : await answer.json()) as Saved;
};
/** The items of a list by their name. */
const ids = async (page: Page, path: string, name = "name", id = "id") => {
  const { items } = (await (await page.request.get(api + path)).json()) as { items: Record<string, string>[] };
  return Object.fromEntries(items.map((item) => [item[name], item[id]!]));
};
const day = (today: string, days: number) => new Date(Date.parse(today) + days * 86_400_000).toISOString().slice(0, 10);

const grid = (page: Page) => page.getByRole("grid", { name: "Work items" });
const codes = (page: Page) => grid(page).locator("[data-column=id] a").allTextContents();
const cell = (page: Page, code: string, column: string) => grid(page).getByRole("row").filter({ has: page.getByRole("link", { name: code, exact: true }) }).locator(`[data-column=${column}]`);
const tabs = (page: Page) => page.getByRole("navigation", { name: "Views" });
const panel = (page: Page) => page.locator(":is(section, div):popover-open");
/** Opens a menu, which gets the focus a moment later. */
const openPanel = async (page: Page, name: string) => {
  await page.getByRole("button", { name, exact: true }).click();
  await expect(panel(page)).toBeVisible();
};
/** What the list shows somebody with the same filters. */
const listed = async (page: Page, project: string, query: string) => {
  const { items } = (await (await page.request.get(`${api}/projects/${project}/work-items?limit=100&${query}`)).json()) as { items: { code: string }[] };
  return items.map((item) => item.code);
};

// E11-REQ-01, E11-REQ-03, E11-REQ-04, E11-REQ-05, E11-REQ-06, E11-REQ-07
test("a view that is saved and shared shows everyone what they may see", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  await send(page, "post", "/projects", { name: "Field guide", identifier: "FLD" });
  const people = await ids(page, "/projects/FLD/people", "name", "user_id");
  const guests = await ids(page, "/members?role=guest", "email", "user_id");
  await send(page, "put", `/projects/FLD/members/${guests[ben]!}`);
  const { today } = (await (await page.request.get(`${api}/projects/FLD/cycles`)).json()) as { today: string };
  for (const [title, due, person] of [
    ["Name the birds", 0, "Rafi Pratama"],
    ["Draw a map", 0, "Priya Nair"],
    ["Print it", 40, "Rafi Pratama"],
    ["Find a printer", undefined, undefined],
  ] as const) {
    await send(page, "post", "/projects/FLD/work-items", { title, priority: "none", ...(due !== undefined && { due_date: day(today, due) }), ...(person && { assignee_id: people[person] }) });
  }

  await page.goto("/acme-corp/projects/FLD");
  await page.getByRole("navigation", { name: "Acme Corp" }).getByRole("link", { name: "Views" }).click();
  await expect(page).toHaveURL("/acme-corp/projects/FLD/views/all-work");
  await expect.poll(() => codes(page)).toEqual(["FLD-1", "FLD-2", "FLD-3", "FLD-4"]);
  await expect(page.getByText("Unsaved changes")).toHaveCount(0);

  await openPanel(page, "Filter");
  await panel(page).getByRole("button", { name: "Due date" }).click();
  await panel(page).getByRole("checkbox", { name: "This week" }).click();
  await expect.poll(() => codes(page)).toEqual(["FLD-1", "FLD-2"]);
  await page.keyboard.press("Escape");
  await expect(page.getByText("Unsaved changes")).toBeVisible();
  // It survives a reload, and the way to a work item and back.
  await page.reload();
  await expect.poll(() => codes(page)).toEqual(["FLD-1", "FLD-2"]);
  await page.getByRole("link", { name: "FLD-1", exact: true }).click();
  await expect(page.getByText("1 of 2")).toBeVisible();
  await page.getByRole("main").getByRole("link", { name: "Views" }).click();
  await expect(page.getByText("Unsaved changes")).toBeVisible();

  await page.getByRole("button", { name: "Save view" }).click();
  const dialog = page.getByRole("dialog", { name: "Save view" });
  await expect(dialog.getByLabel("Name")).toBeFocused();
  await page.keyboard.type("Due this week");
  await dialog.getByRole("radio", { name: /Everyone who can see Field guide/ }).check();
  await dialog.getByRole("button", { name: "Save view" }).click();
  await expect(tabs(page).getByRole("link", { name: "Due this week (shared)" })).toHaveAttribute("aria-current", "page");
  await expect(page).toHaveURL(/\/views\/[\da-f-]{36}$/);
  await expect(page.getByText("Unsaved changes")).toHaveCount(0);
  const url = page.url();
  const query = "due=this_week";
  expect(await codes(page)).toEqual(await listed(page, "FLD", query));

  const guest = await secondBrowser(page, baseURL!);
  await signIn(guest, ben);
  await guest.goto(url);
  await expect.poll(() => codes(guest)).toEqual(["FLD-1", "FLD-2"]);
  expect(await codes(guest)).toEqual(await listed(guest, "FLD", query));
  await expect(guest.getByRole("button", { name: "Actions for Due this week" })).toHaveCount(0);
  const admin = await secondBrowser(page, baseURL!);
  await signIn(admin, priya);
  await admin.goto(url);
  await expect.poll(() => codes(admin)).toEqual(["FLD-1", "FLD-2"]);
  expect(await codes(admin)).toEqual(await listed(admin, "FLD", query));

  // "Me" is whoever looks.
  const mine = await send(page, "post", "/projects/FLD/views", { name: "Mine", visibility: "shared", settings: { format: 1, assignee: ["me"], columns: ["status", "due_date"] } });
  for (const [browser, expected] of [
    [page, ["FLD-1", "FLD-3"]],
    [admin, ["FLD-2"]],
    [guest, []],
  ] as const) {
    await browser.goto(`/acme-corp/projects/FLD/views/${mine.id}`);
    await expect(browser.getByText(`${expected.length} item${expected.length === 1 ? "" : "s"}`, { exact: true })).toBeVisible();
    expect(await codes(browser)).toEqual(expected);
    expect(await listed(browser, "FLD", "assignee=me")).toEqual(expected);
  }

  // A guest may keep a view, but only for themselves.
  await guest.getByRole("button", { name: "Title", exact: true }).click();
  await guest.getByRole("button", { name: "Save as new view" }).click();
  await expect(guest.getByRole("radio")).toHaveCount(0);
  await guest.keyboard.type("Of Ben");
  await guest.keyboard.press("Enter");
  await expect(tabs(guest).getByRole("link", { name: "Of Ben (personal)" })).toBeVisible();
  await page.goto(guest.url());
  await expect(heading(page, "This page wandered off")).toBeVisible();

  // Two people change the same view. The second one keeps what they have changed.
  for (const browser of [page, admin]) {
    await browser.goto(url);
    await expect.poll(() => codes(browser)).toHaveLength(2);
  }
  await admin.getByRole("button", { name: "Title", exact: true }).click();
  await expect(admin.getByText("Unsaved changes")).toBeVisible();
  await page.getByRole("button", { name: "Priority", exact: true }).click();
  await page.getByRole("button", { name: "Save view" }).click();
  await expect(page.getByText("Unsaved changes")).toHaveCount(0);
  const banner = admin.getByRole("alert").filter({ hasText: "Rafi Pratama changed this view while you were working on it. Your changes are still here." });
  await expect(banner).toBeVisible();
  await expect.poll(() => codes(admin)).toEqual(["FLD-2", "FLD-1"]);
  await admin.getByRole("button", { name: "Load latest" }).click();
  await expect(banner).toHaveCount(0);
  await expect(admin.getByRole("columnheader", { name: "Priority" })).toHaveAttribute("aria-sort", "descending");
  await Promise.all([guest, admin].map((other) => other.context().close()));
});

const board = [
  ["Fix avatar stack overflow in workload strip", "Working on", "urgent", "Design", 2, -1],
  ["Loading state guidelines", "Working on", "high", "Design", 5, 0],
  ["Export work items to PDF", "Not started", "medium", "Customer", 3, 2],
  ["Onboarding empty state", "Working on", "medium", "Design", 2, 2],
  ["Bulk edit due dates", "Not started", "high", "Frontend", 5, 3],
  ["Slack integration settings page", "Working on", "low", "Backend", 3, 6],
  ["Keyboard shortcuts cheat sheet", "Not started", "low", "Docs", 1, 8],
  ["SSO with Okta (SAML)", "Backlog", "high", "Backend", 8, 10],
  ["Dark mode contrast audit", "Backlog", "none", "Design", 2, 10],
  ["=Export work items to CSV", "Not started", "medium", "Backend", 3, 13],
  ["Recurring work items", "Backlog", "low", "Backend", 5, 16],
  ["Command palette: recent items", "Working on", "medium", "Frontend", 2, 17],
] as const;

// E11-REQ-01, E11-REQ-02, E11-REQ-09
test("the table is edited and copied with the keyboard, and looks like its design", async ({ page, context, baseURL }) => {
  test.setTimeout(180_000);
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await signIn(page, rafi);
  await send(page, "post", "/projects", { name: "Tables", identifier: "TAB" });
  const status = await ids(page, "/projects/TAB/statuses");
  const people = await ids(page, "/projects/TAB/people", "name", "user_id");
  let labels = await ids(page, "/labels?limit=100");
  for (const [name, color] of [["Design", "chart-5"], ["Customer", "chart-2"], ["Frontend", "chart-1"], ["Backend", "chart-1"], ["Docs", "chart-3"]] as const) {
    if (!labels[name]) await send(page, "post", "/labels", { name, color, group: "area", description: "" });
  }
  labels = await ids(page, "/labels?limit=100");
  const { today } = (await (await page.request.get(`${api}/projects/TAB/cycles`)).json()) as { today: string };
  for (const [title, statusName, priority, label, estimate, due] of board) {
    await send(page, "post", "/projects/TAB/work-items", { title, priority, estimate, status_id: status[statusName], label_ids: [labels[label]], due_date: day(today, due), assignee_id: people["Rafi Pratama"] });
  }

  await page.goto("/acme-corp/projects/TAB/views/my-open");
  await expect.poll(() => codes(page)).toHaveLength(12);
  await expect(page.getByText("Σ Est. 41 pts", { exact: true })).toBeVisible();

  // One stop for the Tab key, and then the arrow keys.
  await page.getByRole("button", { name: "Columns", exact: true }).focus();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "ID", exact: true })).toBeFocused();
  for (const key of ["ArrowDown", "ArrowDown", "ArrowDown", "ArrowDown", "ArrowRight", "ArrowRight"]) await page.keyboard.press(key);
  await expect(cell(page, "TAB-4", "status")).toBeFocused();
  await page.getByRole("checkbox", { name: "Select TAB-3" }).check();
  await cell(page, "TAB-4", "status").dblclick();
  await expect(page.getByRole("textbox", { name: "Change status…" })).toBeFocused();
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
    await page.screenshot({ path: `test-results/screens/views-edit-${width}-light.png` });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.keyboard.press("Escape");
  await expect(cell(page, "TAB-4", "status")).toBeFocused();
  await capture(page, "views-spreadsheet");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("textbox", { name: "Change status…" })).toBeFocused();
  await page.keyboard.press("2");
  await expect(cell(page, "TAB-4", "status")).toHaveText("Not started");
  await expect(cell(page, "TAB-4", "status")).toBeFocused();
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.type("Onboarding");
  await page.keyboard.press("Enter");
  await expect(cell(page, "TAB-4", "title")).toHaveText("Onboarding");
  for (const key of ["End", "ArrowLeft"]) await page.keyboard.press(key);
  await page.keyboard.type("13");
  await page.keyboard.press("Enter");
  await expect(page.getByText("Σ Est. 52 pts", { exact: true })).toBeVisible();

  // The row leaves the view, and the focus goes to the one that takes its place.
  await cell(page, "TAB-5", "status").focus();
  await page.keyboard.type("compl");
  await page.keyboard.press("Enter");
  await expect.poll(() => codes(page)).toHaveLength(11);
  await expect(cell(page, "TAB-6", "status")).toBeFocused();

  // Somebody else changes a title while it is being changed here.
  const { items } = (await (await page.request.get(`${api}/projects/TAB/work-items?title=palette`)).json()) as { items: Saved[] };
  await cell(page, "TAB-12", "title").dblclick();
  const admin = await secondBrowser(page, baseURL!);
  await signIn(admin, priya);
  await send(admin, "patch", `/work-items/${items[0]!.id}`, { version: items[0]!.version, title: "Theirs" });
  await page.keyboard.type("Mine");
  await page.keyboard.press("Enter");
  await expect(page.getByText("TAB-12 was changed by someone else")).toBeVisible();
  await expect(cell(page, "TAB-12", "title")).toHaveText("Theirs");

  await page.getByRole("checkbox", { name: "Select TAB-10" }).check();
  await expect(page.getByText("11 items · 2 selected")).toBeVisible();
  await page.keyboard.press("ControlOrMeta+c");
  await expect(page.getByText("2 rows copied")).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
    [
      ["ID", "Title", "Status", "Priority", "Assignee", "Labels", "Estimate", "Due date"],
      ["TAB-3", "Export work items to PDF", "Not started", "Medium", "Rafi Pratama", "Customer", "3", day(today, 2)],
      ["TAB-10", "'=Export work items to CSV", "Not started", "Medium", "Rafi Pratama", "Backend", "3", day(today, 13)],
    ]
      .map((row) => row.join("\t"))
      .join("\n"),
  );
  await page.reload();

  // Columns, also with the keyboard.
  await openPanel(page, "Columns");
  await page.screenshot({ path: "test-results/screens/views-columns-menu-1440-light.png" });
  await panel(page).getByRole("checkbox", { name: "Cycle" }).click();
  await panel(page).getByRole("button", { name: "Move Cycle" }).focus();
  for (let n = 0; n < 6; n++) await page.keyboard.press("ArrowUp");
  await expect(panel(page).getByRole("button", { name: "Move Cycle" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect.poll(() => grid(page).getByRole("columnheader").allTextContents()).toEqual(["Select all", "ID", "Title", "Cycle", "Status", "Priority", "Assignee", "Labels", "Est.", "Due"]);
  await page.getByRole("button", { name: "Save view" }).click();
  await page.getByRole("dialog").getByLabel("Name").fill("With cycles");
  await capture(page, "views-save-modal");
  await page.keyboard.press("Enter");
  await expect(tabs(page).getByRole("link", { name: "With cycles (personal)" })).toHaveAttribute("aria-current", "page");
  await openPanel(page, "Actions for With cycles");
  await page.screenshot({ path: "test-results/screens/views-view-menu-1440-light.png" });
  await panel(page).getByRole("button", { name: "Share with the project" }).click();
  await expect(page.getByText("View shared")).toBeVisible();
  await expect(tabs(page).getByRole("link", { name: "With cycles (shared)" })).toBeVisible();

  // Someone else saves it first.
  await page.getByRole("button", { name: "Title", exact: true }).click();
  await expect(page.getByText("Unsaved changes")).toBeVisible();
  await admin.goto(page.url().split("?")[0]!);
  await admin.getByRole("button", { name: "Due", exact: true }).click();
  await admin.getByRole("button", { name: "Save view" }).click();
  await expect(page.getByText("Priya Nair changed this view while you were working on it.")).toBeVisible();
  await capture(page, "views-conflict");
  await admin.context().close();
  await page.getByRole("button", { name: "Load latest" }).click();

  // Grouped, and with a filter by something that is gone.
  await openPanel(page, "Group: None");
  await panel(page).getByRole("button", { name: "Status" }).click();
  await expect(page.getByRole("button", { name: /^Backlog/, expanded: true })).toBeVisible();
  await expect.poll(() => codes(page)).toHaveLength(11);
  await capture(page, "views-grouped");
  const added = await send(page, "post", "/projects/TAB/statuses", { name: "In review", category: "in_progress", color: "chart-5" });
  const lost = await send(page, "post", "/projects/TAB/views", {
    name: "Reviews",
    visibility: "shared",
    settings: { format: 1, status: [added.id], assignee: ["0198c0de-0000-7000-8000-000000000000"], columns: ["status", "priority", "assignee", "labels", "estimate", "due_date"] },
  });
  expect((await page.request.delete(`${api}/projects/TAB/statuses/${added.id}?replacement=${status["Backlog"]}`)).ok()).toBe(true);
  await page.goto(`/acme-corp/projects/TAB/views/${lost.id}`);
  await expect(heading(page, "A filter of this view no longer exists")).toBeVisible();
  await expect(page.getByText("Unavailable person")).toBeVisible();
  await capture(page, "views-missing-filter");
  await page.getByRole("button", { name: "Remove the filter", exact: true }).click();
  await expect(heading(page, "A filter of this view finds nobody")).toBeVisible();
  await page.getByRole("button", { name: "Remove the filter", exact: true }).click();
  await expect.poll(() => codes(page)).toHaveLength(12);
});
