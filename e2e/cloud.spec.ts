import { readFileSync } from "node:fs";
import { expect, type Page, test as base } from "@playwright/test";
import { capture, cloud, heading, listenWithTLS, password, watch } from "./helpers";

const app = "https://cloud.example";
/** It acts as Clerk: cmd/fake-clerk. The real form of Clerk is not in these tests. */
const clerk = "https://clerk.cloud.example";

/** Only this browser finds the two servers by their names. */
const test = base.extend<object, { clerkAddress: string }>({
  clerkAddress: [async ({}, use) => use(cloud("port", "clerk", "443")), { scope: "worker" }],
  browser: [
    async ({ playwright, clerkAddress }, use) => {
      const file = (name: string) => readFileSync(`${process.env.E2E_CERTIFICATES}/${name}`);
      const proxy = await listenWithTLS({ key: file("cloud.key"), cert: file("cloud.pem") }, cloud("port", "app", "8080"));
      const browser = await playwright.chromium.launch({ args: [`--host-resolver-rules=MAP cloud.example 127.0.0.1:${proxy.port},MAP clerk.cloud.example ${clerkAddress}`] });
      await use(browser);
      await browser.close();
      proxy.close();
    },
    { scope: "worker" },
  ],
});
test.use({ baseURL: app, ignoreHTTPSErrors: true });
test.describe.configure({ mode: "serial" });
test.beforeEach(({ context }) => {
  context.on("page", (page) => watch(page, app, clerk, "about:blank"));
});

const rafi = { first: "Rafi", last: "Pratama", email: "rafi@acme.com" };
const maya = { first: "Maya", last: "Arif", email: "maya@acme.com" };
const submit = (page: Page) => page.getByRole("button", { name: "Continue" }).click();

async function signUp(page: Page, person: typeof rafi) {
  await page.getByLabel("First name").fill(person.first);
  await page.getByLabel("Last name").fill(person.last);
  await page.getByLabel("Email address").fill(person.email);
  await page.getByLabel("Password").fill(password);
  await submit(page);
}

async function signIn(page: Page, email: string) {
  await page.getByLabel("Email address").fill(email);
  await page.getByLabel("Password").fill(password);
  await submit(page);
}

const sql = (query: string) => cloud("exec", "-T", "postgres", "psql", "-U", "pacetion_owner", "-d", "pacetion", "-At", "-c", query);

/** Calls the API from a page, because only the browser knows where the installation is. */
const call = (page: Page, method: string, path: string, body?: unknown) =>
  page.evaluate(
    async ([method, path, body]) => {
      const answer = await fetch(path!, { method, headers: { "Content-Type": "application/json" }, body });
      return { status: answer.status, body: await answer.json().catch(() => null) };
    },
    [method, `/api/v1${path}`, body === undefined ? undefined : JSON.stringify(body)] as const,
  );

// E17-REQ-02
test("a team signs up and creates its workspace", async ({ page }) => {
  await page.goto("/");
  await expect(heading(page, "Welcome back")).toBeVisible();
  await expect(page.getByLabel("Email address")).toBeVisible();
  await expect(page.getByRole("status", { name: "Loading" })).toHaveCount(0);
  await capture(page, "cloud-sign-in");
  await page.getByRole("link", { name: "Sign up" }).click();
  await expect(heading(page, "Start with Pacetion")).toBeVisible();
  await expect(page.getByLabel("First name")).toBeVisible();
  await capture(page, "cloud-sign-up");

  await signUp(page, rafi);
  await expect(heading(page, "Create your workspace")).toBeVisible();
  await capture(page, "cloud-create-workspace");
  await page.getByLabel("Workspace name").fill("Acme");
  await expect(page.getByText("/acme is available")).toBeVisible();
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(heading(page, "Invite your team")).toBeVisible();
  await page.goto("/acme");
  await expect(heading(page, "Welcome to Acme")).toBeVisible();
  expect((await call(page, "GET", "/me")).body).toMatchObject({ name: "Rafi Pratama", email: rafi.email, has_password: false, is_instance_admin: false });
});

// E17-REQ-02
test("signing out also signs out at Clerk, for the next person on this browser", async ({ page }) => {
  await page.goto("/acme/settings/security");
  await signIn(page, rafi.email);
  await expect(heading(page, "Active sessions")).toBeVisible(); // the page that was asked for
  await expect(heading(page, "Password")).toHaveCount(0);
  await capture(page, "cloud-security");
  await page.goto("/acme");
  await page.getByRole("button", { name: "Account of Rafi Pratama" }).click();
  await page.getByRole("button", { name: "Log out" }).click();
  await expect(page.getByLabel("Email address")).toBeVisible();
  await page.goto("/acme");
  await expect(page.getByLabel("Email address")).toBeVisible();
  expect((await call(page, "GET", "/me")).status).toBe(401);

  // Also when the session has expired on a page that is still open: the server cannot help then.
  await signIn(page, rafi.email);
  await expect(heading(page, "Welcome to Acme")).toBeVisible();
  sql("UPDATE sessions SET expires_at = now()");
  await page.getByRole("button", { name: "Account of Rafi Pratama" }).click();
  await page.getByRole("button", { name: "Log out" }).click();
  await expect(page.getByLabel("Email address")).toBeVisible();
  await page.goto("/acme");
  await expect(page.getByLabel("Email address")).toBeVisible();
  expect((await call(page, "GET", "/me")).status).toBe(401);
});

// E17-REQ-02
test("somebody with an invite signs up and is in the workspace", async ({ page }) => {
  await page.goto("/sign-in");
  await signIn(page, rafi.email);
  await expect(heading(page, "Welcome to Acme")).toBeVisible();
  const created = await call(page, "POST", "/workspaces/acme/invites", { invites: [{ email: maya.email, role: "guest" }] });
  expect(created.status).toBe(201);
  await page.context().clearCookies();

  await page.goto(new URL(created.body.items[0].url).pathname);
  await expect(heading(page, "Join Acme")).toBeVisible();
  await capture(page, "cloud-join");
  await page.getByRole("link", { name: "Create account" }).click();
  await expect(page.getByLabel("Email address")).toHaveValue(maya.email);
  expect(page.url()).toBe(`${app}/sign-up`);
  await signUp(page, maya);
  await expect(page).toHaveURL(`${app}/acme`);
  expect((await call(page, "GET", "/workspaces/acme")).body).toMatchObject({ role: "guest" });
});

// E17-REQ-02
test("an address that already has an account is not connected to it", async ({ page }) => {
  await page.goto("/sign-up");
  await signUp(page, { first: "Mallory", last: "", email: maya.email });
  await expect(heading(page, "This email already has an account")).toBeVisible();
  await expect(page.getByText(`${maya.email} belongs to another way of signing in.`)).toBeVisible();
  await capture(page, "cloud-sign-up-email-used");
  expect((await call(page, "GET", "/me")).status).toBe(401);
  await page.getByRole("button", { name: "Sign in another way" }).click();
  await expect(page.getByLabel("Email address")).toBeVisible();
});

// E17-REQ-01
test("the built-in sign-in is gone", async ({ page }) => {
  for (const path of ["/setup", "/forgot-password", "/reset-password/abc", "/sign-in/sso/connect"]) {
    await page.goto(path);
    await expect(heading(page, "This page wandered off")).toBeVisible();
  }
  for (const path of ["/setup", "/auth/login", "/auth/register", "/auth/forgot-password", "/me/password"]) {
    expect((await call(page, "POST", path, {})).status, path).toBe(404);
  }
});

// E17-REQ-04
test("deleting the account at Clerk ends the session, and leaves the work", async ({ page, request, clerkAddress }) => {
  const budi = { first: "Budi", last: "Santoso", email: "budi@beta.com" };
  await page.goto("/sign-up");
  await signUp(page, budi);
  await expect(heading(page, "Create your workspace")).toBeVisible();
  expect((await call(page, "POST", "/workspaces", { name: "Beta", slug: "beta" })).status).toBe(201);
  await page.goto("/beta");
  await expect(heading(page, "Welcome to Beta")).toBeVisible();

  const atClerk = (kind: string) => request.post(`https://${clerkAddress}/fake/${kind}?email=${budi.email}`);
  expect((await atClerk("user.deleted")).status()).toBe(200);
  // The session ends within a moment, without anybody doing something on the page.
  await expect.poll(async () => (await call(page, "GET", "/me")).status).toBe(401);
  await page.goto("/beta");
  await expect(heading(page, "Welcome back")).toBeVisible();
  await expect(page.getByLabel("Email address")).toBeVisible();
  await signIn(page, budi.email);
  await expect(page.getByText("Couldn't find your account.")).toBeVisible();
  expect(sql("SELECT name, closed_at IS NOT NULL FROM users WHERE name LIKE 'Budi%'")).toBe("Budi Santoso|t");
});
