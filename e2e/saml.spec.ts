import { type AddressInfo, connect, type Server } from "node:net";
import { createServer as createTLSServer } from "node:tls";
import { expect, type Page, test as base } from "@playwright/test";
import { capture, heading, password, sso, watch } from "./helpers";
import { certificate, IdentityProvider } from "./identity-provider";

const app = "https://pacetion.example";
const provider = "https://idp.example";

/** Two servers with names of their own, which only this browser finds. */
const test = base.extend<object, { idp: IdentityProvider }>({
  idp: [
    async ({}, use) => {
      const idp = new IdentityProvider(provider);
      await idp.listen();
      await use(idp);
      idp.close();
    },
    { scope: "worker" },
  ],
  browser: [
    async ({ playwright, idp }, use) => {
      // It puts https in front of the installation, like the proxy of a real one.
      const [host, port] = sso("port", "app", "8080").split(":");
      const proxy: Server = createTLSServer(certificate, (socket) => {
        const upstream = connect(Number(port), host);
        socket.pipe(upstream).pipe(socket);
        socket.on("error", () => upstream.destroy());
        upstream.on("error", () => socket.destroy());
      });
      await new Promise<void>((done) => proxy.listen(0, "127.0.0.1", done));
      const rules = `MAP pacetion.example 127.0.0.1:${(proxy.address() as AddressInfo).port},MAP idp.example 127.0.0.1:${idp.port}`;
      const browser = await playwright.chromium.launch({ args: [`--host-resolver-rules=${rules}`] });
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
  context.on("page", (page) => watch(page, app, provider, "about:blank"));
});

/** Calls the API from a page, because only the browser knows where the installation is. */
async function call<T>(page: Page, method: string, path: string, body?: unknown): Promise<{ status: number; body: T }> {
  if (!page.url().startsWith(app)) await page.goto("/sign-in");
  return await page.evaluate(
    async ([method, path, body]) => {
      const answer = await fetch(path!, { method, headers: { "Content-Type": "application/json" }, body });
      const text = await answer.text();
      return { status: answer.status, body: text ? JSON.parse(text) : null };
    },
    [method, `/api/v1${path}`, body === undefined ? undefined : JSON.stringify(body)] as const,
  );
}
const signIn = async (page: Page, email: string) => expect((await call(page, "POST", "/auth/login", { email, password })).status).toBe(200);
const sql = (query: string) => sso("exec", "-T", "postgres", "psql", "-U", "pacetion_owner", "-d", "pacetion", "-At", "-v", "ON_ERROR_STOP=1", "-c", query);

/** The path of the link for a new member. */
async function invite(page: Page, email: string) {
  const answer = await call<{ items: { url: string }[] }>(page, "POST", "/workspaces/acme/invites", { invites: [{ email, role: "member" }] });
  expect(answer.status).toBe(201);
  return new URL(answer.body.items[0]!.url).pathname;
}

const rafi = { id: "rafi.pratama", email: "rafi@acme.com", name: "Rafi Pratama" };
const dina = { id: "dina.larasati", email: "dina@acme.com", name: "Dina Larasati" };
const maya = { id: "maya.arif", email: "maya@acme.com", name: "Maya Arif" };

const settings = "/acme/settings/saml";
const continueWithSSO = (page: Page) => page.getByRole("button", { name: "Continue with SSO" });
const show = (page: Page) => page.getByRole("switch", { name: "Show “Continue with SSO” on the sign-in page" });
const required = (page: Page) => page.getByRole("switch", { name: "Require SSO" });
const result = (page: Page) => page.getByRole("region", { name: "Result of the test" });

/** Saves and tests, and signs in at the identity provider in the window that opens. */
async function saveAndTest(page: Page) {
  const opening = page.waitForEvent("popup");
  await page.getByRole("button", { name: "Save and test" }).click();
  const popup = await opening;
  await popup.waitForURL(`${app}${settings}`);
  await popup.close();
}

test("without a license there is only an explanation", async ({ page }) => {
  await page.goto("/setup");
  const token = [...sso("logs", "--no-color", "--no-log-prefix", "app").matchAll(/"setup_token":"([^"]+)"/g)].at(-1)?.[1];
  expect((await call(page, "POST", "/setup", { token, name: rafi.name, email: rafi.email, password })).status).toBe(201);
  expect((await call(page, "POST", "/workspaces", { name: "Acme", slug: "acme" })).status).toBe(201);
  await page.goto(settings);
  await expect(heading(page, "SAML sign-in needs a license")).toBeVisible();
  await capture(page, "saml-never-licensed", 1500);
  await page.context().clearCookies();
  await page.goto("/sign-in");
  await expect(heading(page, "Welcome back")).toBeVisible();
  await expect(continueWithSSO(page)).toHaveCount(0);
});

test("an admin of the installation tests the connection and turns it on", async ({ page, idp }) => {
  const key = sso("run", "--rm", "--no-deps", "-T", "-v", `${process.cwd()}/../ee/license/testdata/test-private-key.pem:/test.pem:ro`, "--user", "root", "--entrypoint", "sh", "app", "-c",
    "install -m 600 /test.pem /tmp/key.pem && pacetion license create -private-key /tmp/key.pem -holder 'Acme Inc.'");
  await signIn(page, rafi.email);
  expect((await call(page, "PUT", "/instance/license", { key, version: 0 })).status).toBe(200);
  await page.goto(settings);
  await expect(page.getByLabel("Entity ID", { exact: true })).toHaveValue(`${app}/saml`);
  await expect(show(page)).toBeDisabled();
  await expect(required(page)).toBeDisabled();
  await capture(page, "saml-first", 1500);

  await page.getByLabel("Or metadata XML").fill(idp.metadata());
  idp.person = rafi;
  idp.audience = "https://old.pacetion.example/saml";
  await saveAndTest(page);
  await expect(result(page)).toContainText("Test failed");
  await expect(show(page)).toBeDisabled();
  await capture(page, "saml-test-failed", 1500);

  idp.audience = undefined;
  await saveAndTest(page);
  await expect(result(page)).toContainText("Test passed");
  for (const value of Object.values(rafi)) await expect(result(page)).toContainText(value);
  await capture(page, "saml-test-passed", 1500);
  await show(page).click();
  await expect(show(page)).toBeChecked();
  await page.reload();
  await expect(show(page)).toBeChecked();
  await capture(page, "saml", 1500);
});

test("an employee joins with an invite and signs in, until the company turns the account off", async ({ page, idp }) => {
  await signIn(page, rafi.email);
  const link = await invite(page, dina.email);
  await page.context().clearCookies();

  idp.person = { ...dina, email: "stranger@acme.com", id: "stranger" };
  await page.goto("/sign-in");
  await expect(continueWithSSO(page)).toBeVisible();
  await capture(page, "sign-in-sso");
  await continueWithSSO(page).click();
  await expect(heading(page, "You need an invite first")).toBeVisible();
  await capture(page, "sign-in-sso-refused");

  idp.person = dina;
  await page.goto(link);
  await expect(continueWithSSO(page)).toBeVisible();
  await capture(page, "join-sso", 1000);
  await continueWithSSO(page).click();
  await expect(page).toHaveURL(/\/acme$/);
  await page.goto("/acme/settings/security");
  await expect(page.getByText(/^SSO · /)).toBeVisible();
  await expect(page.getByRole("button", { name: "Change password" })).toHaveCount(0);
  await capture(page, "security-sso");
  // The admin's page is not hers.
  await page.goto(settings);
  await expect(heading(page, "This page wandered off")).toBeVisible();

  await page.context().clearCookies();
  await page.goto("/acme/settings/profile");
  await continueWithSSO(page).click();
  await expect(page).toHaveURL(/\/acme\/settings\/profile$/);
  await expect(heading(page, "Profile")).toBeVisible();

  idp.deactivated.add(dina.id);
  await page.context().clearCookies();
  await page.goto("/sign-in");
  await continueWithSSO(page).click();
  await expect(heading(page, "Your company account can't be used")).toBeVisible();
  await capture(page, "sign-in-sso-deactivated");
  expect((await call(page, "GET", "/me")).status).toBe(401);
  await page.goto("/acme");
  await expect(page).toHaveURL(/\/sign-in/);
});

test("somebody with an account connects it once, and then needs SSO", async ({ page, idp }) => {
  await signIn(page, rafi.email);
  const token = (await invite(page, maya.email)).split("/").at(-1);
  await page.context().clearCookies();
  expect((await call(page, "POST", "/auth/register", { token, name: maya.name, password })).status).toBe(201);
  await page.context().clearCookies();

  idp.person = maya;
  await page.goto("/sign-in");
  await continueWithSSO(page).click();
  await expect(heading(page, "Connect your account")).toBeVisible();
  await capture(page, "sign-in-sso-connect");
  const field = page.getByLabel("Password", { exact: true });
  await field.fill("not the password");
  await page.getByRole("button", { name: "Connect and sign in" }).click();
  await expect(page.getByText("This is not the password of that account.")).toBeVisible();
  await field.fill(password);
  await page.getByRole("button", { name: "Connect and sign in" }).click();
  await expect(page).toHaveURL(/\/acme$/);

  await page.context().clearCookies();
  await signIn(page, rafi.email);
  await page.goto(settings);
  await required(page).click();
  await expect(required(page)).toBeChecked();
  await expect(page.getByRole("region", { name: "Status" })).toContainText("People using SSO 2");

  await page.context().clearCookies();
  await page.goto("/sign-in");
  await expect(page.getByText("Sign in with your company account to continue.")).toBeVisible();
  await capture(page, "sign-in-sso-required");
  await page.getByRole("button", { name: "Sign in with a password" }).click();
  await page.getByLabel("Email").fill(maya.email);
  await field.fill(password);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page.getByText("Your password doesn't work here")).toBeVisible();
  await capture(page, "sign-in-sso-led-back");
  await continueWithSSO(page).click();
  await expect(page).toHaveURL(/\/acme$/);
});

test("after the end of the license, people still sign in and SSO can be turned off", async ({ page, idp }) => {
  sql(`UPDATE instance_clock SET latest_at = now() + interval '400 days'`);
  sql(`SELECT pg_notify('pacetion_events', '{"type":"license.changed"}')`);
  idp.person = maya;
  await page.goto("/sign-in");
  await continueWithSSO(page).click();
  await expect(page).toHaveURL(/\/acme$/);

  // The owner does not need the identity provider.
  await page.context().clearCookies();
  await signIn(page, rafi.email);
  await page.goto(settings);
  await expect(page.getByText("The license has ended, so these settings are locked.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Save and test" })).toBeDisabled();
  await capture(page, "saml-license-ended", 1500);
  await show(page).click();
  await expect(show(page)).not.toBeChecked();
  await expect(required(page)).not.toBeChecked();
  await page.context().clearCookies();
  await page.goto("/sign-in");
  await expect(page.getByLabel("Email")).toBeVisible();
  await expect(continueWithSSO(page)).toHaveCount(0);
});
