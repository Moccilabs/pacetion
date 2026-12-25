import { expect, type Page, test } from "@playwright/test";
import { capture, heading, password, runInOrder, secondBrowser, signIn } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const ben = "ben@agency.co";
const region = (page: Page, name: string) => page.getByRole("region", { name, exact: true });
const statusNames = (page: Page) => region(page, "Statuses").getByRole("listitem").locator("span.font-medium").allTextContents();
const pick = async (page: Page, of: string, item: string) => {
  await page.getByRole("button", { name: `Actions for ${of}`, exact: true }).click();
  await page.getByRole("button", { name: item, exact: true }).click();
};

test("an owner creates a project and shapes it", async ({ page }) => {
  await signIn(page, rafi);
  await page.goto("/acme/projects");
  await expect(heading(page, "No projects yet")).toBeVisible();
  await capture(page, "projects-empty");
  await page.goto("/acme");
  await page.getByRole("button", { name: "Create your first project" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Project name").fill("Website redesign");
  await expect(dialog.getByLabel("Identifier")).toHaveValue("WEB");
  await capture(page, "new-project");
  await dialog.getByLabel("Description").fill("The new site, and everything around the launch.");
  await dialog.getByRole("button", { name: "Create project" }).click();
  await expect(heading(page, "No work items yet")).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/acme/projects/WEB");
  await capture(page, "overview-empty");
  await page.getByRole("navigation", { name: "Project" }).getByRole("link", { name: /^Work items/ }).click();
  await expect(heading(page, "Work items")).toBeVisible();
  await capture(page, "work-items-empty");

  await page.goto("/acme/settings/projects/WEB");
  await expect(page.getByText("Project settings · WEB")).toBeVisible();
  await region(page, "Statuses").getByRole("button", { name: "Add status" }).click();
  await page.getByLabel("Name", { exact: true }).fill("In review");
  await page.getByLabel("Category").selectOption("in_progress");
  await page.getByRole("radio", { name: "Violet" }).check();
  await capture(page, "new-status");
  await dialog.getByRole("button", { name: "Add status" }).click();
  await expect(region(page, "Statuses").getByText("In review")).toBeVisible();

  // By dragging, and by the menu for everyone who does not use a pointer.
  const handle = page.locator('[data-drag="In review"]');
  const from = (await handle.boundingBox())!;
  const x = from.x + from.width / 2;
  const y = from.y + from.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x, y - 30, { steps: 3 });
  await page.mouse.move(x, y - 50, { steps: 3 });
  await page.mouse.up();
  await expect.poll(() => statusNames(page)).toEqual(["Backlog", "Not started", "Working on", "In review", "Completed"]);
  await pick(page, "Backlog", "Move down");
  await expect.poll(() => statusNames(page)).toEqual(["Not started", "Backlog", "Working on", "In review", "Completed"]);
  await page.reload();
  await expect.poll(() => statusNames(page)).toEqual(["Not started", "Backlog", "Working on", "In review", "Completed"]);
  await pick(page, "Not started", "Move down");
  await expect.poll(() => statusNames(page)).toEqual(["Backlog", "Not started", "Working on", "In review", "Completed"]);
});

test("labels belong to the whole workspace", async ({ page }) => {
  await signIn(page, rafi);
  await page.goto("/acme/settings/labels");
  await expect(heading(page, "Labels")).toBeVisible();
  const dialog = page.getByRole("dialog");
  for (const [name, description, group, colour] of [
    ["Bug", "Something isn't working", "type", "Red"],
    ["Feature", "New capability", "type", "Blue"],
    ["Backend", "APIs, data and jobs", "area", "Orange"],
    ["Security", "Access, passwords and data safety", "area", "Green"],
  ] as const) {
    await page.getByRole("button", { name: "New label" }).click();
    await dialog.getByLabel("Name", { exact: true }).fill(name);
    await dialog.getByLabel("Description").fill(description);
    await dialog.getByLabel("Group").selectOption(group);
    await dialog.getByRole("radio", { name: colour }).check();
    if (name === "Security") await capture(page, "new-label");
    await dialog.getByRole("button", { name: "Create label" }).click();
    await expect(region(page, group === "type" ? "Type" : "Area").getByText(name, { exact: true })).toBeVisible();
  }
  await expect(dialog).toHaveCount(0);
  await capture(page, "labels");
});

test("a guest sees only the project that is shared with them", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  const created = await page.request.post("/api/v1/workspaces/acme/projects", { data: { name: "Operations", identifier: "OPS" } });
  expect(created.status()).toBe(201);
  const invited = await page.request.post("/api/v1/workspaces/acme/invites", { data: { invites: [{ email: ben, role: "guest" }] } });
  const { items } = (await invited.json()) as { items: { url: string }[] };
  const guest = await secondBrowser(page, baseURL!);
  const joined = await guest.request.post("/api/v1/auth/register", { data: { token: items[0]!.url.split("/").at(-1)!, name: "Ben Kusuma", password } });
  expect(joined.status()).toBe(201);
  await guest.goto("/acme/projects/WEB");
  await expect(heading(guest, "This page wandered off")).toBeVisible();

  await page.goto("/acme/settings/projects/WEB");
  const access = region(page, "Guest access");
  await access.getByRole("button", { name: "Share with a guest" }).click();
  await page.getByLabel("Guest", { exact: true }).selectOption({ label: "Ben Kusuma (ben@agency.co) · Guest" });
  await capture(page, "share-with-guest");
  await page.getByRole("dialog").getByRole("button", { name: "Share" }).click();
  await expect(access.getByText("ben@agency.co")).toBeVisible();
  await capture(page, "project-settings", 1240);

  await guest.goto("/acme/projects");
  await expect(guest.getByRole("list", { name: "Projects" }).getByRole("listitem")).toHaveCount(1);
  await expect(guest.getByRole("list", { name: "Projects" })).toContainText("Website redesign");
  await expect(guest.locator("body")).not.toContainText("Operations");
  await expect(guest.getByRole("button", { name: "New project" })).toHaveCount(0);
  await capture(guest, "projects-guest");
  await guest.goto("/acme/projects/OPS");
  await expect(heading(guest, "This page wandered off")).toBeVisible();
  await guest.goto("/acme/projects/WEB");
  await expect(heading(guest, "Website redesign")).toBeVisible();

  await access.getByRole("button", { name: "Stop sharing: Ben Kusuma" }).click();
  await expect(access.getByText("This project isn't shared with any guest.")).toBeVisible();
  await guest.reload();
  await expect(heading(guest, "This page wandered off")).toBeVisible();
  await guest.context().close();
});

test("a project gets another address, and comes back after it was archived", async ({ page }) => {
  await signIn(page, rafi);
  await page.goto("/acme/settings/projects/WEB");
  await page.getByLabel("Identifier").fill("site");
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(page).toHaveURL(/\/acme\/settings\/projects\/SITE$/);
  await page.goto("/acme/projects/WEB");
  await expect(heading(page, "Website redesign")).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/acme/projects/SITE");
  for (const [name, identifier] of [
    ["Mobile app", "MOB"],
    ["Hiring", "HIR"],
    ["Billing revamp", "BIL"],
    ["Design system", "DS"],
  ]) {
    await page.request.post("/api/v1/workspaces/acme/projects", { data: { name, identifier } });
  }
  await page.goto("/acme/projects");
  await expect(page.getByRole("list", { name: "Projects" }).getByRole("listitem")).toHaveCount(6);
  await capture(page, "projects");

  await page.goto("/acme/settings/projects/OPS");
  await page.getByRole("button", { name: "Archive" }).click();
  await expect(page).toHaveURL(/\/acme\/projects$/);
  await expect(page.getByText("Operations is archived")).toBeVisible();
  await expect(page.getByRole("list", { name: "Projects" }).getByRole("listitem")).toHaveCount(5);
  await capture(page, "project-archived");
  expect((await page.request.get("/api/v1/workspaces/acme/projects/OPS")).status()).toBe(404);
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(page.getByRole("list", { name: "Projects" }).getByRole("listitem")).toHaveCount(6);
  expect((await page.request.get("/api/v1/workspaces/acme/projects/OPS")).status()).toBe(200);

  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Open navigation" }).click();
  await expect(page.getByRole("dialog", { name: "Navigation" }).getByRole("link", { name: "Operations" })).toBeVisible();
  await page.screenshot({ path: "test-results/screens/drawer-projects-390-light.png" });
});
