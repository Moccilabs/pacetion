import { execFileSync } from "node:child_process";
import { expect, type Page, test } from "@playwright/test";

const password = "correct horse battery";
const heading = (page: Page, name: string) => page.getByRole("heading", { name, exact: true });

function setupToken(): string {
  const log = execFileSync("docker", ["compose", "logs", "--no-color", "--no-log-prefix", "app"], { cwd: "..", encoding: "utf8" });
  const token = [...log.matchAll(/"setup_token":"([^"]+)"/g)].at(-1)?.[1];
  if (!token) throw new Error("the server log has no setup token");
  return token;
}

/** Saves the page at the three supported widths, and checks that nothing sticks out sideways. */
async function capture(page: Page, name: string) {
  for (const width of [1440, 768, 390]) {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
    for (const colorScheme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
      const moving = await page.evaluate(() => document.getAnimations().filter((a) => a instanceof CSSTransition).length);
      expect(moving, `${name} still fades between themes with reduced motion`).toBe(0);
      await page.screenshot({ path: `test-results/screens/${name}-${width}-${colorScheme}.png` });
    }
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow, `${name} scrolls sideways at ${width}px`).toBe(0);
  }
  await page.emulateMedia({ colorScheme: "light" });
  await page.setViewportSize({ width: 1440, height: 900 });
}

test.describe.configure({ mode: "serial" });

test.beforeEach(({ page, baseURL }) => {
  // INV-3: the app never contacts another server, and nothing breaks its own security policy.
  page.on("request", (request) => expect.soft(request.url().startsWith(baseURL!), request.url()).toBe(true));
  page.on("console", (message) => {
    expect.soft(message.text()).not.toContain("Content Security Policy");
  });
  page.on("pageerror", (error) => expect.soft(String(error)).toBe(""));
});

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
  const signIn = await page.request.post("/api/v1/auth/login", { data: { email: "rafi@company.com", password } });
  expect(signIn.status()).toBe(200);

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
