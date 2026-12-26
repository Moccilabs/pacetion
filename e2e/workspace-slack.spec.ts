import { type Browser, expect, type Page, test } from "@playwright/test";
import { capture, compose, heading, password, runInOrder, serverLog, signIn, sql } from "./helpers";

// cmd/fake-slack has these tokens, and knows Rafi and Priya. The second token lacks a permission.
const token = "xoxb-acme";
const fewer = "xoxb-acme-few";
const newer = "xoxb-acme-new";
const priya = "slack.member@company.com";

const api = "/api/v1/workspaces/quartz";
const settings = "/quartz/settings/integrations/slack";

runInOrder();
test.beforeEach(({ page }) => signIn(page, "rafi@company.com"));

const send = async <T>(page: Page, method: "patch" | "post" | "put", path: string, data: object) => {
  const answer = await page.request[method](path, { data });
  expect(answer.ok(), await answer.text()).toBe(true);
  return (await answer.json()) as T;
};

type Message = { to: string; shown: string; url: string };
const fake = (path: string) => compose("exec", "-T", "slack", "wget", "-q", "-O", "-", `http://127.0.0.1:8091/${path}`);
/** What has arrived in Slack, once nothing is on its way any more. */
const messages = async () => {
  await expect.poll(() => sql("SELECT count(*) FROM river_job WHERE kind = 'notify.slack' AND state NOT IN ('completed', 'cancelled', 'discarded');").trim()).toBe("0");
  return (JSON.parse(fake("messages")) as Message[]).map(({ to, shown, url }) => ({ to, shown, url }));
};
const row = (page: Page, name: string) => page.getByRole("list", { name: "People" }).getByRole("listitem").filter({ hasText: name });
const paste = async (page: Page, secret: string, button: "Connect" | "Save") => {
  await page.getByLabel("Bot token").fill(secret);
  await page.getByRole("button", { name: button, exact: true }).click();
};

/** Somebody else joins the workspace, in a browser of their own. */
async function join(browser: Browser, baseURL: string, link: string, name: string, email: string) {
  const context = await browser.newContext({ baseURL });
  const answer = await context.request.post("/api/v1/auth/register", { data: { token: link.split("/").at(-1), name, email, password } });
  expect(answer.ok(), await answer.text()).toBe(true);
  await context.close();
}

// E13-REQ-01, E13-REQ-02, E13-REQ-08
test("an admin connects Slack, sees who is there, and gets a test message", async ({ page, browser, baseURL }) => {
  test.setTimeout(180_000);
  await send(page, "post", "/api/v1/workspaces", { name: "Quartz", slug: "quartz" });
  await send(page, "post", `${api}/projects`, { name: "Website", identifier: "WEB" });
  const { url } = await send<{ url: string }>(page, "put", `${api}/join-link`, {});
  await join(browser, baseURL!, url, "Priya Nair", priya);
  await join(browser, baseURL!, url, "Ben Kusuma", "ben@quartz.example");

  await page.goto("/quartz/settings/notifications");
  await expect(page.getByRole("checkbox", { name: "Mentions: In-app" })).toBeVisible();
  await expect(page.getByRole("main").getByText("Slack")).toHaveCount(0);
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Integrations" }).click();
  await page.getByRole("link", { name: "Connect Slack" }).click();
  await expect(heading(page, "Slack")).toBeVisible();
  await expect(page.getByLabel("Bot token")).toBeVisible();
  await capture(page, "slack-not-connected");

  await paste(page, fewer, "Connect");
  await expect(page.getByText("This token lacks im:write", { exact: false })).toBeVisible();
  await capture(page, "slack-permission-missing");
  await paste(page, token, "Connect");
  await expect(page.getByText("Connected to acme.slack.com by Rafi Pratama")).toBeVisible();
  await expect(page.getByLabel("Bot token")).toHaveValue("");
  await expect(row(page, "Priya Nair")).toContainText("Matched");
  await expect(row(page, "Rafi Pratama")).toContainText("Matched");
  await expect(row(page, "Ben Kusuma")).toContainText("Not in Slack");
  await page.reload();
  await expect(row(page, "Priya Nair")).toContainText("Matched");
  await capture(page, "slack-connected", 980);

  await page.getByRole("button", { name: "Send a test message" }).click();
  await expect(page.getByText("Test message sent")).toBeVisible();
  expect((await messages()).map(({ to }) => to)).toEqual(["rafi@company.com"]);

  expect(await (await page.request.get(`${api}/integrations/slack`)).text()).not.toContain("xoxb-");
  expect(serverLog()).not.toContain("xoxb-");
});

// E13-REQ-03, E13-REQ-04
test("somebody who gets a work item hears of it in Slack once, with a link to it", async ({ page, browser, baseURL }) => {
  test.setTimeout(180_000);
  const before = (await messages()).length;
  const title = "Skeletons for <!channel> & *cards*";
  await send(page, "post", `${api}/projects/WEB/work-items`, { title });
  await page.goto("/quartz/work-items/WEB-1");
  const choose = async (field: string, choice: string) => {
    await page.getByRole("button", { name: field, exact: true }).click();
    await page.locator("section:popover-open").getByRole("button", { name: choice, exact: true }).click();
  };
  await choose("Assignee: nobody", "Priya Nair");
  const started = Date.now();
  await expect.poll(async () => (await messages()).length).toBe(before + 1);
  expect(Date.now() - started).toBeLessThan(10_000);
  const [message] = (await messages()).slice(before);
  expect(message).toMatchObject({ to: priya, url: `${baseURL}/quartz/work-items/WEB-1` });
  expect(message!.shown).toContain("Rafi Pratama");
  expect(message!.shown).toContain(`WEB-1 ${title}`);

  // Ben is not in Slack, so only his inbox has it.
  await choose("Assignee: Priya Nair", "Ben Kusuma");
  await expect.poll(() => sql("SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id WHERE u.email = 'ben@quartz.example';").trim()).toBe("1");
  expect(await messages()).toHaveLength(before + 1);

  const context = await browser.newContext({ baseURL });
  const other = await context.newPage();
  await signIn(other, priya);
  // The link in the message leads to the work item.
  await other.goto(message!.url);
  await expect(other.getByRole("heading", { name: title })).toBeVisible();
  await other.goto("/quartz/settings/notifications");
  const box = (name: string) => other.getByRole("checkbox", { name: `${name}: Slack` });
  await expect(other.getByText("Direct messages in acme.slack.com")).toBeVisible();
  await expect(box("Mentions")).toBeChecked();
  await expect(box("Status changes")).not.toBeChecked();
  await capture(other, "settings-notifications-slack", 960);
  const saved = other.waitForResponse((answer) => answer.request().method() === "PATCH" && answer.ok());
  await box("Assigned to me").click();
  await saved;
  await other.reload();
  await expect(box("Assigned to me")).not.toBeChecked();
  await context.close();

  await choose("Assignee: Ben Kusuma", "Priya Nair");
  await expect.poll(() => sql(`SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id WHERE u.email = '${priya}';`).trim()).toBe("2");
  expect(await messages()).toHaveLength(before + 1);
});

// E13-REQ-07
test("a revoked token is noticed, and a new one connects again", async ({ page }) => {
  test.setTimeout(180_000);
  fake("revoke");
  await page.goto(settings);
  await page.getByRole("button", { name: "Send a test message" }).click();
  await expect(page.getByText("Slack no longer accepts the token", { exact: true })).toBeVisible();
  await expect(page.getByText(/^Nobody gets notifications in Slack since /)).toBeVisible();
  await expect(page.getByText("Was connected to acme.slack.com by Rafi Pratama")).toBeVisible();
  await page.reload();
  await expect(row(page, "Priya Nair")).toBeVisible();
  await capture(page, "slack-reconnect", 980);
  await page.goto("/quartz/settings/integrations");
  await expect(page.getByText("Reconnect needed")).toBeVisible();
  await capture(page, "integrations-slack-reconnect");
  await page.goto("/quartz/settings/notifications");
  await expect(page.getByText("Paused until an admin connects Slack again")).toBeVisible();

  await page.goto(settings);
  await paste(page, newer, "Save");
  await expect(page.getByText("Connected to acme.slack.com by Rafi Pratama")).toBeVisible();
  await expect(page.getByText("Slack no longer accepts the token", { exact: true })).toHaveCount(0);
  const before = (await messages()).length;
  await page.getByRole("button", { name: "Send a test message" }).click();
  await expect(page.getByText("Test message sent")).toBeVisible();
  expect(await messages()).toHaveLength(before + 1);
});

// E13-REQ-09
test("after disconnecting, Slack is gone from the settings", async ({ page }) => {
  test.setTimeout(120_000);
  await page.goto(settings);
  await page.getByRole("button", { name: "Disconnect" }).click();
  const dialog = page.getByRole("dialog", { name: "Disconnect Slack?" });
  await expect(dialog).toBeVisible();
  await capture(page, "slack-disconnect");
  await dialog.getByRole("button", { name: "Disconnect" }).click();
  await expect(page.getByRole("link", { name: "Connect Slack" })).toBeVisible();
  expect(sql("SELECT (SELECT count(*) FROM slack_people) + (SELECT count(*) FROM integration_secrets);").trim()).toBe("0");
  await page.goto("/quartz/settings/notifications");
  await expect(page.getByRole("checkbox", { name: "Mentions: In-app" })).toBeVisible();
  await expect(page.getByRole("main").getByText("Slack")).toHaveCount(0);
  expect(serverLog()).not.toContain("xoxb-");
});
