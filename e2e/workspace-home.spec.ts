import { expect, type Locator, type Page, test } from "@playwright/test";
import { capture, heading, password, runInOrder, secondBrowser, signIn, sql } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const jon = "jon@skylark.example";
const api = "/api/v1/workspaces/skylark";

const send = async <T>(page: Page, method: "post" | "patch" | "put", path: string, data: object) => {
  const answer = await page.request[method](path, { data });
  expect(answer.ok(), await answer.text()).toBe(true);
  return (answer.status() === 204 ? undefined : await answer.json()) as T;
};
const read = async <T>(page: Page, path: string) => {
  const answer = await page.request.get(api + path);
  expect(answer.ok(), await answer.text()).toBe(true);
  return (await answer.json()) as T;
};
const idsOf = async (page: Page, path: string) => {
  const { items } = await read<{ items: { id: string; name: string }[] }>(page, path);
  return Object.fromEntries(items.map(({ id, name }) => [name, id]));
};
type Item = { id: string; version: number };

const main = (page: Page) => page.getByRole("main");
const region = (page: Page, name: string) => main(page).getByRole("region", { name, exact: true });
const yourWork = (page: Page) => page.getByRole("navigation", { name: "Skylark" }).getByRole("link", { name: /^Your work/ });
/** The codes in the list that is open. */
const codes = async (page: Page) => (await main(page).getByRole("table").getByRole("link").evaluateAll((links) => links.map((link) => link.getAttribute("href")!.split("/").at(-1)!))).toSorted();
const cards = ["Work items created", "Work items assigned", "Work items subscribed"];

/** E07-REQ-02: opens the list behind every number of the home page and counts the rows. Returns the numbers. */
async function compareNumbers(page: Page, search = "") {
  const seen: Record<string, number> = {};
  const compare = async (name: string, find: (page: Page) => ReturnType<Page["getByRole"]>) => {
    await page.goto(`/skylark${search}`);
    const link = find(page);
    await expect(link).toHaveAccessibleName(/\d/);
    const number = Number(/\d+/.exec((await link.getAttribute("aria-label")) ?? (await link.innerText()))![0]);
    await link.click();
    await expect(page).toHaveURL(/\/skylark\/your-work/);
    await expect(main(page).getByRole("table").or(heading(page, "No work item matches these filters"))).toBeVisible();
    await expect.poll(async () => (await codes(page)).length, { message: name }).toBe(number);
    // What the URL says stays the same after a reload.
    await page.reload();
    await expect.poll(async () => (await codes(page)).length, { message: `${name} after a reload` }).toBe(number);
    seen[name] = number;
  };
  for (const card of cards) {
    await compare(card, (at) => region(at, card).getByRole("link").first());
    await compare(`${card}, compared`, (at) => region(at, card).getByRole("link").nth(1));
  }
  for (const part of ["Not started", "In progress", "Completed"]) await compare(part, (at) => region(at, "Workload").getByRole("link", { name: new RegExp(`^${part}: `) }));
  await compare("open items", (at) => region(at, "Workload").getByRole("link", { name: /open items?$/ }));
  return seen;
}

/** E07-REQ-05: the people of a project and the work items that they have in its own list. */
async function compareTeam(page: Page, project: string, ids: Record<string, string>) {
  await page.goto(`/skylark?within=all_time&team=${project}`);
  await expect(region(page, "Team performance").getByRole("listitem").first()).toBeVisible();
  const said = await region(page, "Team performance").getByRole("listitem").locator(".sr-only").allTextContents();
  for (const line of said) {
    const [, name, completed, assigned] = /^(.+): (\d+) of (\d+) completed/.exec(line)!;
    const count = async (more: string) =>
      (await read<{ groups: { count: number }[] }>(page, `/projects/${project}/work-item-groups?group_by=status&assignee=${ids[name!]}${more}`)).groups.reduce((sum, { count: n }) => sum + n, 0);
    const all = await count("");
    expect([all - (await count("&completed=false")), all], line).toEqual([Number(completed), Number(assigned)]);
  }
  return said;
}

test("somebody new gets useful next steps", async ({ page }) => {
  await signIn(page, rafi);
  await send(page, "post", "/api/v1/workspaces", { name: "Skylark", slug: "skylark" });
  await page.goto("/skylark");
  await expect(heading(page, "Welcome to Skylark")).toBeVisible();
  await expect(main(page).getByRole("button", { name: "Create your first project" })).toBeVisible();
  await capture(page, "home-new");
  await page.goto("/skylark/your-work");
  await expect(heading(page, "Nothing is assigned to you")).toBeVisible();
  await capture(page, "your-work-empty");
  await main(page).getByRole("link", { name: "Browse projects" }).click();
  await expect(page).toHaveURL(/\/skylark\/projects$/);
});

test("every number agrees with its list, for two people who see different projects", async ({ page, baseURL }) => {
  test.setTimeout(420_000);
  await signIn(page, rafi);
  const { url } = await send<{ url: string }>(page, "put", `${api}/join-link`, {});
  const join = async (name: string, email: string) => {
    const other = await secondBrowser(page, baseURL!);
    await send(other, "post", "/api/v1/auth/register", { token: url.split("/").at(-1), name, email, password });
    const { id } = (await (await other.request.get("/api/v1/me")).json()) as { id: string };
    return { page: other, id };
  };
  const me = (await (await page.request.get("/api/v1/me")).json()) as { id: string; timezone: string };
  const people = {
    rafi: { page, id: me.id },
    jon: await join("Jon Dimas", jon),
    maya: await join("Maya Arif", "maya@skylark.example"),
    priya: await join("Priya Nair", "priya@skylark.example"),
    alex: await join("Alex Lim", "alex@skylark.example"),
  };
  await send(page, "post", `${api}/projects`, { name: "Website", identifier: "WEB" });
  await send(page, "post", `${api}/projects`, { name: "Hiring", identifier: "HIR", visibility: "private" });
  await send(page, "put", `${api}/projects/HIR/members/${people.maya.id}`, {});
  await send(page, "put", `${api}/projects/HIR/members/${people.jon.id}`, {});
  const colors = { Design: "chart-5", Frontend: "chart-1", Analytics: "chart-2", Bug: "destructive", Integrations: "chart-3", Docs: "chart-2" };
  for (const [name, color] of Object.entries(colors)) await page.request.post(`${api}/labels`, { data: { name, color, group: "area", description: "" } });
  const labels = await idsOf(page, "/labels?limit=100");
  const later = (from: string, days: number) => new Date(Date.parse(from) + days * 86_400_000).toISOString().slice(0, 10);
  const { today } = await read<{ today: string }>(page, "/projects/WEB/cycles");
  // What is overdue depends on the day where Rafi is. In the evening that is another one than in the workspace.
  const todayOfRafi = new Intl.DateTimeFormat("en-CA", { timeZone: me.timezone || "UTC" }).format(new Date());
  const day = (n: number) => later(todayOfRafi, n);
  const statuses = { WEB: await idsOf(page, "/projects/WEB/statuses"), HIR: await idsOf(page, "/projects/HIR/statuses") };
  const cycle = await send<{ id: string }>(page, "post", `${api}/projects/WEB/cycles`, { name: "Sprint 14", starts_on: later(today, -7), ends_on: later(today, 6) });

  type Who = keyof typeof people;
  const create = (project: keyof typeof statuses, title: string, by: Who, assignee: Who | undefined, status: string, more: object = {}) =>
    send<Item>(people[by].page, "post", `${api}/projects/${project}/work-items`, {
      title,
      priority: "none",
      status_id: statuses[project][status],
      ...(assignee && { assignee_id: people[assignee].id }),
      ...(project === "WEB" && { cycle_id: cycle.id }),
      ...more,
    });
  const labelled = (...names: string[]) => ({ label_ids: names.flatMap((name) => labels[name] ?? []) });
  const guidelines = await create("WEB", "Loading state guidelines", "maya", "rafi", "Working on", { priority: "high", due_date: day(-1), ...labelled("Design", "Frontend") });
  await create("WEB", "Sprint 14 capacity report", "priya", "rafi", "Working on", { priority: "medium", due_date: day(0), ...labelled("Analytics") });
  await create("WEB", "Fix avatar stack overflow in workload strip", "rafi", "rafi", "Working on", { priority: "urgent", due_date: day(0), ...labelled("Bug", "Frontend") });
  const onboarding = await create("HIR", "Onboarding empty state", "jon", "rafi", "Not started", { priority: "medium", due_date: day(1), ...labelled("Design") });
  await create("WEB", "Slack integration settings page", "jon", "rafi", "Not started", { priority: "low", due_date: day(2), ...labelled("Integrations") });
  const old = await create("WEB", "Keyboard shortcuts cheat sheet", "rafi", "rafi", "Not started", { priority: "low", due_date: day(8), ...labelled("Frontend", "Docs") });
  await create("HIR", "Export work items to CSV", "maya", "rafi", "Not started", { priority: "medium", due_date: day(13) });
  await create("HIR", "Retention objective check-in", "rafi", "rafi", "Completed", { priority: "medium" });
  const review = await create("WEB", "Hiring pipeline review", "rafi", "maya", "Working on", { priority: "high" });
  for (const [who, done, open] of [["jon", 3, 1], ["priya", 5, 1], ["maya", 0, 3], ["alex", 1, 2], ["rafi", 2, 0]] as const) {
    for (let n = 0; n < done + open; n++) await create("WEB", `Part ${n + 1} of ${who}`, who === "priya" ? "rafi" : "priya", who, n < done ? "Completed" : "Not started");
  }
  // Jon loses the access to Hiring, but what he has created there stays.
  await create("HIR", "Reference calls", "jon", "maya", "Not started");
  await page.request.delete(`${api}/projects/HIR/members/${people.jon.id}`);
  sql(`UPDATE work_items SET created_at = now() - interval '20 days', assigned_at = now() - interval '20 days' WHERE id = '${old.id}';`);
  await send(people.maya.page, "patch", `${api}/work-items/${review.id}`, { version: review.version, status_id: statuses.WEB.Completed });
  await send(people.maya.page, "post", `${api}/work-items/${onboarding.id}/comments`, { body: `<@${people.rafi.id}> can you review the copy before Friday?` });
  await send(page, "patch", `${api}/work-items/${guidelines.id}`, { version: guidelines.version, priority: "urgent" });

  const names = { "Rafi Pratama": people.rafi.id, "Jon Dimas": people.jon.id, "Maya Arif": people.maya.id, "Priya Nair": people.priya.id, "Alex Lim": people.alex.id };
  const forRafi = await compareNumbers(page);
  const ofRafi = await compareTeam(page, "WEB", names);
  expect(ofRafi).toHaveLength(5);
  const forJon = await compareNumbers(people.jon.page);
  // E07-REQ-07
  expect(forJon).not.toEqual(forRafi);
  expect(await compareTeam(people.jon.page, "WEB", names)).toEqual(ofRafi);
  expect((await people.jon.page.request.get(`${api}/home/team?project=HIR`)).status()).toBe(404);
  await people.jon.page.goto("/skylark/your-work?tab=created&completed=true");
  await expect(main(people.jon.page).getByRole("table")).toBeVisible();
  expect((await codes(people.jon.page)).filter((code) => code.startsWith("HIR"))).toEqual([]);
  expect(await region(people.jon.page, "Recent activity").getByText("HIR-").count()).toBe(0);
  // One work item is older than a week.
  const always = await compareNumbers(page, "?within=all_time");
  expect(always["Work items assigned"]).toBe(forRafi["Work items assigned"]! + 1);

  await page.goto("/skylark");
  const progress = main(page).getByRole("complementary", { name: "Your profile" }).getByRole("link", { name: /^Sprint 14 progress/ });
  const percent = /\d+%/.exec((await progress.innerText()).split("progress")[1]!)![0];
  await progress.click();
  await expect(main(page).getByText(percent, { exact: false }).first()).toBeVisible();
});

test("the home page follows what others change, and shows what they did", async ({ page, baseURL }) => {
  test.setTimeout(180_000);
  await signIn(page, rafi);
  await page.goto("/skylark");
  const assigned = region(page, "Work items assigned").getByRole("link").first();
  await expect(assigned).toHaveAccessibleName(/\d/);
  const [count, open] = [Number((await assigned.innerText()).trim()), Number(/(\d+) open/.exec((await yourWork(page).textContent())!)![1])];
  const writer = await secondBrowser(page, baseURL!);
  await signIn(writer, jon);
  const { id } = (await (await page.request.get("/api/v1/me")).json()) as { id: string };
  const statuses = await idsOf(writer, "/projects/WEB/statuses");
  await send(writer, "post", `${api}/projects/WEB/work-items`, { title: "Search is slow", priority: "none", status_id: statuses["Not started"], assignee_id: id });
  // E07-REQ-09
  await expect(assigned).toHaveAccessibleName(`Work items assigned: ${count + 1}`, { timeout: 2_000 });
  await expect(yourWork(page)).toContainText(`${open + 1} open`);
  const activity = region(page, "Recent activity");
  await expect(activity.getByRole("listitem").first()).toContainText("Search is slow");
  await capture(page, "home", 1191);
  await page.setViewportSize({ width: 390, height: 2576 });
  await page.screenshot({ path: "test-results/screens/home-390-long.png" });
  await page.setViewportSize({ width: 1440, height: 900 });

  // E07-REQ-06
  await activity.getByRole("button", { name: "Mentions" }).click();
  await expect(activity.getByRole("listitem")).toHaveCount(1);
  await expect(activity.getByRole("listitem")).toContainText("Maya Arif commented on");
  await activity.getByRole("link", { name: "View all" }).click();
  await expect(page.getByRole("tab", { name: "Activity" })).toHaveAttribute("aria-selected", "true");
  await main(page).getByRole("button", { name: "All", exact: true }).click();
  await expect(main(page).getByRole("listitem").nth(5)).toBeVisible();
  await capture(page, "your-work-activity");
  await main(page).getByRole("button", { name: "Show more" }).click();
  await expect(main(page).getByRole("listitem").nth(31)).toBeVisible();

  await page.getByRole("tab", { name: "Summary" }).click();
  await expect(region(page, "Work items assigned")).toBeVisible();
  await capture(page, "your-work-summary", 1191);
});

test("your work can be changed where it stands", async ({ page }) => {
  await signIn(page, rafi);
  await page.goto("/skylark/your-work");
  const table = main(page).getByRole("table");
  const group = (name: string) => table.getByRole("rowheader", { name: new RegExp(`^${name}`) });
  for (const name of ["Overdue", "Today", "Later", "No due date"]) await expect(group(name)).toBeVisible();
  await expect(table.getByRole("link", { name: "Loading state guidelines" })).toBeVisible();
  await expect(table.getByRole("link", { name: "Export work items to CSV" })).toBeVisible();
  await capture(page, "your-work-assigned", 860);

  // On a small screen each field still stands below its own heading, and nothing lies on the status.
  const row = table.getByRole("row").filter({ hasText: "Loading state guidelines" });
  await page.setViewportSize({ width: 768, height: 900 });
  const left = async (locator: Locator) => (await locator.boundingBox())!.x;
  const checkbox = row.getByRole("checkbox");
  await expect(checkbox).toBeVisible();
  expect(await left(row.getByRole("cell").first())).toBe(await left(table.getByRole("columnheader", { name: "Select" })));
  const box = (await row.getByRole("cell").first().boundingBox())!;
  expect(await left(row.getByRole("button", { name: /^Status of/ }))).toBeGreaterThanOrEqual(box.x + box.width);
  await row.getByRole("button", { name: "Status of WEB-1: Working on" }).click();
  await page.getByRole("button", { name: "Not started", exact: true }).click();
  await expect(row.getByRole("button", { name: "Status of WEB-1: Not started" })).toBeVisible();
  await page.setViewportSize({ width: 1440, height: 900 });

  // E07-REQ-04: from one group into another.
  await row.getByRole("button", { name: /^Due date of/ }).click();
  await page.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(group("Overdue")).toHaveCount(0);
  await expect(row.getByRole("button", { name: /^Due date of/ })).toBeVisible();

  // Completing one takes it off the list, and off the number in the sidebar.
  const before = Number(/(\d+) open/.exec((await yourWork(page).textContent())!)![1]);
  await row.getByRole("button", { name: /^Status of/ }).click();
  await page.getByRole("button", { name: "Completed", exact: true }).click();
  await expect(row).toHaveCount(0);
  await expect(yourWork(page)).toContainText(`${before - 1} open`);

  // Two projects: only what these have in common can be changed at once.
  await table.getByRole("checkbox", { name: "Select all" }).check();
  const bar = page.getByRole("toolbar", { name: "Selected work items" });
  await expect(bar.getByRole("button", { name: "Priority of the selected work items" })).toBeVisible();
  await expect(bar.getByRole("button", { name: "Status of the selected work items" })).toHaveCount(0);
  await capture(page, "your-work-selected");
  await bar.getByRole("button", { name: "Clear" }).click();

  await page.getByRole("tab", { name: "Created" }).click();
  await expect(page).toHaveURL(/tab=created/);
  await expect(table.getByRole("link", { name: "Reference calls" })).toHaveCount(0);
  await page.getByRole("tab", { name: "Subscribed" }).click();
  await expect(table.getByRole("link").first()).toBeVisible();
});
