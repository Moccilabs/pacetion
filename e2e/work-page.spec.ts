import { expect, type Page, test } from "@playwright/test";
import { capture, heading, runInOrder, schemaVersion, secondBrowser, signIn, wordsOf } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const priya = "priya@company.com";
const api = "/api/v1/workspaces/acme-corp";
const address = (number: number) => `/acme-corp/work-items/DET-${number}`;

const send = async <T>(page: Page, method: "post" | "patch" | "put", path: string, data: object, status = 201) => {
  const answer = await page.request[method](api + path, { data });
  expect(answer.status(), await answer.text()).toBe(status);
  return (status === 204 ? undefined : await answer.json()) as T;
};
/** The items of a list by their name. */
const ids = async (page: Page, path: string, name = "name", id = "id") => {
  const { items } = (await (await page.request.get(api + path)).json()) as { items: Record<string, string>[] };
  return Object.fromEntries(items.map((item) => [item[name], item[id]!]));
};
const choose = async (page: Page, field: string, choice: string) => {
  await page.getByRole("button", { name: field, exact: true }).click();
  await page.locator("section:popover-open").getByRole("button", { name: choice, exact: true }).click();
};
/** The description, which is no text box while nobody can write. */
const editor = (page: Page) => page.getByLabel("Description", { exact: true });
/** Puts the cursor at the end of the description, without a pointer. */
const beginEditing = async (page: Page) => {
  await expect(editor(page)).toHaveAttribute("contenteditable", "true");
  await editor(page).focus();
  await page.keyboard.press("Control+End");
};
const says = (page: Page, state: string) => expect(page.getByText(state, { exact: true })).toBeVisible();

test("two people write one description, and nobody has to save it", async ({ page, baseURL }) => {
  test.setTimeout(90_000);
  await signIn(page, rafi);
  await send(page, "post", "/projects", { name: "Detail pages", identifier: "DET" });
  const statuses = await ids(page, "/projects/DET/statuses");
  const labels = await ids(page, "/labels?group=area");
  const people = await ids(page, "/projects/DET/people", "name", "user_id");
  const create = (title: string, fields: object = {}) => send<{ id: string }>(page, "post", "/projects/DET/work-items", { title, priority: "none", ...fields });
  const main = await create("Loading state guidelines for empty and error screens", {
    status_id: statuses["Not started"],
    priority: "high",
    due_date: "2026-11-12",
    estimate: 5,
    label_ids: Object.values(labels).slice(0, 2),
  });
  for (const [title, status, person] of [
    ["Audit existing empty states", "Completed", "Rafi Pratama"],
    ["Skeleton component for cards and rows", "Completed", "Priya Nair"],
    ["Error state copy and Retry pattern", "Working on", "Priya Nair"],
    ["Document patterns in the design system", "Not started", "Priya Nair"],
  ] as const) {
    await create(title, { parent_id: main.id, status_id: statuses[status], assignee_id: people[person] });
  }
  for (const [title, status] of [
    ["Fix avatar stack overflow", "Working on"],
    ["Onboarding empty state", "Not started"],
  ] as const) {
    const { id } = await create(title, { status_id: statuses[status] });
    await send(page, "post", "/work-items/DET-1/links", { item: id }, 204);
  }

  // Lists load nothing of the editor.
  const scripts: string[] = [];
  page.on("request", (request) => request.resourceType() === "script" && scripts.push(request.url()));
  await page.goto("/acme-corp/projects/DET/work-items?group=priority");
  await expect(page.getByRole("link", { name: "Loading state guidelines for empty and error screens" })).toBeVisible();
  expect(scripts.filter((url) => url.includes("editor") || url.includes("shared"))).toEqual([]);
  await page.getByRole("link", { name: "Loading state guidelines for empty and error screens" }).click();
  await expect(heading(page, "Loading state guidelines for empty and error screens")).toBeVisible();
  await expect(page.getByText("1 of 7")).toBeVisible();

  await expect(editor(page)).toHaveAttribute("contenteditable", "true");
  await capture(page, "work-page-empty-description");
  await editor(page).click();
  await page.keyboard.type(
    "Define one consistent pattern for loading, empty and error states across the dashboard, work items and cycles. Every data-driven card should show a skeleton while fetching, a helpful empty state with a primary action, and a recoverable error message.",
  );
  await page.keyboard.press("Enter");
  await page.keyboard.type("- Skeletons match the final card layout (radius, padding, row height).");
  for (const point of ["Empty states use one illustration size and one primary action.", "Errors explain what happened and offer Retry."]) {
    await page.keyboard.press("Enter");
    await page.keyboard.type(point);
  }
  await says(page, "Saved");

  // Both write at once, and see where the other one is.
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, priya);
  await other.goto(address(1));
  await expect(editor(other)).toContainText("Errors explain what happened and offer Retry.");
  await beginEditing(other);
  await expect(editor(page).getByText("Priya Nair")).toBeVisible();
  await beginEditing(page);
  await page.keyboard.press("Control+Home");
  await Promise.all([page.keyboard.type("Mine. ", { delay: 20 }), other.keyboard.type(" Hers.", { delay: 20 })]);
  for (const who of [page, other]) {
    await expect.poll(() => wordsOf(editor(who))).toMatch(/^Mine\. Define one consistent pattern.*offer Retry\. Hers\.$/s);
  }
  await capture(page, "work-page-together", 1290);
  // The name at the cursor of the other person stays inside the text, also at the end of a line.
  await page.setViewportSize({ width: 390, height: 844 });
  const name = editor(page).locator(".text-cursor-label");
  await expect.poll(() => name.evaluate((label) => label.getBoundingClientRect().right <= label.closest(".pacetion-editor")!.getBoundingClientRect().right)).toBe(true);
  await page.setViewportSize({ width: 1440, height: 900 });
  for (const who of [page, other]) await says(who, "Saved");

  // A change through the API needs the present version, and everyone who has the text open sees it.
  type Text = { version: number; content: { type: string }[] };
  const document = `/documents/work_item/${main.id}`;
  const { version, content } = (await (await page.request.get(api + document)).json()) as Text;
  const old = { version: version - 1, schema_version: schemaVersion, content: [] };
  await send(page, "put", document, old, 409);
  await send(page, "put", document, { version, schema_version: schemaVersion, content: content.slice(0, 3) }, 200);
  for (const who of [page, other]) {
    await expect.poll(() => wordsOf(editor(who))).toMatch(/^Mine\. Define one consistent pattern.*one primary action\.$/s);
  }
  // The cursor is where it was, because its line has not changed.
  for (const _ of "Mine. ") await page.keyboard.press("Backspace");
  await expect.poll(() => wordsOf(editor(other))).toMatch(/^Define one consistent pattern/);
  await beginEditing(other);
  await other.keyboard.press("Enter");
  await other.keyboard.type("Errors explain what happened and offer Retry.");
  await says(other, "Saved");
  await page.reload();
  const list = page.getByRole("main").getByText(/^Skeletons match|^Empty states use|^Errors explain/);
  await expect(list).toHaveCount(3);
  await other.context().close();
});

test("people talk about a work item, and its page looks like the design", async ({ page, baseURL }) => {
  test.setTimeout(60_000);
  await signIn(page, rafi);
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, priya);
  await other.goto(address(1));
  await page.goto("/acme-corp/projects/DET/work-items?group=priority");
  await page.getByRole("link", { name: /^Loading state guidelines/ }).click();

  await choose(page, "Assignee: nobody", "Priya Nair");
  await choose(other, "Status: Not started", "Working on");
  await expect(page.getByRole("button", { name: "Status: Working on" })).toBeVisible();
  await expect(page.getByText("Priya Nair changed status from Not started to Working on")).toBeVisible();

  // Without a pointer: the text, the person and the button.
  const field = page.getByRole("textbox", { name: "Comment" });
  await field.focus();
  await page.keyboard.type("Can we reuse the skeleton from the dashboard cards here, @pri");
  await expect(page.getByRole("option", { name: "Priya Nair" })).toBeVisible();
  await page.screenshot({ path: "test-results/screens/work-page-mention-1440-light.png" });
  await page.keyboard.press("Enter");
  await page.keyboard.type("? It already matches the card radius.");
  for (const _ of ["Attach files", "Mention someone", "Comment"]) await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Comment", exact: true })).toBeFocused();
  await page.keyboard.press("Enter");
  // The other page shows it at once, with the name of the person who reads it.
  await expect(other.getByText("@Priya Nair")).toBeVisible();
  await expect(field).toHaveValue("");

  await other.getByRole("textbox", { name: "Comment" }).fill("Yes — I'll extract it into a Skeleton component. <b>Sharing</b> the first pass at https://example.com/skeleton.");
  await other.keyboard.press("Control+Enter");
  await expect(page.getByText("<b>Sharing</b>")).toBeVisible();
  await expect(page.getByRole("link", { name: "https://example.com/skeleton", exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Actions for the comment by Rafi Pratama" })).toBeVisible();
  await expect(other.getByRole("button", { name: "Actions for the comment by Rafi Pratama" })).toHaveCount(0);
  await other.context().close();

  await expect(page.getByText("2 / 4")).toBeVisible();
  await page.getByRole("main").evaluate((main) => [main, ...main.querySelectorAll("*")].forEach((box) => box.scrollTo({ top: 0, behavior: "instant" })));
  await capture(page, "work-page", 1290);
  await page.setViewportSize({ width: 390, height: 2300 });
  await page.screenshot({ path: "test-results/screens/work-page-390-whole.png" });
  await page.setViewportSize({ width: 1440, height: 900 });

  await page.getByRole("button", { name: "History", exact: true }).click();
  await expect(page.getByText("<b>Sharing</b>")).toHaveCount(0);
  await expect(page.getByText("Rafi Pratama assigned Priya Nair")).toBeVisible();
  // Everything that somebody types within ten minutes is one entry.
  for (const name of ["Priya Nair", "Rafi Pratama"]) await expect(page.getByText(`${name} changed the description`)).toHaveCount(1);

  // The counts in the list and on the board.
  await page.goto("/acme-corp/projects/DET/work-items");
  await expect(page.getByRole("row", { name: /DET-1 / }).getByTitle("2 comments")).toBeVisible();
  await capture(page, "work-page-list");
  await page.goto("/acme-corp/projects/DET/work-items?layout=board");
  const card = page.getByRole("listitem").filter({ hasText: "DET-1" });
  await expect(card.getByTitle("2 of 4 sub-tasks done")).toBeVisible();
  await capture(page, "work-page-board");
  // Dragging a card by its title does not open it, a click does.
  const title = page.getByRole("button", { name: "Onboarding empty state" });
  const [from, to] = [(await title.boundingBox())!, (await page.getByRole("region", { name: "Working on" }).boundingBox())!];
  await page.mouse.move(from.x + 10, from.y + 5);
  await page.mouse.down();
  await page.mouse.move(to.x + 60, to.y + 80, { steps: 5 });
  await page.mouse.up();
  await expect(page.getByRole("region", { name: "Working on" }).getByRole("button", { name: "Onboarding empty state" })).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/acme-corp/projects/DET/work-items");
  await page.getByRole("button", { name: "Onboarding empty state" }).click();
  await expect(heading(page, "Onboarding empty state")).toBeVisible();
});

test("the page works without a pointer, and keeps what is not saved", async ({ page }) => {
  test.setTimeout(90_000);
  await signIn(page, rafi);
  await page.goto("/acme-corp/projects/DET/work-items?layout=board");
  await page.getByRole("button", { name: "Error state copy and Retry pattern" }).focus();
  await page.keyboard.press("Enter");
  await expect(heading(page, "Error state copy and Retry pattern")).toBeVisible();

  await beginEditing(page);
  await page.keyboard.type("/heading 2");
  const menu = page.getByRole("listbox", { name: "Blocks" });
  await expect(menu.getByRole("option", { name: "Heading 2" })).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Enter");
  await expect(menu).toHaveCount(0);
  await page.keyboard.type("Steps");
  await expect(editor(page).locator("h2")).toHaveText("Steps");
  await page.keyboard.press("Enter");
  await page.keyboard.type("[] Write it down");
  await page.keyboard.press("Enter");
  await page.keyboard.press("Tab");
  await page.keyboard.type("with ");
  await page.keyboard.press("Control+b");
  await page.keyboard.type("care");
  await page.keyboard.press("Control+b");
  await page.keyboard.press("Enter");
  await page.keyboard.press("Enter");
  await page.keyboard.press("Enter");
  await page.keyboard.type("1. See the guide");
  for (const _ of "guide") await page.keyboard.press("Shift+ArrowLeft");
  const tools = page.getByRole("toolbar", { name: "Formatting" });
  await expect(tools).toBeVisible();
  await page.keyboard.press("Alt+F10");
  await expect(tools.locator(":focus")).toHaveCount(1);
  await tools.getByRole("button", { name: "Link", exact: true }).focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("textbox", { name: "Address of the link" })).toBeFocused();
  await page.keyboard.type("javascript:alert(1)");
  await page.keyboard.press("Enter");
  await expect(page.getByText("Use an address that starts with https, http or mailto.")).toBeVisible();
  await page.getByRole("textbox", { name: "Address of the link" }).fill("example.com/guide");
  await page.keyboard.press("Enter");
  await expect(editor(page).getByRole("link", { name: "guide" })).toHaveAttribute("href", "https://example.com/guide");
  await capture(page, "work-page-editor", 1100);
  // Tab belongs to lists, so another key leads out of the text.
  await beginEditing(page);
  await page.keyboard.press("Escape");
  await expect(page.getByRole("button", { name: "Type / for blocks, @ to mention" })).toBeFocused();
  await says(page, "Saved");

  // Neither a link nor the browser takes a comment away without a question.
  await page.getByRole("textbox", { name: "Comment" }).fill("Not sent yet");
  await page.getByRole("link", { name: "Work items" }).first().click();
  const question = page.getByRole("dialog", { name: "Leave this page?" });
  await expect(question).toBeVisible();
  await capture(page, "work-page-leave");
  await question.getByRole("button", { name: "Keep editing" }).click();
  await expect(page.getByRole("textbox", { name: "Comment" })).toHaveValue("Not sent yet");
  const asked = page.waitForEvent("dialog");
  const closing = page.close({ runBeforeUnload: true });
  const dialog = await asked;
  expect(dialog.type()).toBe("beforeunload");
  await dialog.dismiss();
  await closing;
  await page.getByRole("textbox", { name: "Comment" }).fill("");

  await page.reload();
  await expect(editor(page)).toHaveAttribute("contenteditable", "true");
  await expect(editor(page).getByRole("heading", { name: "Steps" })).toBeVisible();
  await expect(editor(page)).toContainText("with care");
  await expect(editor(page).locator("strong")).toHaveText("care");
  await expect(editor(page).getByRole("link", { name: "guide" })).toHaveAttribute("href", "https://example.com/guide");
  await expect(editor(page).getByRole("checkbox").first()).toBeVisible();
  await capture(page, "work-page-formatted", 1100);
});

test("a work item is archived and restored on its page", async ({ page }) => {
  await signIn(page, rafi);
  await page.goto(address(7));
  // Opened by its address, it is in no list.
  await expect(heading(page, "Onboarding empty state")).toBeVisible();
  await expect(page.getByRole("link", { name: /^(Next|Previous): / })).toHaveCount(0);
  await page.getByRole("button", { name: "Actions for DET-7" }).click();
  await page.getByRole("button", { name: "Archive" }).click();
  await expect(page.getByText("This work item is archived")).toBeVisible();
  await capture(page, "work-page-archived");
  await page.getByRole("button", { name: "Restore" }).click();
  await expect(page.getByText("This work item is archived")).toHaveCount(0);
  await expect(editor(page)).toHaveAttribute("contenteditable", "true");
  const gone = await page.goto(address(99));
  expect(gone!.status()).toBe(200);
  await expect(heading(page, "This page wandered off")).toBeVisible();
});
