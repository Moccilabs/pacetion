import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vitest";
import { refused } from "../api/client";
import { fileSize } from "../file-size";
import { outdatedBy } from "../live/signals";
import { heading, open, press } from "../test/open";
import { acme, acmeAs, fakeServer, problem, rafi } from "../test/server";
import type { Billing, Invoice, Plan, Usage } from "./billing-queries";
import { contentOf, money, usageText } from "./billing-text";
import { leave } from "./leave";

vi.mock("./leave", () => ({ leave: vi.fn() }));
beforeEach(() => vi.mocked(leave).mockReset());

const page = "/acme/settings/billing";
const api = "/api/v1/workspaces/acme/billing";
const GB = 2 ** 30;

const free: Plan = {
  id: "free", name: "Free", description: "For small teams.", price: 0, currency: "USD", billed: "monthly", popular: false, trial_days: 0, features: [],
  limits: [{ kind: "seats", max: 10 }, { kind: "projects", max: 3 }, { kind: "storage", max: 5 * GB }],
};
const pro: Plan = { ...free, id: "pro", name: "Pro", price: 800, billed: "yearly", popular: true, features: ["integrations"], limits: [{ kind: "storage", max: 100 * GB }] };
const business: Plan = { ...pro, id: "business", name: "Business", price: 1600, popular: false, features: ["integrations", "audit_log"], limits: [{ kind: "storage", max: 1024 * GB }] };

const usage: Usage[] = [{ kind: "seats", used: 6, max: 10 }, { kind: "projects", used: 2, max: 3 }, { kind: "storage", used: 1.2 * GB, max: 5 * GB }];
const onFree: Billing = { plan: free, state: "free", usage, plans: [free, pro, business], can_pay: true };
const onPro: Billing = {
  ...onFree, plan: pro, state: "active", renews_at: "2027-01-21T10:00:00Z", usage: [{ kind: "seats", used: 12 }, { kind: "projects", used: 4 }, { kind: "storage", used: 0, max: 100 * GB }],
  payment: { billing_email: "billing@acme.com", card: { brand: "Visa", last4: "4242", expires: "08/28" } },
};
const invoice = (id: string, change: Partial<Invoice> = {}): Invoice => ({ id, number: `INV-${id}`, created_at: "2026-10-01T10:00:00Z", description: "Pro · 6 seats", amount: 4800, currency: "USD", status: "paid", ...change });

function cloud(billing: Billing, { workspace = acme, invoices = [] as Invoice[], features = ["billing", "audit_log"] } = {}) {
  const server = fakeServer({ user: { ...rafi, is_instance_admin: false }, workspaces: [workspace] });
  const state = { billing };
  server.on("GET /api/v1/instance", () => ({
    body: { version: "0.1.0", edition: "enterprise", features, setup_required: false, max_file_bytes: 50 << 20, clerk: { publishable_key: "pk_test_x", frontend_url: "https://clerk.example" } },
  }));
  server.on(`GET ${api}`, () => ({ body: state.billing }));
  server.on(`GET ${api}/invoices`, () => ({ body: { items: invoices } }));
  server.on(`POST ${api}/checkout`, () => ({ body: { url: "https://pay.example/checkout" } }));
  server.on(`POST ${api}/portal`, () => ({ body: { url: "https://pay.example/portal" } }));
  server.on(`DELETE ${api}/checkout`, () => {
    const { waiting: _, ...rest } = state.billing;
    state.billing = rest;
    return { status: 204 };
  });
  return { ...server, state };
}

const region = (name: string) => screen.findByRole("region", { name });
const planCard = (name: string) => within(screen.getByRole("listitem", { name }));
const lines = (name: string) => planCard(name).getAllByRole("listitem").map((item) => item.textContent);
const inMenu = () => within(screen.getByRole("navigation", { name: "Settings" })).queryByRole("link", { name: "Billing" });

describe("the billing page", () => {
  test("shows the plan, what is used, and what else there is", async () => {
    cloud(onFree);
    open(page);
    const current = within(await region("Current plan"));
    expect(current.getByText("$0 / month")).toBeTruthy();
    expect(current.getByRole("progressbar", { name: "Seats" }).getAttribute("aria-valuetext")).toBe("6 / 10");
    expect(current.getByText("1.2 / 5 GB")).toBeTruthy();
    expect(current.getByText("2 / 3")).toBeTruthy();
    expect(planCard("Free").getByText("Current plan")).toBeTruthy();
    expect(planCard("Free").queryByRole("button")).toBeNull();
    expect(lines("Free")).toEqual(["10 members", "3 projects", "5 GB of files"]);
    expect(lines("Pro")).toEqual(["Unlimited members", "Unlimited projects", "100 GB of files", "GitHub and Slack"]);
    expect(lines("Business")).toEqual(["Everything in Pro", "1 TB of files", "Audit log"]);
    expect(planCard("Pro").getByText("Most popular")).toBeTruthy();
    expect(planCard("Pro").getByText("per user / month, billed yearly")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Invoices" })).toBeNull();
    expect(inMenu()?.getAttribute("aria-current")).toBe("page");
  });

  test("leads to the payment provider for another plan", async () => {
    const server = cloud(onFree);
    open(page);
    await region("Current plan");
    await userEvent.click(planCard("Business").getByRole("button", { name: "Upgrade to Business" }));
    await waitFor(() => expect(leave).toHaveBeenCalledWith("https://pay.example/checkout"));
    expect(server.calls.find(({ operation }) => operation === `POST ${api}/checkout`)?.body).toEqual({ plan: "business" });
    // Nobody pays twice while the other page loads.
    expect(planCard("Pro").getByRole<HTMLButtonElement>("button", { name: "Upgrade to Pro" }).disabled).toBe(true);
  });

  test("says when the payment provider does not answer", async () => {
    const server = cloud(onFree);
    server.on(`POST ${api}/portal`, () => problem(503, "billing_unavailable", "The payment provider does not answer."));
    open(page);
    await region("Payment");
    await press("Manage payment");
    expect((await screen.findByRole("alert")).textContent).toContain("The payment provider does not answer.");
    expect(leave).not.toHaveBeenCalled();
  });

  test("waits for the payment, and changes once it is there", async () => {
    const server = cloud({ ...onFree, waiting: { plan: "pro", since: "2026-12-26T00:00:00Z" } });
    const app = open(`${page}?checkout=done`);
    const waiting = within(await region("Waiting for payment"));
    expect(waiting.getByText(/hasn't confirmed Pro yet/)).toBeTruthy();
    await waitFor(() => expect(app.search()).toBe(""));
    await userEvent.click(waiting.getByRole("button", { name: "Open payment again" }));
    await waitFor(() => expect(leave).toHaveBeenCalledWith("https://pay.example/checkout"));
    expect(server.calls.some(({ operation }) => operation === `DELETE ${api}/checkout`)).toBe(false);
    expect(outdatedBy({ id: "1", type: "billing.changed", subject_id: "w1" }, "acme").queries).toContainEqual(["workspaces", "billing", "acme"]);
  });

  test("does not wait for somebody who came back without paying", async () => {
    const server = cloud({ ...onFree, waiting: { plan: "pro", since: "2026-12-26T00:00:00Z" } });
    const app = open(`${page}?checkout=back`);
    await waitFor(() => expect(app.search()).toBe(""));
    expect(server.calls.some(({ operation }) => operation === `DELETE ${api}/checkout`)).toBe(true);
    await region("Current plan");
    expect(screen.queryByRole("region", { name: "Waiting for payment" })).toBeNull();
  });

  test("shows the card and the invoices of a subscription", async () => {
    cloud(onPro, { invoices: [invoice("2"), invoice("1", { status: "refunded", amount: 4050 })] });
    open(page);
    const current = within(await region("Current plan"));
    expect(current.getByText("$8 / member / month")).toBeTruthy();
    expect(current.getByText("Renews on 21 Jan 2027.")).toBeTruthy();
    expect(current.getByText("12 / Unlimited")).toBeTruthy();
    expect(current.queryByRole("button")).toBeNull();
    const payment = within(screen.getByRole("region", { name: "Payment method" }));
    expect(payment.getByText("4242")).toBeTruthy();
    expect(payment.getByText("08 / 28")).toBeTruthy();
    expect(payment.getByText("billing@acme.com")).toBeTruthy();
    const rows = within(await screen.findByRole("table", { name: "Invoices" })).getAllByRole("row").slice(1);
    expect(within(rows[0]!).getAllByRole("cell").slice(0, 5).map((cell) => cell.textContent)).toEqual(["INV-2", "1 Oct 2026", "Pro · 6 seats", "$48.00", "Paid"]);
    expect(within(rows[1]!).getByText("Refunded")).toBeTruthy();
    expect(within(rows[1]!).getByText("$40.50")).toBeTruthy();
    expect(within(rows[0]!).getByRole("link", { name: "Download INV-2" }).getAttribute("href")).toBe(`${api}/invoices/2/file`);
    expect(screen.getByRole("link", { name: "Download all" }).getAttribute("href")).toBe(`${api}/invoices/all`);
    expect(planCard("Free").getByRole("button", { name: "Change to Free" })).toBeTruthy();
  });

  test("tells about a payment that failed", async () => {
    const { renews_at: _, ...rest } = onPro;
    cloud({ ...rest, state: "past_due", ends_at: "2026-11-21T10:00:00Z" });
    open(page);
    const failed = within(await region("The last payment failed"));
    expect(failed.getByText(/Update the payment by 21 Nov 2026\. After that this workspace is on the Free plan/)).toBeTruthy();
    expect(screen.getByText("Active until 21 Nov 2026 while the payment is open.")).toBeTruthy();
    expect(screen.getByText("Payment is open")).toBeTruthy();
    await userEvent.click(failed.getByRole("button", { name: "Update payment" }));
    await waitFor(() => expect(leave).toHaveBeenCalledWith("https://pay.example/portal"));
  });

  test("says that a payment which is still open has cost the plan", async () => {
    const { renews_at: _, ...rest } = onPro;
    cloud({ ...rest, plan: free, usage, state: "past_due" });
    open(page);
    const failed = within(await region("The last payment failed"));
    expect(failed.getByText(/^This workspace is on the Free plan because the payment is still open\. Paying it brings your plan back\..* over the limits you can't add/)).toBeTruthy();
    expect(screen.getByText("You have this plan until the open payment is paid.")).toBeTruthy();
    expect(screen.queryByText(/Active until|Update the payment by|Invalid/)).toBeNull();
    await userEvent.click(failed.getByRole("button", { name: "Update payment" }));
    await waitFor(() => expect(leave).toHaveBeenCalledWith("https://pay.example/portal"));
  });

  test("offers to keep a plan that was cancelled", async () => {
    const { renews_at: _, ...rest } = onPro;
    cloud({ ...rest, state: "cancelled", ends_at: "2026-11-21T10:00:00Z" });
    open(page);
    await region("Current plan");
    expect(screen.getByText(/^Active until 21 Nov 2026\. After that/)).toBeTruthy();
    expect(planCard("Pro").getByRole("button", { name: "Keep Pro" })).toBeTruthy();
    expect(planCard("Free").getByText("From 21 Nov 2026")).toBeTruthy();
    expect(planCard("Free").queryByRole("button")).toBeNull();
  });

  test("counts the days of a trial", async () => {
    const ends = new Date(Date.now() + 6.5 * 86_400_000).toISOString();
    cloud({ ...onPro, state: "trialing", trial_ends_at: ends, renews_at: ends });
    open(page);
    expect(await screen.findByText("Pro trial · 7 days left")).toBeTruthy();
    expect(screen.getByText(/^After trial · /)).toBeTruthy();
  });

  test("stays calm when the workspace has more than its plan allows", async () => {
    cloud({ ...onFree, state: "ended", usage: [{ kind: "seats", used: 12, max: 10 }, ...usage.slice(1)] });
    open(page);
    const current = within(await region("Current plan"));
    expect(current.getByText("12 / 10")).toBeTruthy();
    expect(current.getByText(/Nothing is deleted/)).toBeTruthy();
    expect(current.getByRole("button", { name: "Upgrade to Pro" })).toBeTruthy();
  });

  test("offers nothing without a payment provider", async () => {
    cloud({ ...onFree, can_pay: false });
    open(page);
    await region("Current plan");
    expect(screen.queryByRole("button", { name: /Upgrade|Manage/ })).toBeNull();
    expect(screen.queryByRole("region", { name: "Payment" })).toBeNull();
  });

  test("is for owners, and for the cloud with plans", async () => {
    cloud(onFree, { workspace: acmeAs("admin") });
    open(page);
    expect(await heading("This page wandered off")).toBeTruthy();
  });

  test("does not exist without plans", async () => {
    cloud(onFree, { features: [] });
    open("/acme/settings/general");
    await heading("General");
    expect(inMenu()).toBeNull();
  });

  test("does not exist on other installations", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    server.on("GET /api/v1/instance", () => ({ body: { version: "0.1.0", edition: "enterprise", features: [], setup_required: false } }));
    server.on("GET /api/v1/instance/license", () => ({ body: { state: "none", version: 0, ends_soon: false, days_left: 0, features: [] } }));
    open("/acme/settings/general");
    await heading("General");
    expect(inMenu()).toBeNull();
  });
});

const full = (kind: string, max: number, used = max) => problem(403, "plan_limit", "The Free plan has no room.", { limit: { kind, plan: "Free", max, used } });

const refuse = (body: ReturnType<typeof problem>["body"], method = "POST") => act(() => void refused(new Request("http://localhost/api", { method }), 403, body as object));

describe("a limit of the plan", () => {
  test("is explained where it was reached, with the way to upgrade", async () => {
    const server = cloud(onFree);
    server.on("POST /api/v1/workspaces/acme/invites", () => full("seats", 10));
    const app = open("/acme/settings/members");
    await press((await screen.findByRole("button", { name: "Invite" })).textContent!);
    await userEvent.type(screen.getByLabelText("Email address 1"), "maya@company.com");
    await press("Create 1 invite link");
    const dialog = within(await screen.findByRole("dialog", { name: "The Free plan has 10 members" }));
    expect(dialog.getByText("Acme has 10. Upgrade to invite more people.")).toBeTruthy();
    // Without an upgrade, what was typed is still there.
    await userEvent.click(dialog.getByRole("button", { name: "Cancel" }));
    expect(screen.getByLabelText<HTMLInputElement>("Email address 1").value).toBe("maya@company.com");
    await press("Create 1 invite link");
    await userEvent.click(await screen.findByRole("link", { name: "See plans" }));
    await region("Current plan");
    expect(app.path()).toBe(page);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  test("leads out of a form on the billing page itself", async () => {
    const server = cloud(onFree);
    server.on("POST /api/v1/workspaces/acme/invites", () => full("seats", 10, 12));
    open(page);
    await press((await screen.findByRole("button", { name: "Invite" })).textContent!);
    await userEvent.type(screen.getByLabelText("Email address 1"), "maya@company.com");
    await press("Create 1 invite link");
    expect(await screen.findByText("Acme has 12. Upgrade to invite more people.")).toBeTruthy();
    await userEvent.click(screen.getByRole("link", { name: "See plans" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  test("tells others whom to ask", async () => {
    cloud(onFree, { workspace: acmeAs("admin") });
    open("/acme/settings/members");
    await screen.findByRole("button", { name: "Invite" });
    refuse(full("projects", 3).body);
    expect(await screen.findByRole("dialog", { name: "The Free plan has 3 projects" })).toBeTruthy();
    expect(screen.getByText("Acme has 3. Ask an owner to upgrade to add more projects.")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "See plans" })).toBeNull();
    refuse(full("storage", 5 * GB, 4.9 * GB).body);
    expect(await screen.findByRole("dialog", { name: "The Free plan has 5 GB of files" })).toBeTruthy();
    expect(screen.getByText(/^Acme has 4\.9 GB\./)).toBeTruthy();
    refuse(problem(403, "plan_feature", "The plan of this workspace doesn't include this.").body);
    expect(await screen.findByRole("dialog", { name: "Your plan doesn't include this" })).toBeTruthy();
    await userEvent.click(screen.getAllByRole("button", { name: "Close" })[0]!);
    // A page that cannot load says so itself.
    refuse(full("seats", 10).body, "GET");
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});

describe("the audit log in the cloud", () => {
  const log = "GET /api/v1/workspaces/acme/audit-log";

  test("leads to the plans when the plan does not have it", async () => {
    cloud(onFree).on(log, () => problem(403, "plan_feature"));
    open("/acme/settings/audit-log");
    const missing = within(await region("The audit log isn't in your plan"));
    expect(missing.getByRole("link", { name: "See plans" }).getAttribute("href")).toBe(page);
    expect(missing.getByText(/Changes are being recorded, and you can read them with a plan that has the audit log\./)).toBeTruthy();
  });

  test("goes on after a change to a smaller plan", async () => {
    cloud(onFree).on(log, () => ({ body: { items: [], recording_since: "2026-12-20T09:00:00Z", empty: true, license: { state: "ended" } } }));
    open("/acme/settings/audit-log");
    expect(await screen.findByText("Your plan no longer includes the audit log")).toBeTruthy();
    expect(screen.queryByText(/license/i)).toBeNull();
  });
});

describe("the words about plans", () => {
  test("format money in every currency", () => {
    expect(money(800, "USD", { short: true })).toBe("$8");
    expect(money(850, "USD", { short: true })).toBe("$8.50");
    expect(money(4800, "EUR")).toBe("€48.00");
    expect(money(1200, "JPY")).toBe("¥1,200");
  });

  test("list everything when a plan is not simply larger", () => {
    const odd: Plan = { ...business, features: ["audit_log", "something_new"] };
    expect(contentOf(odd, [free, pro, odd])).toEqual(["Unlimited members", "Unlimited projects", "1 TB of files", "Audit log"]);
    expect(contentOf({ ...free, limits: [{ kind: "seats", max: 1 }] }, [])).toEqual(["1 member", "Unlimited projects", "Unlimited files"]);
  });

  test("say how much is used", () => {
    expect(usageText({ kind: "storage", used: 300 * 2 ** 20, max: 5 * GB })).toBe("300 MB / 5 GB");
    expect(usageText({ kind: "storage", used: 0, max: 5 * GB })).toBe("0 / 5 GB");
    expect(usageText({ kind: "seats", used: 1200 })).toBe("1,200 / Unlimited");
    expect([fileSize(5 * GB), fileSize(1024 * GB), fileSize(2 ** 30 - 1), fileSize(1.5 * 2 ** 20)]).toEqual(["5 GB", "1 TB", "1 GB", "1.5 MB"]);
  });
});
