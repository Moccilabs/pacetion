import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import type { Notification } from "./api/client";
import { byDay, clockTime, detail, lead, parseInboxSearch, snoozeChoices, subject, verb } from "./screens/inbox/view";
import { ago, jon, maya, notification } from "./test/inbox";
import { open } from "./test/open";
import { page } from "./test/pages";
import { project } from "./test/projects";
import { acme, fakeServer, member, problem, rafi } from "./test/server";
import { streams } from "./test/stream";
import { comment, type Page, paragraph } from "./test/work-item-page";
import { workItem } from "./test/work-items";

const base = "/api/v1/workspaces/acme";
const user = { ...rafi, timezone: "UTC" };
const person = ({ user_id, name }: typeof jon) => member({ id: user_id, name, email: `${user_id}@company.com` }, "member");

const assigned = (change: Partial<Notification> = {}) =>
  notification("n2", {
    reason: "assignment",
    actor: maya,
    at: ago(60),
    work_item: { id: "item-WEB-2", code: "WEB-2", title: "Write the docs", state: "open", priority: "medium", due_date: "2030-11-25" },
    ...change,
  });
const moved = (change: Partial<Notification> = {}) =>
  notification("n3", {
    reason: "status",
    actor: maya,
    at: ago(4 * 24 * 60),
    read: true,
    work_item: { id: "item-WEB-3", code: "WEB-3", title: "Hire someone", state: "open", priority: "none" },
    status: { from: "Not started", to: "Working on", completed: false },
    ...change,
  });

function start(path = "/acme/inbox", inbox = [notification("n1"), assigned(), moved()], pages: Record<string, Page> = {}) {
  const server = fakeServer({
    user,
    workspaces: [acme],
    members: [member(rafi, "owner"), person(jon), person(maya)],
    projects: [project("WEB", "Website")],
    workItems: [
      workItem("WEB-1", "Fix the header", { status_id: "not-started", priority: "medium", due_date: "2030-11-14", assignee: jon }),
      workItem("WEB-2", "Write the docs"),
      workItem("WEB-3", "Hire someone"),
    ],
    pages: {
      "item-WEB-1": {
        description: { version: 1, schema_version: 3, content: [paragraph("It is too tall.")] },
        activity: [
          { id: "e1", type: "work_item.created", at: "2026-12-20T00:00:00Z", actor: jon },
          comment("c0", maya, "I have a picture.", { can_edit: false }),
          comment("c1", jon, "<@u1> can you look at this?", { mentions: [{ user_id: "u1", name: rafi.name }], can_edit: false }),
        ],
      },
      ...pages,
    },
    inbox,
  });
  return { server, app: open(path) };
}

const gone = (state: "archived" | "deleted", title: string) => ({ id: "item-WEB-1", code: "WEB-1", title, state });
/** Jon mentioned the user in a page. */
const mentioned = (id: string, title: string, state: "open" | "archived" | "deleted", minutes: number) => {
  const { comment: _, work_item: __, ...others } = notification(id, { at: ago(minutes) });
  return { ...others, page: { id: "p1", title, state, project: "WEB" } };
};
const offered = (now: string, timezone = "Asia/Jakarta") => snoozeChoices(timezone, new Date(now)).map(({ name, at }) => `${name} ${clockTime(at, timezone, new Date(now))} ${at.toISOString()}`);

const list = () => within(screen.getByRole("region", { name: "Notifications" }));
const pane = () => screen.findByRole("region", { name: "Notification" });
const row = (code: string) => screen.findByRole("link", { name: new RegExp(`Dimas.*${code}|Arif.*${code}`) });
const rows = () => list().queryAllByRole("link").map((link) => /WEB-\d+/.exec(link.textContent)?.[0]);
const counts = () => list().getAllByRole("tab").map((tab) => tab.textContent);
const tab = (name: string) => userEvent.click(list().getByRole("tab", { name: new RegExp(name) }));
const bell = (unread: number) => screen.findAllByRole("link", { name: `Notifications, ${unread} unread` });

describe("the inbox", () => {
  // E04-REQ-04
  test("shows what happened by day, with who did what to which work item", async () => {
    start();
    const first = await row("WEB-1");
    expect(first.textContent).toBe("JDJon Dimasmentioned youUnread10mWEB-1Fix the header@Rafi Pratama can you look at this?");
    expect((await row("WEB-2")).textContent).toContain("assigned youUnread1hWEB-2Write the docsDue 25 Nov ’30 · Medium priority");
    expect((await row("WEB-3")).textContent).toContain("changed status4dWEB-3Hire someoneNot started → Working on");
    expect(rows()).toEqual(["WEB-1", "WEB-2", "WEB-3"]);
    expect(within(list().getByRole("region", { name: "Earlier" })).getAllByRole("link")).toHaveLength(1);
    expect(counts()).toEqual(["All3", "Mentions1", "Assigned1", "Unread2"]);
    expect(list().getByText("2 new")).toBeTruthy();
  });

  // E10: only the text of a comment is in the inbox.
  test("shows a mention in a description, which is there to read", async () => {
    const { comment: _, ...others } = notification("n1");
    start("/acme/inbox", [{ ...others, in_description: true }]);
    const it = await row("WEB-1");
    expect(it.textContent).toContain("mentioned youUnread10mWEB-1Fix the headerIn the description");
    await userEvent.click(it);
    const item = within(await pane());
    expect(await item.findByText("It is too tall.")).toBeTruthy();
    expect(item.queryByText(/has been deleted/)).toBeNull();
    expect(item.queryByLabelText("Description")).toBeNull();
  });

  // E04-REQ-14
  test("shows a reminder, which nobody sent", async () => {
    const { actor: _, comment: __, ...reminder } = notification("n1", { reason: "due_date", due_date: "2030-11-25", work_item: { id: "item-WEB-1", code: "WEB-1", title: "Fix the header", state: "open", priority: "medium" } });
    start("/acme/inbox", [reminder]);
    const it = await screen.findByRole("link", { name: /WEB-1/ });
    expect(it.textContent).toBe("Due 25 Nov ’30Unread10mWEB-1Fix the header25 Nov ’30 · Medium priority");
    await userEvent.click(it);
    const item = within(await pane());
    expect((await item.findAllByText("Reminder for")).length).toBeGreaterThan(0);
    expect(await item.findByRole("heading", { name: "Fix the header" })).toBeTruthy();
    expect(item.queryByText(/has been deleted/)).toBeNull();
    const now = new Date("2026-11-24T10:00:00Z");
    expect(["2026-11-24", "2026-11-25", "2026-11-26"].map((due_date) => lead({ ...reminder, due_date }, "UTC", now))).toEqual(["Due today", "Due tomorrow", "Due 26 Nov"]);
    expect(lead({ ...reminder, due_date: "2026-11-25" }, "Pacific/Kiritimati", now)).toBe("Due today");
  });

  // E06-REQ-11
  test("shows a reminder of a cycle that ends, with the way to it", async () => {
    const { actor: _, comment: __, work_item: ___, ...others } = notification("n1", { reason: "cycle", due_date: "2030-11-25" });
    const reminder = { ...others, cycle: { id: "c1", name: "Sprint 14", state: "open" as const, project: "WEB", open_count: 2 } };
    start("/acme/inbox", [reminder]);
    const it = await screen.findByRole("link", { name: /Sprint 14/ });
    expect(it.textContent).toBe("Cycle ends 25 Nov ’30Unread10mSprint 14You have 2 open work items in it.");
    await userEvent.click(it);
    const item = within(await pane());
    expect(await item.findByRole("heading", { name: "Sprint 14" })).toBeTruthy();
    expect(item.getByRole("link", { name: "View cycles" }).getAttribute("href")).toBe("/acme/projects/WEB/cycles");
    expect(item.queryByText(/ubscribe/)).toBeNull();
    const now = new Date("2026-11-24T10:00:00Z");
    expect(["2026-11-23", "2026-11-24", "2026-11-25", "2026-11-26"].map((due_date) => lead({ ...reminder, due_date }, "UTC", now))).toEqual(["Cycle ended 23 Nov", "Cycle ends today", "Cycle ends tomorrow", "Cycle ends 26 Nov"]);
    const about = (change: object) => detail({ ...reminder, cycle: { ...reminder.cycle, ...change } }, "UTC");
    expect([about({ open_count: 1 }), about({ open_count: 0 }), about({ state: "completed" }), about({ state: "deleted" })]).toEqual([
      "You have 1 open work item in it.",
      "All your work items in it are done.",
      "It is completed.",
      "It was deleted.",
    ]);
    await userEvent.click(item.getByRole("button", { name: "Mark done" }));
    expect(await screen.findByText("Marked as done")).toBeTruthy();
  });

  // E04-REQ-04
  test("has tabs, which stand in the URL", async () => {
    const { app } = start();
    await row("WEB-1");
    await tab("Assigned");
    await waitFor(() => expect(rows()).toEqual(["WEB-2"]));
    expect(app.search()).toBe("?tab=assigned");
    await tab("Unread");
    await waitFor(() => expect(rows()).toEqual(["WEB-1", "WEB-2"]));
    await tab("All");
    await waitFor(() => expect(rows()).toHaveLength(3));
    expect(app.search()).toBe("");
  });

  // E04-REQ-04
  test("says so when there is nothing", async () => {
    start("/acme/inbox", []);
    expect(await screen.findByRole("heading", { name: "You're all caught up" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Mark all as read" })).toBeNull();
    expect(screen.queryByText(/ new$/)).toBeNull();
    await tab("Mentions");
    expect(await screen.findByRole("heading", { name: "No mentions" })).toBeTruthy();
  });

  test("loads more when somebody asks for it, and says when it cannot load", async () => {
    const many = Array.from({ length: 31 }, (_, n) => notification(`n${n}`, { at: ago(n + 1) }));
    const { server } = start("/acme/inbox", many);
    await waitFor(() => expect(rows()).toHaveLength(30));
    await userEvent.click(list().getByRole("button", { name: "Show more" }));
    await waitFor(() => expect(rows()).toHaveLength(31));
    server.on(`GET ${base}/inbox`, () => problem(500, "internal", "It broke."));
    await tab("Assigned");
    expect(await screen.findByText("Couldn't load your inbox")).toBeTruthy();
  });

  // E04-REQ-05
  test("opens a notification, which marks it as read", async () => {
    const { server, app } = start();
    await userEvent.click(await row("WEB-1"));
    expect(app.search()).toBe("?notification=n1");
    const item = within(await pane());
    expect(await item.findByRole("heading", { name: "Fix the header" })).toBeTruthy();
    expect(await item.findByText("It is too tall.")).toBeTruthy();
    expect(await item.findByText("Not started")).toBeTruthy();
    for (const text of ["Medium", "14 Nov ’30", "2 comments"]) expect(item.getByText(text)).toBeTruthy();
    const asked = await item.findByRole("article", { name: "Comment by Jon Dimas" });
    expect(asked.textContent).toContain("· mentioned you");
    expect(item.getByRole("article", { name: "Comment by Maya Arif" }).textContent).not.toContain("mentioned you");
    expect(server.sent(`PATCH ${base}/inbox/n1`)).toEqual([{ read: true }]);
    await waitFor(() => expect(counts()).toEqual(["All3", "Mentions1", "Assigned1", "Unread1"]));
    await bell(1);
    expect((await row("WEB-1")).textContent).not.toContain("Unread");
  });

  // E04-REQ-05
  test("keeps an opened notification among the unread ones until another one is open", async () => {
    start("/acme/inbox?tab=unread");
    await userEvent.click(await row("WEB-1"));
    await bell(1);
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)));
    expect(rows()).toEqual(["WEB-1", "WEB-2"]);
    await userEvent.click(await row("WEB-2"));
    await waitFor(() => expect(rows()).toEqual(["WEB-2"]));
  });

  // E04-REQ-05
  test("looks for a comment among the earlier ones", async () => {
    const later = Array.from({ length: 40 }, (_, n) => comment(`later-${n}`, maya, `Later ${n}`));
    start("/acme/inbox?notification=n1", undefined, { "item-WEB-1": { activity: [comment("c1", jon, "Here it is"), ...later] } });
    expect(await screen.findByText("Here it is")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Show earlier" })).toBeNull();
  });

  // E04-REQ-05
  // E10-REQ-08
  test("shows the page that somebody is mentioned in, with the way to it", async () => {
    const { server, app } = start("/acme/inbox", [mentioned("n1", "Guidelines", "open", 10), mentioned("n2", "Old notes", "archived", 20), mentioned("n3", "", "deleted", 30)]);
    server.state.written.push(page("p1", "Guidelines", server.state.projects[0]!, ["Keep it short."]));
    const link = await screen.findByRole("link", { name: /Guidelines/ });
    expect(link.textContent).toBe("JDJon Dimasmentioned youUnread10mGuidelinesPage in WEB");
    await userEvent.click(link);
    let item = within(await pane());
    expect(await item.findByText("Keep it short.")).toBeTruthy();
    expect(item.getByRole("button", { name: "Snooze" })).toBeTruthy();
    expect(item.queryByText(/ubscribe/)).toBeNull();
    await userEvent.click(item.getByRole("link", { name: "Open page" }));
    await waitFor(() => expect(app.path()).toBe("/acme/pages/p1"));

    document.body.replaceChildren();
    open("/acme/inbox?notification=n2");
    item = within(await pane());
    expect(await item.findByText("It was archived.")).toBeTruthy();
    expect(item.queryByRole("link", { name: "Open page" })).toBeNull();
    await userEvent.click(await screen.findByRole("link", { name: /Deleted page/ }));
    expect(await within(await pane()).findByText("It was deleted for good.")).toBeTruthy();
  });

  // E04-REQ-04
  test("says that a work item was archived or deleted, or that a comment is gone", async () => {
    const { server } = start("/acme/inbox?notification=n1", [
      notification("n1", { work_item: gone("archived", "Fix the header") }),
      notification("n2", { work_item: gone("deleted", ""), at: ago(20) }),
      notification("n3", { work_item: assigned().work_item, at: ago(30) }),
    ]);
    server.state.workItems[0]!.archived = true;
    server.state.inbox = server.state.inbox.map(({ comment: about, ...item }) => ({ ...item, ...(item.id !== "n3" && about && { comment: about }) }));
    const item = within(await pane());
    expect(await item.findByText(/^This work item was archived on 25 Dec/)).toBeTruthy();
    expect(item.queryByRole("button", { name: "Snooze" })).toBeNull();
    expect(item.queryByRole("textbox")).toBeNull();
    expect(item.getByRole("button", { name: "Mark done" })).toBeTruthy();
    await userEvent.click(list().getByRole("link", { name: /Deleted work item/ }));
    expect(await screen.findByText("This work item was deleted for good. Nobody can restore it.")).toBeTruthy();
    await userEvent.click(await row("WEB-2"));
    expect(await screen.findByText("The comment that this is about has been deleted.")).toBeTruthy();
  });

  // E04-REQ-09
  test("says that a notification is not there for somebody who may not see it", async () => {
    start("/acme/inbox?notification=somebody-elses");
    expect(await screen.findByRole("heading", { name: "This notification isn't there" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Mark done" })).toBeNull();
  });

  // E04-REQ-06
  test("marks as done, and brings it back with Undo as it was", async () => {
    const { server, app } = start("/acme/inbox?notification=n1");
    await userEvent.click(await screen.findByRole("button", { name: "Mark done" }));
    await waitFor(() => expect(rows()).toEqual(["WEB-2", "WEB-3"]));
    expect(app.search()).toBe("");
    expect(document.activeElement).toBe(await row("WEB-2"));
    await waitFor(() => expect(counts()).toEqual(["All2", "Mentions0", "Assigned1", "Unread1"]));
    await userEvent.click(await screen.findByRole("button", { name: "Undo" }));
    await waitFor(() => expect(rows()).toEqual(["WEB-1", "WEB-2", "WEB-3"]));
    expect(server.sent(`PATCH ${base}/inbox/n1`)).toEqual([{ read: true }, { done: true }, { done: false, read: true }]);
  });

  test("offers the way back on a notification that is done", async () => {
    const { server } = start("/acme/inbox?notification=n1", [notification("n1", { done: true, read: true })]);
    await userEvent.click(await screen.findByRole("button", { name: "Move to inbox" }));
    expect(await screen.findByRole("button", { name: "Mark done" })).toBeTruthy();
    expect(server.state.inbox[0]!.done).toBe(false);
  });

  // E04-REQ-06
  test("puts everything back when the server does not mark it as done", async () => {
    const { server } = start();
    server.on(`PATCH ${base}/inbox/n1`, () => problem(500, "internal", "It broke."));
    (await row("WEB-1")).focus();
    await userEvent.keyboard("e");
    expect(await screen.findByText("Couldn't mark it as done")).toBeTruthy();
    await waitFor(() => expect(rows()).toEqual(["WEB-1", "WEB-2", "WEB-3"]));
    expect(counts()).toEqual(["All3", "Mentions1", "Assigned1", "Unread2"]);
  });

  // E04-REQ-06
  test("marks everything as read that the page knows of, and not what arrives after", async () => {
    const { server } = start();
    await row("WEB-1");
    const newest = server.state.inbox[0]!.at;
    server.state.inbox.push(notification("n4", { at: ago(0), work_item: moved().work_item }));
    await userEvent.click(screen.getByRole("button", { name: "Mark all as read" }));
    expect(server.sent(`POST ${base}/inbox/read`)).toEqual([{ until: newest }]);
    await waitFor(() => expect(counts()).toEqual(["All4", "Mentions2", "Assigned1", "Unread1"]));
  });

  // E04 acceptance: usable with the keyboard
  test("can be used with the arrow keys, Enter and E", async () => {
    const { server } = start();
    (await row("WEB-1")).focus();
    await userEvent.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(await row("WEB-2"));
    await userEvent.keyboard("{ArrowDown}{ArrowDown}{ArrowUp}{Enter}");
    expect(await within(await pane()).findByRole("heading", { name: "Write the docs" })).toBeTruthy();
    // The open one, wherever the focus is.
    (document.activeElement as HTMLElement).blur();
    await userEvent.keyboard("e");
    await waitFor(() => expect(rows()).toEqual(["WEB-1", "WEB-3"]));
    expect(document.activeElement).toBe(await row("WEB-3"));
    // The one with the focus.
    await userEvent.keyboard("e");
    await waitFor(() => expect(rows()).toEqual(["WEB-1"]));
    expect(document.activeElement).toBe(await row("WEB-1"));
    expect(server.state.inbox.filter(({ done }) => done).map(({ id }) => id)).toEqual(["n2", "n3"]);
  });

  test("takes an E in a reply for a letter", async () => {
    const { server } = start("/acme/inbox?notification=n1");
    await userEvent.type(await screen.findByRole("textbox", { name: "Comment" }), "Yes, there");
    expect(server.state.inbox.some(({ done }) => done)).toBe(false);
  });

  // E04-REQ-07
  test("snoozes until one of the offered times", async () => {
    const { server, app } = start("/acme/inbox?notification=n1");
    await userEvent.click(await screen.findByRole("button", { name: "Snooze" }));
    const menu = within(screen.getByRole("region", { name: "Snooze" }));
    await userEvent.click(menu.getByRole("button", { name: /^Tomorrow .*09:00$/ }));
    await waitFor(() => expect(rows()).toEqual(["WEB-2", "WEB-3"]));
    const [until] = server.sent(`PATCH ${base}/inbox/n1`).flatMap((body) => (body as { snoozed_until?: string }).snoozed_until ?? []);
    expect(until).toMatch(/T09:00:00\.000Z$/);
    expect(app.search()).toBe("");
    expect(await screen.findByText(/^It comes back .* as unread\.$/)).toBeTruthy();

    // Its time comes soon after, and it is opened again. What the page knows of it is older.
    const { snoozed_until: _, ...back } = server.state.inbox[0]!;
    server.state.inbox[0] = back;
    act(() => streams[0]!.signal("inbox.changed"));
    await bell(2);
    await userEvent.click(await row("WEB-1"));
    await bell(1);
    expect(server.state.inbox[0].read).toBe(true);
  });

  // E04-REQ-07
  test("snoozes until a time of one's own, which has to be in the future", async () => {
    const { server } = start("/acme/inbox?notification=n1");
    await userEvent.click(await screen.findByRole("button", { name: "Snooze" }));
    await userEvent.click(screen.getByRole("button", { name: "Pick a time…" }));
    const dialog = within(await screen.findByRole("dialog", { name: "Snooze until" }));
    const field = dialog.getByLabelText("Date and time");
    await userEvent.clear(field);
    await userEvent.type(field, "2020-01-01T08:00");
    await userEvent.click(dialog.getByRole("button", { name: "Snooze" }));
    expect(await dialog.findByText("choose a time in the future")).toBeTruthy();
    await userEvent.clear(field);
    await userEvent.type(field, "2099-01-01T08:00");
    await userEvent.click(dialog.getByRole("button", { name: "Snooze" }));
    await waitFor(() => expect(server.state.inbox[0]!.snoozed_until).toBe("2099-01-01T08:00:00.000Z"));
    await waitFor(() => expect(rows()).toEqual(["WEB-2", "WEB-3"]));
  });

  // E04-REQ-08
  test("answers a comment, also with a mention", async () => {
    const { server } = start("/acme/inbox?notification=n1");
    const field = await screen.findByPlaceholderText("Reply to Jon…");
    await userEvent.type(field, "Looks good @May{Enter}today");
    await userEvent.click(screen.getByRole("button", { name: "Comment" }));
    expect(await screen.findByRole("article", { name: "Comment by Rafi Pratama" })).toBeTruthy();
    expect(server.sent(`POST ${base}/work-items/item-WEB-1/comments`)).toEqual([{ body: "Looks good <@u3> today" }]);
    expect(await screen.findByText("3 comments")).toBeTruthy();
  });

  test("asks before a reply that is not sent goes away, but not when the tab changes", async () => {
    const { app } = start("/acme/inbox?notification=n1");
    await userEvent.type(await screen.findByRole("textbox", { name: "Comment" }), "Wait");
    await tab("Assigned");
    await waitFor(() => expect(app.search()).toBe("?tab=assigned&notification=n1"));
    await userEvent.click(await row("WEB-2"));
    await userEvent.click(within(await screen.findByRole("dialog", { name: "Leave this page?" })).getByRole("button", { name: "Keep editing" }));
    expect(app.search()).toBe("?tab=assigned&notification=n1");
    expect(screen.getByDisplayValue("Wait")).toBeTruthy();
  });

  test("can mark something as unread again", async () => {
    const { server, app } = start("/acme/inbox?notification=n1");
    await bell(1);
    await userEvent.click(await screen.findByRole("button", { name: "More actions" }));
    await userEvent.click(await screen.findByRole("button", { name: "Mark as unread" }));
    await bell(2);
    expect(app.search()).toBe("");
    expect(server.state.inbox[0]!.read).toBe(false);
  });

  test("marks as read what was marked as unread in another tab since it was last open", async () => {
    const { server } = start("/acme/inbox?notification=n1");
    await bell(1);
    await userEvent.click(await row("WEB-2"));
    await screen.findAllByRole("link", { name: "Notifications" });
    server.state.inbox[0]!.read = false;
    await userEvent.click(await row("WEB-1"));
    await waitFor(() => expect(server.sent(`PATCH ${base}/inbox/n1`)).toEqual([{ read: true }, { read: true }]));
    expect(server.state.inbox[0]!.read).toBe(true);
  });

  // Acceptance: list and item are separate steps on a phone, with a way back.
  test("leads back to the list", async () => {
    const { app } = start("/acme/inbox?tab=unread&notification=n1");
    await userEvent.click(within(await pane()).getByRole("link", { name: "Inbox" }));
    await waitFor(() => expect(app.search()).toBe("?tab=unread"));
    expect(screen.queryByRole("region", { name: "Notification" })).toBeNull();
    expect(document.activeElement).toBe(await row("WEB-2"));
  });
});

describe("the badge", () => {
  // E04-REQ-03
  test("follows the inbox on every page without a reload", async () => {
    const { server } = start("/acme/projects");
    expect(await bell(2)).toHaveLength(2); // on the rail, and on a phone at the top
    expect(screen.getAllByRole("link", { name: "Inbox, 2 unread" })).toHaveLength(2);
    server.state.inbox.push(notification("n4", { at: ago(0) }));
    act(() => streams[0]!.signal("inbox.changed"));
    await bell(3);
    server.state.inbox = [];
    act(() => streams[0]!.signal("inbox.changed"));
    expect(await screen.findAllByRole("link", { name: "Notifications" })).toHaveLength(2);
  });

  // Nothing stores the signals of an inbox, so the server cannot say that one was missed.
  test("and the list load again when a stream has been opened", async () => {
    const { server } = start();
    await bell(2);
    await row("WEB-1");
    server.state.inbox.push(notification("n4", { at: ago(0) }));
    act(() => streams[0]!.connect());
    await bell(3);
    await waitFor(() => expect(rows()).toHaveLength(4));
  });

  test("leads to the tab Unread", async () => {
    const { app } = start("/acme/projects");
    await userEvent.click((await bell(2))[0]!);
    await waitFor(() => expect(rows()).toEqual(["WEB-1", "WEB-2"]));
    expect([app.path(), app.search()]).toEqual(["/acme/inbox", "?tab=unread"]);
  });

  // E04-REQ-09
  test("and the list lose what somebody may not see any more", async () => {
    const { server } = start();
    await row("WEB-1");
    server.state.inbox = [moved()];
    act(() => streams[0]!.signal("project_member.removed"));
    await waitFor(() => expect(rows()).toEqual(["WEB-3"]));
    expect(await screen.findAllByRole("link", { name: "Notifications" })).toHaveLength(2);
  });
});

describe("a subscription", () => {
  // E04-REQ-10
  test("can be chosen on the page of a work item, and in the inbox", async () => {
    const { server } = start("/acme/work-items/WEB-1");
    await userEvent.click(await screen.findByRole("button", { name: "Subscribe" }));
    expect(await screen.findByRole("button", { name: "Unsubscribe" })).toBeTruthy();
    expect(server.state.following).toEqual({ "item-WEB-1": true });
    await userEvent.click((await bell(2))[0]!);
    await userEvent.click(await row("WEB-1"));
    await userEvent.click(await screen.findByRole("button", { name: "More actions" }));
    await userEvent.click(await screen.findByRole("button", { name: "Unsubscribe" }));
    await waitFor(() => expect(server.state.following).toEqual({ "item-WEB-1": false }));
  });

  test("is not offered on an archived work item", async () => {
    const { server } = start("/acme/projects");
    server.state.workItems[0]!.archived = true;
    await bell(2);
    open("/acme/work-items/WEB-1");
    await screen.findByText("This work item is archived");
    expect(screen.queryByRole("button", { name: "Subscribe" })).toBeNull();
  });
});

describe("the words of a notification", () => {
  test.each([
    [notification("n"), "mentioned you", "Mentioned you in", "@Rafi Pratama can you look at this?"],
    [notification("n", { reason: "comment" }), "commented", "Commented on", "@Rafi Pratama can you look at this?"],
    [assigned(), "assigned you", "Assigned you", "Due 25 Nov ’30 · Medium priority"],
    [assigned({ work_item: notification("n").work_item }), "assigned you", "Assigned you", "No due date"],
    [moved(), "changed status", "Changed the status of", "Not started → Working on"],
    [moved({ status: { from: "Working on", to: "Working on", completed: false } }), "changed status", "Changed the status of", "Back to Working on"],
    [moved({ status: { from: "Working on", to: "Completed", completed: true } }), "completed", "Completed", "Marked as done"],
  ])("fit its reason (%#)", (item, does, begins, says) => {
    expect([verb(item), subject(item), detail(item, "UTC")]).toEqual([does, begins, says]);
  });

  test("say when a comment is gone", () => {
    const { comment: _, ...item } = notification("n");
    expect(detail(item, "UTC")).toBe("This comment has been deleted.");
  });
});

describe("the days", () => {
  // E04-REQ-04
  test("begin at midnight where the user is", () => {
    const items = ["2026-12-25T01:00:00Z", "2026-12-24T18:00:00Z", "2026-12-24T16:00:00Z", "2026-12-23T16:00:00Z"].map((at, n) => notification(`n${n}`, { at }));
    const days = (timezone: string) => byDay(items, timezone, new Date("2026-12-25T02:00:00Z")).map(({ name, items: its }) => [name, its.length]);
    expect(days("Asia/Jakarta")).toEqual([["Today", 2], ["Yesterday", 1], ["Earlier", 1]]);
    expect(days("UTC")).toEqual([["Today", 1], ["Yesterday", 2], ["Earlier", 1]]);
  });
});

describe("the times for a snooze", () => {
  // E04-REQ-07
  test("follow the clocks of the user", () => {
    // A Friday morning in Jakarta.
    expect(offered("2026-12-25T02:00:00Z")).toEqual([
      "Later today 17:00 2026-12-25T10:00:00.000Z",
      "Tomorrow Sat 09:00 2026-12-26T02:00:00.000Z",
      "Next week Mon 09:00 2026-12-28T02:00:00.000Z",
    ]);
  });

  test("are different ones late in the day, on a Sunday and on a Monday", () => {
    expect(offered("2026-12-25T10:30:00Z")[0]).toBe("Later today 20:00 2026-12-25T13:00:00.000Z");
    expect(offered("2026-12-25T15:00:00Z")[0]).toMatch(/^Tomorrow/);
    expect(offered("2026-12-27T02:00:00Z").slice(1)).toEqual(["Tomorrow Mon 09:00 2026-12-28T02:00:00.000Z", "Next week 4 Jan 2027 09:00 2027-01-04T02:00:00.000Z"]);
    expect(offered("2026-12-28T02:00:00Z")[2]).toBe("Next week 4 Jan 2027 09:00 2027-01-04T02:00:00.000Z");
  });
});

test("the URL of the inbox only takes what the page knows", () => {
  expect(parseInboxSearch({ tab: "mentions", notification: "0199-ab" })).toEqual({ tab: "mentions", notification: "0199-ab" });
  expect(parseInboxSearch({ tab: "all", notification: "../x" })).toEqual({});
  expect(parseInboxSearch({ tab: 3, notification: 4 })).toEqual({});
});
