import { readFileSync } from "node:fs";
import { expect, type Page, test } from "@playwright/test";
import { capture, compose, composeWith, heading, pacetion, password, runInOrder, secondBrowser, signIn, sql } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const day = 86_400_000;
const inDays = (n: number) => new Date(Date.now() + n * day);
const isoDay = (date: Date) => date.toISOString().slice(0, 10);
const inWords = (date: Date) => new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" }).format(date);

const privateKey = "/tmp/owner/private.pem";
const createKey = (holder: string, until: Date) => pacetion("license", "create", "-private-key", privateKey, "-holder", holder, "-until", isoDay(until));

/** Lets time go by. The clock of the server stays, so it is behind afterwards. */
const pass = (days: number) =>
  sql(`UPDATE instance_clock SET latest_at = now() + interval '${days} days'; SELECT pg_notify('pacetion_events', '{"type":"license.changed"}');`);

const card = (page: Page, name: string) => page.getByRole("main").getByRole("region", { name });
const settings = "/api/v1/workspaces/acme/paid-feature-probe"; // of a paid feature, only in test builds

test("the product owner makes keys with a private key that nobody else can read", () => {
  // INV-3: from here on, nothing can come from another server. This has a container of its own, so that
  // workspace-outgoing.spec.ts does not take it for a request of the app.
  expect(() => compose("run", "--rm", "--no-deps", "-T", "--entrypoint", "wget", "app", "-q", "-T", "5", "-O", "/dev/null", "http://1.1.1.1/")).toThrow(/timed out/);

  const pem = readFileSync("../ee/license/testdata/test-private-key.pem", "utf8");
  composeWith(pem, "exec", "-T", "app", "sh", "-c", `mkdir -p /tmp/owner && cat > ${privateKey} && chmod 644 ${privateKey}`);
  expect(() => createKey("Acme Inc.", inDays(364))).toThrow(/other users can read/);
  compose("exec", "-T", "app", "chmod", "600", privateKey);
  const key = createKey("Nobody", inDays(5));
  expect(key).toMatch(/^PACETION-1\.[\w-]+\.[\w-]{86}$/);
  expect(pacetion("license", "show", key)).toContain(`Valid until: ${inWords(inDays(5))}`);
  expect(compose("exec", "-T", "app", "cat", "/tmp/owner/licenses.jsonl").trim().split("\n")).toHaveLength(1);
});

test("a license opens the paid features, and its end only locks their settings", async ({ page }) => {
  test.setTimeout(120_000);
  await signIn(page, rafi);
  const statusOf = async (method: "GET" | "PUT") => {
    const answer = await page.request.fetch(settings, { method });
    return answer.ok() ? "allowed" : `${answer.status()} ${((await answer.json()) as { code: string }).code}`;
  };
  await page.goto("/acme/settings/profile");
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "License" }).click();
  await expect(heading(page, "License")).toBeVisible();
  await expect(card(page, "Current license")).toContainText("This installation has no license");
  await capture(page, "license-none");
  expect(await statusOf("PUT")).toBe("403 license_required");
  expect(await statusOf("GET")).toBe("403 license_required");
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Audit log" }).click();
  await expect(heading(page, "The audit log needs a license")).toBeVisible();
  await capture(page, "audit-log-never-licensed");
  await page.getByRole("link", { name: "Go to License" }).click();

  const field = card(page, "License key").getByRole("textbox");
  const save = page.getByRole("button", { name: "Save key" });
  const key = createKey("Acme Inc.", inDays(364));
  await field.fill(key.slice(0, -1) + (key.endsWith("A") ? "B" : "A"));
  await save.click();
  await expect(page.getByText("This license key was changed after it was made.")).toBeVisible();
  await capture(page, "license-refused");
  await field.fill(`  ${key.slice(0, 50)}\n${key.slice(50)}\n`);
  await save.click();
  await expect(page.getByText("Saved. The paid features of this license are on.")).toBeVisible();
  await expect(card(page, "Current license")).toContainText(`ActiveAcme Inc.Valid until ${inWords(inDays(364))}`);
  await page.reload();
  await expect(card(page, "Paid features").getByText("On", { exact: true })).toHaveCount(2);
  await capture(page, "license-active");
  expect(await statusOf("PUT")).toBe("allowed");

  // A key that ends earlier needs a second look.
  await field.fill(createKey("Acme Inc.", inDays(100)));
  await save.click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(`The current license is valid until ${inWords(inDays(364))}.`);
  await capture(page, "license-older");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await page.reload();
  await expect(card(page, "Current license")).toContainText(inWords(inDays(364)));

  pass(340);
  await page.goto("/acme");
  const reminder = page.getByRole("complementary", { name: "License" });
  await expect(reminder).toContainText(`Your license ends on ${inWords(inDays(364))}`);
  await capture(page, "license-reminder");
  await reminder.getByRole("link", { name: "Go to License" }).click();
  await expect(card(page, "Current license")).toContainText("days left");
  await capture(page, "license-ends-soon");

  pass(366);
  await page.reload();
  await expect(card(page, "Current license")).toContainText(`EndedAcme Inc.Ended on ${inWords(inDays(364))}`);
  await expect(card(page, "Paid features").getByText("Settings locked")).toHaveCount(2);
  await expect(reminder).toHaveCount(0);
  await capture(page, "license-ended");
  expect(await statusOf("PUT")).toBe("403 license_expired");
  expect(await statusOf("GET")).toBe("allowed");

  // The audit log goes on.
  await page.goto("/acme/settings/audit-log");
  await expect(heading(page, `Your license ended on ${inWords(inDays(364))}`)).toBeVisible();
  await expect(page.getByRole("cell", { name: "License installed" })).toHaveCount(1);
  await capture(page, "audit-log-license-ended");
  expect((await page.request.put("/api/v1/workspaces/acme/join-link")).ok()).toBe(true);
  await page.reload();
  await expect(page.getByRole("cell", { name: "Join link created" })).toHaveCount(1);
  expect((await page.request.get("/api/v1/workspaces/acme/audit-log/export")).status()).toBe(200);

  // INV-4: the data can still be taken out.
  await page.goto("/acme/settings/import-export");
  await page.getByRole("button", { name: "Export workspace" }).click();
  const link = page.getByRole("region", { name: "History" }).getByRole("link", { name: /^Download the export of/ });
  await expect(link).toBeVisible({ timeout: 20_000 });
  const downloading = page.waitForEvent("download");
  await link.click();
  expect((await downloading).suggestedFilename()).toMatch(/^acme-export-.*\.zip$/);
});

test("somebody who does not manage the installation finds no such page", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  expect((await page.request.post("/api/v1/workspaces", { data: { name: "Lumen", slug: "lumen" } })).status()).toBe(201);
  const invited = await page.request.post("/api/v1/workspaces/lumen/invites", { data: { invites: [{ email: "omar@lumen.example", role: "owner" }] } });
  const { items } = (await invited.json()) as { items: { url: string }[] };
  const other = await secondBrowser(page, baseURL!);
  const joined = await other.request.post("/api/v1/auth/register", { data: { token: items[0]!.url.split("/").at(-1), name: "Omar Haddad", password } });
  expect(joined.status(), await joined.text()).toBe(201);
  expect((await other.request.get("/api/v1/instance/license")).status()).toBe(404);
  await other.goto("/lumen/settings/profile");
  await expect(heading(other, "Profile")).toBeVisible();
  await expect(other.getByRole("link", { name: "License" })).toHaveCount(0);
  await other.goto("/lumen/settings/license");
  await expect(heading(other, "This page wandered off")).toBeVisible();
  await other.context().close();
  // The later tests count on Rafi having no workspace besides Acme Corp.
  expect((await page.request.post("/api/v1/workspaces/lumen/archive", { data: { name: "Lumen" } })).status()).toBe(204);
});
