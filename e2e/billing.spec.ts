import { execFileSync } from "node:child_process";
import { expect, type Page } from "@playwright/test";
import { app, call, clerk, payments, signIn, signUp, sql, test } from "./cloud-browser";
import { capture, cloud, heading, watch } from "./helpers";

test.use({ baseURL: app, ignoreHTTPSErrors: true });
test.describe.configure({ mode: "serial" });
test.beforeEach(({ context }) => {
  context.on("page", (page) => watch(page, app, clerk, payments, "about:blank"));
});

// e2e/cloud.spec.ts has the workspace Acme of the same installation.
const dewi = { first: "Dewi", last: "Lestari", email: "dewi@northwind.example" };
const workspace = "/workspaces/northwind";
const billing = "/northwind/settings/billing";
/** High enough for the whole page at every width. */
const wholePage = 2500;

const part = (page: Page, name: string) => page.getByRole("region", { name, exact: true });
const planCard = (page: Page, name: string) => page.getByRole("listitem", { name, exact: true });
const people = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, n) => ({ email: `person${from + n}@northwind.example`, role: "member" }));

async function enter(page: Page, path: string) {
  await page.goto(path);
  await signIn(page, dewi.email);
  await expect(page).toHaveURL(app + path);
}

async function change(page: Page, method: string, path: string, body?: unknown, status = 201) {
  const answer = await call(page, method, workspace + path, body);
  expect(answer.status, JSON.stringify(answer.body)).toBe(status);
  return answer.body;
}

const setStorage = (bytes: number) =>
  sql(`INSERT INTO workspace_usage (workspace_id, kind, amount) SELECT id, 'storage', ${Math.round(bytes)} FROM workspaces WHERE slug = 'northwind' ON CONFLICT (workspace_id, kind) DO UPDATE SET amount = excluded.amount`);

/** The whole workspace, as an owner takes it out, without what differs between two exports of the same. */
async function exported(page: Page, name: string) {
  await page.goto("/northwind/settings/import-export");
  await page.getByRole("button", { name: "Export workspace" }).click();
  const link = page.getByRole("region", { name: "History" }).getByRole("link", { name: /^Download the export of/ });
  await expect(link).toHaveCount(name === "before" ? 1 : 2, { timeout: 30_000 });
  const downloading = page.waitForEvent("download");
  await link.first().click();
  const path = `test-results/billing-${name}.zip`;
  await (await downloading).saveAs(path);
  const files = execFileSync("unzip", ["-Z1", path], { encoding: "utf8" }).trim().split("\n").filter((file) => /\.(json|csv)$/.test(file));
  return Object.fromEntries(files.toSorted().map((file) => [file, execFileSync("unzip", ["-p", path, file], { encoding: "utf8" })]));
}

const atProvider = async (page: Page, what: "fail" | "recover" | "end", address: string) => {
  const answer = await page.request.post(`https://${address}/fake/${what}?workspace=Northwind`);
  expect(answer.ok(), await answer.text()).toBe(true);
};

// E17-REQ-05
test("an owner sees the plan of the workspace, and what it uses", async ({ page }) => {
  await page.goto("/sign-up");
  await signUp(page, dewi);
  await expect(heading(page, "Create your workspace")).toBeVisible();
  expect((await call(page, "POST", "/workspaces", { name: "Northwind", slug: "northwind" })).status).toBe(201);
  await change(page, "POST", "/invites", { invites: people(1, 5) });
  await change(page, "POST", "/projects", { name: "Website", identifier: "WEB" });
  await change(page, "POST", "/projects", { name: "Hiring", identifier: "HIR" });
  await change(page, "POST", "/projects/WEB/work-items", { title: "Pricing table" });
  setStorage(1.2 * 2 ** 30); // nobody uploads that much in a test

  await page.goto("/northwind/settings/general");
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Billing" }).click();
  const current = part(page, "Current plan");
  await expect(current.getByText("$0 / month")).toBeVisible();
  await expect(current.getByText("6 / 10")).toBeVisible();
  await expect(current.getByText("1.2 / 5 GB")).toBeVisible();
  await expect(current.getByText("2 / 3")).toBeVisible();
  await expect(planCard(page, "Free").getByText("Current plan")).toBeVisible();
  await expect(planCard(page, "Free").getByRole("button")).toHaveCount(0);
  await expect(part(page, "Invoices")).toHaveCount(0);
  await capture(page, "billing-free", wholePage);
  setStorage(0);

  await page.goto("/northwind/settings/audit-log");
  await expect(heading(page, "The audit log isn't in your plan")).toBeVisible();
  await capture(page, "billing-audit-log");
});

// E17-REQ-07
test("a full plan explains itself, and leads to the plans", async ({ page }) => {
  await enter(page, "/northwind/settings/members");
  await change(page, "POST", "/invites", { invites: people(6, 9) });
  await page.getByRole("button", { name: "Invite", exact: true }).click();
  const form = page.getByRole("dialog", { name: "Invite members" });
  await form.getByLabel("Email address 1").fill("one-more@northwind.example");
  await form.getByRole("button", { name: "Create 1 invite link" }).click();
  const limit = page.getByRole("dialog", { name: "The Free plan has 10 members" });
  await expect(limit.getByText("Northwind has 10. Upgrade to invite more people.")).toBeVisible();
  await capture(page, "billing-plan-limit");
  await limit.getByRole("button", { name: "Cancel" }).click();
  await expect(form.getByLabel("Email address 1")).toHaveValue("one-more@northwind.example");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);

  await change(page, "POST", "/projects", { name: "Finance", identifier: "FIN" });
  await page.goto("/northwind/projects");
  await page.getByRole("button", { name: "New project" }).first().click();
  await page.getByLabel("Project name").fill("Legal");
  await page.getByRole("button", { name: "Create project" }).click();
  await expect(page.getByRole("dialog", { name: "The Free plan has 3 projects" })).toBeVisible();
  await page.getByRole("link", { name: "See plans" }).click();
  await expect(heading(page, "Billing")).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(part(page, "Current plan").getByText("3 / 3")).toBeVisible();
});

// E17-REQ-06
test("nothing changes before the payment", async ({ page }) => {
  await enter(page, billing);
  await part(page, "Current plan").getByRole("button", { name: "Upgrade to Pro" }).click();
  await expect(heading(page, "Pay for prod_pro")).toBeVisible();
  await page.getByRole("button", { name: "Back without paying" }).click();
  await expect(page).toHaveURL(app + billing);
  await expect(part(page, "Current plan").getByText("$0 / month")).toBeVisible();
  await expect(part(page, "Waiting for payment")).toHaveCount(0);

  await planCard(page, "Pro").getByRole("button", { name: "Upgrade to Pro" }).click();
  await expect(heading(page, "Pay for prod_pro")).toBeVisible();
  // Somebody else, or the same person in another tab, sees that a payment is open.
  const other = await page.context().newPage();
  await other.goto(billing);
  await expect(part(other, "Waiting for payment")).toBeVisible();
  await expect(part(other, "Current plan").getByText("$0 / month")).toBeVisible();
  await capture(other, "billing-waiting", wholePage);

  await page.getByRole("button", { name: "Pay", exact: true }).click();
  await expect(page).toHaveURL(app + billing);
  for (const each of [page, other]) {
    // It comes with the report of the provider, and nobody loads the page again.
    await expect(part(each, "Current plan").getByText("$8 / member / month")).toBeVisible();
    await expect(part(each, "Waiting for payment")).toHaveCount(0);
  }
  await expect(part(page, "Payment method").getByText("4242")).toBeVisible();
  await expect(part(page, "Invoices").getByRole("row")).toHaveCount(2);
  await expect(part(page, "Current plan").getByText("10 / Unlimited")).toBeVisible();
  await capture(page, "billing-pro", wholePage);
  const downloading = page.waitForEvent("download");
  await part(page, "Invoices").getByRole("link", { name: /^Download FAKE/ }).click();
  expect((await downloading).suggestedFilename()).toMatch(/\.pdf$/);

  // What was full before has room now.
  await change(page, "POST", "/invites", { invites: people(10, 11) });
  await change(page, "POST", "/projects", { name: "Legal", identifier: "LEG" });
});

// E17-REQ-08
test("a payment that failed changes nothing for seven days", async ({ page, paymentsAddress }) => {
  await enter(page, billing);
  await atProvider(page, "fail", paymentsAddress);
  const failed = part(page, "The last payment failed");
  await expect(failed).toBeVisible();
  await expect(part(page, "Current plan").getByText("$8 / member / month")).toBeVisible();
  await capture(page, "billing-payment-failed", wholePage);
  await failed.getByRole("button", { name: "Update payment" }).click();
  await page.getByRole("button", { name: "Pay the open invoice" }).click();
  await expect(page).toHaveURL(app + billing);
  await expect(heading(page, "Plans")).toBeVisible();
  await expect(failed).toHaveCount(0);
});

// E17-REQ-08, INV-4
test("after the subscription everything stays, but nothing can be added", async ({ page, paymentsAddress }) => {
  await enter(page, billing);
  await planCard(page, "Free").getByRole("button", { name: "Change to Free" }).click();
  await page.getByRole("button", { name: "Cancel subscription" }).click();
  await expect(page).toHaveURL(app + billing);
  await expect(planCard(page, "Pro").getByRole("button", { name: "Keep Pro" })).toBeVisible();
  await capture(page, "billing-cancelled", wholePage);
  const before = await exported(page, "before");

  await page.goto(billing);
  await atProvider(page, "end", paymentsAddress);
  const current = part(page, "Current plan");
  await expect(current.getByText("$0 / month")).toBeVisible();
  await expect(current.getByText("12 / 10")).toBeVisible();
  await expect(current.getByText("4 / 3")).toBeVisible();
  await capture(page, "billing-over-limits", wholePage);

  expect(await change(page, "POST", "/invites", { invites: people(12, 12) }, 403)).toMatchObject({ code: "plan_limit", limit: { kind: "seats", max: 10, used: 12 } });
  expect(await change(page, "POST", "/projects", { name: "More", identifier: "MOR" }, 403)).toMatchObject({ code: "plan_limit" });
  const after = await exported(page, "after");
  expect(Object.keys(after)).toEqual(Object.keys(before));
  for (const file of ["json/projects.json", "json/work_items.json", "csv/members.csv"]) expect(after[file], file).toBe(before[file]);
  await change(page, "POST", "/projects/LEG/work-items", { title: "Work goes on" });
});

// E17-REQ-14
test("the operator sees the numbers", async () => {
  const stats = cloud("exec", "-T", "app", "pacetion", "cloud", "stats");
  expect(stats).toContain("Free");
  expect(cloud("exec", "-T", "app", "pacetion", "cloud", "stats", "-csv").split("\n").length).toBeGreaterThan(3);
});
