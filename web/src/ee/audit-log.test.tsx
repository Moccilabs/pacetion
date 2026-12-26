import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import { heading, open, press } from "../test/open";
import { acme, acmeAs, fakeServer, problem, rafi } from "../test/server";
import { moment } from "./audit-log";
import { exportURL, filterOf, searchOf } from "./audit-log-queries";
import type { AuditEntry } from "./audit-log-text";
import type { components } from "./schema";

type Log = components["schemas"]["AuditLogBody"];

const page = "/acme/settings/audit-log";
const get = "GET /api/v1/workspaces/acme/audit-log";
const getPeople = "GET /api/v1/workspaces/acme/audit-log/people";

const maya = "00000000-0000-4000-8000-000000000001";
const ben = "00000000-0000-4000-8000-000000000002";
const people = [
  { ref: ben, name: "Ben Kusuma" },
  { ref: maya, name: "Maya Arif" },
  { ref: "pacetion", name: "Pacetion" },
];

const roleChanged: AuditEntry = {
  id: "e1",
  created_at: "2026-12-24T08:12:00Z",
  event: "member.role_changed",
  actor: { id: rafi.id, name: "Rafi Pratama" },
  subject: { type: "person", id: maya, name: "Maya Arif", email: "maya@company.com" },
  changes: [{ field: "role", old: "member", new: "admin" }],
};
const deleted: AuditEntry = { id: "e2", created_at: "2025-12-22T11:03:00Z", event: "project.deleted", subject: { type: "project", name: "Website" }, changes: [] };

const log = (change: Partial<Log> = {}): Log => ({ items: [roleChanged, deleted], recording_since: "2026-12-20T09:00:00Z", empty: false, license: { state: "active" }, ...change });

type Options = { user?: typeof rafi; workspace?: typeof acme; features?: string[] };

/** An installation with paid features. `answer` is null without a license. */
function paidServer(answer: ((query: URLSearchParams) => Log) | null, { user = rafi, workspace = acme, features = answer ? ["audit_log"] : [] }: Options = {}) {
  const server = fakeServer({ user, workspaces: [workspace] });
  server.on("GET /api/v1/instance", () => ({ body: { version: "0.1.0", edition: "enterprise", features, setup_required: false } }));
  server.on("GET /api/v1/instance/license", () => ({ body: { state: "none", version: 0, ends_soon: false, days_left: 0, features: [] } }));
  server.on(get, ({ url }) => (answer ? { body: answer(url.searchParams) } : problem(403, "license_required", "This is a paid feature.")));
  server.on(getPeople, ({ url }) => {
    const ids = url.searchParams.get("id")?.split(",") ?? [];
    const search = (url.searchParams.get("search") ?? "").toLowerCase();
    return { body: { items: people.filter(({ ref, name }) => (ids.length === 0 || ids.includes(ref)) && name.toLowerCase().includes(search)) } };
  });
  return server;
}

const other = { ...rafi, is_instance_admin: false };
const inMenu = () => within(screen.getByRole("navigation", { name: "Settings" })).queryByRole("link", { name: "Audit log" });
const exported = () => screen.getByRole("link", { name: "Export CSV" }).getAttribute("href");

describe("the audit log", () => {
  test("shows who changed what, and since when", async () => {
    paidServer(() => log());
    open(page);
    const table = within(await screen.findByRole("table", { name: "Entries" }));
    const rows = table.getAllByRole("row").slice(1).map((row) => within(row).getAllByRole("cell").map((cell) => cell.textContent));
    expect(rows[0]!.slice(1)).toEqual(["Rafi Pratama", "Role changed", "Maya Arif: Member → Admin"]);
    expect(rows[1]!.slice(1)).toEqual(["Pacetion", "Project deleted", "Website"]);
    const kept = within(screen.getByRole("region", { name: "Kept for" }));
    expect(kept.getByText("No limit")).toBeTruthy();
    expect(kept.getByText("20 Dec 2026")).toBeTruthy();
    expect(inMenu()?.getAttribute("aria-current")).toBe("page");
    expect(exported()).toBe("/api/v1/workspaces/acme/audit-log/export?days=30");
    expect(screen.queryByRole("button", { name: "Load older entries" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Clear" })).toBeNull();
  });

  test("loads older entries", async () => {
    const server = paidServer((query) => (query.get("cursor") ? log({ items: [deleted] }) : log({ items: [roleChanged], next_cursor: "older" })));
    open(page);
    await userEvent.click(await screen.findByRole("button", { name: "Load older entries" }));
    expect(await screen.findByText("Project deleted")).toBeTruthy();
    expect(screen.getByText("Role changed")).toBeTruthy();
    expect(server.asked(get)).toEqual(["?days=30", "?days=30&cursor=older"]);
    expect(screen.queryByRole("button", { name: "Load older entries" })).toBeNull();
  });

  test("filters by people, events and time, in the address of the page too", async () => {
    const server = paidServer(() => log());
    const app = open(page);
    await screen.findByRole("table", { name: "Entries" });
    await press("Filter by person");
    await userEvent.type(screen.getByLabelText("Search people"), "may");
    await waitFor(() => expect(screen.queryByRole("checkbox", { name: "Ben Kusuma" })).toBeNull());
    await userEvent.click(screen.getByRole("checkbox", { name: "Maya Arif" }));
    await userEvent.clear(screen.getByLabelText("Search people"));
    await userEvent.click(await screen.findByRole("checkbox", { name: "Pacetion" }));
    expect(await screen.findByRole("button", { name: "Filter by person: Maya Arif, Pacetion" })).toBeTruthy();

    await press("Filter by event");
    await userEvent.click(screen.getByRole("checkbox", { name: "Project access" }));
    await userEvent.click(screen.getByRole("checkbox", { name: "Archive" }));
    await press("Filter by time: Last 30 days");
    await userEvent.click(screen.getByRole("button", { name: "All time" }));
    expect(await screen.findByRole("button", { name: "Filter by time: All time" })).toBeTruthy();

    const query = `?person=${maya},pacetion&group=project_access,archive`;
    await waitFor(() => expect(server.asked(get).at(-1)).toBe(query));
    expect(exported()).toBe(`/api/v1/workspaces/acme/audit-log/export${query}`);
    expect(filterOf(Object.fromEntries(new URLSearchParams(app.search())))).toEqual({ people: [maya, "pacetion"], groups: ["project_access", "archive"], days: 0 });
    expect(inMenu()?.getAttribute("aria-current")).toBe("page");

    await press("Clear");
    await waitFor(() => expect(app.search()).toBe(""));
    expect(screen.getByRole("button", { name: "Filter by person" })).toBeTruthy();
  });

  test("keeps every choice of somebody who is faster than the page", async () => {
    paidServer(() => log());
    const app = open(page);
    await screen.findByRole("table", { name: "Entries" });
    await press("Filter by event");
    for (const name of ["Invites", "SAML", "Archive"]) fireEvent.click(screen.getByRole("checkbox", { name }));
    await waitFor(() => expect(filterOf(Object.fromEntries(new URLSearchParams(app.search()))).groups).toEqual(["invites", "saml", "archive"]));
  });

  test("starts with the filter in the address", async () => {
    const server = paidServer(() => log({ items: [] }));
    const app = open(`${page}?person=${ben},nobody&event=saml,nonsense&time=7`);
    await heading("No entries match these filters");
    expect(await screen.findByRole("button", { name: "Filter by person: Ben Kusuma" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Filter by event: SAML" })).toBeTruthy();
    expect(server.asked(get)).toEqual([`?person=${ben}&group=saml&days=7`]);
    await press("Clear filters");
    await waitFor(() => expect(app.search()).toBe(""));
  });

  test("says when nothing has been recorded yet", async () => {
    paidServer(() => log({ items: [], empty: true }));
    open(page);
    await heading("Nothing recorded yet");
    expect(screen.queryByRole("link", { name: "Export CSV" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Filter by person" })).toBeNull();
    expect(screen.getByRole("region", { name: "Kept for" })).toBeTruthy();
  });

  test.each([
    ["2027-12-24T23:59:59Z", "Your license ended on 24 Dec 2027"],
    [undefined, "Your license doesn't include the audit log"],
  ])("goes on after the license: %s", async (at, title) => {
    paidServer(() => log({ license: { state: "ended", ...(at && { ended_at: at }) } }));
    open(page);
    await heading(title);
    expect(screen.getByText("Role changed")).toBeTruthy();
    expect(exported()).toContain("/export");
  });

  test("leads the admin of the installation to the license", async () => {
    paidServer(null);
    open(page);
    await heading("The audit log needs a license");
    expect(screen.getByRole("link", { name: "Go to License" }).getAttribute("href")).toBe("/acme/settings/license");
    expect(inMenu()).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Kept for" })).toBeNull();
  });

  test("tells other admins whom to ask, and is not in their menu", async () => {
    paidServer(null, { user: other, workspace: acmeAs("admin") });
    open(page);
    await heading("The audit log needs a license");
    expect(screen.getByText("The person who manages this installation can add one.")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Go to License" })).toBeNull();
    expect(inMenu()).toBeNull();
  });

  test("is in the menu of owners and admins once there was a license", async () => {
    paidServer(() => log(), { user: other, workspace: acmeAs("admin") });
    open("/acme/settings/profile");
    await waitFor(() => expect(inMenu()).toBeTruthy());
  });

  test.each(["member", "guest"] as const)("does not exist for a %s", async (role) => {
    // Also not for one who manages the installation.
    const server = paidServer(() => log(), { workspace: acmeAs(role) });
    open(page);
    await heading("This page wandered off");
    expect(server.asked(get)).toEqual([]);
  });

  test("does not exist in the core", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open(page);
    await heading("This page wandered off");
    expect(server.asked(get)).toEqual([]);
  });

  test("says when it cannot be loaded", async () => {
    const server = paidServer(() => log());
    server.on(get, () => problem(500, "internal_error", "Something went wrong on the server."));
    open(page);
    expect((await screen.findByRole("alert")).textContent).toContain("Couldn't load the audit log");
  });
});

test("times are those of the user", () => {
  const now = new Date("2026-12-24T18:30:00Z");
  expect(moment("2026-12-24T08:12:00Z", "UTC", now)).toBe("Today 08:12");
  expect(moment("2026-12-23T17:40:00Z", "UTC", now)).toBe("Yesterday 17:40");
  expect(moment("2026-12-22T11:03:00Z", "UTC", now)).toBe("22 Dec 11:03");
  expect(moment("2025-12-22T11:03:00Z", "UTC", now)).toBe("22 Dec 2025 11:03");
  // It is the 25th in Jakarta already.
  expect(moment("2026-12-24T08:12:00Z", "Asia/Jakarta", now)).toBe("Yesterday 15:12");
  expect(moment("2026-12-24T17:00:00Z", "Asia/Jakarta", now)).toBe("Today 00:00");
});

test("the address keeps the filter", () => {
  const filter = { people: [maya, "pacetion"], groups: ["saml", "license"] as const, days: 90 as const };
  expect(filterOf(searchOf({ ...filter, groups: [...filter.groups] }))).toEqual(filter);
  expect(filterOf({ time: 7 }).days).toBe(7);
  expect(filterOf({ person: "x", event: "constructor", time: "5" })).toEqual({ people: [], groups: [], days: 30 });
  expect(exportURL("a b", { people: [], groups: [], days: 0 })).toBe("/api/v1/workspaces/a%20b/audit-log/export");
});
