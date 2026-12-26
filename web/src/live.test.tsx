import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { follow, type Message } from "./live/connection";
import { inboxChanged } from "./live/signals";
import { heading, open } from "./test/open";
import { label, project } from "./test/projects";
import { acme, fakeServer, member, problem, rafi } from "./test/server";
import { streams } from "./test/stream";
import { workItem } from "./test/work-items";

const base = "/api/v1/workspaces/acme";
const list = `GET ${base}/projects/project-WEB/work-items`;
const start = async (path = "/acme/projects/WEB/work-items") => {
  const server = fakeServer({
    user: { ...rafi, timezone: "UTC" },
    workspaces: [acme],
    members: [member(rafi, "owner")],
    projects: [project("WEB", "Website")],
    labels: Array.from({ length: 9 }, (_, n) => label("area", `Area ${n}`)),
    workItems: [workItem("WEB-1", "Fix the header"), workItem("WEB-2", "Write the docs")],
  });
  const app = open(path);
  await waitFor(() => expect(streams).toHaveLength(1));
  return { server, app, stream: streams[0]! };
};
const person = (id: string, name: string) => ({ ...member(rafi, "member"), user_id: id, name, email: `${id}@acme.test` });
const pause = (ms: number) => act(() => new Promise((resolve) => setTimeout(resolve, ms)));

afterEach(() => vi.useRealTimers());

describe("an open page", () => {
  // E02-REQ-23
  test("shows what someone else changes, and loads many changes once", async () => {
    const { server, stream } = await start();
    expect(stream.url).toMatch(/^\/api\/v1\/workspaces\/acme\/events\?loaded_ago=\d+$/);
    await screen.findByText("WEB-2");
    const before = server.asked(list).length;
    server.state.workItems[0]!.title = "Fix the footer";
    for (let n = 0; n < 100; n++) stream.signal("work_item.updated");
    await screen.findByText("Fix the footer");
    await pause(300);
    expect(server.asked(list)).toHaveLength(before + 1);
    // Another project, and something that only a newer server knows.
    stream.signal("work_item.updated", "project-OPS");
    stream.signal("weather.changed");
    await pause(300);
    expect(server.asked(list)).toHaveLength(before + 1);
  });

  // E02-REQ-25
  test("loads everything again when the connection is back", async () => {
    const { server, stream } = await start();
    await screen.findByText("WEB-2");
    act(() => stream.drop());
    server.state.workItems.push(workItem("WEB-3", "Missed"));
    server.state.projects[0]!.name = "New name";
    await pause(300);
    expect(screen.queryByText("WEB-3")).toBeNull();
    act(() => stream.connect());
    await screen.findByText("WEB-3");
    await screen.findAllByText("New name");
    server.state.workItems.push(workItem("WEB-4", "Missed by the server"));
    act(() => stream.send("reset"));
    await screen.findByText("WEB-4");
  });

  // E02-REQ-23: an answer that was on its way when something changed may be from before.
  test("loads once more what was being loaded for the first time", async () => {
    const { server, stream } = await start();
    await screen.findByText("WEB-2");
    let answer: (() => void) | undefined;
    let loads = 0;
    server.on(list, async () => {
      if (++loads > 1) return { body: { items: [workItem("WEB-2", "Write the new docs")] } };
      await new Promise<void>((resolve) => (answer = resolve));
      return { body: { items: [workItem("WEB-2", "Write the docs")] } };
    });
    await userEvent.type(screen.getByRole("searchbox", { name: "Filter by title" }), "docs");
    await waitFor(() => expect(answer).toBeTruthy());
    act(() => stream.signal("work_item.updated"));
    await pause(400);
    expect(loads).toBe(1);
    answer!();
    await screen.findByText("Write the new docs");
    expect(loads).toBe(2);
  });

  // The click would be lost if the pages that are there were loaded again meanwhile.
  test("lets the next page of a list arrive first", async () => {
    const { server, stream } = await start("/acme/settings/members");
    let answer: (() => void) | undefined;
    let name = "First";
    server.on(`GET ${base}/members`, async ({ url }) => {
      if (!url.searchParams.get("cursor")) return { body: { items: [person("u1", name)], total: 2, next_cursor: "next" } };
      if (!answer) await new Promise<void>((resolve) => (answer = resolve));
      return { body: { items: [person("u2", "Second")], total: 2 } };
    });
    act(() => stream.send("reset"));
    const more = await screen.findByRole("button", { name: "Show more" });
    // Everything is loaded again. The click comes while the page looks whether it may still be here.
    let checked: (() => void) | undefined;
    server.on("GET /api/v1/me", async () => {
      if (!checked) await new Promise<void>((resolve) => (checked = resolve));
      return { body: server.state.user };
    });
    name = "First, renamed";
    act(() => stream.send("reset"));
    await waitFor(() => expect(checked).toBeTruthy());
    await userEvent.click(more);
    await waitFor(() => expect(answer).toBeTruthy());
    checked!();
    await pause(500);
    expect(screen.queryByText("First, renamed")).toBeNull();
    answer!();
    await screen.findByText("Second");
    await screen.findByText("First, renamed");
    expect(screen.getByText("Second")).toBeTruthy();
  });

  // E02-REQ-24
  test("keeps what someone types", async () => {
    const { server, stream } = await start();
    await screen.findByText("WEB-2");
    // In a menu inside a row. The row would move, so the list waits until the menu is closed.
    const trigger = screen.getByRole("button", { name: "Labels of WEB-2: none" });
    await userEvent.click(trigger);
    const find = await within(document.getElementById(trigger.getAttribute("popovertarget")!)!).findByRole<HTMLInputElement>("searchbox", { name: "Find" });
    await userEvent.type(find, "Area 3");
    server.state.workItems.reverse();
    server.state.workItems[1]!.title = "Fix the footer";
    act(() => stream.signal("work_item.updated"));
    await pause(500);
    expect(find.isConnected && find.value).toBe("Area 3");
    expect(screen.queryByText("Fix the footer")).toBeNull();
    await userEvent.click(trigger);
    await screen.findByText("Fix the footer");

    // In a form, which stands on its own.
    await userEvent.keyboard("c");
    const title = within(screen.getByRole("dialog", { name: "New work item" })).getByRole<HTMLInputElement>("textbox", { name: "Title" });
    await userEvent.type(title, "Half a ti");
    server.state.workItems[1]!.title = "Fix everything";
    server.state.projects[0]!.name = "New name";
    act(() => stream.send("reset"));
    await screen.findByText("Fix everything");
    await screen.findAllByText("New name");
    expect(title.isConnected && title.value).toBe("Half a ti");
  });

  test("keeps the settings that someone types when others change them", async () => {
    const { server, stream } = await start("/acme/settings/general");
    const name = await screen.findByLabelText<HTMLInputElement>("Workspace name");
    await userEvent.type(name, " Studio");
    Object.assign(server.state.workspaces[0]!, { slug: "acme-two", version: 2 });
    act(() => stream.signal("workspace.updated", ""));
    // The page follows to the new address, and still knows that the text is based on the old version.
    await waitFor(() => expect(streams[0]!.url).toContain("/acme-two/"));
    expect(name.isConnected && name.value).toBe("Acme Studio");
    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByText("Someone else changed these settings");
    expect(server.state.workspaces[0]!.name).toBe("Acme");
  });

  test("does not load while a change of the user is on its way", async () => {
    const { server, stream } = await start();
    await screen.findByText("WEB-2");
    let answer: (() => void) | undefined;
    server.on(`PATCH ${base}/work-items/item-WEB-1`, async () => {
      await new Promise<void>((resolve) => (answer = resolve));
      Object.assign(server.state.workItems[0]!, { priority: "high", version: 2 });
      return { body: server.state.workItems[0] };
    });
    const trigger = screen.getByRole("button", { name: "Priority of WEB-1: No priority" });
    await userEvent.click(trigger);
    await userEvent.click(within(document.getElementById(trigger.getAttribute("popovertarget")!)!).getByRole("button", { name: "High" }));
    act(() => stream.signal("work_item.updated"));
    await pause(500);
    expect(screen.getByRole("button", { name: "Priority of WEB-1: High" })).toBeTruthy();
    const before = server.asked(list).length;
    answer!();
    await waitFor(() => expect(server.asked(list).length).toBeGreaterThan(before));
    expect(screen.getByRole("button", { name: "Priority of WEB-1: High" })).toBeTruthy();
  });

  test("closes when the user is removed, and asks to sign in after signing out elsewhere", async () => {
    const first = await start();
    await screen.findByText("WEB-2");
    // A proxy that answers for a server that is starting changes nothing.
    first.server.on(`GET ${base}`, () => ({ status: 502 }));
    act(() => first.stream.refuse());
    await pause(300);
    expect(screen.getByText("WEB-2")).toBeTruthy();
    first.server.on(`GET ${base}`, () => problem(404, "not_found"));
    first.server.state.workspaces = [];
    await waitFor(() => expect(streams).toHaveLength(1), { timeout: 20_000 });
    act(() => streams[0]!.refuse());
    await waitFor(() => expect(screen.queryByText("WEB-2")).toBeNull());
    expect(streams).toHaveLength(0);
  });

  test("leads to signing in after the session has ended", async () => {
    const { server, stream, app } = await start();
    await heading("Work items");
    server.state.user = null;
    act(() => stream.refuse());
    await waitFor(() => expect(app.path()).toBe("/sign-in"));
  });
});

/** Asks like a tab with this name, and collects what the connected one answers. */
const askOn = (name: string) => {
  const channel = new BroadcastChannel(`${name} joining`);
  const answers: unknown[] = [];
  channel.addEventListener("message", ({ data }: MessageEvent<unknown>) => answers.push(data));
  // oxlint-disable-next-line unicorn/require-post-message-target-origin
  return { answers, ask: (tab: string, loadedAgo: number) => channel.postMessage({ tab, loadedAgo }), close: () => channel.close() };
};

/** Another tab, in the same window. */
const tab = (name: string) => {
  const got: Message[] = [];
  const stop = new AbortController();
  follow(name, "/events", (message) => got.push(message), stop.signal);
  return { got, close: () => stop.abort() };
};

describe("the tabs of one browser", () => {
  // E02-REQ-23
  test("share one stream, and the next one takes over", async () => {
    const tabs = Array.from({ length: 10 }, () => tab("shared"));
    await waitFor(() => expect(streams).toHaveLength(1));
    await pause(20); // until the others have said that they are there
    streams[0]!.connect();
    streams[0]!.send("reset"); // something changed while the page was loading
    streams[0]!.signal("label.created");
    await waitFor(() => expect(tabs.every(({ got }) => got.length === 3)).toBe(true));
    expect(tabs.at(-1)!.got).toMatchObject([{ signal: inboxChanged }, "reload", { signal: { type: "label.created" } }]);

    tabs[0]!.close();
    await waitFor(() => expect(streams).toHaveLength(1));
    streams[0]!.connect(); // what the inbox missed until then, only a new load can tell
    await waitFor(() => expect(tabs[9]!.got.slice(3)).toEqual([{ signal: inboxChanged }]));
    streams[0]!.drop();
    streams[0]!.connect();
    await waitFor(() => expect(tabs[9]!.got).toHaveLength(5));
    expect(tabs[9]!.got.at(-1)).toBe("reload");
    expect(tabs[0]!.got).toHaveLength(3);
    for (const { close } of tabs) close();
    await waitFor(() => expect(streams).toHaveLength(0));
  });

  // E02-REQ-23
  test("a new one loads again if it has missed something, and the others do not", async () => {
    const tabs = [tab("joining"), tab("joining")];
    await waitFor(() => expect(streams).toHaveLength(1));
    streams[0]!.connect();
    await waitFor(() => expect(tabs[1]!.got).toEqual([{ signal: inboxChanged }]));
    const early = tab("joining");
    await pause(50);
    expect(early.got).toEqual([]);
    streams[0]!.signal("label.created");
    await waitFor(() => expect(tabs[1]!.got).toHaveLength(2));
    const late = tab("joining");
    await waitFor(() => expect(late.got).toEqual(["reload"]));

    // What the connected tab says to a tab that was loaded so long ago, 10 seconds after the signal.
    const now = performance.now() + 10_000;
    vi.spyOn(performance, "now").mockReturnValue(now);
    const { answers, ask, close: stopAsking } = askOn("joining");
    ask("fresh", 7000);
    ask("overlapping", 9000);
    ask("old", 11_000);
    await pause(50);
    expect(answers).toEqual([{ missed: "overlapping" }, { missed: "old" }]);
    stopAsking();
    expect([...tabs, early].map(({ got }) => got.length)).toEqual([2, 2, 1]);
    for (const { close } of [...tabs, early, late]) close();
  });

  test("a tab that is older than the connected one loads again", async () => {
    const first = tab("older");
    await waitFor(() => expect(streams).toHaveLength(1));
    const { answers, ask, close } = askOn("older");
    ask("same age", performance.now() - 1);
    ask("older", performance.now() + 60_000);
    await waitFor(() => expect(answers).toEqual([{ missed: "older" }]));
    expect(first.got).toEqual([]);
    close();
    first.close();
  });

  test("connect again when the stream has gone quiet, or the network is back", async () => {
    vi.useFakeTimers();
    const { close } = tab("quiet");
    await vi.advanceTimersByTimeAsync(0);
    const first = streams[0]!;
    first.connect();
    for (let n = 0; n < 4; n++) {
      await vi.advanceTimersByTimeAsync(25_000); // oxlint-disable-line no-await-in-loop
      first.send("heartbeat");
    }
    expect(streams[0]).toBe(first);
    await vi.advanceTimersByTimeAsync(75_000);
    const second = streams[0]!;
    expect(second).not.toBe(first);
    window.dispatchEvent(new Event("online"));
    expect(streams[0]).not.toBe(second);
    expect(streams).toHaveLength(1);
    close();
    await vi.advanceTimersByTimeAsync(0);
    expect(streams).toHaveLength(0);
  });

  test("without locks, only visible tabs connect", () => {
    vi.spyOn(navigator, "locks", "get").mockReturnValue(undefined as unknown as LockManager);
    const visibility = vi.spyOn(document, "visibilityState", "get").mockReturnValue("visible");
    const { close } = tab("no locks");
    expect(streams).toHaveLength(1);
    visibility.mockReturnValue("hidden");
    document.dispatchEvent(new Event("visibilitychange"));
    expect(streams).toHaveLength(0);
    visibility.mockReturnValue("visible");
    document.dispatchEvent(new Event("visibilitychange"));
    expect(streams).toHaveLength(1);
    close();
    expect(streams).toHaveLength(0);
  });
});
