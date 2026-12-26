import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import type { Subscriber } from "./api/client";
import { heading, open, press } from "./test/open";
import { acme, acmeAs, type Answer, fakeServer, problem, rafi } from "./test/server";

const path = "/api/v1/workspaces/acme/notification-settings";
const change = `PATCH ${path}`;

function start({ sendsEmail = true, workspace = acme } = {}) {
  const server = fakeServer({ user: rafi, workspaces: [workspace], sendsEmail });
  open("/acme/settings/notifications");
  return server;
}

const box = (name: string) => screen.findByRole<HTMLInputElement>("checkbox", { name });
const messages = () => screen.findByRole<HTMLInputElement>("switch", { name: "Send direct messages in Slack" });
const emails = () => screen.findByRole<HTMLInputElement>("switch", { name: "Send emails" });

/** The settings of somebody whose workspace has connected Slack. */
function connect(slack: { paused?: boolean } = {}, options: Parameters<typeof start>[0] = {}) {
  const server = fakeServer({ user: rafi, workspaces: [options.workspace ?? acme], sendsEmail: options.sendsEmail ?? true });
  const { kinds, ...rest } = server.state.settings;
  server.state.settings = {
    ...rest,
    slack: { account: "acme.slack.com", enabled: true, paused: false, ...slack },
    kinds: kinds.map((its) => ({ ...its, slack: ["mention", "assignment"].includes(its.kind) })),
  };
  open("/acme/settings/notifications");
  return server;
}

/** Keeps the answers to an operation back until the test lets one go. */
function hold(server: ReturnType<typeof fakeServer>, operation: string) {
  const waiting: ((answer: Answer) => void)[] = [];
  server.on(operation, () => new Promise((resolve) => waiting.push(resolve)));
  return async (answer: Answer) => {
    await waitFor(() => expect(waiting.length).toBeGreaterThan(0));
    waiting.shift()!(answer);
  };
}

describe("notification settings", () => {
  // E04-REQ-11
  test("show each event with its channels, and mentions always in the inbox", async () => {
    start();
    await heading("Notifications");
    expect((await emails()).checked).toBe(true);
    expect(within(screen.getByRole("region", { name: "Delivery channels" })).getByText("rafi@company.com")).toBeTruthy();
    const rows = screen.getAllByRole("group").map((row) => [row.getAttribute("aria-label"), ...within(row).getAllByRole<HTMLInputElement>("checkbox").map(({ checked }) => checked)]);
    expect(rows).toEqual([
      ["Mentions", true, true],
      ["Assigned to me", true, true],
      ["Status changes", true, false],
      ["New comments", true, false],
      ["Due date reminders", true, true],
      ["Cycle reminders", true, true],
    ]);
    expect((await box("Mentions: In-app")).disabled).toBe(true);
    expect((await box("Mentions: Email")).disabled).toBe(false);
    expect(screen.getByRole("link", { name: "Notifications", current: "page" })).toBeTruthy();
  });

  // INV-3
  test("say nothing about email when the installation sends none", async () => {
    start({ sendsEmail: false, workspace: acmeAs("guest") });
    expect(await screen.findAllByRole("checkbox")).toHaveLength(6);
    expect(screen.queryByRole("switch")).toBeNull();
    expect(screen.queryByText("Delivery channels")).toBeNull();
    expect(within(screen.getByRole("main")).queryByText(/email/i)).toBeNull();
  });

  test("save each choice at once", async () => {
    const server = start();
    await userEvent.click(await box("Status changes: In-app"));
    await userEvent.click(await box("New comments: Email"));
    await userEvent.click(await emails());
    await waitFor(() =>
      expect(server.sent(change)).toEqual([{ kinds: [{ kind: "status", in_app: false }] }, { kinds: [{ kind: "comment", email: true }] }, { email_enabled: false }]),
    );
    expect((await box("Status changes: In-app")).checked).toBe(false);
    // The choices about email stay as they are, for when emails are back.
    const comments = await box("New comments: Email");
    expect([comments.checked, comments.disabled]).toEqual([true, true]);
    expect((await box("Status changes: In-app")).disabled).toBe(false);
    await userEvent.click(await emails());
    await waitFor(() => expect(comments.disabled).toBe(false));
  });

  // E13-REQ-04
  describe("with Slack", () => {
    test("has a column of its own, with assignments and mentions on", async () => {
      const server = connect();
      expect((await messages()).checked).toBe(true);
      expect(screen.getByText("Direct messages in acme.slack.com")).toBeTruthy();
      const rows = screen.getAllByRole("group").map((row) => within(row).getAllByRole<HTMLInputElement>("checkbox").map(({ checked }) => checked));
      expect(rows).toEqual([
        [true, true, true],
        [true, true, true],
        [true, false, false],
        [true, false, false],
        [true, true, false],
        [true, true, false],
      ]);
      await userEvent.click(await box("Status changes: Slack"));
      await userEvent.click(await messages());
      await waitFor(() => expect(server.sent(change)).toEqual([{ kinds: [{ kind: "status", slack: true }] }, { slack_enabled: false }]));
      const status = await box("Status changes: Slack");
      expect([status.checked, status.disabled]).toEqual([true, true]);
      expect((await box("Mentions: Email")).disabled).toBe(false);
    });

    test("works without emails", async () => {
      connect({}, { sendsEmail: false, workspace: acmeAs("guest") });
      await messages();
      expect(screen.getAllByRole("switch")).toHaveLength(1);
      expect(screen.getAllByRole("checkbox")).toHaveLength(12);
      expect(screen.getByText("Delivery channels")).toBeTruthy();
      expect(within(screen.getByRole("main")).queryByText(/email/i)).toBeNull();
    });

    // E13-REQ-07
    test("says that it is paused while the connection does not work", async () => {
      connect({ paused: true });
      expect(await screen.findByText("Paused until an admin connects Slack again")).toBeTruthy();
      expect((await box("Mentions: Slack")).disabled).toBe(false);
    });
  });

  test("go back to what applies when a choice cannot be saved", async () => {
    const server = start();
    const answer = hold(server, change);
    const comments = await box("New comments: In-app");
    await userEvent.click(comments);
    // Before the server has answered.
    expect(comments.checked).toBe(false);
    await answer(problem(500, "internal", "It broke."));
    expect(await screen.findByText("Couldn't save your choice")).toBeTruthy();
    expect(screen.getByText("It broke.")).toBeTruthy();
    await waitFor(() => expect(comments.checked).toBe(true));
  });

  test("keep the last of several quick choices", async () => {
    const server = start();
    const answer = hold(server, change);
    const comments = await box("New comments: In-app");
    await userEvent.click(comments);
    await userEvent.click(comments);
    await userEvent.click(comments);
    // One after the other, so that they arrive in this order.
    expect(server.sent(change)).toHaveLength(1);
    for (const on of [false, true, false]) {
      server.state.settings = { ...server.state.settings, kinds: server.state.settings.kinds.map((its) => (its.kind === "comment" ? { ...its, in_app: on } : its)) };
      await answer({ body: server.state.settings });
      await waitFor(() => expect(comments.checked).toBe(false));
    }
    expect(server.sent(change).map((body) => (body as { kinds: { in_app: boolean }[] }).kinds[0]!.in_app)).toEqual([false, true, false]);
  });

  test("say when they cannot be loaded, and ignore events that this page does not know", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    server.on(`GET ${path}`, () => problem(500, "internal", "It broke."));
    open("/acme/settings/notifications");
    expect(await screen.findByText("Couldn't load your settings")).toBeTruthy();
    server.on(`GET ${path}`, () => ({ body: { kinds: [{ kind: "mention", in_app: true }, { kind: "moon", in_app: true }] } }));
    await press("Try again");
    expect(await screen.findAllByRole("checkbox")).toHaveLength(1);
  });
});

describe("the link in an email", () => {
  const lookUp = "POST /api/v1/unsubscribe/lookup";
  const stop = "POST /api/v1/unsubscribe";
  const jon: Subscriber = { email: "jon@company.com", workspace_name: "Acme", workspace_slug: "acme", kinds: ["mention"], in_inbox: true, stopped: false };
  const visit = (link: Partial<Subscriber> = {}) => {
    const server = fakeServer({ user: null, workspaces: [acme], sendsEmail: true });
    server.on(lookUp, () => ({ body: { ...jon, ...link } }));
    server.on(stop, () => ({ body: { ...jon, ...link, stopped: true } }));
    return { server, app: open("/unsubscribe/mention.abc") };
  };

  // E04-REQ-13
  test("stops the emails once somebody confirms it, without signing in", async () => {
    const { server } = visit();
    await heading("Stop emails about mentions?");
    expect(screen.getByText("jon@company.com will get no more emails when someone mentions you in Acme. Mentions still show up in your inbox.")).toBeTruthy();
    expect(server.sent(stop)).toEqual([]);
    await press("Stop these emails");
    await heading("These emails are off");
    expect(screen.getByText("You won't get emails about mentions in Acme any more. You can turn them on again under Settings, Notifications.")).toBeTruthy();
    expect(server.sent(stop)).toEqual([{ token: "mention.abc" }]);
    expect(screen.getByRole("link", { name: "Open Pacetion" }).getAttribute("href")).toBe("/");
  });

  test("leads to all settings, after signing in", async () => {
    const { app } = visit();
    await heading("Stop emails about mentions?");
    await userEvent.click(screen.getByRole("link", { name: "Choose what I get" }));
    await waitFor(() => expect(app.path()).toBe("/sign-in"));
    expect(app.search()).toContain(encodeURIComponent("/acme/settings/notifications"));
  });

  test("names everything that it stops", async () => {
    visit({ kinds: ["mention", "assignment", "due_date", "cycle"], in_inbox: false });
    await heading("Stop emails about mentions, assignments, due dates and cycle reminders?");
    expect(screen.getByText("jon@company.com will get no more emails about mentions, assignments, due dates and cycle reminders in Acme.")).toBeTruthy();
  });

  test("says so when these emails are off already", async () => {
    visit({ stopped: true });
    await heading("These emails are off");
  });

  test("says so when it does not work", async () => {
    const { server } = visit();
    server.on(lookUp, () => problem(400, "unsubscribe_invalid", "This link doesn't work."));
    await heading("This link doesn't work");
    expect(screen.queryByRole("button")).toBeNull();
  });

  test("can be tried again when the server fails", async () => {
    const { server } = visit();
    server.on(stop, () => problem(500, "internal", "It broke."));
    await heading("Stop emails about mentions?");
    await press("Stop these emails");
    expect(await screen.findByText("Couldn't stop these emails")).toBeTruthy();
    // The account was deleted in the meantime.
    server.on(stop, () => problem(400, "unsubscribe_invalid", "This link doesn't work."));
    await press("Stop these emails");
    await heading("This link doesn't work");
  });
});
