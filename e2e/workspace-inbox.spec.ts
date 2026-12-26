import { expect, type Page, test } from "@playwright/test";
import { capture, heading, pacetion, password, runInOrder, schemaVersion, secondBrowser, signIn, sql } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const jon = "jon@harbor.example";
const api = "/api/v1/workspaces/harbor";

const send = async <T>(page: Page, method: "post" | "patch" | "put", path: string, data: object) => {
  const answer = await page.request[method](path, { data });
  expect(answer.ok(), await answer.text()).toBe(true);
  return (answer.status() === 204 ? undefined : await answer.json()) as T;
};
type Item = { id: string; version: number };

const list = (page: Page) => page.getByRole("region", { name: "Notifications", exact: true });
const pane = (page: Page) => page.getByRole("region", { name: "Notification", exact: true });
const row = (page: Page, title: string) => list(page).getByRole("link").filter({ hasText: title });
const counts = (page: Page) => list(page).getByRole("tab").allTextContents();
const bell = (page: Page) => page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: /^Notifications/ });

/** Makes what somebody heard of a work item older, for the days in the list. */
const age = (workspace: string, title: string, interval: string) =>
  sql(`UPDATE notifications SET shown_at = now() - interval '${interval}' WHERE work_item_id = (SELECT id FROM work_items WHERE workspace_id = '${workspace}' AND title = '${title}');`);

test("somebody hears of a mention within two seconds, answers it and finishes it", async ({ page, baseURL }) => {
  test.setTimeout(240_000);
  await signIn(page, rafi);
  const workspace = await send<{ id: string }>(page, "post", "/api/v1/workspaces", { name: "Harbor", slug: "harbor" });
  const { url } = await send<{ url: string }>(page, "put", `${api}/join-link`, {});
  const join = async (name: string, email: string) => {
    const other = await secondBrowser(page, baseURL!);
    await send(other, "post", "/api/v1/auth/register", { token: url.split("/").at(-1), name, email, password });
    return other;
  };
  const me = (await (await page.request.get("/api/v1/me")).json()) as { id: string };
  await send(page, "post", `${api}/projects`, { name: "Website", identifier: "WEB" });
  const { items: statuses } = (await (await page.request.get(`${api}/projects/WEB/statuses`)).json()) as { items: { id: string; name: string }[] };
  const status = (name: string) => statuses.find((found) => found.name === name)!.id;
  const create = (by: Page, title: string, fields: object = {}) => send<Item>(by, "post", `${api}/projects/WEB/work-items`, { title, priority: "none", status_id: status("Not started"), ...fields });

  await page.goto("/harbor/inbox");
  await expect(heading(page, "You're all caught up")).toBeVisible();
  await capture(page, "inbox-empty");

  // Rafi follows what he has created.
  const ben = await join("Ben Kurnia", "ben.k@harbor.example");
  const review = await create(page, "Hiring pipeline review");
  await send(ben, "patch", `${api}/work-items/${review.id}`, { version: review.version, status_id: status("Completed") });
  const alex = await join("Alex Lim", "alex@harbor.example");
  const settings = await create(page, "Slack integration settings page");
  await send(alex, "patch", `${api}/work-items/${settings.id}`, { version: settings.version, status_id: status("Working on") });
  const maya = await join("Maya Arif", "maya@harbor.example");
  await create(maya, "Export work items to CSV", { priority: "medium", due_date: "2026-11-25", assignee_id: me.id });
  const priya = await join("Priya Nair", "priya@harbor.example");
  const guidelines = await create(page, "Loading state guidelines");
  await send(priya, "post", `${api}/work-items/${guidelines.id}/comments`, { body: "Sharing the first pass in the attachments above." });
  await expect(row(page, "Loading state guidelines")).toBeVisible();
  await expect.poll(() => counts(page)).toEqual(["All4", "Mentions0", "Assigned1", "Unread4"]);
  for (const [title, interval] of [
    ["Hiring pipeline review", "3 days"],
    ["Slack integration settings page", "1 day"],
    ["Export work items to CSV", "1 hour"],
    ["Loading state guidelines", "18 minutes"],
  ] as const) age(workspace.id, title, interval);

  // Jon writes in his browser. Rafi is on another page, and his badge changes without a reload.
  const writer = await join("Jon Dimas", jon);
  const empty = await create(writer, "Onboarding empty state", { priority: "medium", due_date: "2026-11-14" });
  await send(writer, "put", `${api}/documents/work_item/${empty.id}`, {
    version: 0,
    schema_version: schemaVersion,
    content: [
      {
        id: "p1",
        type: "paragraph",
        props: { textColor: "default", backgroundColor: "default", textAlignment: "left" },
        content: [{ type: "text", text: "First-run empty state for a brand-new workspace: headline, one-line explanation, primary CTA to create the first project and a secondary link to import.", styles: {} }],
        children: [],
      },
    ],
  });
  await send(maya, "post", `${api}/work-items/${empty.id}/comments`, { body: "Illustration is ready in the design file. Kept it to one size so it works for every empty state." });
  await page.goto("/harbor/projects");
  await expect(bell(page)).toHaveAccessibleName("Notifications, 4 unread");
  await writer.goto("/harbor/work-items/WEB-5");
  await writer.getByRole("textbox", { name: "Comment" }).pressSequentially("@Raf");
  await expect(writer.getByRole("option", { name: "Rafi Pratama" })).toBeVisible();
  await writer.keyboard.press("Enter");
  await writer.keyboard.type("can you review the copy before Friday? I tightened the headline and moved the CTA above the fold.");
  const sent = writer.waitForResponse((answer) => answer.request().method() === "POST" && answer.url().endsWith("/comments"));
  await writer.getByRole("button", { name: "Comment", exact: true }).click();
  await sent;
  await expect(bell(page)).toHaveAccessibleName("Notifications, 5 unread", { timeout: 2_000 });

  await bell(page).click();
  await expect(page).toHaveURL(/\/harbor\/inbox\?tab=unread$/);
  await row(page, "Onboarding empty state").click();
  await expect(pane(page).getByRole("article", { name: "Comment by Jon Dimas" })).toContainText("mentioned you");
  await expect(bell(page)).toHaveAccessibleName("Notifications, 4 unread");
  await list(page).getByRole("tab", { name: /^All/ }).click();
  await expect(row(page, "Hiring pipeline review")).toBeVisible();
  await capture(page, "inbox-item");

  await pane(page).getByRole("button", { name: "Snooze" }).click();
  await expect(page.getByRole("region", { name: "Snooze" }).getByRole("button").first()).toBeFocused();
  await page.screenshot({ path: "test-results/screens/inbox-snooze-menu-1440-light.png" });
  await page.keyboard.press("Escape");

  await pane(page).getByRole("textbox", { name: "Comment" }).fill("Looks good to me.");
  await pane(page).getByRole("button", { name: "Comment", exact: true }).click();
  await expect(pane(page).getByRole("article", { name: "Comment by Rafi Pratama" })).toContainText("Looks good to me.");
  // Jon created the work item, so he hears of the answer. Whoever writes something does not.
  await expect(bell(writer)).toHaveAccessibleName("Notifications, 2 unread");
  await pane(page).getByRole("button", { name: "Mark done" }).click();
  await expect(row(page, "Onboarding empty state")).toHaveCount(0);
  await expect.poll(() => counts(page)).toEqual(["All4", "Mentions0", "Assigned1", "Unread4"]);
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(row(page, "Onboarding empty state")).toBeVisible();
  await expect.poll(() => counts(page)).toEqual(["All5", "Mentions1", "Assigned1", "Unread4"]);
});

test("the inbox can be used without a mouse, and on a phone in two steps", async ({ page }) => {
  await signIn(page, rafi);
  await page.goto("/harbor/inbox");
  await row(page, "Onboarding empty state").focus();
  await page.keyboard.press("ArrowDown");
  await expect(row(page, "Loading state guidelines")).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await expect(heading(page, "Export work items to CSV")).toBeVisible();
  await page.keyboard.press("e");
  await expect(row(page, "Export work items to CSV")).toHaveCount(0);
  await expect(row(page, "Slack integration settings page")).toBeFocused();

  await page.setViewportSize({ width: 390, height: 844 });
  await capture(page, "inbox-list");
  await page.setViewportSize({ width: 390, height: 844 });
  await row(page, "Loading state guidelines").click();
  await expect(heading(page, "Loading state guidelines")).toBeVisible();
  await expect(list(page)).toBeHidden();
  await expect(pane(page)).toBeFocused();
  await pane(page).getByRole("button", { name: "Snooze" }).click();
  const menu = page.getByRole("region", { name: "Snooze" });
  await expect(menu.getByRole("button").first()).toBeFocused();
  await expect(menu).toBeInViewport({ ratio: 1 });
  await page.screenshot({ path: "test-results/screens/inbox-snooze-menu-390-light.png" });
  await page.keyboard.press("Escape");
  await pane(page).getByRole("link", { name: "Inbox" }).click();
  await expect(row(page, "Loading state guidelines")).toBeFocused();
  await page.goBack();
  await expect(pane(page)).toBeVisible();
  await page.goBack();
  await expect(list(page)).toBeVisible();
  await page.setViewportSize({ width: 1440, height: 900 });

  await page.getByRole("button", { name: "Mark all as read" }).click();
  await expect(bell(page)).toHaveAccessibleName("Notifications");
});

test("a work item that is gone says so, and people choose what they follow", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  const { items } = (await (await page.request.get(`${api}/projects/WEB/work-items?title=Hiring`)).json()) as { items: Item[] };
  await send(page, "post", `${api}/work-items/archive`, { ids: [items[0]!.id] });
  await page.goto("/harbor/inbox");
  await row(page, "Hiring pipeline review").click();
  await expect(pane(page).getByText(/^This work item was archived on/)).toBeVisible();
  await capture(page, "inbox-item-archived");

  await page.goto("/harbor/work-items/WEB-4");
  await page.getByRole("button", { name: "Unsubscribe", exact: true }).click();
  await expect(page.getByRole("button", { name: "Subscribe", exact: true })).toBeVisible();
  const priya = await secondBrowser(page, baseURL!);
  await signIn(priya, "priya@harbor.example");
  const { items: found } = (await (await priya.request.get(`${api}/projects/WEB/work-items?title=Loading`)).json()) as { items: Item[] };
  await send(priya, "post", `${api}/work-items/${found[0]!.id}/comments`, { body: "And the second pass." });
  const me = (await (await page.request.get("/api/v1/me")).json()) as { id: string };
  await send(priya, "post", `${api}/work-items/${found[0]!.id}/comments`, { body: `<@${me.id}> are you still there?` });
  await expect(bell(page)).toHaveAccessibleName("Notifications, 1 unread");

  expect(pacetion("unread-notifications")).toContain("Harbor");
});
