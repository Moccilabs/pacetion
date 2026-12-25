import { createHmac } from "node:crypto";
import { type APIRequestContext, expect, test } from "@playwright/test";
import { runInOrder, seller, signIn, sql } from "./helpers";

runInOrder();

type Payment = { id: string; name?: string; email?: string; amount?: number; refunded?: number; license?: string };

/** Reports something the way the payment provider does. */
async function report(request: APIRequestContext, type: "payment.succeeded" | "payment.refunded", payment: Payment, secret = "e2e-webhook-secret") {
  const body = JSON.stringify({
    id: `${type}-${payment.id}`,
    type,
    payment: { paid_at: new Date().toISOString(), product: "pacetion-year", amount: 49900, currency: "EUR", ...payment },
  });
  const time = Math.floor(Date.now() / 1000);
  const signature = createHmac("sha256", secret).update(`${time}.${body}`).digest("hex");
  // The port changes when the server starts again.
  const answer = await request.post(`http://${seller("port", "app", "8080")}/api/v1/sales/reports`, {
    data: Buffer.from(body),
    headers: { "Content-Type": "application/json", "Fake-Signature": `t=${time},v1=${signature}` },
  });
  return answer.status();
}

type Email = { ID: string; Subject: string; To: { Address: string }[] };

const mailbox = <T>(path: string) => JSON.parse(seller("exec", "-T", "mailbox", "wget", "-q", "-O", "-", `http://127.0.0.1:8025/api/v1/${path}`)) as T;
const emails = () => mailbox<{ messages: Email[] }>("messages").messages;
const textOf = (email: Email) => mailbox<{ Text: string }>(`message/${email.ID}`).Text;
const keyIn = (text: string) => /^PACETION-1\.\S+$/m.exec(text)?.[0] ?? "";
const list = (...args: string[]) => seller("exec", "-T", "app", "pacetion", "license", "list", ...args);
const licenseID = (holder: string) => new RegExp(`${holder}.* ([0-9a-f-]{36})$`, "m").exec(list())?.[1] ?? "";

test("a payment becomes one license key, which works in another installation", async ({ page, request }) => {
  // The other installation has had a license before. Give it back its first day.
  sql(`DELETE FROM instance_license; DELETE FROM instance_clock; SELECT pg_notify('pacetion_events', '{"type":"license.changed"}');`);

  expect(await report(request, "payment.succeeded", { id: "p1" }, "guessed")).toBe(401);
  for (let n = 0; n < 3; n++) {
    expect(await report(request, "payment.succeeded", { id: "p1", name: "Lumen Studio", email: "ana@lumen.example" })).toBe(204);
  }
  await expect.poll(() => emails().length, { timeout: 20_000 }).toBe(1);
  const email = emails()[0]!;
  expect(email.To[0]!.Address).toBe("ana@lumen.example");

  await signIn(page, "rafi@company.com");
  await page.goto("/acme/settings/license");
  await page.getByRole("region", { name: "License key" }).getByRole("textbox").fill(keyIn(textOf(email)));
  await page.getByRole("button", { name: "Save key" }).click();
  await expect(page.getByText("Saved. The paid features of this license are on.")).toBeVisible();
  await expect(page.getByRole("region", { name: "Current license" })).toContainText("ActiveLumen Studio");
  expect((await page.request.put("/api/v1/workspaces/acme/paid-feature-probe")).status()).toBe(204);
  // This installation sells nothing.
  expect((await page.request.post("/api/v1/sales/reports", { data: {} })).status()).toBe(404);
});

test("a payment survives a mail server that is down and a server that is killed", async ({ request }) => {
  test.setTimeout(180_000);
  seller("stop", "mailbox"); // which also forgets the first email
  expect(await report(request, "payment.succeeded", { id: "p2", name: "Orbit", email: "leo@orbit.example" })).toBe(204);
  const inDatabase = (query: string) => seller("exec", "-T", "postgres", "psql", "-U", "pacetion_owner", "-d", "pacetion", "-At", "-c", query);
  const attempts = "SELECT count(*) FROM river_job WHERE kind = 'sales.license_email' AND state = 'retryable'";
  await expect.poll(() => inDatabase(attempts), { timeout: 30_000 }).toBe("1");
  const stored = inDatabase("SELECT key FROM sales_keys ORDER BY created_at DESC LIMIT 1");
  seller("kill", "app");
  seller("up", "--detach", "--wait", "mailbox", "app");
  await expect.poll(() => emails().length, { timeout: 120_000 }).toBe(1);
  expect(emails()[0]!.To[0]!.Address).toBe("leo@orbit.example");
  expect(keyIn(textOf(emails()[0]!))).toBe(stored);
});

test("the product owner counts licenses, sends a key again, and sees refunds and wrong payments", async ({ request }) => {
  expect(list()).toMatch(/^Active licenses: 2\n/);
  const id = licenseID("Orbit");
  seller("exec", "-T", "app", "pacetion", "license", "resend", id);
  const [again, first] = emails();
  expect(again!.To[0]!.Address).toBe("leo@orbit.example");
  expect(textOf(again!)).toBe(textOf(first!));

  expect(await report(request, "payment.refunded", { id: "p2", refunded: 49900 })).toBe(204);
  expect(await report(request, "payment.succeeded", { id: "p3", amount: 100, name: "Cheap", email: "eve@cheap.example" })).toBe(204);
  await expect.poll(() => list(), { timeout: 20_000 }).toContain("p3 at fake");
  expect(list()).toMatch(/^Active licenses: 1\n/);
  expect(list()).toContain("100 EUR is not the price");
  const rows = list("-csv").split(/\r?\n/);
  expect(rows[0]).toContain("license_id,holder,buyer_email,state,valid_until");
  expect(rows.find((row) => row.startsWith(id))).toContain(",Orbit,leo@orbit.example,refunded,");
  expect(emails()).toHaveLength(2);
});
