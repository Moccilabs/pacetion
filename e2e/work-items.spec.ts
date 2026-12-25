import { expect, type Page, test } from "@playwright/test";
import { capture, compose, heading, runInOrder, secondBrowser, signIn, watch } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const priya = "priya@company.com";
const api = "/api/v1/workspaces/acme-corp";
const list = "/acme-corp/projects/PAC/work-items";
const codes = (page: Page) => page.getByRole("table", { name: "Work items" }).locator("td.font-mono").allTextContents();
const groups = (page: Page) => page.getByRole("rowheader").allTextContents();
const toolbar = (page: Page) => page.getByRole("toolbar", { name: "Selected work items" });
const choose = async (page: Page, field: string | RegExp, choice: string) => {
  await page.getByRole("button", { name: field, exact: true }).click();
  await page.locator("section:popover-open").getByRole("button", { name: choice, exact: true }).click();
};
const post = async <T>(page: Page, path: string, data: object) => {
  const answer = await page.request.post(api + path, { data });
  expect(answer.status(), await answer.text()).toBe(201);
  return (await answer.json()) as T;
};
const column = (page: Page, name: string) => page.getByRole("region", { name, exact: true });
/** The items of a list by their name. */
const ids = async (page: Page, path: string, name = "name", id = "id") => {
  const { items } = (await (await page.request.get(api + path)).json()) as { items: Record<string, string>[] };
  return Object.fromEntries(items.map((item) => [item[name], item[id]!]));
};

test("a team creates work items, finds them and changes them in the list", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  await post(page, "/projects", { name: "Pacetion Core", identifier: "PAC" });
  await page.goto(list);
  await expect(heading(page, "No work items yet")).toBeVisible();

  // The first one without a pointer.
  await page.keyboard.press("c");
  const dialog = page.getByRole("dialog", { name: "New work item" });
  await expect(dialog.getByLabel("Title")).toBeFocused();
  await page.keyboard.type("Loading state guidelines");
  await capture(page, "work-items-new");
  await page.keyboard.press("Control+Enter");
  await expect(page.getByText("PAC-1 was added to Backlog.")).toBeVisible();
  await expect(dialog).toHaveCount(0);

  // The others in a row, with all fields.
  await page.getByRole("button", { name: "New work item: Backlog" }).click();
  await dialog.getByText("Create another after this one").click();
  for (const [n, title] of ["Sprint 14 capacity report", "Fix avatar stack overflow", "Onboarding empty state", "Dark mode contrast audit"].entries()) {
    await dialog.getByLabel("Title").fill(title);
    if (n === 1) {
      await choose(page, "Assignee: nobody", "Priya Nair");
      await dialog.getByRole("button", { name: "Labels: 0" }).click();
      await dialog.getByText("Bug", { exact: true }).click();
      // Escape closes the choices, and not the whole form.
      await page.keyboard.press("Escape");
      await expect(dialog.getByRole("button", { name: "Labels: 1" })).toBeFocused();
      await dialog.getByRole("button", { name: "Due date: none" }).click();
      await dialog.getByLabel("Due date", { exact: true }).last().fill("2026-01-11");
      await page.screenshot({ path: "test-results/screens/work-items-new-due-1440-light.png" });
      await dialog.getByRole("button", { name: "Set date" }).click();
    }
    if (n === 2) await choose(page, "Assignee: Priya Nair", "Nobody");
    await page.keyboard.press("Control+Enter");
    await expect(page.getByText(`PAC-${n + 2} was added to Backlog.`)).toBeVisible();
  }
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect.poll(() => groups(page)).toEqual(["Backlog5"]);

  await choose(page, "Status of PAC-3: Backlog", "Working on");
  await expect(page.getByRole("button", { name: "Status of PAC-3: Working on" })).toBeVisible();
  await page.reload();
  await expect.poll(() => groups(page)).toEqual(["Backlog4", "Working on1"]);
  await expect.poll(async () => (await codes(page)).at(-1)).toBe("PAC-3");

  await page.getByRole("button", { name: "Filter by status" }).click();
  const choices = page.locator("section:popover-open");
  await expect(choices.getByRole("listitem").filter({ hasText: "Working on" })).toHaveText("Working on1");
  await choices.getByText("Working on").click();
  await expect.poll(() => codes(page)).toEqual(["PAC-3"]);
  expect(new URL(page.url()).search).toMatch(/^\?status=[\w-]+$/);
  await choices.getByRole("button", { name: "Clear" }).click();
  await page.keyboard.press("Escape");
  await expect.poll(async () => (await codes(page)).length).toBe(5);
  await page.getByRole("button", { name: "Filter by assignee" }).click();
  await choices.getByText("Priya Nair").click();
  await expect.poll(() => codes(page)).toEqual(["PAC-3"]);
  await choices.getByRole("button", { name: "Clear" }).click();
  await page.keyboard.press("Escape");
  await expect.poll(async () => (await codes(page)).length).toBe(5);

  for (const code of ["PAC-1", "PAC-2", "PAC-3"]) await page.getByRole("checkbox", { name: `Select ${code}`, exact: true }).check();
  await expect(toolbar(page)).toContainText("3 selected");
  await choose(page, "Priority of the selected work items", "High");
  for (const code of ["PAC-1", "PAC-2", "PAC-3"]) await expect(page.getByRole("button", { name: `Priority of ${code}: High` })).toBeVisible();
  await expect(page.getByRole("button", { name: "Priority of PAC-4: No priority" })).toBeVisible();
  await toolbar(page).getByRole("button", { name: "Clear" }).click();

  await choose(page, "Actions for PAC-4", "Archive");
  await expect(page.getByText("Work item archived")).toBeVisible();
  await expect.poll(async () => (await codes(page)).includes("PAC-4")).toBe(false);
  await page.getByRole("button", { name: "Undo" }).last().click();
  await expect.poll(async () => (await codes(page)).includes("PAC-4")).toBe(true);

  // Someone else was faster. Their change waits until the menu is closed, but the server knows it.
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, priya);
  await other.goto(list);
  await page.getByRole("button", { name: "Priority of PAC-1: High" }).click();
  await choose(other, "Priority of PAC-1: High", "Urgent");
  await expect(other.getByRole("button", { name: "Priority of PAC-1: Urgent" })).toBeVisible();
  await expect.poll(async () => ((await (await page.request.get(`${api}/projects/PAC/work-items?priority=urgent`)).json()) as { items: unknown[] }).items.length).toBe(1);
  await page.locator("section:popover-open").getByRole("button", { name: "Low", exact: true }).click();
  await expect(page.getByText("PAC-1 was changed by someone else")).toBeVisible();
  await expect(page.getByRole("button", { name: "Priority of PAC-1: Urgent" })).toBeVisible();
  await capture(page, "work-items-conflict");
  await other.context().close();
});

test("the list looks like its design, and a copied address shows the same", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  await post(page, "/projects", { name: "Website", identifier: "NEW" });
  const status = await ids(page, "/projects/NEW/statuses");
  const person = await ids(page, "/projects/NEW/people", "name", "user_id");
  for (const [name, color] of [
    ["Design", "chart-5"],
    ["Frontend", "chart-1"],
    ["Analytics", "chart-2"],
    ["Docs", "chart-2"],
  ])
    await post(page, "/labels", { name, color, group: "area", description: "" });
  const label = await ids(page, "/labels?limit=100");
  for (const [title, statusName, priority, labels, due, assignee] of [
    ["Loading state guidelines", "Working on", "high", ["Design", "Frontend"], "2027-11-12", "Priya Nair"],
    ["Sprint 14 capacity report", "Working on", "medium", ["Analytics"], "2027-11-13", "Rafi Pratama"],
    ["Fix avatar stack overflow in workload strip", "Working on", "urgent", ["Bug", "Frontend"], "2026-11-11", "Priya Nair"],
    ["Onboarding empty state", "Not started", "medium", ["Design"], "2027-11-14", "Priya Nair"],
    ["Slack integration settings page", "Not started", "low", ["Backend", "Security", "Docs"], "2027-11-18", "Rafi Pratama"],
    ["Keyboard shortcuts cheat sheet", "Not started", "low", ["Frontend", "Docs"], "2027-11-20", undefined],
    ["Dark mode contrast audit", "Backlog", "none", ["Design"], "2027-11-22", "Rafi Pratama"],
    ["Export work items to CSV", "Backlog", "medium", ["Backend"], undefined, "Rafi Pratama"],
    ["Hiring pipeline review", "Completed", "high", [], "2026-11-08", "Priya Nair"],
    ["Retention objective check-in", "Completed", "medium", ["Docs"], "2026-11-06", undefined],
  ] as const) {
    await post(page, "/projects/NEW/work-items", {
      title,
      priority,
      status_id: status[statusName],
      label_ids: labels.map((name) => label[name]),
      ...(due && { due_date: due }),
      ...(assignee && { assignee_id: person[assignee] }),
    });
  }
  await page.goto("/acme-corp/projects/NEW/work-items");
  await expect.poll(async () => (await codes(page)).length).toBe(10);
  await capture(page, "work-items");
  await page.getByRole("checkbox", { name: "Select NEW-1", exact: true }).check();
  await capture(page, "work-items-selected");
  await page.getByRole("button", { name: "Filter by status" }).click();
  await page.locator("section:popover-open").getByText("Not started").click();
  await page.locator("section:popover-open").getByText("Working on").click();
  await expect.poll(async () => (await codes(page)).length).toBe(6);
  await page.screenshot({ path: "test-results/screens/work-items-filter-1440-light.png" });
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Display" }).click();
  await page.getByLabel("Group by", { exact: true }).selectOption("assignee");
  await page.getByLabel("Order by", { exact: true }).selectOption("priority");
  await expect.poll(async () => (await groups(page)).length).toBe(3);
  await page.screenshot({ path: "test-results/screens/work-items-display-1440-light.png" });
  await page.keyboard.press("Escape");
  await page.getByLabel("Filter by title").fill("s");
  await expect.poll(() => new URL(page.url()).search).toContain("title=s");
  const wanted = "group=assignee&sort=priority&";
  expect(page.url()).toContain(wanted);
  await expect.poll(async () => (await codes(page)).length).toBeGreaterThan(3);

  // It survives signing in, too.
  const other = await secondBrowser(page, baseURL!);
  await other.goto(page.url());
  await expect(heading(other, "Welcome back")).toBeVisible();
  await other.getByLabel("Email").fill(priya);
  await other.getByLabel("Password", { exact: true }).fill("correct horse battery");
  await other.getByRole("button", { name: "Sign in" }).click();
  await expect(heading(other, "Work items")).toBeVisible();
  await expect.poll(() => codes(other)).toEqual(await codes(page));
  expect(await groups(other)).toEqual(await groups(page));
  expect(other.url()).toBe(page.url());
  await other.context().close();

  await page.getByLabel("Filter by title").fill("nothing like this");
  await expect(page.getByText("No work item matches these filters.")).toBeVisible();
  await capture(page, "work-items-no-match");
  await page.getByRole("button", { name: "Clear filters" }).click();
  await expect.poll(async () => (await codes(page)).length).toBe(10);

  // On a phone the fields without a column are in the menu of the row.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Actions for NEW-1", exact: true }).click();
  await page.locator("section:popover-open").getByRole("button", { name: "Labels" }).click();
  await expect(page.locator("section:popover-open").getByRole("checkbox", { name: "Design" })).toBeChecked();
  await page.screenshot({ path: "test-results/screens/work-items-actions-390-light.png" });
});

test("waiting and errors have their own looks", async ({ page }) => {
  await signIn(page, rafi);
  let answer = () => {};
  const gate = new Promise<void>((resolve) => (answer = resolve));
  await page.route("**/work-items?*", async (route) => {
    await gate;
    await route.continue();
  });
  await page.goto("/acme-corp/projects/NEW/work-items");
  await expect(page.getByRole("rowheader")).toHaveCount(4);
  await capture(page, "work-items-loading");
  answer();
  await expect.poll(async () => (await codes(page)).length).toBe(10);
  await page.unroute("**/work-items?*");
  await page.route("**/work-item-groups?*", (route) =>
    route.fulfill({
      status: 500,
      contentType: "application/problem+json",
      json: { type: "about:blank", title: "Internal Server Error", status: 500, code: "internal_error", request_id: "req_8f2c1a9e-4b7d" },
    }),
  );
  await page.reload();
  await expect(page.getByText("Couldn't load work items")).toBeVisible();
  await capture(page, "work-items-error");
  await page.unroute("**/work-item-groups?*");
  await page.getByRole("button", { name: "Try again" }).click();
  await expect.poll(async () => (await codes(page)).length).toBe(10);
});

test("a thousand work items load while someone scrolls", async ({ page }) => {
  test.setTimeout(120_000);
  await signIn(page, rafi);
  await post(page, "/projects", { name: "Big one", identifier: "BIG" });
  for (let from = 1; from <= 1000; from += 20) {
    await Promise.all(Array.from({ length: 20 }, (_, n) => post(page, "/projects/BIG/work-items", { title: `Item ${from + n}`, priority: "none" })));
  }
  const pages: number[] = [];
  page.on("requestfinished", (request) => {
    if (/\/work-items\?/.test(request.url())) pages.push(request.timing().responseEnd);
  });
  await page.goto("/acme-corp/projects/BIG/work-items");
  await expect.poll(async () => (await codes(page)).length).toBe(50);
  // The items are so new that the server may ask to load them again.
  expect(pages.length).toBeLessThanOrEqual(2);
  expect(Math.max(...pages)).toBeLessThan(200);
  for (const loaded of [100, 150, 200]) {
    await page.getByRole("row").last().scrollIntoViewIfNeeded();
    await expect.poll(async () => (await codes(page)).length).toBeGreaterThanOrEqual(loaded);
  }
  const seen = await codes(page);
  expect(new Set(seen).size).toBe(seen.length);
  await expect(page.getByRole("rowheader")).toHaveText(["Backlog1000"]);

  // On the board a column loads the rest while it scrolls.
  await page.getByRole("button", { name: "Board" }).click();
  const backlog = column(page, "Backlog");
  await expect(backlog.getByRole("heading", { name: "Backlog" }).locator("..")).toContainText("1000");
  const cards = backlog.locator("[data-card]");
  await expect(cards).toHaveCount(30);
  for (const loaded of [60, 90]) {
    await backlog.locator("[data-scrolls]").evaluate((list) => (list.scrollTop = list.scrollHeight));
    await expect.poll(() => cards.count()).toBeGreaterThanOrEqual(loaded);
  }
});

/** "Backlog: NEW-7 NEW-8" for every column. */
const board = (page: Page) =>
  page.locator("[data-column]").evaluateAll((columns) =>
    columns.map((one) => [`${one.getAttribute("aria-label")}:`, ...[...one.querySelectorAll("[data-card]")].map((card) => card.querySelector(".font-mono")!.textContent)].join(" ")),
  );
const card = (page: Page, code: string) => page.locator("[data-card]").filter({ has: page.getByText(code, { exact: true }) });
const middleOf = async (page: Page, code: string) => {
  const { x, y, width, height } = (await card(page, code).boundingBox())!;
  return { x: x + width / 2, y: y + height / 2, height };
};
const inTime = { timeout: 2000 };

test("two people share a board, which looks like its design", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  await page.goto("/acme-corp/projects/NEW/work-items");
  await page.getByRole("button", { name: "Board" }).click();
  const before = ["Backlog: NEW-7 NEW-8", "Not started: NEW-4 NEW-5 NEW-6", "Working on: NEW-1 NEW-2 NEW-3", "Completed: NEW-9 NEW-10"];
  await expect.poll(() => board(page)).toEqual(before);
  expect(new URL(page.url()).search).toBe("?layout=board");
  await page.mouse.move(700, 10);
  await capture(page, "board");
  await page.setViewportSize({ width: 390, height: 2230 });
  await page.screenshot({ path: "test-results/screens/board-whole-390-light.png" });
  await page.setViewportSize({ width: 1440, height: 900 });

  const other = await secondBrowser(page, baseURL!);
  await signIn(other, priya);
  await other.goto(page.url());
  await expect.poll(() => board(other)).toEqual(before);

  // With the mouse, between two cards of another column. The answer takes its time, and the card stays all the same.
  let answer = () => {};
  const gate = new Promise<void>((resolve) => (answer = resolve));
  await page.route("**/move", async (route) => {
    await gate;
    await route.continue();
  });
  const from = await middleOf(page, "NEW-7");
  const to = await middleOf(page, "NEW-2");
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x + 20, from.y + 5);
  await page.mouse.move(to.x, to.y - 10, { steps: 8 });
  await expect(column(page, "Working on").locator("[data-gap]")).toBeVisible();
  await page.screenshot({ path: "test-results/screens/board-dragging-1440-light.png" });
  await page.mouse.up();
  const after = ["Backlog: NEW-8", "Not started: NEW-4 NEW-5 NEW-6", "Working on: NEW-1 NEW-7 NEW-2 NEW-3", "Completed: NEW-9 NEW-10"];
  expect(await board(page)).toEqual(after);
  const box = await card(page, "NEW-7").boundingBox();
  await page.waitForTimeout(400);
  expect(await card(page, "NEW-7").boundingBox()).toEqual(box);
  expect(await board(other)).toEqual(before);
  answer();
  await expect.poll(() => board(other), inTime).toEqual(after);
  expect(await card(page, "NEW-7").boundingBox()).toEqual(box);
  await page.unroute("**/move");

  // Without a pointer.
  await page.getByRole("button", { name: "Dark mode contrast audit" }).focus();
  await page.keyboard.press("Space");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowUp");
  await expect(page.locator("main output[aria-live=assertive]")).toHaveText("NEW-7: Completed, place 1 of 3.");
  await page.screenshot({ path: "test-results/screens/board-carrying-1440-light.png" });
  await page.keyboard.press("Escape");
  expect(await board(page)).toEqual(after);
  await page.keyboard.press("Space");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("Space");
  await expect(page.getByRole("button", { name: "Dark mode contrast audit" })).toBeFocused();
  const last = ["Backlog: NEW-8", "Not started: NEW-4 NEW-5 NEW-6", "Working on: NEW-1 NEW-2 NEW-3", "Completed: NEW-9 NEW-7 NEW-10"];
  await expect.poll(() => board(other), inTime).toEqual(last);

  // With the menu.
  await page.getByRole("button", { name: "Actions for NEW-7", exact: true }).click();
  await page.screenshot({ path: "test-results/screens/board-menu-1440-light.png" });
  await page.locator("section:popover-open").getByRole("button", { name: "Move to" }).click();
  await page.locator("section:popover-open").getByRole("button", { name: "Backlog" }).click();
  await expect.poll(() => board(other), inTime).toEqual(before);
  await expect.poll(() => board(page)).toEqual(before);

  // What the other one does arrives here too, also in the list, and nothing of what someone types gets lost.
  await page.getByRole("button", { name: "List" }).click();
  await page.keyboard.press("c");
  await page.keyboard.type("Half a ti");
  await other.getByRole("button", { name: "Actions for NEW-8", exact: true }).click();
  await other.locator("section:popover-open").getByRole("button", { name: "Move to" }).click();
  await other.locator("section:popover-open").getByRole("button", { name: "Working on" }).click();
  await expect(page.getByRole("button", { name: "Status of NEW-8: Working on", includeHidden: true })).toBeAttached(inTime);
  await expect(page.getByRole("dialog", { name: "New work item" }).getByLabel("Title")).toHaveValue("Half a ti");
  await other.context().close();
});

test("a finger drags a card on a phone", async ({ page, baseURL }) => {
  const context = await page.context().browser()!.newContext({ baseURL: baseURL!, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  const phone = await context.newPage();
  watch(phone, baseURL!);
  await signIn(phone, rafi);
  await phone.goto("/acme-corp/projects/NEW/work-items?layout=board");
  await expect(card(phone, "NEW-7")).toBeVisible();
  const client = await context.newCDPSession(phone);
  const touch = (type: "touchStart" | "touchMove" | "touchEnd", x = 0, y = 0) =>
    client.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x, y }] });
  const scrolled = () => phone.locator("main").evaluate((main) => main.scrollTop);

  // At once it scrolls.
  const start = await middleOf(phone, "NEW-7");
  await touch("touchStart", start.x, start.y);
  for (let n = 1; n <= 6; n++) await touch("touchMove", start.x, start.y - n * 15);
  await touch("touchEnd");
  expect(await scrolled()).toBeGreaterThan(20);
  // A finger that stops a page which still glides belongs to the browser.
  await phone.waitForTimeout(1500);
  await phone.locator("main").evaluate((main) => (main.scrollTop = 0));
  await expect.poll(async () => (await middleOf(phone, "NEW-7")).y).toBe(start.y);

  // After a moment it drags.
  const target = await middleOf(phone, "NEW-4");
  await touch("touchStart", start.x, start.y);
  await phone.waitForTimeout(400);
  for (let n = 1; n <= 8; n++) await touch("touchMove", start.x, start.y + ((target.y + 20 - start.y) * n) / 8);
  await expect(column(phone, "Not started").locator("[data-gap]")).toBeVisible();
  await phone.screenshot({ path: "test-results/screens/board-dragging-390-light.png" });
  await touch("touchEnd");
  await expect.poll(async () => (await board(phone))[1]).toMatch(/^Not started: NEW-4 NEW-7 /);
  await expect.poll(async () => ((await (await phone.request.get(`${api}/work-items/NEW-7`)).json()) as { version: number }).version).toBeGreaterThan(4);
  await context.close();
});

test("the tabs of one browser share one stream", async ({ page, baseURL }) => {
  test.setTimeout(60_000);
  await signIn(page, rafi);
  let streams = 0;
  page.context().on("request", (request) => {
    if (request.url().includes("/events?")) streams++;
  });
  const tabs = [page];
  while (tabs.length < 10) tabs.push(await page.context().newPage());
  for (const tab of tabs) await tab.goto("/acme-corp/projects/NEW/work-items");
  await expect(tabs[9]!.getByText("NEW-1", { exact: true })).toBeVisible();
  expect(streams).toBe(1);

  const other = await secondBrowser(page, baseURL!);
  await signIn(other, priya);
  await other.goto("/acme-corp/projects/NEW/work-items");
  const change = async (from: string, to: string, seenBy: Page[]) => {
    await choose(other, `Priority of NEW-1: ${from}`, to);
    for (const tab of seenBy) await expect(tab.getByRole("button", { name: `Priority of NEW-1: ${to}` })).toBeVisible(inTime);
  };
  await change("High", "Low", tabs);
  // The first tab has the stream. Another one takes over.
  await tabs[1]!.bringToFront();
  await tabs[0]!.close();
  await expect.poll(() => streams).toBe(2);
  await change("Low", "High", tabs.slice(1));
  await other.context().close();
});

test("the page catches up after the connection was gone", async ({ page, baseURL }) => {
  test.setTimeout(120_000);
  await signIn(page, rafi);
  await page.goto("/acme-corp/projects/NEW/work-items");
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, priya);
  const setPriority = async (priority: string) => {
    const { version } = (await (await other.request.get(`${api}/work-items/NEW-1`)).json()) as { version: number };
    expect((await other.request.patch(`${api}/work-items/NEW-1`, { data: { version, priority } })).status()).toBe(200);
  };
  const shows = (name: string) => page.getByRole("button", { name: `Priority of NEW-1: ${name}` });
  await expect(shows("High")).toBeVisible();

  await page.context().setOffline(true);
  await setPriority("urgent");
  await page.waitForTimeout(1500);
  await expect(shows("High")).toBeVisible();
  await page.context().setOffline(false);
  await expect(shows("Urgent")).toBeVisible();

  // The server stops at once although pages are open, and they find it again.
  const stopping = Date.now();
  compose("stop", "app");
  expect(Date.now() - stopping).toBeLessThan(8000);
  compose("up", "--detach", "--wait", "app");
  await setPriority("low");
  await expect(shows("Low")).toBeVisible({ timeout: 15_000 });
  await setPriority("medium");
  await expect(shows("Medium")).toBeVisible(inTime);

  compose("restart", "postgres");
  await expect.poll(async () => (await other.request.get(`${api}/work-items/NEW-1`)).status(), { timeout: 30_000 }).toBe(200);
  await setPriority("high");
  await expect(shows("High")).toBeVisible({ timeout: 15_000 });
  await setPriority("urgent");
  await expect(shows("Urgent")).toBeVisible(inTime);
  await setPriority("high");
  await other.context().close();
});
