import { expect, type Page, test } from "@playwright/test";
import { capture, demo, heading, secondBrowser, watch } from "./helpers";

const address = process.env.E2E_DEMO_URL!;
const sql = (query: string) => demo("exec", "-T", "postgres", "psql", "-U", "pacetion_owner", "-d", "pacetion", "-At", "-v", "ON_ERROR_STOP=1", "-c", query);
/** What the installation has of its visitors. */
const left = () => sql("SELECT (SELECT count(*) FROM demos), (SELECT count(*) FROM workspaces), (SELECT count(*) FROM users), (SELECT count(*) FROM sessions), (SELECT count(*) FROM work_items)");

const column = (page: Page, name: string) => page.getByRole("region", { name, exact: true });
const card = (page: Page, title: string) => page.locator("[data-card]", { hasText: title });
const notice = (page: Page) => page.getByRole("complementary", { name: "Demo" });

/** Says that the requests of a page come from this address. The installation believes a proxy. */
const from = (page: Page, visitor: string) => page.context().setExtraHTTPHeaders({ "X-Forwarded-For": visitor });

async function open(page: Page) {
  await page.goto("/");
  await page.getByRole("button", { name: "Open the demo" }).click();
  // E18-REQ-02: within five seconds.
  await expect(card(page, "Dark mode contrast audit")).toBeVisible({ timeout: 5_000 });
}

test.use({ baseURL: address });
test.describe.configure({ mode: "serial" });

let first: Page;
let second: Page;
test.beforeAll(async ({ browser }) => {
  first = await (await browser.newContext({ baseURL: address })).newPage();
  watch(first, address);
  await from(first, "203.0.113.1");
  second = await secondBrowser(first, address, { colorScheme: "dark" });
  await from(second, "203.0.113.2");
});
test.afterAll(async () => {
  await Promise.all([first, second].map((page) => page.context().close()));
});

// E18-REQ-01, E18-REQ-02, E18-REQ-08
test("a visitor opens a demo of their own, without an account", async () => {
  for (const path of ["/setup", "/sign-in", "/forgot-password", "/create-workspace", "/"]) {
    await first.goto(path);
    await expect(heading(first, "Try Pacetion")).toBeVisible();
    expect(new URL(first.url()).pathname).toBe("/");
  }
  await capture(first, "demo-start");
  await open(first);
  expect(new URL(first.url()).search).toBe("?layout=board");
  await expect(notice(first)).toContainText("This is your own demo workspace. It is deleted in 23 hours.");
  await expect(notice(first).getByRole("link", { name: "Install Pacetion" })).toHaveAttribute("href", /github\.com/);
  await capture(first, "demo-banner");
  await first.setViewportSize({ width: 390, height: 2330 });
  await first.screenshot({ path: "test-results/screens/demo-banner-whole-390-light.png" });
  await first.setViewportSize({ width: 1440, height: 900 });

  // The same browser comes back to it.
  const workspace = new URL(first.url()).pathname.split("/")[1]!;
  await first.goto("/");
  await expect(first).toHaveURL(`${address}/${workspace}`);
  await expect(notice(first)).toBeVisible();
  await capture(first, "demo-home");
  const texts = { "projects/WEB": "The new website and the app behind it.", "projects/WEB/cycles": "Sprint 15", inbox: "Priya" };
  for (const [page, text] of Object.entries(texts)) {
    await first.goto(`/${workspace}/${page}`);
    await expect(notice(first)).toBeVisible();
    await expect(first.locator("main").getByText(text).first()).toBeVisible();
    await first.screenshot({ path: `test-results/screens/demo-${page.replaceAll("/", "-")}-1440-light.png` });
  }
});

// E18-REQ-03, E18-REQ-04
test("two visitors do not see each other", async () => {
  await open(second);
  const mine = new URL(first.url()).pathname.split("/")[1]!;
  const theirs = new URL(second.url()).pathname.split("/")[1]!;
  expect(theirs).not.toBe(mine);

  await first.goto(`/${mine}/projects/WEB/work-items?layout=board`);
  const title = "Dark mode contrast audit";
  await expect(column(first, "Backlog").locator("[data-card]", { hasText: title })).toBeVisible();
  const start = (await card(first, title).boundingBox())!;
  const target = (await column(first, "Working on").locator("[data-card]").first().boundingBox())!;
  await first.mouse.move(start.x + 100, start.y + 20);
  await first.mouse.down();
  await first.mouse.move(start.x + 120, start.y + 25);
  const moved = first.waitForResponse((answer) => answer.url().endsWith("/move"));
  await first.mouse.move(target.x + 100, target.y + 20, { steps: 8 });
  await first.mouse.up();
  expect((await moved).status()).toBe(200);
  await expect(column(first, "Working on").locator("[data-card]", { hasText: title })).toBeVisible();

  await second.reload();
  await expect(column(second, "Backlog").locator("[data-card]", { hasText: title })).toBeVisible();
  await expect(column(second, "Working on").locator("[data-card]", { hasText: title })).toHaveCount(0);

  await second.goto(`/${mine}/projects/WEB/work-items`);
  await expect(heading(second, "This page wandered off")).toBeVisible();
  expect((await second.request.get(`/api/v1/workspaces/${mine}`, { headers: { "X-Forwarded-For": "203.0.113.2" } })).status()).toBe(404);
});

// E18-REQ-06
test("what the mode turns off has no controls, and the API explains it", async () => {
  const workspace = new URL(first.url()).pathname.split("/")[1]!;
  const shot = (name: string) => first.screenshot({ path: `test-results/screens/demo-${name}-1440-light.png` });
  await first.goto(`/${workspace}/settings/profile`);
  await expect(heading(first, "Personal details")).toBeVisible();
  await expect(heading(first, "Photo")).toHaveCount(0);
  await expect(first.getByRole("link", { name: "Import & export" })).toHaveCount(0);
  await shot("profile");
  await first.goto(`/${workspace}/settings/security`);
  await expect(first.getByText("Active now")).toBeVisible();
  await expect(heading(first, "Password")).toHaveCount(0);
  await shot("security");
  await first.goto(`/${workspace}/settings/members`);
  await expect(first.getByText("Priya", { exact: false }).first()).toBeVisible();
  await expect(first.getByRole("button", { name: /Invite/ })).toHaveCount(0);
  await expect(first.getByRole("button", { name: /^Actions for/ })).toHaveCount(0);
  await shot("members");
  await first.goto(`/${workspace}/projects/WEB/work-items?layout=board`);
  await card(first, "Loading state guidelines").getByRole("link").first().click();
  await expect(first.getByRole("textbox", { name: "Comment" })).toBeVisible();
  await expect(first.getByRole("button", { name: "Attach files" })).toHaveCount(0);
  await expect(first.getByText(/Drop files here/)).toHaveCount(0);
  await shot("work-item");

  const refused = await first.request.post(`/api/v1/workspaces/${workspace}/exports`, { headers: { Origin: address } });
  expect(refused.status()).toBe(403);
  expect(await refused.json()).toMatchObject({ code: "demo_disabled", detail: "This is turned off in the demo. Install Pacetion on your own server to use it." });
});

// E18-REQ-07
test("the limits have a friendly page", async ({ page }) => {
  test.setTimeout(120_000);
  await from(page, "203.0.113.3");
  await page.goto("/");
  await expect(heading(page, "Try Pacetion")).toBeVisible();
  for (let n = 0; n < 10; n++) {
    const answer = await page.request.post("/api/v1/demo", { headers: { Origin: address, "X-Forwarded-For": "203.0.113.3" }, data: {} });
    expect(answer.status(), await answer.text()).toBe(201);
    await page.context().clearCookies();
  }
  const refusal = page.waitForResponse("**/api/v1/demo");
  await page.getByRole("button", { name: "Open the demo" }).click();
  expect((await refusal).status()).toBe(429);
  await expect(heading(page, "All demos are in use")).toBeVisible();
  await expect(page.getByText(/^Many people are trying Pacetion from your network\. Try again in \d+ (minute|hour)s?, or install it on your own server\.$/)).toBeVisible();
  await capture(page, "demo-limit");

  // The last free place, and then nobody gets one.
  await from(page, "203.0.113.4");
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(card(page, "Dark mode contrast audit")).toBeVisible();
  await page.context().clearCookies();
  await page.evaluate(() => localStorage.clear());
  await from(page, "203.0.113.5");
  await page.goto("/");
  await page.getByRole("button", { name: "Open the demo" }).click();
  await expect(page.getByText(/^Many people are trying Pacetion right now\. Try again in .+, or install it on your own server\.$/)).toBeVisible();
  await capture(page, "demo-full");
});

// E18-REQ-05
test("after a day, everything of a demo is gone", async () => {
  test.setTimeout(240_000);
  expect(left()).toMatch(/^13\|13\|91\|13\|[1-9]/);
  await first.goto("/");
  await expect(notice(first)).toBeVisible();
  sql("UPDATE demos SET expires_at = expires_at - interval '25 hours', created_at = created_at - interval '25 hours'; UPDATE sessions SET expires_at = expires_at - interval '25 hours'");

  // At once, whether or not the job was there already.
  await first.getByRole("link", { name: "Projects" }).first().click();
  await expect(heading(first, "Your demo has ended")).toBeVisible();
  await capture(first, "demo-expired");
  await expect.poll(left, { timeout: 180_000, intervals: [2_000] }).toBe("0|0|0|0|0");

  await first.getByRole("button", { name: "Open a new demo" }).click();
  await expect(card(first, "Dark mode contrast audit")).toBeVisible();
  await expect(column(first, "Backlog").locator("[data-card]", { hasText: "Dark mode contrast audit" })).toBeVisible();
});
