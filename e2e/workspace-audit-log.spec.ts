import { readFileSync } from "node:fs";
import { expect, type Page, test } from "@playwright/test";
import { capture, heading, password, runInOrder, secondBrowser, signIn } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const api = "/api/v1/workspaces/meridian";
const settings = "/meridian/settings/audit-log";
const today = String.raw`Today \d\d:\d\d`;

const entries = (page: Page) => page.getByRole("table", { name: "Entries" });
const entry = (page: Page, person: string, event: string, details: string) =>
  entries(page).getByRole("row").filter({ has: page.getByRole("cell", { name: person, exact: true }) }).filter({ has: page.getByRole("cell", { name: event, exact: true }) }).filter({ has: page.getByRole("cell", { name: details, exact: true }) });

/** Opens a filter, and waits until the arrow keys work in it. */
async function openFilter(page: Page, name: string | RegExp) {
  await page.getByRole("button", { name }).click();
  const menu = page.getByRole("region", { name });
  await expect(menu.locator(":focus")).toHaveCount(1);
  return menu;
}

/** Someone joins with an invite for this role. */
async function join(page: Page, baseURL: string, name: string, email: string, role: string) {
  const invited = await page.request.post(`${api}/invites`, { data: { invites: [{ email, role }] } });
  const { items } = (await invited.json()) as { items: { url: string }[] };
  const browser = await secondBrowser(page, baseURL);
  const joined = await browser.request.post("/api/v1/auth/register", { data: { token: items[0]!.url.split("/").at(-1), name, password } });
  expect(joined.status(), await joined.text()).toBe(201);
  return browser;
}

// The license is the one that sales.spec.ts bought.
test("an owner sees who changed what, and takes it along as CSV", async ({ page, baseURL }) => {
  test.setTimeout(120_000);
  await signIn(page, rafi);
  expect((await page.request.post("/api/v1/workspaces", { data: { name: "Meridian", slug: "meridian" } })).status()).toBe(201);
  const maya = await join(page, baseURL!, "Maya Arif", "maya@meridian.example", "member");
  const ben = await join(page, baseURL!, "Ben Kusuma", "ben@meridian.example", "guest");
  expect((await page.request.post(`${api}/projects`, { data: { name: "Website", identifier: "WEB" } })).status()).toBe(201);

  // A role, access to a project and a setting change.
  await page.goto("/meridian/settings/members");
  await page.getByRole("row", { name: /Maya Arif/ }).getByLabel("Role of Maya Arif").selectOption("admin");
  await expect.poll(async () => (await maya.request.get(`${api}/audit-log`)).status()).toBe(200);
  await page.goto("/meridian/settings/projects/WEB");
  const access = page.getByRole("region", { name: "Guest access", exact: true });
  await access.getByRole("button", { name: "Share with a guest" }).click();
  await page.getByLabel("Guest", { exact: true }).selectOption({ label: "Ben Kusuma (ben@meridian.example) · Guest" });
  await page.getByRole("dialog").getByRole("button", { name: "Share" }).click();
  await expect(access.getByText("ben@meridian.example")).toBeVisible();
  await maya.goto("/meridian/settings/general");
  await maya.getByLabel("Workspace name").fill("Meridian Labs");
  await maya.getByRole("button", { name: "Save changes" }).click();
  await expect(maya.getByText("Saved. Everyone in the workspace sees the changes.")).toBeVisible();

  await page.goto("/meridian/settings/profile");
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Audit log" }).click();
  await expect(heading(page, "Audit log")).toBeVisible();
  const changes = [
    ["Maya Arif", "Workspace settings changed", "Name: Meridian → Meridian Labs"],
    ["Rafi Pratama", "Project shared", "Website with Ben Kusuma"],
    ["Rafi Pratama", "Role changed", "Maya Arif: Member → Admin"],
  ] as const;
  for (const change of changes) await expect(entry(page, ...change)).toHaveCount(1);
  // The latest is the first.
  await expect(entries(page).getByRole("row").nth(1)).toHaveText(new RegExp(`^${today}Maya ArifWorkspace settings changed`));
  await capture(page, "audit-log", 1300);

  // With the keyboard: one event, then another one
  const events = await openFilter(page, "Filter by event");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("ArrowDown");
  await expect(events.getByRole("checkbox", { name: "Project access" })).toBeFocused();
  await page.keyboard.press("Space");
  await page.screenshot({ path: "test-results/screens/audit-log-event-menu-1440-light.png" });
  await page.keyboard.press("Escape");
  await expect(entry(page, ...changes[1])).toHaveCount(1);
  await expect(entry(page, ...changes[2])).toHaveCount(0);
  await openFilter(page, "Filter by event: Project access");
  await page.getByRole("checkbox", { name: "Members and roles" }).click();
  await page.keyboard.press("Escape");
  await expect(entry(page, ...changes[2])).toHaveCount(1);
  await expect(entry(page, ...changes[0])).toHaveCount(0);

  await openFilter(page, "Filter by person");
  await page.keyboard.type("raf");
  await expect(page.getByRole("checkbox", { name: "Maya Arif" })).toHaveCount(0);
  await page.getByRole("checkbox", { name: "Rafi Pratama" }).click();
  await page.screenshot({ path: "test-results/screens/audit-log-person-menu-1440-light.png" });
  await page.keyboard.press("Escape");
  await openFilter(page, "Filter by time: Last 30 days");
  await page.screenshot({ path: "test-results/screens/audit-log-time-menu-1440-light.png" });
  await page.getByRole("button", { name: "Last 7 days" }).click();
  await expect(page.getByRole("button", { name: "Filter by time: Last 7 days" })).toBeFocused();
  // Both have joined with an invite, which is what they did themselves.
  await expect(entries(page).getByRole("cell", { name: "Maya Arif", exact: true })).toHaveCount(0);

  // The address keeps the filter, and the file has what it lets through.
  await page.reload();
  await expect(entry(page, ...changes[1])).toHaveCount(1);
  await expect(page.getByRole("button", { name: "Filter by person: Rafi Pratama" })).toBeVisible();
  const shown = (await entries(page).getByRole("row").count()) - 1;
  await capture(page, "audit-log-filtered");
  const download = async () => {
    const downloading = page.waitForEvent("download");
    await page.getByRole("link", { name: "Export CSV" }).click();
    const file = await downloading;
    expect(file.suggestedFilename()).toMatch(/^meridian-audit-log-\d{8}\.csv$/);
    await file.saveAs("test-results/audit-log.csv");
    return readFileSync("test-results/audit-log.csv", "utf8").replace(/^\uFEFF/, "").trimEnd().split(/\r?\n/);
  };
  const filtered = await download();
  expect(filtered).toHaveLength(1 + shown);
  expect(filtered.find((line) => line.includes("Role changed"))).toMatch(/Rafi Pratama.*Maya Arif.*Member.*Admin/);
  expect(filtered.join("\n")).not.toContain("Workspace settings changed");

  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(entry(page, ...changes[0])).toHaveCount(1);
  const everything = await download();
  expect(everything.find((line) => line.includes("Workspace settings changed"))).toMatch(/Maya Arif.*Meridian.*Meridian Labs/);
  expect(everything.find((line) => line.includes("Project shared"))).toMatch(/Rafi Pratama.*Website.*Ben Kusuma/);

  await openFilter(page, "Filter by event");
  await page.getByRole("checkbox", { name: "SAML" }).click();
  await page.keyboard.press("Escape");
  await expect(heading(page, "No entries match these filters")).toBeVisible();
  await capture(page, "audit-log-no-matches");
  await page.getByRole("button", { name: "Clear filters" }).click();
  await expect(entry(page, ...changes[2])).toHaveCount(1);

  // Whoever is not an owner or admin finds no such page.
  expect((await ben.request.get(`${api}/audit-log`)).status()).toBe(403);
  await ben.goto(settings);
  await expect(heading(ben, "This page wandered off")).toBeVisible();
  await expect(ben.getByRole("link", { name: "Audit log" })).toHaveCount(0);

  await maya.context().close();
  await ben.context().close();
});

test("older entries come on request, on a phone too", async ({ page }) => {
  await signIn(page, rafi);
  for (let n = 0; n < 60; n++) {
    const answer = await page.request.post(`${api}/projects`, { data: { name: `Project ${n}`, identifier: `P${n}` } });
    expect(answer.status(), await answer.text()).toBe(201);
  }
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(settings);
  await expect(entries(page).getByText("Project 59", { exact: true })).toBeVisible();
  await expect(entries(page).getByText("Maya Arif: Member → Admin")).toHaveCount(0);
  await page.getByRole("button", { name: "Load older entries" }).click();
  await expect(entries(page).getByText("Maya Arif: Member → Admin")).toBeVisible();
  await expect(page.getByRole("button", { name: "Load older entries" })).toHaveCount(0);
});
