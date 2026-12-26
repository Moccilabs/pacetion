import { expect, type Page, test } from "@playwright/test";
import { capture, heading, password, runInOrder, secondBrowser, seller, signIn } from "./helpers";

runInOrder();

const api = "/api/v1/workspaces/lantern";
type Item = { id: string; version: number };

const settings = (page: Page) => page.getByRole("region", { name: "Notify me about" });
const box = (page: Page, name: string) => settings(page).getByRole("checkbox", { name });
const bell = (page: Page) => page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: /^Notifications/ });

const send = async <T>(page: Page, method: "get" | "post" | "patch" | "put", path: string, data?: object) => {
  const answer = await page.request[method](path, data && { data });
  expect(answer.ok(), await answer.text()).toBe(true);
  return (answer.status() === 204 ? undefined : await answer.json()) as T;
};

/** A workspace of the user, with the project WEB and somebody else in it. */
async function prepare(page: Page, other: Page, email: string) {
  await send(page, "post", "/api/v1/workspaces", { name: "Lantern", slug: "lantern" });
  await send(page, "post", `${api}/projects`, { name: "Website", identifier: "WEB" });
  const { url } = await send<{ url: string }>(page, "put", `${api}/join-link`, {});
  await send(other, "post", "/api/v1/auth/register", { token: url.split("/").at(-1), name: "Jon Dimas", email, password });
  const { items } = await send<{ items: { id: string; name: string }[] }>(page, "get", `${api}/projects/WEB/statuses`);
  const status = (name: string) => items.find((found) => found.name === name)!.id;
  const create = (title: string, by = page, fields: object = {}) =>
    send<Item>(by, "post", `${api}/projects/WEB/work-items`, { title, priority: "none", status_id: status("Not started"), ...fields });
  return { create, status, me: await send<{ id: string }>(page, "get", "/api/v1/me") };
}

const saved = (page: Page) => page.waitForResponse((answer) => answer.request().method() === "PATCH" && answer.url().endsWith("/notification-settings") && answer.ok());

// The installation of this test sends no email.
test("somebody turns off changes of the status, and hears no more of them", async ({ page, baseURL }) => {
  await signIn(page, "rafi@company.com");
  const jon = await secondBrowser(page, baseURL!);
  const { create, status } = await prepare(page, jon, "jon@lantern.example");
  // Rafi follows what he has created.
  const item = await create("Onboarding empty state");

  await page.goto("/lantern/settings/profile");
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Notifications" }).click();
  await expect(box(page, "Status changes: In-app")).toBeChecked();
  await expect(box(page, "Mentions: In-app")).toBeDisabled();
  // INV-3
  await expect(page.getByRole("switch")).toHaveCount(0);
  await expect(page.getByRole("main").getByText(/email/i)).toHaveCount(0);
  await capture(page, "settings-notifications-without-email", 1100);
  const stored = saved(page);
  await box(page, "Status changes: In-app").click();
  await stored;
  await page.reload();
  await expect(box(page, "Status changes: In-app")).not.toBeChecked();

  const moved = await send<Item>(jon, "patch", `${api}/work-items/${item.id}`, { version: item.version, status_id: status("Working on") });
  // What comes after it arrives alone, so the change of the status did not.
  await send(jon, "post", `${api}/work-items/${item.id}/comments`, { body: "Started on it." });
  await expect(bell(page)).toHaveAccessibleName("Notifications, 1 unread");
  await page.goto("/lantern/inbox");
  const rows = page.getByRole("region", { name: "Notifications", exact: true }).getByRole("link");
  await expect(rows).toHaveCount(1);
  await expect(rows).toContainText("commented");

  await page.goto("/lantern/settings/notifications");
  const again = saved(page);
  await box(page, "Status changes: In-app").click();
  await again;
  await send(jon, "patch", `${api}/work-items/${item.id}`, { version: moved.version, status_id: status("Completed") });
  await expect(bell(page)).toHaveAccessibleName("Notifications, 2 unread");
});

type Email = { ID: string; Subject: string; To: { Address: string }[] };
const mailbox = <T>(path: string) => JSON.parse(seller("exec", "-T", "mailbox", "wget", "-q", "-O", "-", `http://127.0.0.1:8025/api/v1/${path}`)) as T;
const inDatabase = (query: string) => seller("exec", "-T", "postgres", "psql", "-U", "pacetion_owner", "-d", "pacetion", "-At", "-c", query);

const rafi = "rafi@lantern.example";
const emails = () => mailbox<{ messages: Email[] }>("messages?limit=200").messages.filter(({ To }) => To[0]!.Address === rafi);

/** Lets the five minutes pass that somebody has to read a notification, and waits until nothing is on its way. */
async function deliver() {
  await expect.poll(() => inDatabase("SELECT count(*) FROM river_job WHERE kind = 'notify.email' AND state = 'scheduled'"), { timeout: 20_000 }).toBe("1");
  inDatabase("UPDATE notifications SET shown_at = shown_at - interval '5 minutes' WHERE awaits_email AND shown_at > now() - interval '5 minutes'");
  inDatabase("UPDATE river_job SET state = 'available', scheduled_at = now() WHERE kind = 'notify.email' AND state = 'scheduled'");
  await expect.poll(() => inDatabase("SELECT count(*) FROM river_job WHERE kind = 'notify.email' AND state IN ('available', 'running', 'retryable')"), { timeout: 30_000 }).toBe("0");
}

test("an unread mention arrives by email, and a link in it stops these emails", async ({ page: first, baseURL }) => {
  test.setTimeout(300_000);
  const address = `http://${seller("port", "app", "8080")}`;
  // It does not listen where the links in its emails lead to.
  const here = (link: string | null) => link!.replace(baseURL!, address);
  const page = await secondBrowser(first, address);
  const token = [...seller("logs", "--no-color", "--no-log-prefix", "app").matchAll(/"setup_token":"([^"]+)"/g)].at(-1)![1];
  await send(page, "post", "/api/v1/setup", { token, name: "Rafi Pratama", email: rafi, password });
  const jon = await secondBrowser(page, address);
  const { create, status, me } = await prepare(page, jon, "jon@lantern.example");

  await page.goto("/lantern/settings/notifications");
  await expect(page.getByRole("switch", { name: "Send emails" })).toBeChecked();
  await expect(page.getByRole("region", { name: "Delivery channels" })).toContainText(rafi);
  await expect(box(page, "Status changes: Email")).not.toBeChecked();
  await capture(page, "settings-notifications", 1100);
  await page.getByRole("switch", { name: "Send emails" }).focus();
  let stored = saved(page);
  await page.keyboard.press("Space");
  await stored;
  await expect(box(page, "Mentions: Email")).toBeDisabled();
  await expect(box(page, "Mentions: Email")).toBeChecked();
  await capture(page, "settings-notifications-email-off", 1100);
  stored = saved(page);
  await page.getByRole("switch", { name: "Send emails" }).click();
  await stored;
  await expect(box(page, "Mentions: Email")).toBeEnabled();

  await create("Export work items to CSV", jon, { assignee_id: me.id, due_date: "2030-11-25" });
  const item = await create("Onboarding empty state");
  const mention = (text: string) => send(jon, "post", `${api}/work-items/${item.id}/comments`, { body: `<@${me.id}> ${text}` });
  // By default, a change of the status is not worth an email.
  await send(jon, "patch", `${api}/work-items/${item.id}`, { version: item.version, status_id: status("Working on") });
  await mention("can you review the copy before Friday? I tightened the headline and moved the CTA above the fold.");
  await expect(bell(page)).toHaveAccessibleName("Notifications, 3 unread");
  await deliver();
  await expect.poll(() => emails().length, { timeout: 20_000 }).toBe(1);
  expect(emails()[0]!.Subject).toBe("2 unread notifications in Lantern");
  const { HTML: html, Text: text } = mailbox<{ HTML: string; Text: string }>(`message/${emails()[0]!.ID}`);
  expect(text).toContain("Jon Dimas mentioned you");
  expect(text).toContain("WEB-2 Onboarding empty state");
  expect(text).not.toContain("changed status");
  const headers = mailbox<Record<string, string[]>>(`message/${emails()[0]!.ID}/headers`);
  expect(headers["List-Unsubscribe-Post"]).toEqual(["List-Unsubscribe=One-Click"]);
  expect(headers["List-Unsubscribe"]![0]).toMatch(new RegExp(`^<${baseURL}/unsubscribe/mention,assignment\\.`));

  // As a mail program shows it: it needs nothing from anywhere.
  const program = await secondBrowser(page, "http://nothing.example");
  await program.setContent(html);
  for (const width of [640, 390]) {
    await program.setViewportSize({ width, height: 700 });
    for (const colorScheme of ["light", "dark"] as const) {
      await program.emulateMedia({ colorScheme });
      await program.screenshot({ path: `test-results/screens/email-unread-notifications-${width}-${colorScheme}.png` });
    }
    expect(await program.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
  }
  const inbox = here(await program.getByRole("link", { name: /WEB-2/ }).getAttribute("href"));
  const stop = here(await program.getByRole("link", { name: "mentions" }).getAttribute("href"));

  // Somebody who is not signed in.
  const visitor = await secondBrowser(page, address);
  await visitor.goto(stop);
  await expect(heading(visitor, "Stop emails about mentions?")).toBeVisible();
  await capture(visitor, "unsubscribe");
  await visitor.getByRole("link", { name: "Choose what I get" }).click();
  await expect(heading(visitor, "Welcome back")).toBeVisible();
  await visitor.goBack();
  await visitor.getByRole("button", { name: "Stop these emails" }).click();
  await expect(heading(visitor, "These emails are off")).toBeVisible();
  await capture(visitor, "unsubscribe-done");
  await visitor.goto(stop.slice(0, -1) + (stop.endsWith("A") ? "B" : "A"));
  await expect(heading(visitor, "This link doesn't work")).toBeVisible();
  await capture(visitor, "unsubscribe-invalid");

  // The page of the settings hears of it.
  await expect(box(page, "Mentions: Email")).not.toBeChecked();
  await expect(box(page, "Assigned to me: Email")).toBeChecked();
  await page.goto(inbox);
  await expect(page.getByRole("region", { name: "Notification", exact: true }).getByRole("heading", { name: "Onboarding empty state" })).toBeVisible();
  await mention("and the second draft?");
  await expect(bell(page)).toHaveAccessibleName("Notifications, 3 unread");
  await create("Loading state guidelines", jon, { assignee_id: me.id });
  await expect(bell(page)).toHaveAccessibleName("Notifications, 4 unread");
  await deliver();
  await expect.poll(() => emails().length, { timeout: 20_000 }).toBe(2);
  const later = mailbox<{ Text: string }>(`message/${emails()[0]!.ID}`).Text;
  expect(later).toContain("Loading state guidelines");
  expect(later).not.toContain("mentioned you");
});
