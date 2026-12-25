import { expect, type Page, test } from "@playwright/test";
import { capture, heading, pacetion, password, runInOrder, serverLog, signIn, watch } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const priya = "priya@company.com";

/** Opens another browser. */
async function secondBrowser(page: Page, baseURL: string, options: { colorScheme?: "dark" | "light" } = {}) {
  const context = await page.context().browser()!.newContext({ baseURL, ...options });
  const other = await context.newPage();
  watch(other, baseURL);
  return other;
}

test("two admins change the settings, and nobody's work gets lost", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  const invited = await page.request.post("/api/v1/workspaces/acme/invites", { data: { invites: [{ email: priya, role: "admin" }] } });
  const { items } = (await invited.json()) as { items: { url: string }[] };
  const other = await secondBrowser(page, baseURL!);
  const token = items[0]!.url.split("/").at(-1)!;
  const joined = await other.request.post("/api/v1/auth/register", { data: { token, name: "Priya Nair", password } });
  expect(joined.status()).toBe(201);

  await page.goto("/acme/settings/general");
  await expect(heading(page, "General")).toBeVisible();
  await other.goto("/acme/settings/general");
  await expect(heading(other, "General")).toBeVisible();
  await expect(heading(other, "Danger zone")).toHaveCount(0);
  await capture(page, "settings-general", 1900);

  await page.getByLabel("Workspace name").fill("Acme Corp");
  await page.getByLabel("Description").fill("Product design & engineering for everyone at Acme.");
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(page.getByText("Saved. Everyone in the workspace sees the changes.")).toBeVisible();

  await other.getByLabel("Description").fill("Written by Priya");
  await other.getByRole("button", { name: "Save changes" }).click();
  const notice = other.getByRole("alert");
  await expect(notice).toContainText("Everyone in Acme already sees the newer version.");
  await expect(other.getByLabel("Description")).toHaveValue("Written by Priya");
  await capture(other, "settings-conflict");
  await notice.getByRole("button", { name: "Load latest" }).click();
  await expect(notice).toHaveCount(0);
  await expect(other.getByLabel("Workspace name")).toHaveValue("Acme Corp");
  await other.getByLabel("Description").fill("Written by Priya");
  await other.getByRole("button", { name: "Save changes" }).click();
  await expect(other.getByText("Saved. Everyone in the workspace sees the changes.")).toBeVisible();

  // The page follows the new address, and the old one is gone.
  await other.getByLabel("Workspace URL").fill("settings");
  await expect(other.getByText("This URL is reserved.")).toBeVisible();
  await other.getByLabel("Workspace URL").fill("acme-corp");
  await other.getByRole("button", { name: "Save changes" }).click();
  await expect(other).toHaveURL(/\/acme-corp\/settings\/general$/);
  await page.goto("/acme");
  await expect(heading(page, "This page wandered off")).toBeVisible();
  await page.goto("/acme-corp");
  await expect(heading(page, "Welcome to Acme Corp")).toBeVisible();

  // Preferences are saved as soon as they are chosen.
  await other.getByLabel("Default timezone").selectOption("Asia/Jakarta");
  await other.getByLabel("Week starts on").selectOption("sunday");
  await expect
    .poll(async () => (await page.request.get("/api/v1/workspaces/acme-corp")).json())
    .toMatchObject({ timezone: "Asia/Jakarta", week_start: "sunday", description: "Written by Priya" });
  await other.context().close();
});

test("a profile and a theme follow the account", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  await page.goto("/acme-corp/settings/profile");
  await page.getByLabel("Title").fill("Product Lead");
  await page.getByLabel("Timezone").selectOption("Asia/Jakarta");
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(page.getByText("Saved.")).toBeVisible();
  await capture(page, "settings-profile");
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Members" }).click();
  await expect(page.getByRole("row", { name: /Rafi Pratama/ })).toContainText("Product Lead · Jakarta");

  const background = (target: Page) => target.evaluate(() => getComputedStyle(document.documentElement).backgroundColor);
  const dark = "rgb(10, 10, 10)";
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Preferences" }).click();
  await expect(page.getByRole("radio", { name: "System" })).toBeChecked();
  await capture(page, "settings-preferences");
  expect(await background(page)).toBe("rgb(255, 255, 255)");
  await page.getByRole("radio", { name: "Dark" }).check();
  await expect.poll(() => background(page)).toBe(dark);
  await expect.poll(async () => ((await (await page.request.get("/api/v1/me")).json()) as { theme: string }).theme).toBe("dark");
  await page.screenshot({ path: "test-results/screens/settings-preferences-dark-chosen-1440.png" });

  // The next visit is dark before the app has even started.
  await page.route("**/assets/*.js", (route) => route.abort());
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(page.locator("#root")).toBeEmpty();
  expect(await background(page)).toBe(dark);
  await page.unroute("**/assets/*.js");

  const other = await secondBrowser(page, baseURL!, { colorScheme: "light" });
  await signIn(other, rafi);
  await other.goto("/acme-corp/settings/preferences");
  await expect(other.getByRole("radio", { name: "Dark" })).toBeChecked();
  expect(await background(other)).toBe(dark);
  await other.getByRole("radio", { name: "System" }).check();
  await expect.poll(() => background(other)).toBe("rgb(255, 255, 255)");
  await expect.poll(async () => ((await (await other.request.get("/api/v1/me")).json()) as { theme: string }).theme).toBe("system");
  await other.context().close();
});

test("a new password signs the other browser out", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, rafi);
  await other.goto("/acme-corp");
  await expect(heading(other, "Welcome to Acme Corp")).toBeVisible();

  await page.goto("/acme-corp/settings/security");
  await expect(page.getByText("This device")).toBeVisible();
  await expect(page.getByRole("button", { name: /^Sign out Chrome on/ }).first()).toBeVisible();
  await capture(page, "settings-security");
  await page.getByRole("button", { name: "Change password" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Current password").fill("not my password");
  await dialog.getByLabel("New password", { exact: true }).fill("a brand new password");
  await dialog.getByLabel("Confirm new password").fill("a brand new password");
  await dialog.getByRole("button", { name: "Change password" }).click();
  await expect(dialog.getByText("This is not your current password.")).toBeVisible();
  await capture(page, "change-password");
  expect((await other.request.get("/api/v1/me")).status()).toBe(200);
  await dialog.getByLabel("Current password").fill(password);
  await dialog.getByRole("button", { name: "Change password" }).click();
  await expect(page.getByText("Password changed. All other devices are signed out.")).toBeVisible();
  await expect(page.getByRole("button", { name: /^Sign out Chrome/ })).toHaveCount(0);

  await other.reload();
  await expect(heading(other, "Welcome back")).toBeVisible();
  await other.context().close();
});

test("without email, a command makes the link for a new password", async ({ page, baseURL }) => {
  const signedIn = await secondBrowser(page, baseURL!);
  await signIn(signedIn, rafi, "a brand new password");

  await page.goto("/sign-in");
  await page.getByRole("link", { name: "Forgot password?" }).click();
  await expect(heading(page, "Reset your password")).toBeVisible();
  await expect(page.getByText(/Ask the admin of this installation/)).toBeVisible();
  await capture(page, "forgot-password-without-email");
  // How the page looks on an installation that sends email.
  const instance = (await (await page.request.get("/api/v1/instance")).json()) as object;
  await page.route("**/api/v1/instance", (route) => route.fulfill({ json: { ...instance, features: ["email"] } }));
  await page.reload();
  await expect(page.getByRole("button", { name: "Send reset link" })).toBeVisible();
  await capture(page, "forgot-password");
  await page.unroute("**/api/v1/instance");

  expect(() => pacetion("reset-password", "nobody@company.com")).toThrow(/no account/);
  const link = pacetion("reset-password", rafi);
  expect(link).toMatch(new RegExp(`^${baseURL}/reset-password/[\\w-]+$`));
  await page.goto(link);
  await expect(heading(page, "Choose a new password")).toBeVisible();
  await capture(page, "reset-password");
  await page.getByLabel("New password", { exact: true }).fill(password);
  await page.getByLabel("Confirm new password").fill(password);
  await page.getByRole("button", { name: "Save new password" }).click();
  await expect(heading(page, "Password changed")).toBeVisible();
  await capture(page, "password-changed");
  expect((await signedIn.request.get("/api/v1/me")).status()).toBe(401);
  await signedIn.context().close();

  await page.getByRole("link", { name: "Go to sign in" }).click();
  await page.getByLabel("Email").fill(rafi);
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(heading(page, "Welcome to Acme Corp")).toBeVisible();
  await page.goto(link);
  await expect(heading(page, "This link no longer works")).toBeVisible();
  await capture(page, "reset-password-dead");
  expect(serverLog()).not.toContain(link.split("/").at(-1)!);
});

test("the owner hands over a workspace, and deletes and restores one", async ({ page }) => {
  await signIn(page, rafi);
  await page.goto("/acme-corp/settings/general");
  await page.getByRole("button", { name: "Transfer" }).click();
  await expect(page.getByLabel("New owner")).toContainText("Priya Nair");
  await capture(page, "transfer-ownership");
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();

  await page.getByRole("button", { name: "Delete workspace" }).click();
  const dialog = page.getByRole("dialog");
  const confirm = dialog.getByRole("button", { name: "Delete workspace" });
  await expect(dialog).toContainText("For 90 days");
  await expect(confirm).toBeDisabled();
  await dialog.getByRole("textbox").fill("Acme Corp");
  await expect(confirm).toBeEnabled();
  await capture(page, "delete-workspace");
  await confirm.click();
  await expect(heading(page, "Create your workspace")).toBeVisible();
  expect((await page.request.get("/api/v1/workspaces/acme-corp")).status()).toBe(404);

  expect(pacetion("restore-workspace", "acme-corp")).toContain("Acme Corp is back");
  await page.goto("/");
  await expect(heading(page, "Welcome to Acme Corp")).toBeVisible();

  await page.goto("/acme-corp/settings/general");
  await page.getByRole("button", { name: "Transfer" }).click();
  await page.getByLabel("New owner").selectOption({ label: `Priya Nair (${priya}) · Admin` });
  await page.getByRole("button", { name: "Transfer ownership" }).click();
  await expect(heading(page, "Danger zone")).toHaveCount(0);
  await expect(page.getByRole("dialog")).toHaveCount(0);
});
