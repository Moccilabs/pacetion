import { expect, type Page, test } from "@playwright/test";
import { capture, heading, runInOrder, secondBrowser, signIn, sql } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const priya = "priya@company.com";
const api = "/api/v1/workspaces/acme-corp";

const post = async <T = { id: string; version: number }>(page: Page, path: string, data: object) => {
  const answer = await page.request.post(api + path, { data });
  expect(answer.status(), await answer.text()).toBe(201);
  return (await answer.json()) as T;
};
const patch = async (page: Page, path: string, data: object) => {
  const answer = await page.request.patch(api + path, { data });
  expect(answer.status(), await answer.text()).toBe(200);
};
/** The items of a list by their name. */
const ids = async (page: Page, path: string, name = "name", id = "id") => {
  const { items } = (await (await page.request.get(api + path)).json()) as { items: Record<string, string>[] };
  return Object.fromEntries(items.map((item) => [item[name], item[id]!]));
};
const choose = async (page: Page, field: string | RegExp, choice: string) => {
  await page.getByRole("button", { name: field, exact: true }).click();
  await page.locator("section:popover-open").getByRole("button", { name: choice, exact: true }).click();
};
const codes = (page: Page) => page.getByRole("table", { name: "Work items" }).locator("td.font-mono").allTextContents();
const card = (page: Page, name: string) => page.getByRole("article", { name });
/** The four numbers of a cycle. */
const numbers = async (page: Page, name: string) => (await card(page, name).getByRole("definition").allInnerTexts()).map((text) => text.replace(/\s+/g, " "));
/** What the burndown says in words: what remained on each day that is not in the future. */
const remaining = async (page: Page, name: string) => (await card(page, name).locator("figure tbody tr td:nth-child(2)").allTextContents()).filter((text) => /^\d+$/.test(text)).map(Number);
const row = (page: Page, name: string) => page.getByRole("listitem").filter({ has: page.getByRole("button", { name: `Actions for ${name}`, exact: true }) });
const day = (today: string, days: number) => new Date(Date.parse(today) + days * 86_400_000).toISOString().slice(0, 10);

// E06-REQ-01, E06-REQ-04, E06-REQ-05, E06-REQ-06
test("a team plans a cycle, chooses its work items in the list, and sees how far it is", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  await post(page, "/projects", { name: "Handbook", identifier: "HND" });
  for (const title of ["Write the outline", "Collect questions", "Draft the first chapter", "Choose a cover", "Ask for feedback"]) {
    await post(page, "/projects/HND/work-items", { title, priority: "none" });
  }
  await page.goto("/acme-corp/projects/HND");
  await page.getByRole("navigation", { name: "Project", exact: true }).getByRole("link", { name: "Cycles" }).click();
  await expect(heading(page, "Plan your first cycle")).toBeVisible();
  await capture(page, "cycles-empty");
  await page.getByRole("button", { name: "New cycle" }).last().click();
  const dialog = page.getByRole("dialog", { name: "New cycle" });
  await expect(dialog.getByLabel("Name")).toBeFocused();
  await page.keyboard.type("Sprint 1");
  await dialog.getByRole("button", { name: "Create cycle" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(card(page, "Sprint 1").getByText("No work items in this cycle yet")).toBeVisible();
  await expect(card(page, "Sprint 1")).toContainText("13 days left");
  await capture(page, "cycles-without-items");

  await card(page, "Sprint 1").getByRole("link", { name: "Choose work items" }).click();
  await expect.poll(async () => (await codes(page)).length).toBe(5);
  await page.getByRole("checkbox", { name: "Select all" }).check();
  await choose(page, "Cycle of the selected work items", "Sprint 1");
  // The list only has those without a cycle.
  await expect(page.getByText("No work item matches these filters.")).toBeVisible();

  const sidebar = page.getByRole("navigation", { name: "Acme Corp" });
  await sidebar.getByRole("link", { name: "Cycles" }).click();
  await expect.poll(() => numbers(page, "Sprint 1")).toEqual(["5 items", "0 0%", "0 0%", "5 100%"]);
  expect(await remaining(page, "Sprint 1")).toEqual([5]);

  await card(page, "Sprint 1").getByRole("link", { name: "View work items" }).click();
  await expect(page.getByRole("button", { name: "Filter by cycle: 1 chosen" })).toBeVisible();
  await expect.poll(async () => (await codes(page)).toSorted()).toEqual(["HND-1", "HND-2", "HND-3", "HND-4", "HND-5"]);
  for (const code of ["HND-1", "HND-2"]) {
    await choose(page, `Status of ${code}: Backlog`, "Completed");
    await expect(page.getByRole("button", { name: `Status of ${code}: Completed` })).toBeVisible();
  }
  await sidebar.getByRole("link", { name: "Cycles" }).click();
  await expect.poll(() => numbers(page, "Sprint 1")).toEqual(["5 items", "2 40%", "0 0%", "3 60%"]);
  expect(await remaining(page, "Sprint 1")).toEqual([3]);

  // The page follows what others do.
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, priya);
  await other.goto("/acme-corp/projects/HND/work-items?group=cycle");
  await choose(other, "Status of HND-3: Backlog", "Working on");
  await choose(other, "Status of HND-2: Completed", "Backlog");
  await expect.poll(() => numbers(page, "Sprint 1")).toEqual(["5 items", "1 20%", "1 20%", "3 60%"]);
  expect(await remaining(page, "Sprint 1")).toEqual([4]);
  await other.context().close();
});

// E06-REQ-02, E06-REQ-03, E06-REQ-05, E06-REQ-06, E06-REQ-07
test("the page of the cycles looks like its design", async ({ page }) => {
  test.setTimeout(180_000);
  await signIn(page, rafi);
  const project = await post(page, "/projects", { name: "Storefront", identifier: "STO" });
  const status = await ids(page, "/projects/STO/statuses");
  const people = await ids(page, "/projects/STO/people", "name", "user_id");
  const { today } = (await (await page.request.get(`${api}/projects/STO/cycles`)).json()) as { today: string };
  const cycle: Record<string, string> = {};
  for (const [name, first, last] of [
    ["Sprint 11", -49, -36],
    ["Sprint 12", -35, -22],
    ["Sprint 13", -21, -8],
    ["Sprint 14", -7, 6],
    ["Sprint 15", 7, 20],
    ["Sprint 16", 21, 34],
  ] as const) {
    cycle[name] = (await post(page, "/projects/STO/cycles", { name, starts_on: day(today, first), ends_on: day(today, last), lead_id: people["Rafi Pratama"] })).id;
  }
  /** Makes everything that has happened in the project since the last time happen some days earlier. */
  let since = "-infinity";
  const passDays = (days: number) => {
    sql(`UPDATE events SET created_at = created_at - interval '${days} days' WHERE project_id = '${project.id}' AND created_at > '${since}'`);
    since = sql("SELECT clock_timestamp()").trim();
  };
  let number = 0;
  const add = (sprint: string, statusName: string, assignee?: string) =>
    post(page, "/projects/STO/work-items", {
      title: `Task ${++number}`,
      priority: "none",
      status_id: status[statusName],
      cycle_id: cycle[sprint],
      ...(assignee && { assignee_id: people[assignee] }),
    });
  for (const [sprint, done, open] of [
    ["Sprint 11", 4, 0],
    ["Sprint 12", 5, 1],
    ["Sprint 13", 11, 1],
  ] as const) {
    for (let n = 0; n < done; n++) await add(sprint, "Completed", n % 2 ? "Rafi Pratama" : "Priya Nair");
    for (let n = 0; n < open; n++) await add(sprint, "Not started", "Rafi Pratama");
  }
  const late = await add("Sprint 13", "Working on", "Priya Nair");
  for (let n = 0; n < 5; n++) await add("Sprint 15", "Not started", n % 2 ? "Rafi Pratama" : "Priya Nair");
  await add("Sprint 16", "Backlog", "Priya Nair");
  passDays(12);
  const items: Awaited<ReturnType<typeof add>>[] = [];
  for (let n = 0; n < 20; n++) items.push(await add("Sprint 14", n < 5 || n > 11 ? "Not started" : "Working on", n < 9 ? "Priya Nair" : n < 17 ? "Rafi Pratama" : undefined));
  await patch(page, `/work-items/${late.id}`, { version: late.version, cycle_id: cycle["Sprint 14"] });
  passDays(7);
  for (let n = 0; n < 3; n++) await add("Sprint 14", "Not started", "Rafi Pratama");
  passDays(6);
  let next = 0;
  for (const [daysAgo, amount] of [
    [5, 1],
    [4, 2],
    [3, 1],
    [2, 2],
    [1, 2],
    [0, 3],
  ] as const) {
    for (let n = 0; n < amount; n++) {
      const item = items[next++]!;
      await patch(page, `/work-items/${item.id}`, { version: item.version, status_id: status.Completed });
    }
    passDays(daysAgo);
  }
  for (const name of ["Sprint 11", "Sprint 12", "Sprint 13"]) {
    const answer = await page.request.post(`${api}/projects/STO/cycles/${cycle[name]}/complete`, { data: { version: 1, leftovers: { to: "none" } } });
    expect(answer.status(), await answer.text()).toBe(200);
  }
  sql(`UPDATE cycles SET completed_at = (ends_on + 1)::timestamptz WHERE project_id = '${project.id}' AND name IN ('Sprint 11', 'Sprint 12', 'Sprint 13')`);

  await page.goto("/acme-corp/projects/STO/cycles");
  await expect.poll(() => numbers(page, "Sprint 14")).toEqual(["24 items", "11 45%", "2 9%", "11 46%"]);
  expect(await remaining(page, "Sprint 14")).toEqual([21, 24, 23, 21, 20, 18, 16, 13]);
  const changes = card(page, "Sprint 14").getByRole("region", { name: "Scope changes" });
  await expect(changes.getByRole("link")).toHaveText(["3 items added after start", "1 item carried over from Sprint 13"]);
  await expect(card(page, "Sprint 14")).toContainText("6 days left");
  await expect(row(page, "Sprint 15")).toContainText("5 items planned");
  await expect(row(page, "Sprint 13")).toContainText("91%");
  await expect(page.getByRole("tab")).toHaveText(["All6", "Active1", "Upcoming2", "Completed3"]);
  await capture(page, "cycles", 1261);
  await page.setViewportSize({ width: 390, height: 1870 });
  await page.screenshot({ path: "test-results/screens/cycles-390-long.png" });
  await page.setViewportSize({ width: 1440, height: 900 });

  await changes.getByRole("link", { name: /carried over/ }).click();
  await expect(page.getByText("Carried over from Sprint 13", { exact: true })).toBeVisible();
  await expect.poll(() => codes(page)).toEqual(["STO-23"]);
  await capture(page, "work-items-carried-over");
  await page.goBack();

  await page.getByRole("searchbox", { name: "Search cycles" }).fill("sprint 16");
  await expect(card(page, "Sprint 14")).toHaveCount(0);
  await row(page, "Sprint 16").getByRole("button", { name: "Sprint 16", exact: true }).click();
  // No day has passed, so there is only the ideal line.
  await expect(row(page, "Sprint 16").getByRole("figure", { name: "Burndown" })).toBeVisible();
  await expect(row(page, "Sprint 16").locator("figure tbody tr").first()).toContainText("Not yet known1");
  await capture(page, "cycles-upcoming-open");
  await page.getByRole("searchbox", { name: "Search cycles" }).fill("");
  await expect(card(page, "Sprint 14")).toBeVisible();

  await row(page, "Sprint 15").getByRole("button", { name: "Actions for Sprint 15" }).click();
  await page.screenshot({ path: "test-results/screens/cycles-row-menu-1440-light.png" });
  await page.locator("[popover]:popover-open").getByRole("button", { name: "Edit" }).click();
  const edit = page.getByRole("dialog", { name: "Edit cycle" });
  await edit.getByLabel("Starts").fill(day(today, 6));
  await edit.getByRole("button", { name: "Save changes" }).click();
  await expect(edit.getByRole("alert")).toContainText("These days overlap with Sprint 14");
  await edit.getByLabel("Starts").fill(day(today, 8));
  await edit.getByLabel("Name").fill("Sprint 15b");
  await edit.getByRole("button", { name: "Save changes" }).click();
  await expect(row(page, "Sprint 15b")).toBeVisible();

  await page.getByRole("button", { name: "New cycle" }).click();
  const dialog = page.getByRole("dialog", { name: "New cycle" });
  await expect(dialog.getByLabel("Starts")).toHaveValue(day(today, 35));
  await dialog.getByLabel("Name").fill("Sprint 17");
  await capture(page, "cycles-new");
  await dialog.getByRole("button", { name: "Cancel" }).click();

  // Past its end, and nobody has completed it.
  sql(`UPDATE cycles SET starts_on = starts_on - 8, ends_on = ends_on - 8 WHERE project_id = '${project.id}' AND name = 'Sprint 14'`);
  await page.reload();
  await expect(card(page, "Sprint 14")).toContainText("Ended 2 days ago");
  await expect(card(page, "Sprint 14").getByText("Today")).toHaveCount(0);
  await capture(page, "cycles-ended", 1261);
});

// E06-REQ-08, E06-REQ-09, E06-REQ-10
test("a cycle is completed, what is left goes on in the next one, and its numbers stay", async ({ page, baseURL }) => {
  test.setTimeout(120_000);
  await signIn(page, rafi);
  const project = await post(page, "/projects", { name: "Campaign", identifier: "CAM" });
  const status = await ids(page, "/projects/CAM/statuses");
  const people = await ids(page, "/projects/CAM/people", "name", "user_id");
  const { today } = (await (await page.request.get(`${api}/projects/CAM/cycles`)).json()) as { today: string };
  const plan = (name: string, first: number, last: number) =>
    post(page, "/projects/CAM/cycles", { name, starts_on: day(today, first), ends_on: day(today, last), lead_id: people["Rafi Pratama"] });
  const cycle = await plan("Sprint 1", -12, 1);
  const next = await plan("Sprint 2", 2, 15);
  const items: { id: string; version: number }[] = [];
  for (let n = 0; n < 15; n++) {
    const assignee = people[n % 3 ? "Priya Nair" : "Rafi Pratama"];
    items.push(await post(page, "/projects/CAM/work-items", { title: `Step ${n + 1}`, priority: "none", status_id: status["Not started"], cycle_id: cycle.id, assignee_id: assignee }));
  }
  /** Everything up to now happened some days earlier. */
  const passDays = (days: number) => sql(`UPDATE events SET created_at = created_at - interval '${days} days' WHERE project_id = '${project.id}'`);
  passDays(2);
  for (let n = 0; n < 11; n++) {
    await patch(page, `/work-items/${items[n]!.id}`, { version: items[n]!.version, status_id: status.Completed });
    passDays(1);
  }
  await patch(page, `/work-items/${items[11]!.id}`, { version: items[11]!.version, status_id: status.Completed });
  await patch(page, `/work-items/${items[12]!.id}`, { version: items[12]!.version, status_id: status["Working on"] });

  await page.goto("/acme-corp/projects/CAM/cycles");
  const before = ["15 items", "12 80%", "1 7%", "2 13%"];
  await expect.poll(() => numbers(page, "Sprint 1")).toEqual(before);
  const days = await remaining(page, "Sprint 1");

  // Someone else is about to do the same.
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, priya);
  await other.goto("/acme-corp/projects/CAM/cycles");
  const dialog = (at: Page) => at.getByRole("dialog", { name: "Complete Sprint 1?" });
  for (const at of [other, page]) {
    await card(at, "Sprint 1").getByRole("button", { name: "Complete cycle" }).click();
    await expect(dialog(at)).toContainText("12 of 15 work items are done. Choose where the other 3 go.");
  }
  await expect(dialog(page).getByRole("radio", { name: /Move to Sprint 2/ })).toBeChecked();
  await expect(dialog(page).getByRole("radio", { name: /Move to Sprint 2/ })).toBeFocused();
  await capture(page, "cycles-complete");
  await dialog(page).getByRole("radio", { name: /Move to a new cycle/ }).check();
  await expect(dialog(page).getByLabel("Name", { exact: true })).toHaveValue("Sprint 3");
  await expect(dialog(page).getByLabel("Starts", { exact: true })).toHaveValue(day(today, 16));
  await expect(dialog(page).getByLabel("Ends", { exact: true })).toHaveValue(day(today, 29));
  await capture(page, "cycles-complete-new");
  await dialog(page).getByRole("radio", { name: /Move to Sprint 2/ }).check();
  await dialog(page).getByRole("button", { name: "Complete cycle" }).click();
  await expect(page.getByText("3 work items moved to Sprint 2.")).toBeVisible();
  await expect(card(page, "Sprint 1")).toHaveCount(0);
  await expect(row(page, "Sprint 1")).toContainText("12 / 15 items");
  await expect(row(page, "Sprint 2")).toContainText("3 items planned");
  await expect(other.getByRole("dialog", { name: "Sprint 1 is completed" })).toContainText("Rafi Pratama has already completed this cycle.");
  await other.context().close();

  // What happens later changes nothing in it.
  for (const n of [12, 13]) await patch(page, `/work-items/${items[n]!.id}`, { version: items[n]!.version + (n === 12 ? 2 : 1), status_id: status.Completed });
  await patch(page, `/work-items/${items[0]!.id}`, { version: items[0]!.version + 1, status_id: status.Backlog });
  await patch(page, `/projects/CAM/cycles/${next.id}`, { version: next.version, name: "Sprint two" });
  await row(page, "Sprint 1").getByRole("link", { name: "Sprint 1", exact: true }).click();
  await expect(heading(page, "Sprint 1").first()).toBeVisible();
  await expect(card(page, "Sprint 1")).toContainText("by Rafi Pratama");
  await expect(card(page, "Sprint 1").getByRole("region", { name: "Scope changes" })).toContainText("3 items went to Sprint 2");
  expect(await numbers(page, "Sprint 1")).toEqual(before);
  expect(await remaining(page, "Sprint 1")).toEqual(days);
  await capture(page, "cycles-completed");

  await page.goto("/acme-corp/projects/CAM/work-items?group=cycle");
  await expect(page.getByRole("rowheader").filter({ hasText: "Sprint two" })).toHaveText("Sprint two3");
  await page.getByRole("link", { name: "Step 14" }).click();
  await expect(page.getByText(/completed Sprint 1 and moved this to Sprint 2/)).toBeVisible();
  await capture(page, "work-item-left-over");
});

// E06-REQ-01, E06-REQ-04
test("deleting a cycle keeps its work items", async ({ page }) => {
  await signIn(page, priya);
  await page.goto("/acme-corp/projects/HND/cycles");
  await page.getByRole("button", { name: "Actions for Sprint 1" }).click();
  await page.locator("[popover]:popover-open").getByRole("button", { name: "Delete" }).click();
  const dialog = page.getByRole("dialog", { name: "Delete Sprint 1?" });
  await expect(dialog).toContainText("Its 5 work items stay in the project, without a cycle.");
  await dialog.getByRole("button", { name: "Delete cycle" }).click();
  await expect(heading(page, "Plan your first cycle")).toBeVisible();
  await page.goto("/acme-corp/projects/HND/work-items?group=cycle");
  await expect(page.getByRole("rowheader")).toHaveText(["No cycle5"]);
  await page.getByRole("link", { name: "Write the outline" }).click();
  await expect(page.getByRole("button", { name: "Cycle: none" })).toBeVisible();
  await expect(page.getByText(/added this to Sprint 1/)).toBeVisible();
  await capture(page, "work-item-cycle");
});
