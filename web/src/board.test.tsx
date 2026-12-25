import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";
import { arrange, countWith, type Move } from "./screens/work-items/moves";
import { heading, open } from "./test/open";
import { label, project } from "./test/projects";
import { acme, fakeServer, member, problem, rafi } from "./test/server";
import { streams } from "./test/stream";
import { workItem } from "./test/work-items";

const base = "/api/v1/workspaces/acme";
const items = () => [
  workItem("WEB-1", "Fix the header", { due_date: "2026-01-02", priority: "high", assignee: { user_id: rafi.id, name: rafi.name }, label_ids: ["label-Bug"] }),
  workItem("WEB-2", "Write the docs"),
  workItem("WEB-3", "Ship it", { status_id: "completed" }),
];
const list = `GET ${base}/projects/project-WEB/work-items`;
type Server = ReturnType<typeof fakeServer>;
/** What a column loads right now. */
const answerFor = ({ state }: Server, url: URL) => ({ body: { items: structuredClone(state.workItems.filter((item) => item.status_id === url.searchParams.get("group"))) } });
const start = async (initial: Parameters<typeof fakeServer>[0] = {}, search = "?layout=board", prepare?: (server: Server) => void) => {
  const server = fakeServer({
    user: { ...rafi, timezone: "UTC" },
    workspaces: [acme],
    members: [member(rafi, "owner")],
    projects: [project("WEB", "Website")],
    labels: [label("type", "Bug")],
    workItems: items(),
    ...initial,
  });
  prepare?.(server);
  const app = open(`/acme/projects/WEB/work-items${search}`);
  await heading("Work items");
  await screen.findByText("WEB-3");
  return { server, app };
};
const columnNames = () => [...document.querySelectorAll("[data-column] h2")].map((name) => name.textContent);
const column = (name: string) => screen.getByRole("region", { name });
/** "2 WEB-1 WEB-2": how many the column says it has, and its cards. */
const cards = (name: string) => [column(name).querySelector("h2 + span")!.textContent, ...[...column(name).querySelectorAll("[data-card]")].map((card) => card.querySelector(".font-mono")!.textContent)].join(" ");
const handle = (title: string) => screen.getByRole("button", { name: title });
const announced = () => document.querySelector("output[aria-live=assertive]")!.textContent;
const menu = async (code: string, ...choices: string[]) => {
  const trigger = screen.getByRole("button", { name: `Actions for ${code}` });
  const panel = document.getElementById(trigger.getAttribute("popovertarget")!)!;
  await userEvent.click(trigger);
  for (const choice of choices) await userEvent.click(within(panel).getByRole("button", { name: choice })); // oxlint-disable-line no-await-in-loop
};

/** Holds answers back until it is opened. */
function gate() {
  let release: (() => void) | undefined;
  const opened = new Promise<void>((resolve) => (release = resolve));
  return { opened, open: () => release?.() };
}

/** A layout for jsdom: columns are 200 pixels wide, and cards 100 pixels high. */
function layOut() {
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function rect(this: Element) {
    const own = this.closest("[data-column]");
    if (!own) return new DOMRect(0, 0, 800, 1000);
    const left = [...document.querySelectorAll("[data-column]")].indexOf(own) * 200;
    const card = this.closest("[data-card]");
    if (!card) return new DOMRect(left, 0, 200, 1000);
    const visible = [...own.querySelectorAll("li:not([hidden])")];
    return new DOMRect(left, visible.indexOf(card) * 100, 200, 100);
  });
}
const frame = () => act(() => new Promise((resolve) => setTimeout(resolve, 40)));
const pointer = (type: string, x: number, y: number, more = {}) => ({ type, init: { clientX: x, clientY: y, pointerId: 1, isPrimary: true, button: 0, pointerType: "mouse", bubbles: true, cancelable: true, ...more } });
const fire = (target: Element | Window, { type, init }: ReturnType<typeof pointer>) => {
  // jsdom has no PointerEvent with all of these.
  const event = Object.assign(new MouseEvent(type, init), { pointerId: init.pointerId, isPrimary: init.isPrimary, pointerType: init.pointerType });
  act(() => void target.dispatchEvent(event));
};

describe("the board", () => {
  test("has a column for every status, also an empty one", async () => {
    await start();
    expect(columnNames()).toEqual(["Backlog", "Not started", "Working on", "Completed"]);
    expect([cards("Backlog"), cards("Not started"), cards("Completed")]).toEqual(["2 WEB-1 WEB-2", "0", "1 WEB-3"]);
    expect(within(column("Backlog")).getByText("Bug")).toBeTruthy();
    expect(within(column("Backlog")).getByText(/02 Jan/).className).toContain("destructive");
    // Only what works is there.
    expect(screen.queryByRole("button", { name: /Order by/ })).toBeNull();
  });

  test("shows a name from an import that has no account", async () => {
    await start({ workItems: [workItem("WEB-3", "Contact form", { assignee_text: "Budi" })] });
    expect(within(column("Backlog")).getByText("Assignee: Budi (no account)")).toBeTruthy();
  });

  test("shares its filters with the list, and the URL has both", async () => {
    const { app } = await start({}, "");
    await userEvent.click(screen.getByRole("button", { name: "Board" }));
    await waitFor(() => expect(app.search()).toBe("?layout=board"));
    await userEvent.type(screen.getByRole("searchbox", { name: "Filter by title" }), "docs");
    await waitFor(() => expect(cards("Backlog")).toBe("1 WEB-2"));
    expect(cards("Completed")).toBe("0");
    expect(app.search()).toBe("?layout=board&title=docs");
    await userEvent.click(screen.getByRole("button", { name: "List" }));
    await waitFor(() => expect(app.search()).toBe("?title=docs"));
    expect(within(await screen.findByRole("table", { name: "Work items" })).getByText("WEB-2")).toBeTruthy();
    expect(screen.queryByText("WEB-1")).toBeNull();
  });

  test("hides columns that a filter leaves out", async () => {
    await start({}, "?layout=board&completed=false&status=backlog,completed").catch(() => {});
    await screen.findByText("WEB-2");
    expect(columnNames()).toEqual(["Backlog"]);
  });

  test("loads more cards at the end of a column", async () => {
    const many = Array.from({ length: 70 }, (_, n) => workItem(`WEB-${n + 10}`, `Item ${n}`));
    const { server } = await start({ workItems: [...many, ...items()] });
    await waitFor(() => expect(column("Backlog").querySelectorAll("[data-card]").length).toBe(72));
    expect(cards("Backlog").startsWith("72 WEB-10 WEB-11")).toBe(true);
    expect(server.asked(`GET ${base}/projects/project-WEB/work-items`).filter((query) => query.includes("cursor"))).toHaveLength(2);
  });

  test("watches the page instead of the column when the window gets narrow", async () => {
    const width = Object.assign(new EventTarget(), { matches: true });
    vi.spyOn(window, "matchMedia").mockReturnValue(width as unknown as MediaQueryList);
    const roots: IntersectionObserverInit["root"][] = [];
    vi.spyOn(globalThis, "IntersectionObserver").mockImplementation(function observer(_, options) {
      roots.push(options!.root);
      return { observe: () => {}, disconnect: () => {} } as unknown as IntersectionObserver;
    });
    const many = Array.from({ length: 70 }, (_, n) => workItem(`WEB-${n + 10}`, `Item ${n}`));
    await start({ workItems: [...many, ...items()] });
    await waitFor(() => expect(roots.at(-1)).toBe(column("Backlog").querySelector("[data-scrolls]")));
    act(() => {
      width.matches = false;
      width.dispatchEvent(new Event("change"));
    });
    expect(roots.at(-1)).toBe(document.querySelector("main"));
  });

  test("a new work item starts in the column", async () => {
    const { server } = await start();
    await userEvent.click(within(column("Working on")).getByRole("button", { name: "Add item" }));
    const dialog = within(screen.getByRole("dialog", { name: "New work item" }));
    await userEvent.type(dialog.getByRole("textbox", { name: "Title" }), "Later{Enter}");
    await waitFor(() => expect(cards("Working on")).toBe("1 WEB-4"));
    expect(server.sent(`POST ${base}/projects/project-WEB/work-items`)).toMatchObject([{ status_id: "working-on" }]);
  });
});

describe("moving with the menu", () => {
  test("goes to another status, and up and down", async () => {
    const { server } = await start();
    await menu("WEB-2", "Move to", "Completed");
    await waitFor(() => expect([cards("Backlog"), cards("Completed")]).toEqual(["1 WEB-1", "2 WEB-2 WEB-3"]));
    expect(document.activeElement).toBe(handle("Write the docs"));
    expect(announced()).toBe("Moved WEB-2 to Completed, place 1 of 2.");
    await waitFor(() => expect(server.sent(`POST ${base}/work-items/item-WEB-2/move`)).toEqual([{ version: 1, status_id: "completed", before: "item-WEB-3" }]));
    await menu("WEB-2", "Move down");
    await waitFor(() => expect(server.sent(`POST ${base}/work-items/item-WEB-2/move`)).toHaveLength(2));
    expect(server.sent(`POST ${base}/work-items/item-WEB-2/move`)[1]).toEqual({ version: 2, status_id: "completed", after: "item-WEB-3" });
    expect(cards("Completed")).toBe("2 WEB-3 WEB-2");
    // The last one goes no further.
    const trigger = screen.getByRole("button", { name: "Actions for WEB-2" });
    await userEvent.click(trigger);
    expect(within(document.getElementById(trigger.getAttribute("popovertarget")!)!).queryByRole("button", { name: "Move down" })).toBeNull();
  });

  // E02-REQ-21: the card stays where it was put while the command runs, whatever is loaded meanwhile.
  test("shows the new place at once, and keeps it until the server has saved it", async () => {
    const { server } = await start();
    const saving = gate();
    let saved = false;
    server.on(`POST ${base}/work-items/item-WEB-1/move`, async () => {
      await saving.opened;
      saved = true;
      const item = server.state.workItems.find(({ code }) => code === "WEB-1")!;
      Object.assign(item, { status_id: "working-on", version: 2 });
      return { body: item };
    });
    await menu("WEB-1", "Move to", "Working on");
    expect([cards("Backlog"), cards("Working on")]).toEqual(["1 WEB-2", "1 WEB-1"]);
    await userEvent.click(screen.getByRole("button", { name: "List" }));
    await userEvent.click(screen.getByRole("button", { name: "Board" }));
    saving.open();
    await waitFor(() => expect(saved).toBe(true));
    await waitFor(() => expect([cards("Backlog"), cards("Working on")]).toEqual(["1 WEB-2", "1 WEB-1"]));
  });

  test("stays in a column that was still being loaded", async () => {
    const [first, second] = [gate(), gate()];
    let loads = 0;
    const { server } = await start({}, "?layout=board", (starting) =>
      starting.on(list, async ({ url }) => {
        const answer = answerFor(starting, url);
        if (url.searchParams.get("group") === "working-on") await [first, second][loads++]?.opened;
        return answer;
      }),
    );
    await menu("WEB-1", "Move to", "Working on");
    expect(announced()).toBe("Moved WEB-1 to Working on.");
    await waitFor(() => expect(server.state.workItems.find(({ code }) => code === "WEB-1")!.status_id).toBe("working-on"));
    // This answer does not have the card yet, so the column is loaded once more.
    first.open();
    await waitFor(() => expect(loads).toBe(2));
    expect([cards("Backlog"), cards("Working on")]).toEqual(["1 WEB-2", "1 WEB-1"]);
    second.open();
    await frame();
    expect([cards("Backlog"), cards("Working on")]).toEqual(["1 WEB-2", "1 WEB-1"]);
  });

  test("stays while another card is changed before the board has loaded again", async () => {
    const { server } = await start();
    const loading = gate();
    let loads = 0;
    server.on(list, async ({ url }) => {
      loads++;
      await loading.opened;
      return answerFor(server, url);
    });
    await menu("WEB-1", "Move to", "Completed");
    await waitFor(() => expect(loads).toBeGreaterThan(0));
    await menu("WEB-2", "Priority", "High");
    await waitFor(() => expect(server.state.workItems.find(({ code }) => code === "WEB-2")!.priority).toBe("high"));
    await frame();
    const moved = ["1 WEB-2", "2 WEB-1 WEB-3"];
    expect([cards("Backlog"), cards("Completed")]).toEqual(moved);
    loading.open();
    await frame();
    expect([cards("Backlog"), cards("Completed")]).toEqual(moved);
  });

  test("is not done again while another filter is loading", async () => {
    const { server, app } = await start();
    await menu("WEB-1", "Move to", "Completed");
    await waitFor(() => expect(server.state.workItems.find(({ code }) => code === "WEB-1")!.version).toBe(2));
    // Someone else moves it on.
    Object.assign(server.state.workItems.find(({ code }) => code === "WEB-1")!, { status_id: "working-on", version: 3 });
    act(() => streams[0]!.signal("work_item.updated"));
    const now = ["1 WEB-2", "1 WEB-1", "1 WEB-3"];
    await waitFor(() => expect(["Backlog", "Working on", "Completed"].map(cards)).toEqual(now));
    const loading = gate();
    for (const operation of [list, `GET ${base}/projects/project-WEB/work-item-groups`]) server.on(operation, () => loading.opened.then(() => problem(500, "internal")));
    await userEvent.type(screen.getByRole("searchbox", { name: "Filter by title" }), "e");
    await waitFor(() => expect(app.search()).toBe("?layout=board&title=e"));
    expect(["Backlog", "Working on", "Completed"].map(cards)).toEqual(now);
    loading.open();
  });

  test("says no place in a status that the board does not show", async () => {
    const { server } = await start();
    await userEvent.click(screen.getByRole("button", { name: "Display" }));
    await userEvent.click(screen.getByRole("switch", { name: "Show completed" }));
    await waitFor(() => expect(columnNames()).not.toContain("Completed"));
    await menu("WEB-1", "Move to", "Completed");
    expect(announced()).toBe("Moved WEB-1 to Completed.");
    await waitFor(() => expect(server.sent(`POST ${base}/work-items/item-WEB-1/move`)).toEqual([{ version: 1, status_id: "completed" }]));
  });

  // E02-REQ-22
  test("gives the focus back when the server refuses, but takes it from nowhere else", async () => {
    const { server } = await start();
    let refusing = gate();
    server.on(`POST ${base}/work-items/item-WEB-1/move`, () => refusing.opened.then(() => problem(403, "forbidden")));
    await menu("WEB-1", "Move to", "Working on");
    expect(document.activeElement).toBe(handle("Fix the header"));
    refusing.open();
    await waitFor(() => expect(cards("Backlog")).toBe("2 WEB-1 WEB-2"));
    expect(document.activeElement).toBe(handle("Fix the header"));
    expect(announced()).toBe("WEB-1 is back in its place.");

    refusing = gate();
    await menu("WEB-1", "Move to", "Working on");
    const search = screen.getByRole("searchbox", { name: "Filter by title" });
    act(() => search.focus());
    refusing.open();
    await waitFor(() => expect(cards("Backlog")).toBe("2 WEB-1 WEB-2"));
    expect(document.activeElement).toBe(search);
  });

  test("goes back with a notice when the server refuses", async () => {
    const { server } = await start();
    server.on(`POST ${base}/work-items/item-WEB-1/move`, () => problem(403, "forbidden", "You may not do this."));
    await menu("WEB-1", "Move to", "Working on");
    await screen.findByText("Couldn't move WEB-1");
    expect(screen.getByText("You may not do this.")).toBeTruthy();
    expect([cards("Backlog"), cards("Working on")]).toEqual(["2 WEB-1 WEB-2", "0"]);
  });

  test("shows the version of someone who was faster", async () => {
    const { server } = await start();
    Object.assign(server.state.workItems[0]!, { status_id: "completed", version: 2 });
    await menu("WEB-1", "Move to", "Working on");
    await screen.findByText("Couldn't move WEB-1");
    await waitFor(() => expect(cards("Completed")).toBe("2 WEB-1 WEB-3"));
    expect([cards("Backlog"), cards("Working on")]).toEqual(["1 WEB-2", "0"]);
  });
});

describe("moving with the keyboard", () => {
  test("Space picks up, arrows move and Space puts down", async () => {
    const { server } = await start();
    act(() => handle("Fix the header").focus());
    await userEvent.keyboard(" ");
    expect(announced()).toContain("Picked up WEB-1. Backlog, place 1 of 2.");
    await userEvent.keyboard("{ArrowDown}");
    expect(announced()).toBe("WEB-1: Backlog, place 2 of 2.");
    expect(cards("Backlog")).toBe("2 WEB-2 WEB-1");
    // It takes the first place of the empty columns on the way, and stops at the last one.
    await userEvent.keyboard("{ArrowRight}{ArrowRight}{ArrowRight}{ArrowRight}");
    expect(announced()).toBe("WEB-1: Completed, place 1 of 2.");
    await userEvent.keyboard("{ArrowDown}{ArrowDown}");
    expect(announced()).toBe("WEB-1: Completed, place 2 of 2.");
    expect(document.activeElement).toBe(handle("Fix the header"));
    expect(server.calls.some(({ operation }) => operation.endsWith("/move"))).toBe(false);
    await userEvent.keyboard(" ");
    await waitFor(() => expect(server.sent(`POST ${base}/work-items/item-WEB-1/move`)).toEqual([{ version: 1, status_id: "completed", after: "item-WEB-3" }]));
    expect(document.activeElement).toBe(handle("Fix the header"));
    expect(announced()).toBe("Moved WEB-1 to Completed, place 2 of 2.");
    await waitFor(() => expect([cards("Backlog"), cards("Completed")]).toEqual(["1 WEB-2", "2 WEB-3 WEB-1"]));
  });

  test("Escape puts the card back", async () => {
    const { server } = await start();
    act(() => handle("Fix the header").focus());
    await userEvent.keyboard(" {ArrowRight}");
    expect(within(column("Not started")).getByText("WEB-1")).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    expect(cards("Backlog")).toBe("2 WEB-1 WEB-2");
    expect(announced()).toBe("WEB-1 is back in its place.");
    expect(document.activeElement).toBe(handle("Fix the header"));
    expect(server.calls.some(({ operation }) => operation.endsWith("/move"))).toBe(false);
  });
});

describe("dragging", () => {
  test("drops a card between two others", async () => {
    const { server } = await start();
    layOut();
    fire(handle("Ship it"), pointer("pointerdown", 650, 50));
    fire(window, pointer("pointermove", 652, 51));
    expect(document.querySelector("[data-gap]")).toBeNull(); // too little to be meant
    fire(window, pointer("pointermove", 50, 90));
    await frame();
    expect(column("Backlog").querySelector("[data-card] + [data-gap]")).toBeTruthy();
    fire(window, pointer("pointerup", 50, 90));
    expect(document.querySelector("[data-gap]")).toBeNull();
    expect([cards("Backlog"), cards("Completed")]).toEqual(["3 WEB-1 WEB-3 WEB-2", "0"]);
    await waitFor(() => expect(server.sent(`POST ${base}/work-items/item-WEB-3/move`)).toEqual([{ version: 1, status_id: "backlog", after: "item-WEB-1" }]));
  });

  test("Escape and a lost pointer leave everything as it was", async () => {
    const { server } = await start();
    layOut();
    for (const giveUp of [() => fireEvent.keyDown(document.body, { key: "Escape" }), () => fire(window, pointer("pointercancel", 0, 0))]) {
      fire(handle("Ship it"), pointer("pointerdown", 650, 50));
      fire(window, pointer("pointermove", 50, 90));
      expect(document.querySelector("[data-gap]")).toBeTruthy();
      giveUp();
      expect(document.querySelector("[data-gap]")).toBeNull();
      fire(window, pointer("pointerup", 50, 90));
    }
    expect(server.calls.some(({ operation }) => operation.endsWith("/move"))).toBe(false);
  });

  test("a finger scrolls at once, and drags after a moment", async () => {
    const { server } = await start();
    layOut();
    const finger = { pointerType: "touch" };
    fire(handle("Ship it"), pointer("pointerdown", 650, 50, finger));
    fire(window, pointer("pointermove", 650, 90, finger));
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)));
    expect(document.querySelector("[data-gap]")).toBeNull();
    fire(window, pointer("pointerup", 450, 90, finger));

    fire(handle("Ship it"), pointer("pointerdown", 650, 50, finger));
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)));
    fire(window, pointer("pointermove", 450, 50, finger));
    await frame();
    fire(window, pointer("pointerup", 450, 50, finger));
    await waitFor(() => expect(server.sent(`POST ${base}/work-items/item-WEB-3/move`)).toEqual([{ version: 1, status_id: "working-on" }]));
  });

  test("buttons on a card stay buttons", async () => {
    await start();
    layOut();
    fire(screen.getByRole("button", { name: "Actions for WEB-1" }), pointer("pointerdown", 50, 50));
    fire(window, pointer("pointermove", 450, 50));
    expect(document.querySelector("[data-gap]")).toBeNull();
  });
});

test("moves apply to what was loaded before they were saved, one after the other", () => {
  const [a, b, c] = items() as [ReturnType<typeof workItem>, ReturnType<typeof workItem>, ReturnType<typeof workItem>];
  const moves: Move[] = [
    { id: 1, item: a, to: { status_id: "completed", after: c.id }, savedAt: 100 },
    { id: 2, item: b, to: { status_id: "completed", after: a.id } },
  ];
  const ids = (statusId: string, loaded: typeof a[], at: number) => arrange(loaded, statusId, moves, at).map(({ code }) => code);
  expect(ids("completed", [c], 50)).toEqual(["WEB-3", "WEB-1", "WEB-2"]);
  expect(ids("completed", [c, a], 100)).toEqual(["WEB-3", "WEB-1", "WEB-2"]);
  // Someone moved the first one away afterwards.
  expect(ids("completed", [c], 100)).toEqual(["WEB-3", "WEB-2"]);
  expect(ids("backlog", [a, b], 50)).toEqual([]);
  expect([countWith(1, "completed", moves, 50), countWith(2, "completed", moves, 100), countWith(2, "backlog", moves, 50)]).toEqual([3, 3, 0]);
});
