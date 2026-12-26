import { type BrowserContext, expect, type Page, test } from "@playwright/test";
import { capture, compose, heading, runInOrder, secondBrowser, signIn } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const priya = "priya@company.com";
const api = "/api/v1/workspaces/acme-corp";
const list = "/acme-corp/projects/GUI/pages";

/** The text, which is no text box while nobody can write. */
const text = (page: Page) => page.locator('.pacetion-page[aria-label="Text"]');
const says = (page: Page, state: string) => expect(page.getByText(state, { exact: true })).toBeVisible();
const bar = (page: Page) => page.getByRole("status").filter({ hasText: /./ });
/** The texts of the blocks as everyone reads them who does not have the page open. */
const stored = async (page: Page) => {
  const { content } = (await (await page.request.get(`${api}/documents/page/${page.url().split("/").at(-1)}`)).json()) as { content: { content: { text: string }[] }[] };
  return content.map((block) => (Array.isArray(block.content) ? block.content.map((part) => part.text).join("") : ""));
};
/** Puts the cursor at the end of the block with this text. */
const writeAfter = async (page: Page, start: string) => {
  const block = text(page).getByText(start);
  // A long text has several lines, and the key only goes to the end of one.
  await block.click({ position: { x: 4, y: (await block.boundingBox())!.height - 6 } });
  await page.keyboard.press("End");
};
const openPage = async (page: Page, title: string) => {
  await page.goto(list);
  await expect(page.getByRole("textbox", { name: "Title" })).toBeVisible();
  await page.getByRole("navigation", { name: "Pages" }).getByRole("link", { name: title }).click();
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(title);
  await expect(text(page)).toHaveAttribute("contenteditable", "true");
};
const newTab = async (context: BrowserContext, title: string) => {
  const page = await context.newPage();
  await openPage(page, title);
  return page;
};

test("a page is written with the keyboard", async ({ page }) => {
  await signIn(page, rafi);
  const created = await page.request.post(`${api}/projects`, { data: { name: "Guidelines", identifier: "GUI" } });
  expect(created.status()).toBe(201);
  await page.goto("/acme-corp/projects/GUI");
  await page.getByRole("navigation", { name: "Project" }).getByRole("link", { name: "Pages" }).click();
  await expect(heading(page, "Write the first page")).toBeVisible();
  await capture(page, "pages-empty");

  await page.getByRole("main").getByRole("button", { name: "New page" }).last().click();
  const title = page.getByRole("textbox", { name: "Title" });
  await expect(title).toBeFocused();
  await expect(text(page)).toHaveAttribute("contenteditable", "true");
  await page.keyboard.type("Empty state guidelines");
  await page.keyboard.press("Enter");
  await expect(text(page)).toBeFocused();
  await page.keyboard.type("Empty states are the first thing a new team sees. They should explain what belongs here, why it matters, and give exactly one obvious next step.");
  await page.keyboard.press("Enter");
  await page.keyboard.type("/");
  const menu = page.getByRole("listbox", { name: "Blocks" });
  await expect(menu.getByRole("option")).toHaveCount(12);
  await capture(page, "pages-new-block-menu");
  await page.keyboard.type("heading");
  await expect(menu.getByRole("option")).toHaveCount(3);
  await page.keyboard.press("ArrowDown");
  await expect(menu.getByRole("option", { name: "Heading 2" })).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Enter");
  await expect(menu).toHaveCount(0);
  await page.keyboard.type("Principles");
  await page.keyboard.press("Enter");
  await page.keyboard.type("Say what goes here, in the user's words.");
  await page.keyboard.press("Enter");
  await page.keyboard.type("/bullet");
  await page.keyboard.press("Enter");
  for (const point of ["Offer one primary action and at most one secondary link.", "Use the same illustration size everywhere (96 px).", "Never blame the user for an empty list."]) {
    await page.keyboard.type(point);
    await page.keyboard.press("Enter");
  }
  await page.keyboard.press("Enter");
  await page.keyboard.type("/check");
  await page.keyboard.press("Enter");
  await page.keyboard.type("Audit existing empty states");
  await page.keyboard.press("Enter");
  await page.keyboard.type("Skeleton component for cards and rows");
  await text(page).getByRole("checkbox").first().check();
  await says(page, "Saved");
  await expect.poll(() => stored(page)).toContain("Skeleton component for cards and rows");

  // The tools for a selection, without a pointer.
  await writeAfter(page, "Say what goes here");
  await page.keyboard.press("Shift+Home");
  const tools = page.getByRole("toolbar", { name: "Formatting" });
  await expect(tools).toBeVisible();
  await capture(page, "pages-toolbar");
  await page.keyboard.press("Alt+F10");
  await expect(tools.locator(":focus")).toHaveCount(1);
  await tools.getByRole("button", { name: "Bold" }).focus();
  await page.keyboard.press("Enter");
  await expect(text(page).locator("strong")).toHaveText("Say what goes here, in the user's words.");
  await expect(text(page)).toBeFocused();
  await page.keyboard.press("ArrowRight");
  await expect(tools).toHaveCount(0);
  await says(page, "Saved");

  await page.reload();
  await expect(text(page).locator("strong")).toHaveText("Say what goes here, in the user's words.");
  await expect(text(page).getByRole("checkbox").first()).toBeChecked();
  await expect(text(page)).toHaveAttribute("contenteditable", "true");
  await capture(page, "pages-editor", 1100);

  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(list);
  await expect(page.getByRole("main").getByRole("link", { name: "Empty state guidelines" })).toBeVisible();
  await page.emulateMedia({ colorScheme: "light" });
  await page.screenshot({ path: "test-results/screens/pages-list-390-light.png" });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.screenshot({ path: "test-results/screens/pages-list-390-dark.png" });
});

test("two people write one page, also while one of them has no connection", async ({ page, baseURL }) => {
  test.setTimeout(120_000);
  await signIn(page, rafi);
  await openPage(page, "Empty state guidelines");
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, priya);
  await openPage(other, "Empty state guidelines");
  await expect(page.getByRole("list", { name: "Also here" })).toContainText("Priya Nair");
  await writeAfter(other, "Offer one primary");
  await expect(text(page).getByText("Priya Nair")).toBeVisible();
  await writeAfter(page, "Use the same illustration");

  // Both type into the same line at once.
  await other.keyboard.press("ArrowDown");
  await other.keyboard.press("End");
  await Promise.all([page.keyboard.type(" Rafi was here.", { delay: 20 }), other.keyboard.type(" Priya too.", { delay: 20 })]);
  const lineOf = (who: Page) => text(who).getByRole("listitem").nth(1).or(text(who).locator('[data-content-type="bulletListItem"]').nth(1)).first();
  const letters = (line: string) => [...line.replace(/\s|Priya Nair|Rafi Pratama|⁠/g, "")].toSorted().join("");
  const wanted = letters("Use the same illustration size everywhere (96 px). Rafi was here. Priya too.");
  for (const who of [page, other]) await expect.poll(async () => letters((await lineOf(who).textContent())!)).toBe(wanted);
  await says(page, "Saved");
  await says(other, "Saved");
  await capture(page, "pages-together");
  await expect.poll(async () => (await stored(page)).map(letters)).toContain(wanted);

  await page.context().setOffline(true);
  await expect(bar(page)).toContainText("You are offline. Keep writing: your changes are kept in this browser");
  await writeAfter(page, "Never blame");
  await page.keyboard.type(" Written without a connection.");
  await says(page, "Saved in this browser");
  await capture(page, "pages-offline");
  await writeAfter(other, "Empty states are");
  await other.keyboard.type(" Written in the meantime.");
  await says(other, "Saved");
  await expect(text(page)).not.toContainText("Written in the meantime.");
  await expect(text(other)).not.toContainText("Written without a connection.");

  await page.context().setOffline(false);
  for (const who of [page, other]) {
    await expect(text(who)).toContainText("Never blame the user for an empty list. Written without a connection.", { timeout: 45_000 });
    await expect(text(who)).toContainText("obvious next step. Written in the meantime.");
    await says(who, "Saved");
  }
  await expect(bar(page)).toHaveCount(0);
  await other.context().close();
});

test("what somebody typed offline waits in the browser, and only for them", async ({ page, baseURL }) => {
  test.setTimeout(120_000);
  const mine = await secondBrowser(page, baseURL!);
  const context = mine.context();
  await signIn(mine, rafi);
  await openPage(mine, "Empty state guidelines");
  await context.setOffline(true);
  await expect(bar(mine)).toContainText("You are offline");
  await writeAfter(mine, "Never blame");
  await mine.keyboard.type(" Only in this browser.");
  await says(mine, "Saved in this browser");

  // Nobody logs out without knowing what that costs.
  await mine.getByRole("button", { name: "Account of Rafi Pratama" }).click();
  await mine.getByRole("button", { name: "Log out" }).click();
  await expect(mine.getByRole("dialog")).toContainText("It will be lost.");
  await mine.getByRole("dialog").getByRole("button", { name: "Stay" }).click();
  await mine.close();

  // Somebody else uses the same browser, after the session of the first one has ended.
  await context.setOffline(false);
  await context.clearCookies();
  const hers = await context.newPage();
  await signIn(hers, priya);
  await openPage(hers, "Empty state guidelines");
  await says(hers, "Saved");
  await expect(text(hers)).toContainText("Written without a connection.");
  await expect(text(hers)).not.toContainText("Only in this browser.");
  await context.clearCookies();
  await signIn(hers, rafi);
  const again = await newTab(context, "Empty state guidelines");
  await expect(text(again)).toContainText("Only in this browser.");
  await says(again, "Saved");
  await expect.poll(async () => (await stored(again)).join()).toContain("Only in this browser.");
  await context.close();
});

test("without the collab service, pages can be read and everything else works", async ({ page }) => {
  test.setTimeout(180_000);
  await signIn(page, rafi);
  await openPage(page, "Empty state guidelines");
  await writeAfter(page, "Never blame");
  await page.keyboard.type(" Right before the end.");
  await says(page, "Saved");
  compose("kill", "collab");
  await expect(bar(page)).toContainText("Editing is paused while Pacetion reconnects. You can still read this page.");
  await expect(text(page)).toHaveAttribute("contenteditable", "false");

  // Somebody who opens the page now can read it too, with what was saved last.
  await page.reload();
  await expect(bar(page)).toContainText("Editing is paused");
  await expect(text(page)).toContainText("Right before the end.");
  await capture(page, "page-paused");
  expect((await page.request.get("/healthz")).status()).toBe(200);
  expect(compose("ps", "--format", "{{.Health}}", "app").trim()).toBe("healthy");
  const id = page.url().split("/").at(-1);
  const { version, schema_version, content } = (await (await page.request.get(`${api}/documents/page/${id}`)).json()) as Record<string, unknown>;
  expect((await page.request.put(`${api}/documents/page/${id}`, { data: { version, schema_version, content } })).status()).toBe(503);
  await page.goto("/acme-corp/projects/GUI/work-items");
  await expect(heading(page, "No work items yet")).toBeVisible();

  await openPageForReading(page);
  compose("up", "--detach", "--wait", "collab");
  await expect(bar(page)).toHaveCount(0, { timeout: 45_000 });
  await expect(text(page)).toHaveAttribute("contenteditable", "true");
  await writeAfter(page, "Never blame");
  await page.keyboard.type(" And after it.");
  await says(page, "Saved");
  await expect.poll(async () => (await stored(page)).join()).toContain("Right before the end. And after it.");
});

const openPageForReading = async (page: Page) => {
  await page.goto(list);
  await expect(bar(page)).toContainText("Editing is paused");
  await expect(text(page)).toContainText("Right before the end.");
};

test("an old editor and an archived project only show the page", async ({ page }) => {
  await signIn(page, rafi);
  await page.route("**/documents/page/*/open", (route) =>
    route.fulfill({ status: 409, contentType: "application/problem+json", json: { code: "editor_outdated", title: "Conflict", status: 409, detail: "Reload." } }),
  );
  await page.goto(list);
  await expect(bar(page)).toContainText("Pacetion was updated. Reload to keep editing this page.");
  await expect(text(page)).toHaveAttribute("contenteditable", "false");
  await capture(page, "pages-reload");
  await page.unroute("**/documents/page/*/open");
  await bar(page).getByRole("button", { name: "Reload" }).click();
  await expect(text(page)).toHaveAttribute("contenteditable", "true");

  // Open pages learn of it.
  expect((await page.request.post(`${api}/projects/GUI/archive`)).ok()).toBe(true);
  await expect(bar(page)).toContainText("This project is archived. You can read its pages, but not change them.");
  await expect(text(page)).toHaveAttribute("contenteditable", "false");
  await expect(text(page)).toContainText("Right before the end.");
  await expect(page.getByRole("button", { name: "New page" })).toHaveCount(0);
  await expect(page.getByRole("navigation", { name: "Acme" }).getByRole("link", { name: "Guidelines" })).toHaveCount(0);
  await capture(page, "pages-read-only");
});
