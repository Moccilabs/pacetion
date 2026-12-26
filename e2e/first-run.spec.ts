import { expect, type Locator, test } from "@playwright/test";
import { capture, heading, password, runInOrder, serverLog, signIn } from "./helpers";

function setupToken(): string {
  const token = [...serverLog().matchAll(/"setup_token":"([^"]+)"/g)].at(-1)?.[1];
  if (!token) throw new Error("the server log has no setup token");
  return token;
}

runInOrder();

test("from an empty installation to the first workspace, out and in again", async ({ page, context }) => {
  await page.goto("/");
  await expect(heading(page, "Set up Pacetion")).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/setup");
  await capture(page, "setup");

  await page.getByLabel("Setup token").fill("wrong-token");
  await page.getByLabel("Full name").fill("Rafi Pratama");
  await page.getByLabel("Email").fill("rafi@company.com");
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Create account" }).click();
  await expect(page.getByText("This setup token is not valid.")).toBeVisible();
  await capture(page, "setup-error");

  await page.getByLabel("Setup token").fill(setupToken());
  await page.getByRole("button", { name: "Create account" }).click();

  await expect(heading(page, "Create your workspace")).toBeVisible();
  await page.getByLabel("Workspace name").fill("Settings");
  await expect(page.getByText("This URL is reserved.")).toBeVisible();
  await page.getByLabel("Workspace name").fill("Acme");
  await expect(page.getByText("/acme is available")).toBeVisible();
  await page.getByLabel("Team size").selectOption("6-20");
  await page.getByRole("button", { name: "Product" }).click();
  await page.getByRole("button", { name: "Engineering" }).click();
  await capture(page, "create-workspace");
  await page.getByRole("button", { name: "Continue" }).click();

  await expect(heading(page, "Invite your team")).toBeVisible();
  await expect(page.getByLabel("Join link")).toHaveValue(/\/join\/./);
  await capture(page, "invite-team");
  await page.getByRole("link", { name: "Skip for now" }).click();
  await expect(heading(page, "Acme is ready")).toBeVisible();
  await capture(page, "get-started");
  await page.getByRole("link", { name: "Go to Acme" }).click();

  await expect(heading(page, "Welcome to Acme")).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/acme");
  await capture(page, "dashboard");
  const oldCookies = await context.cookies();
  expect(oldCookies.map((cookie) => cookie.httpOnly)).toEqual([true]);

  await page.getByRole("button", { name: "Account of Rafi Pratama" }).click();
  await page.screenshot({ path: "test-results/screens/account-menu-1440-light.png" });
  await page.getByRole("button", { name: "Log out" }).click();
  await expect(heading(page, "Welcome back")).toBeVisible();
  await capture(page, "sign-in");

  // The old cookie is worthless after signing out.
  await context.addCookies(oldCookies);
  expect((await page.request.get("/api/v1/me")).status()).toBe(401);
  await context.clearCookies();

  // A link into the workspace survives signing in.
  await page.goto("/acme");
  await expect(heading(page, "Welcome back")).toBeVisible();
  await page.getByLabel("Email").fill("rafi@company.com");
  await page.getByLabel("Password", { exact: true }).fill("wrong password");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("alert")).toContainText("Wrong email or password");
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(heading(page, "Welcome to Acme")).toBeVisible();

  // Setup is over for good.
  await page.goto("/setup");
  await expect(heading(page, "Welcome to Acme")).toBeVisible();
});

test("the phone layout has its own navigation, and errors have their own pages", async ({ page }) => {
  await signIn(page, "rafi@company.com");

  await page.goto("/no-such-workspace");
  await expect(heading(page, "This page wandered off")).toBeVisible();
  await capture(page, "error-404");

  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("link", { name: "Back to dashboard" }).click();
  await expect(heading(page, "Welcome to Acme")).toBeVisible();
  await page.getByRole("button", { name: "Open navigation" }).click();
  const drawer = page.getByRole("dialog", { name: "Navigation" });
  await expect(drawer).toBeVisible();
  await page.screenshot({ path: "test-results/screens/drawer-390-light.png" });
  await drawer.getByRole("link", { name: "Home" }).click();
  await expect(drawer).toBeHidden();
  await page.getByRole("button", { name: "Me", exact: true }).click();
  await expect(page.getByRole("button", { name: "Log out" })).toBeVisible();
  await page.screenshot({ path: "test-results/screens/account-menu-390-light.png" });
  await page.keyboard.press("Escape");
  await expect(page.getByRole("button", { name: "Log out" })).toBeHidden();

  await page.route("**/api/v1/workspaces/acme", (route) =>
    route.fulfill({
      status: 500,
      contentType: "application/problem+json",
      json: { type: "about:blank", title: "Internal Server Error", status: 500, code: "internal_error", request_id: "req_8f2c1a9e-4b7d" },
    }),
  );
  await page.reload();
  await expect(heading(page, "Something went wrong on our end")).toBeVisible();
  await expect(page.getByText("req_8f2c1a9e-4b7d")).toBeVisible();
  await capture(page, "error-500");
  await page.unroute("**/api/v1/workspaces/acme");
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(heading(page, "Welcome to Acme")).toBeVisible();
});

test("someone joins with an invite link, gets another role and is removed", async ({ page, context, browser, baseURL }) => {
  test.setTimeout(120_000); // Many steps in three browsers.
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await signIn(page, "rafi@company.com");
  await page.goto("/acme");
  await page.getByRole("link", { name: "Settings" }).click();
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Members" }).click();
  await expect(heading(page, "Members & roles")).toBeVisible();

  // This installation has no mail server: it hands out links, and says nothing about sending.
  await page.getByRole("button", { name: "Invite members" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Email address 1").fill("Dina@Company.com");
  await dialog.getByLabel("Email address 2").fill("bayu@partner.com");
  await dialog.getByLabel("Role 2").selectOption("guest");
  await expect(dialog.getByLabel("Join link")).toHaveValue(/\/join\/./);
  const oldJoinLink = await dialog.getByLabel("Join link").inputValue();
  await dialog.getByRole("button", { name: "Reset link" }).click();
  await expect(dialog.getByLabel("Join link")).not.toHaveValue(oldJoinLink);
  const joinLink = await dialog.getByLabel("Join link").inputValue();
  await capture(page, "invite-dialog");
  await dialog.getByRole("button", { name: "Create 2 invite links" }).click();
  await expect(heading(page, "Share the invite links")).toBeVisible();
  await expect(dialog).not.toContainText(/\bsen[dt]\b/i);
  await capture(page, "invite-links");
  await dialog.getByRole("button", { name: "Copy link for dina@company.com" }).click();
  await expect(dialog.getByText("Copied")).toBeVisible();
  const link = await page.evaluate(() => navigator.clipboard.readText());
  expect(link).toMatch(new RegExp(`^${baseURL}/invite/[\\w-]+$`));
  await dialog.getByRole("button", { name: "Done" }).click();
  await expect(page.getByRole("cell", { name: "dina@company.com", exact: true })).toBeVisible();
  await capture(page, "pending-invites");

  const other = await browser.newContext({ baseURL: baseURL! });
  const dina = await other.newPage();
  await dina.goto(link);
  await expect(heading(dina, "Join Acme")).toBeVisible();
  await expect(dina.getByLabel("Email")).toHaveValue("dina@company.com");
  await capture(dina, "join");
  await dina.getByLabel("Full name").fill("Dina Kusuma");
  await dina.getByLabel("Password", { exact: true }).fill(password);
  await dina.getByRole("button", { name: "Create account and join" }).click();
  await expect(heading(dina, "Welcome to Acme")).toBeVisible();

  // The link worked once. Whoever joined is led to the workspace, anyone else is not.
  const stranger = await browser.newPage({ baseURL: baseURL! });
  await stranger.goto(link);
  await expect(heading(stranger, "This invite no longer works")).toBeVisible();
  await capture(stranger, "invite-dead");
  await stranger.goto(oldJoinLink);
  await expect(heading(stranger, "This invite no longer works")).toBeVisible();
  await stranger.goto(joinLink);
  await expect(heading(stranger, "Join Acme")).toBeVisible();
  await stranger.close();

  // As a member she sees the others, but cannot change anything.
  await dina.getByRole("link", { name: "Settings" }).click();
  await expect(heading(dina, "Profile")).toBeVisible();
  await expect(dina.getByRole("link", { name: "General" })).toHaveCount(0);
  await dina.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Members" }).click();
  await expect(dina.getByRole("row", { name: /Rafi Pratama/ })).toBeVisible();
  await expect(dina.getByRole("button", { name: /Invite/ })).toHaveCount(0);
  await expect(dina.getByRole("checkbox")).toHaveCount(0);
  await capture(dina, "members-as-member");

  await page.getByRole("tab", { name: /Members/ }).click();
  const row: Locator = page.getByRole("row", { name: /Dina Kusuma/ });
  await expect(row).toContainText("Online");
  await row.getByRole("checkbox").check();
  await expect(page.getByText("1 selected")).toBeVisible();
  await capture(page, "members");
  await row.getByRole("checkbox").uncheck();
  await row.getByLabel("Role of Dina Kusuma").selectOption("guest");
  await expect(row.getByText("External")).toBeVisible();

  // The new role counts from the next request on.
  expect((await dina.request.get("/api/v1/workspaces/acme/members")).status()).toBe(403);
  await dina.reload();
  await expect(heading(dina, "This page wandered off")).toBeVisible();
  await dina.goto("/acme");
  await expect(heading(dina, "Welcome to Acme")).toBeVisible();
  // A guest only has settings for the own account.
  await dina.getByRole("link", { name: "Settings" }).click();
  await expect(dina.getByRole("link", { name: "Security" })).toBeVisible();
  await expect(dina.getByRole("link", { name: "Members" })).toHaveCount(0);

  await row.getByRole("button", { name: "Actions for Dina Kusuma" }).click();
  await page.screenshot({ path: "test-results/screens/member-menu-1440-light.png" });
  await page.getByRole("button", { name: "Remove from workspace" }).click();
  await expect(heading(page, "Remove Dina Kusuma?")).toBeVisible();
  await capture(page, "remove-member");
  await page.getByRole("dialog").getByRole("button", { name: "Remove" }).click();
  await expect(row).toHaveCount(0);

  expect((await dina.request.get("/api/v1/workspaces/acme")).status()).toBe(404);
  await dina.reload();
  await expect(heading(dina, "This page wandered off")).toBeVisible();
  await other.close();

  // No token of a link reached the log.
  expect(serverLog()).not.toContain(link.split("/").at(-1)!);
});
