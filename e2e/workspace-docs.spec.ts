import { execFileSync } from "node:child_process";
import { expect, type Locator, type Page, test } from "@playwright/test";
import { capture, compose, drawPicture, heading, isShown, password, runInOrder, secondBrowser, signIn, sql } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const mei = "mei@meadow.example";
const api = "/api/v1/workspaces/meadow";
const site = "/meadow/projects/WEB/pages";

const send = async <T = { id: string }>(page: Page, method: "get" | "post" | "patch" | "put", path: string, data?: object) => {
  const answer = await page.request[method](path, data && { data });
  expect(answer.ok(), await answer.text()).toBe(true);
  return (answer.status() === 204 ? undefined : await answer.json()) as T;
};
const text = (page: Page) => page.locator('.pacetion-page[aria-label="Text"]');
const panel = (page: Page) => page.getByRole("navigation", { name: "Pages" });
const all = (page: Page) => panel(page).getByRole("region", { name: "All pages" });
const row = (page: Page, title: string) => all(page).getByRole("link", { name: title, exact: true });
/** The rows of the tree, with a ">" for each page that they are below. */
const tree = (page: Page) =>
  all(page)
    .locator("[data-tree-page]")
    .evaluateAll((links) =>
      // One that has just left the page has no place.
      links.filter((link) => link.isConnected).map((link) => {
        let depth = -2;
        for (let list = link.closest("ul"); list; list = list.parentElement!.closest("ul")) depth++;
        return ">".repeat(depth + 1) + link.querySelector("span")!.textContent;
      }),
    );
const canWrite = (page: Page) => expect(text(page)).toHaveAttribute("contenteditable", "true");
const openPage = async (page: Page, title: string) => {
  await page.goto(site);
  await row(page, title).click();
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(title);
  await canWrite(page);
};
/** Opens the menu of a page in the tree and chooses something. */
const choose = async (page: Page, title: string, action: string) => {
  const line = all(page).getByRole("button", { name: `Actions for ${title}`, exact: true });
  await line.focus();
  await page.keyboard.press("Enter");
  await page.locator(":popover-open").getByRole("button", { name: action, exact: true }).click();
};
/** Pastes a text or files, such as a screenshot. */
const paste = (target: Locator, plain: string, files: { name: string; type: string; content: Buffer }[] = []) =>
  target.evaluate(
    (element, { text, list }) => {
      const clipboardData = new DataTransfer();
      if (text) clipboardData.setData("text/plain", text);
      for (const { name, type, content } of list) clipboardData.items.add(new File([Uint8Array.from(atob(content), (c) => c.charCodeAt(0))], name, { type }));
      element.dispatchEvent(new ClipboardEvent("paste", { clipboardData, bubbles: true, cancelable: true }));
    },
    { text: plain, list: files.map(({ name, type, content }) => ({ name, type, content: content.toString("base64") })) },
  );
const start = ["Product requirements", "Design system", "Color & tokens", "Engineering", "Meeting notes", "Onboarding checklist", "Release notes", "Empty state guidelines", "Iconography", "Sprint 14 notes"];

test("pages get their places by keyboard, by dragging and from the menu", async ({ page, baseURL }) => {
  test.setTimeout(180_000);
  await signIn(page, rafi);
  await send(page, "post", "/api/v1/workspaces", { name: "Meadow", slug: "meadow" });
  await page.goto("/meadow/docs");
  await expect(heading(page, "No pages yet")).toBeVisible();
  await capture(page, "docs-empty");
  await send(page, "post", `${api}/projects`, { name: "Website", identifier: "WEB" });
  await send(page, "post", `${api}/projects`, { name: "Handbook", identifier: "HBK" });
  const { url } = await send<{ url: string }>(page, "put", `${api}/join-link`, {});
  const other = await secondBrowser(page, baseURL!);
  await send(other, "post", "/api/v1/auth/register", { token: url.split("/").at(-1), name: "Mei Kurniawan", email: mei, password });
  for (const title of start) await send(page, "post", `${api}/projects/WEB/pages`, { title });

  await page.goto(site);
  await expect.poll(() => tree(page)).toEqual(start);
  await other.goto(site);
  await expect.poll(() => tree(other)).toEqual(start);

  // With the keyboard: into the page above, which others see at once.
  await row(page, "Color & tokens").focus();
  await page.keyboard.press("Alt+ArrowRight");
  await expect.poll(() => tree(page)).toContain(">Color & tokens");
  await expect(panel(page).getByRole("status")).toHaveText("“Color & tokens” is below “Design system” now, 1 of 1.");
  await expect(row(page, "Color & tokens")).toBeFocused();
  await expect.poll(() => tree(other), { timeout: 5_000 }).toContain(">Color & tokens");

  // By dragging: onto a page, and between two.
  await row(page, "Iconography").dragTo(row(page, "Design system"));
  await expect.poll(() => tree(page)).toContain(">Iconography");
  await row(page, "Empty state guidelines").dragTo(row(page, "Color & tokens"), { targetPosition: { x: 40, y: 2 } });
  await expect.poll(async () => (await tree(page)).slice(1, 5)).toEqual(["Design system", ">Empty state guidelines", ">Color & tokens", ">Iconography"]);

  // From the menu, to a place among the others.
  await choose(page, "Color & tokens", "Move…");
  const dialog = page.getByRole("dialog", { name: "Move “Color & tokens”" });
  await expect(dialog.getByRole("radio", { name: /Design system/ })).toBeChecked();
  await dialog.getByText("Engineering").click();
  await capture(page, "pages-move");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await choose(page, "Sprint 14 notes", "Move…");
  await page.getByRole("dialog").getByRole("combobox", { name: "Place" }).selectOption("After “Product requirements”");
  await page.getByRole("dialog").getByRole("button", { name: "Move", exact: true }).click();
  await expect(page.getByText("“Sprint 14 notes” is at the top of the project now, 2 of 7.")).toBeVisible();
  const placed = ["Product requirements", "Sprint 14 notes", "Design system", ">Empty state guidelines", ">Color & tokens", ">Iconography", "Engineering", "Meeting notes", "Onboarding checklist", "Release notes"];
  await expect.poll(() => tree(page)).toEqual(placed);
  await expect.poll(() => tree(other)).toEqual(placed);
  await page.reload();
  await expect.poll(() => tree(page)).toEqual(placed);

  // Favorites are only for the one who chose them.
  await choose(page, "Product requirements", "Add to favorites");
  await choose(page, "Sprint 14 notes", "Add to favorites");
  await expect(panel(page).getByRole("region", { name: "Favorites" }).getByRole("link")).toHaveCount(2);
  await other.reload();
  await expect.poll(() => tree(other)).toEqual(placed);
  await expect(panel(other).getByRole("region", { name: "Favorites" })).toHaveCount(0);

  const field = panel(page).getByRole("searchbox", { name: "Search pages" });
  await field.fill("guide");
  await expect(panel(page).getByRole("list", { name: "Pages found" }).getByRole("link")).toHaveText(["Empty state guidelinesDesign system"]);
  await field.fill("budget");
  await capture(page, "pages-search-empty");
  await page.getByRole("button", { name: "Clear search" }).click();
  await expect(field).toBeFocused();
  await other.context().close();
});

test("a page mentions people and work items, and has images", async ({ page, baseURL }) => {
  test.setTimeout(240_000);
  await signIn(page, rafi);
  const { items: statuses } = await send<{ items: { id: string; name: string }[] }>(page, "get", `${api}/projects/WEB/statuses`);
  const me = await send(page, "get", "/api/v1/me");
  const item = await send<{ code: string }>(page, "post", `${api}/projects/WEB/work-items`, { title: "Loading state guidelines for empty and error screens", assignee_id: me.id, status_id: statuses.find(({ name }) => name === "Working on")!.id });
  const next = await send<{ id: string; version: number }>(page, "post", `${api}/projects/WEB/work-items`, { title: "Onboarding empty state" });
  await send(page, "post", `${api}/projects`, { name: "Salaries", identifier: "SAL", visibility: "private" });
  const secret = await send<{ code: string }>(page, "post", `${api}/projects/SAL/work-items`, { title: "Raise for everyone" });

  await openPage(page, "Empty state guidelines");
  await text(page).click();
  await page.keyboard.type("Empty states are the first thing a new team sees. They should explain what belongs here, why it matters, and give exactly one obvious next step.");
  await page.keyboard.press("Enter");
  const pasteAddress = (code: string) => paste(text(page), `${baseURL}/meadow/work-items/${code}`);
  // An address in a line of its own becomes a card.
  await pasteAddress(item.code);
  const card = text(page).getByRole("link", { name: /Loading state guidelines/ });
  await expect(card).toContainText("Working on");
  await page.keyboard.press("Enter");
  await page.keyboard.type("Reviewed with @mei");
  const menu = page.getByRole("listbox", { name: "People and work items" });
  await expect(menu.getByRole("option")).toHaveText([/Mei Kurniawan/]);
  for (let n = 0; n < 3; n++) await page.keyboard.press("Backspace");
  await page.keyboard.type("empty");
  await expect(menu.getByRole("option")).toHaveCount(2);
  await capture(page, "pages-mention-menu");
  for (let n = 0; n < 5; n++) await page.keyboard.press("Backspace");
  await page.keyboard.type("mei");
  await expect(menu.getByRole("option")).toHaveText([/Mei Kurniawan/]);
  await page.keyboard.press("Enter");
  await page.keyboard.type("for @onboarding");
  await expect(menu.getByRole("option", { name: /Onboarding empty state/ })).toBeVisible();
  await page.keyboard.press("Enter");
  await expect(text(page).getByRole("link", { name: /Onboarding empty state/ })).toBeVisible();
  await page.keyboard.press("Enter");
  await pasteAddress(secret.code);
  await expect(text(page).getByRole("link", { name: /Raise for everyone/ })).toBeVisible();
  await page.keyboard.press("Enter");

  // The image stands where the cursor is, while it is on its way too.
  const picture = await drawPicture(page, 640, 300, "#38bdf8", "#2563eb");
  let go = () => {};
  const waiting = new Promise<void>((resolve) => (go = resolve));
  await page.route("**/files?name=empty-board.png", async (route) => {
    await waiting;
    await route.continue();
  });
  await paste(text(page), "", [{ name: "empty-board.png", type: "image/png", content: picture }]);
  await expect(text(page).getByText(/^Uploading, /)).toBeVisible();
  await capture(page, "pages-image-uploading");
  go();
  const image = text(page).getByRole("img", { name: "empty-board.png" });
  await expect(image).toBeVisible();
  await expect.poll(() => isShown(image)).toBe(true);
  await paste(text(page), "", [{ name: "notes.pdf", type: "application/pdf", content: Buffer.from("%PDF") }]);
  await expect(text(page).getByText("This file is no image. Choose a PNG, JPEG, GIF or WebP image.")).toBeVisible();
  await text(page).getByRole("button", { name: "Remove" }).click();
  await expect(text(page)).toBeFocused();
  await page.keyboard.type("/callout");
  await page.keyboard.press("Enter");
  await expect(text(page).locator('[data-content-type="callout"]')).toBeVisible();
  await page.keyboard.type("If you need more than two sentences to explain an empty state, the feature probably needs onboarding instead.");
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await capture(page, "pages-image-and-links", 1300);

  // Mei hears of it once, and does not learn what she may not see.
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, mei);
  await other.goto("/meadow/inbox");
  const notice = other.getByRole("region", { name: "Notifications", exact: true }).getByRole("link", { name: /Rafi Pratama.*mentioned you.*Empty state guidelines/ });
  await expect(notice).toHaveCount(1, { timeout: 30_000 });
  await notice.click();
  const pane = other.getByRole("region", { name: "Notification", exact: true });
  await expect(pane.getByText("This work item is in a project that you can’t see.")).toBeVisible();
  await capture(other, "inbox-page", 1100);
  await pane.getByRole("link", { name: "Open page" }).click();
  await canWrite(other);
  await expect(text(other).getByText("@Mei Kurniawan")).toBeVisible();
  await expect(text(other).getByText("No access")).toBeVisible();
  await expect(text(other)).not.toContainText("Raise for everyone");
  expect(await other.content()).not.toContain(secret.code);
  await expect.poll(() => isShown(text(other).getByRole("img", { name: "empty-board.png" }))).toBe(true);
  // A work item keeps its place, and shows what it is called now.
  await send(page, "patch", `${api}/work-items/${next.id}`, { version: next.version, title: "Onboarding without a blank page" });
  await expect(text(other).getByRole("link", { name: /Onboarding without a blank page/ })).toBeVisible();
  await text(other).getByRole("link", { name: /Loading state guidelines/ }).click();
  await expect(other).toHaveURL(new RegExp(`/meadow/work-items/${item.code}$`));
  await other.context().close();
});

test("a page goes to the archive with everything below it, and comes back", async ({ page, baseURL }) => {
  test.setTimeout(180_000);
  await signIn(page, rafi);
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, mei);
  await openPage(other, "Empty state guidelines");
  await openPage(page, "Release notes");
  await capture(page, "pages-tree");
  const line = panel(page).getByRole("button", { name: "Actions for Color & tokens" });
  await line.focus();
  await page.keyboard.press("Enter");
  await expect(page.locator(":popover-open")).toBeVisible();
  await page.screenshot({ path: "test-results/screens/pages-page-menu-1440-light.png" });
  await page.keyboard.press("Escape");

  const before = await tree(page);
  await choose(page, "Design system", "Archive");
  const toast = page.getByText("Archived “Design system”");
  await expect(toast).toBeVisible();
  const left = before.filter((title) => title !== "Design system" && !title.startsWith(">"));
  await expect.poll(() => tree(page)).toEqual(left);
  // Whoever has one of them open learns of it.
  await expect(other.getByText("Error 404")).toBeVisible();
  await page.getByRole("button", { name: "Undo" }).click();
  await expect.poll(() => tree(page)).toEqual(before);

  await choose(page, "Design system", "Archive");
  await expect.poll(() => tree(page)).toEqual(left);
  await panel(page).getByRole("link", { name: /Trash/ }).click();
  await expect(page).toHaveURL(/\/meadow\/archive\?tab=pages$/);
  const archived = page.getByRole("list", { name: "Archived" }).getByRole("listitem");
  await expect(archived).toHaveCount(1);
  await capture(page, "archive-pages");
  await page.getByRole("button", { name: "Restore Design system" }).click();
  await expect(heading(page, "No archived pages")).toBeVisible();
  await openPage(page, "Empty state guidelines");
  await expect.poll(() => tree(page)).toEqual(before);
  await expect(text(page).getByRole("link", { name: /Onboarding without a blank page/ })).toBeVisible();
  await expect.poll(() => isShown(text(page).getByRole("img", { name: "empty-board.png" }))).toBe(true);
  await other.context().close();
});

test("Docs has the pages of all projects, and the export has every one of them", async ({ page }) => {
  test.setTimeout(120_000);
  await signIn(page, rafi);
  await send(page, "post", `${api}/projects/HBK/pages`, { title: "Product principles" });
  // Two pages with one name must not share a file.
  await send(page, "post", `${api}/projects/WEB/pages`, { title: "Release notes" });
  const put = await send(page, "post", `${api}/projects/WEB/pages`, { title: "Put away" });
  await send(page, "post", `${api}/pages/${put.id}/archive`);
  await page.goto("/meadow");
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Docs" }).click();
  await expect(heading(page, "Docs")).toBeVisible();
  await expect(page.getByRole("table").getByRole("row")).toHaveCount(start.length + 3);
  await expect(page.getByRole("region", { name: "Recently viewed" }).getByRole("link").first()).toContainText("Empty state guidelines");
  await capture(page, "docs");
  await page.getByRole("table").getByRole("link", { name: "Product principles" }).click();
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue("Product principles");

  await page.goto("/meadow/settings/import-export");
  await page.getByRole("button", { name: "Export workspace" }).click();
  const link = page.getByRole("region", { name: "History" }).getByRole("link", { name: /^Download the export of/ });
  await expect(link).toBeVisible({ timeout: 45_000 });
  const downloading = page.waitForEvent("download");
  await link.click();
  const path = "test-results/meadow.zip";
  await (await downloading).saveAs(path);
  const unzip = (...args: string[]) => execFileSync("unzip", args, { encoding: "utf8" });
  const names = unzip("-Z1", path).split("\n");
  const written = Number(sql("SELECT count(*) FROM pages p JOIN workspaces w ON w.id = p.workspace_id WHERE w.slug = 'meadow' AND p.archived_at IS NULL;"));
  expect(written).toBe(start.length + 2);
  for (const kind of ["md", "json"]) expect(names.filter((name) => name.startsWith("pages/") && name.endsWith(`.${kind}`))).toHaveLength(written);
  expect(names).toContain("pages/HBK/Product principles.md");
  expect(names).toContain("pages/WEB/Release notes (2).md");
  const markdown = unzip("-p", path, "pages/WEB/Empty state guidelines.md");
  expect(markdown).toContain("@Mei Kurniawan");
  expect(markdown).toContain("Onboarding without a blank page");
  expect(markdown).toContain("needs onboarding instead.");
  const file = /!\[empty-board\.png\]\(<\.\.\/\.\.\/(files\/[^>]+)>\)/.exec(markdown)![1]!;
  expect(names).toContain(file);
  expect(compose("ps", "--format", "{{.Health}}", "app").trim()).toBe("healthy");
});
