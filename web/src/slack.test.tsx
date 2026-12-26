import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import type { Slack, SlackPerson } from "./api/client";
import { heading, open, press } from "./test/open";
import { acme, acmeAs, fakeServer, member, problem, rafi } from "./test/server";

const base = "/api/v1/workspaces/acme";
const path = `${base}/integrations/slack`;
const page = "/acme/settings/integrations/slack";
const user = { ...rafi, timezone: "UTC" };

const draft = (change: Partial<Slack> = {}): Slack => ({ state: "draft", version: 0, account: "", connected_by: "", is_matched: false, ...change });
const connected = (change: Partial<Slack> = {}): Slack =>
  draft({ state: "connected", version: 3, connection_id: "c1", account: "acme.slack.com", connected_by: "Rafi Pratama", connected_at: "2026-03-12T10:00:00Z", is_matched: true, ...change });
const refused = (change: Partial<Slack> = {}) => connected({ state: "reconnect", problem: "token_refused", problem_since: "2026-03-14T09:30:00Z", ...change });
const person = (name: string, state: SlackPerson["state"] = "matched"): SlackPerson => ({ user_id: name, name, email: `${name.toLowerCase()}@company.com`, state });

/** A server with the connection as the test wants it. */
function start(slack: Slack, { at = page, people = [person("Aisha"), person("Rafi"), person("Jon", "missing")], other = {} }: { at?: string; people?: SlackPerson[]; other?: Parameters<typeof fakeServer>[0] } = {}) {
  const server = fakeServer({ user, workspaces: [acme], members: [member(rafi, "owner")], ...other });
  const stored = { slack, people };
  server.on(`GET ${base}/integrations`, () => ({
    body: {
      items: [
        { provider: "github", state: "draft" },
        { provider: "slack", state: stored.slack.state },
      ],
    },
  }));
  server.on(`GET ${path}`, () => ({ body: stored.slack }));
  server.on(`GET ${path}/people`, () => ({ body: { items: stored.people } }));
  return { server, stored, app: open(at) };
}

const token = () => screen.findByLabelText<HTMLInputElement>("Bot token");
const rows = () => within(screen.getByRole("list", { name: "People" })).getAllByRole("listitem");

describe("the integrations", () => {
  test.each([
    [draft(), "Connect Slack", undefined],
    [connected(), "Configure Slack", "Connected"],
    [refused(), "Configure Slack", "Reconnect needed"],
  ])("say how Slack is doing (%#)", async (slack, link, state) => {
    start(slack, { at: "/acme/settings/integrations" });
    const list = await screen.findByRole("list", { name: "Integrations" });
    expect(within(list).getByRole("link", { name: link }).getAttribute("href")).toBe(page);
    expect(within(list).queryAllByText(/^(Connected|Reconnect needed)$/).map((node) => node.textContent)).toEqual(state ? [state] : []);
  });

  test("Slack is only for those who manage the workspace", async () => {
    start(draft(), { other: { workspaces: [acmeAs("member")] } });
    await heading("This page wandered off");
  });
});

// E13-REQ-01
describe("connecting", () => {
  test("names the permissions, wants a token, and says where it connected to", async () => {
    const { server, stored } = start(draft());
    const field = await token();
    expect(screen.getByText("Permissions: chat:write, im:write, users:read, users:read.email.")).toBeTruthy();
    expect(field.type).toBe("password");
    expect(screen.queryByRole("button", { name: "Send a test message" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Disconnect" })).toBeNull();
    await press("Connect");
    expect(screen.getByText("Paste the bot token of your app.")).toBeTruthy();
    expect(server.sent(`PUT ${path}`)).toEqual([]);

    await userEvent.type(field, "xoxb-1");
    server.on(`PUT ${path}`, () => ({ body: (stored.slack = connected()) }));
    await press("Connect");
    expect(await screen.findByText("Connected to acme.slack.com by Rafi Pratama · 12 Mar 2026")).toBeTruthy();
    expect(server.sent(`PUT ${path}`)).toEqual([{ bot_token: "xoxb-1", version: 0 }]);
    // It is never shown again.
    expect((await token()).value).toBe("");
    expect(screen.getByRole("button", { name: "Save" })).toBeTruthy();
  });

  test("says what is wrong with the token", async () => {
    const { server } = start(draft());
    await userEvent.type(await token(), "xoxb-1");
    const wrong = "The app lacks a permission: im:write. Add it, install the app again and paste its token.";
    server.on(`PUT ${path}`, () => problem(422, "validation_failed", "Please check the fields below.", { errors: [{ location: "body.bot_token", message: wrong }] }));
    await press("Connect");
    expect(await screen.findByText(wrong)).toBeTruthy();
    expect((await token()).getAttribute("aria-invalid")).toBe("true");
    expect((await token()).value).toBe("xoxb-1");
  });

  test("keeps the token while Slack cannot be reached", async () => {
    const { server } = start(draft());
    await userEvent.type(await token(), "xoxb-1");
    server.on(`PUT ${path}`, () => problem(503, "slack_unreachable", "This server can't reach Slack."));
    await press("Connect");
    expect(await screen.findByText("This server can't reach Slack.")).toBeTruthy();
    expect((await token()).value).toBe("xoxb-1");
  });

  // INV-5
  test("says that somebody else was faster, and then saves", async () => {
    const { server, stored } = start(connected());
    await userEvent.type(await token(), "xoxb-2");
    server.on(`PUT ${path}`, () => problem(409, "version_conflict", "Someone else changed this in the meantime."));
    stored.slack = connected({ connection_id: "c2", connected_by: "Aisha" });
    await press("Save");
    await screen.findByText("Someone else changed this in the meantime.");
    await screen.findByText("Connected to acme.slack.com by Aisha · 12 Mar 2026");
    expect((await token()).value).toBe("xoxb-2");
    await screen.findByRole("button", { name: "Save" });
    await press("Save");
    await waitFor(() => expect(server.sent(`PUT ${path}`)).toEqual(["c1", "c2"].map((id) => ({ bot_token: "xoxb-2", version: 3, connection_id: id }))));
  });
});

// E13-REQ-02
describe("people", () => {
  test("are listed with whether Slack knows them, on all pages", async () => {
    const { server } = start(connected());
    server.on(`GET ${path}/people`, ({ url }) => ({ body: url.searchParams.get("cursor") ? { items: [person("Zoe", "missing")] } : { items: [person("Aisha")], next_cursor: "next" } }));
    await screen.findByText("aisha@company.com");
    await press("Show more");
    await screen.findByText("zoe@company.com");
    expect(rows().map((row) => within(row).getByText(/^(Matched|Not in Slack)$/).textContent)).toEqual(["Matched", "Not in Slack"]);
    expect(screen.queryByRole("button", { name: "Show more" })).toBeNull();
  });

  test("are looked up again on request", async () => {
    const { server, stored } = start(connected());
    await screen.findByText("Not in Slack");
    server.on(`POST ${path}/match`, () => {
      stored.people = [person("Jon")];
      return { status: 202, body: (stored.slack = connected({ is_matched: false })) };
    });
    await press("Match again");
    await waitFor(() => expect(screen.getAllByRole("button", { name: "Please wait" })).toHaveLength(1));
    // The page asks until everybody was looked up, as no signal may tell of it.
    stored.slack = connected();
    await screen.findByRole("button", { name: "Match again" }, { timeout: 4_000 });
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(within(rows()[0]!).getByText("Matched")).toBeTruthy();
  });

  test("say why they cannot be looked up", async () => {
    const { server } = start(connected());
    await screen.findByText("Not in Slack");
    server.on(`POST ${path}/match`, () => problem(503, "slack_unreachable", "This server can't reach Slack."));
    await press("Match again");
    expect(await screen.findByText("Couldn't match people again")).toBeTruthy();
    expect(screen.getByText("This server can't reach Slack.")).toBeTruthy();
  });
});

// E13-REQ-08
test("a test message says what became of it", async () => {
  const { server } = start(connected());
  await screen.findByRole("button", { name: "Send a test message" });
  server.on(`POST ${path}/test`, () => problem(409, "slack_not_matched", "Slack knows nobody with your email address."));
  await press("Send a test message");
  expect(await screen.findByText("Slack knows nobody with your email address.")).toBeTruthy();
  server.on(`POST ${path}/test`, () => ({ status: 204 }));
  await press("Send a test message");
  expect(await screen.findByText("Test message sent")).toBeTruthy();
});

// E13-REQ-07
describe("a connection that no longer works", () => {
  test.each([
    [true, "Nobody gets notifications in Slack since 14 Mar, 09:30. The inbox and email still work. Paste a new bot token to connect again."],
    [false, "Nobody gets notifications in Slack since 14 Mar, 09:30. The inbox still works. Paste a new bot token to connect again."],
  ])("says since when, and what to do (with email: %s)", async (sendsEmail, text) => {
    const { server, stored } = start(refused(), { other: { sendsEmail } });
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("Slack no longer accepts the token")).toBeTruthy();
    await within(alert).findByText(text);
    expect(screen.getByText("Was connected to acme.slack.com by Rafi Pratama")).toBeTruthy();
    await userEvent.type(await token(), "xoxb-2");
    server.on(`PUT ${path}`, () => ({ body: (stored.slack = connected({ version: 4 })) }));
    await press("Save");
    await waitFor(() => expect(screen.queryByText("Slack no longer accepts the token")).toBeNull());
  });

  test("says so to somebody without a timezone", async () => {
    start(refused(), { other: { user: { ...rafi, timezone: "" } } });
    expect(await screen.findByText(/^Nobody gets notifications in Slack since 1\d Mar, \d\d:\d\d\./)).toBeTruthy();
  });

  test.each([
    ["permission_missing", "The Slack app has lost a permission"],
    ["secrets_unreadable", "This server can't read the token"],
  ] as const)("says why: %s", async (reason, title) => {
    start(refused({ problem: reason, problem_since: undefined }));
    expect(await screen.findByText(title)).toBeTruthy();
  });
});

// E13-REQ-09
test("disconnecting asks first, and leads back to the integrations", async () => {
  const { server, stored, app } = start(connected());
  await screen.findByRole("button", { name: "Disconnect" });
  await press("Disconnect");
  const dialog = await screen.findByRole("dialog", { name: "Disconnect Slack?" });
  expect(server.sent(`DELETE ${path}`)).toEqual([]);
  server.on(`DELETE ${path}`, () => {
    stored.slack = draft();
    return { status: 204 };
  });
  await userEvent.click(within(dialog).getByRole("button", { name: "Disconnect" }));
  await screen.findByRole("link", { name: "Connect Slack" });
  expect(app.path()).toBe("/acme/settings/integrations");
});

test("a connection that cannot be loaded says so", async () => {
  const server = fakeServer({ user, workspaces: [acme] });
  server.on(`GET ${path}`, () => problem(500, "internal", "It broke."));
  open(page);
  expect(await screen.findByText("Couldn't load the connection")).toBeTruthy();
  expect(screen.queryByLabelText("Bot token")).toBeNull();
});
