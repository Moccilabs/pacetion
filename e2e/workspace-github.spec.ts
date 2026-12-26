import { createHmac, generateKeyPairSync, randomUUID } from "node:crypto";
import { type APIRequestContext, expect, type Page, test } from "@playwright/test";
import { capture, heading, serverLog, signIn, sql, watch } from "./helpers";

// cmd/fake-github has an app with this ID, and one installation of it.
const appID = "123456";
const installation = 7001;
const secret = "zebra-webhook-secret";
const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048, privateKeyEncoding: { type: "pkcs1", format: "pem" }, publicKeyEncoding: { type: "spki", format: "pem" } });
const gitHub = "https://github.com/apps/pacetion-acme/";

const api = "/api/v1/workspaces/orbit";
const settings = "/orbit/settings/integrations/github";
let hook = "";

test.describe.configure({ mode: "serial" });
test.beforeEach(async ({ page, baseURL }) => {
  watch(page, baseURL!, gitHub);
  await signIn(page, "rafi@company.com");
});

const send = async <T>(page: Page, method: "post" | "put", path: string, data: object) => {
  const answer = await page.request[method](path, { data });
  expect(answer.ok(), await answer.text()).toBe(true);
  return (await answer.json()) as T;
};

type Pull = { number: number; title: string; body?: string; repository?: string; author?: string; minute?: number };

/** Sends what GitHub sends about a pull request. */
async function webhook(request: APIRequestContext, action: "opened" | "closed", pull: Pull, options: { merged?: boolean; key?: string } = {}) {
  const name = pull.repository ?? "acme-labs/web";
  const body = JSON.stringify({
    action,
    installation: { id: installation },
    repository: { id: { "acme-labs/web": 1, "acme-labs/api": 2 }[name], full_name: name, default_branch: "main" },
    pull_request: {
      number: pull.number,
      title: pull.title,
      body: pull.body ?? "",
      state: action === "closed" ? "closed" : "open",
      merged: options.merged ?? false,
      html_url: `https://github.com/${name}/pull/${pull.number}`,
      user: { login: pull.author ?? "priya-nair" },
      head: { ref: "priya/work" },
      base: { ref: "main" },
      updated_at: new Date(Date.now() - (pull.minute ?? 0) * 60_000).toISOString(),
    },
  });
  const started = Date.now();
  const answer = await request.post(hook, {
    data: body,
    headers: {
      "Content-Type": "application/json",
      "X-GitHub-Event": "pull_request",
      "X-GitHub-Delivery": randomUUID(),
      "X-Hub-Signature-256": `sha256=${createHmac("sha256", options.key ?? secret).update(body).digest("hex")}`,
    },
  });
  expect(Date.now() - started).toBeLessThan(2000);
  return answer.status();
}

const log = (page: Page) => page.getByRole("list", { name: "Webhook deliveries" });

// E12-REQ-01, E12-REQ-02, E12-REQ-03, E12-REQ-06
test("an admin connects GitHub and says which project a repository has", async ({ page }) => {
  test.setTimeout(180_000);
  await send(page, "post", "/api/v1/workspaces", { name: "Orbit", slug: "orbit" });
  await send(page, "post", `${api}/projects`, { name: "Website", identifier: "WEB" });
  await send(page, "post", `${api}/projects`, { name: "Backend", identifier: "API" });
  await send(page, "post", `${api}/projects/WEB/statuses`, { name: "In review", category: "in_progress", color: "chart-5" });
  for (const title of ["Loading state guidelines for empty and error screens", "Audit existing empty states", "Retry pattern for failed cards"]) await send(page, "post", `${api}/projects/WEB/work-items`, { title });

  await page.goto("/orbit");
  await page.getByRole("link", { name: "Settings" }).click();
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Integrations" }).click();
  await expect(heading(page, "Integrations")).toBeVisible();
  await expect(page.getByRole("link", { name: "Connect GitHub" })).toBeVisible();
  await capture(page, "integrations-none");
  await page.getByRole("link", { name: "Connect GitHub" }).click();
  hook = await page.getByRole("textbox", { name: "Webhook URL" }).inputValue();
  expect(hook).toMatch(/\/api\/v1\/hooks\/github\/[0-9a-f-]{36}$/);
  await capture(page, "github-connect", 980);

  await page.getByLabel("App ID").fill(appID);
  await page.getByLabel("Webhook secret").fill(secret);
  await page.getByLabel("Private key").fill("no key");
  await page.getByRole("button", { name: "Save and install" }).click();
  await expect(page.getByText("paste the whole file", { exact: false })).toBeVisible();
  await page.getByLabel("Private key").fill(privateKey);
  // What GitHub does after somebody has chosen the repositories.
  await page.route(`${gitHub}**`, (route) => {
    const state = new URL(route.request().url()).searchParams.get("state")!;
    return route.fulfill({ status: 302, headers: { location: `${new URL(page.url()).origin}${settings}?installation_id=${installation}&setup_action=install&state=${encodeURIComponent(state)}` } });
  });
  await page.getByRole("button", { name: "Save and install" }).click();
  await expect(page.getByText(/^Connected to acme-labs by Rafi Pratama · /)).toBeVisible();
  expect(new URL(page.url()).search).toBe("");

  const web = page.getByLabel("Project of acme-labs/web");
  await expect(web).toBeVisible();
  await web.selectOption("Website");
  await expect(page.getByLabel("Merged into the main branch")).toHaveValue(/.+/);
  await page.getByLabel("Project of acme-labs/api").selectOption("Backend");
  await expect(page.getByLabel("Project", { exact: true })).toBeVisible();
  await page.getByLabel("Project", { exact: true }).selectOption("Website");
  await page.getByLabel("Pull request opened").selectOption("In review");
  await expect.poll(async () => ((await (await page.request.get(`${api}/integrations/github/status-changes`)).json()) as { items: { opened_status_id?: string }[] }).items.filter((item) => item.opened_status_id).length).toBe(1);
  const answer = await (await page.request.get(`${api}/integrations/github`)).text();
  expect(answer).toContain('"secrets":"saved"');
  for (const hidden of [secret, privateKey.split("\n")[2]!]) {
    expect(answer).not.toContain(hidden);
    expect(serverLog()).not.toContain(hidden);
  }
});

// E12-REQ-04, E12-REQ-05, E12-REQ-07
test("a merged pull request completes the work item that it names", async ({ page, request }) => {
  test.setTimeout(180_000);
  await page.goto("/orbit/work-items/WEB-1");
  await expect(page.getByRole("heading", { name: "Loading state guidelines" })).toBeVisible();
  await expect(page.getByRole("list", { name: "Pull requests" })).toHaveCount(0);

  const skeletons = { number: 412, title: "Add skeletons to cards and rows", body: "Fixes WEB-1" };
  expect(await webhook(request, "opened", skeletons, { key: "guess" })).toBe(401);
  expect(await webhook(request, "opened", { ...skeletons, minute: 120 })).toBe(204);
  const pulls = page.getByRole("list", { name: "Pull requests" });
  await expect(pulls.getByRole("listitem")).toHaveText(/#412Add skeletons to cards and rowsacme-labs\/web · priya-nair · 2h agoOpen/);
  const history = page.getByRole("list", { name: "Activity" });
  await expect(history).toContainText("GitHub changed status from Backlog to In review");

  expect(await webhook(request, "closed", { ...skeletons, minute: 5 }, { merged: true })).toBe(204);
  await expect(pulls.getByRole("listitem")).toHaveText(/Merged$/);
  await expect(history).toContainText("GitHub changed status from In review to Completed");
  await expect(page.getByRole("complementary", { name: "Properties" }).getByRole("button", { name: /Completed/ })).toBeVisible();

  expect(await webhook(request, "opened", { number: 418, title: "Retry pattern for failed cards (WEB-1)", author: "jon-d", minute: 18 })).toBe(204);
  await expect(pulls.getByRole("listitem")).toHaveCount(2);
  await capture(page, "work-item-pull-requests", 1290);
});

// E12-REQ-10
test("the log shows what became of webhooks, and a failed one is processed again", async ({ page, request }) => {
  test.setTimeout(180_000);
  expect(await webhook(request, "opened", { number: 88, title: "Clean up", repository: "acme-labs/api" })).toBe(204);
  expect(await webhook(request, "opened", { number: 419, title: "Closes WEB-3" })).toBe(204);
  await page.goto(settings);
  await expect(log(page).getByRole("listitem")).toHaveCount(5);
  await expect(log(page)).toContainText("WEB-3 moved");
  // Nothing of it has happened yet.
  sql(`UPDATE github_deliveries SET state = 'failed', outcome = NULL, codes = '{}' WHERE number = 419;
    DELETE FROM github_pull_request_links WHERE pull_request_id IN (SELECT id FROM github_pull_requests WHERE number = 419);
    DELETE FROM github_pull_requests WHERE number = 419;
    UPDATE github_repositories r SET shared = false, project_id = p.id FROM projects p WHERE p.workspace_id = r.workspace_id AND p.name = 'Backend' AND r.full_name = 'acme-labs/ios';`);
  await page.reload();
  await expect(log(page).getByText("Failed")).toBeVisible();
  await expect(page.getByText("No longer shared with Pacetion")).toBeVisible();
  await expect(log(page)).toContainText("WEB-1 completed");
  await expect(log(page)).toContainText("No work item named");
  await capture(page, "github-connected", 1240);
  await page.getByRole("button", { name: "Process acme-labs/web #419 again" }).click();
  await expect(log(page).getByText("Failed")).toHaveCount(0);
  await expect(log(page).getByRole("listitem").first()).toContainText("WEB-3");

  await page.goto("/orbit/settings/integrations");
  await expect(page.getByText("Connected", { exact: true })).toBeVisible();
  await capture(page, "integrations");
});

// E12-REQ-11
test("after disconnecting, webhooks are refused and links stay", async ({ page, request }) => {
  test.setTimeout(120_000);
  await page.goto(settings);
  await page.getByRole("button", { name: "Disconnect" }).click();
  const dialog = page.getByRole("dialog", { name: "Disconnect GitHub?" });
  await expect(dialog).toBeVisible();
  await capture(page, "github-disconnect");
  await dialog.getByRole("button", { name: "Disconnect" }).click();
  await expect(page.getByRole("link", { name: "Connect GitHub" })).toBeVisible();
  expect(sql("SELECT count(*) FROM integration_secrets;").trim()).toBe("0");
  expect(await webhook(request, "closed", { number: 418, title: "WEB-1" })).toBe(401);
  await page.goto("/orbit/work-items/WEB-1");
  await expect(page.getByRole("list", { name: "Pull requests" }).getByRole("listitem")).toHaveCount(2);
  expect(serverLog()).not.toContain(secret);
});
