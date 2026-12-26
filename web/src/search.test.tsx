import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { FoundWorkItem } from "./api/client";
import { hasWords, oneLine } from "./screens/search/words";
import { heading, open } from "./test/open";
import { project } from "./test/projects";
import { acme, acmeAs, type Answer, fakeServer, problem, rafi } from "./test/server";
import { workItem } from "./test/work-items";

const base = "/api/v1/workspaces/acme";
const searching = `GET ${base}/work-items/search`;
const shown = () => [
  workItem("WEB-1", "Onboarding empty state", { status_id: "not-started" }),
  workItem("WEB-2", "Empty the trash"),
  workItem("WEB-3", "Ship it", { status_id: "completed" }),
];
const start = async (initial: Parameters<typeof fakeServer>[0] = {}, path = "/acme/projects", title = "Projects") => {
  const server = fakeServer({ user: rafi, workspaces: [acme], projects: [project("WEB", "Website"), project("API", "Backend")], workItems: shown(), ...initial });
  const app = open(path);
  await heading(title);
  return { server, app };
};
const palette = () => screen.queryByRole("dialog", { name: "Search" });
const field = () => screen.getByRole<HTMLInputElement>("combobox", { name: "Search work items or type a code" });
const openPalette = async () => {
  await userEvent.keyboard("{Control>}k{/Control}");
  return within(screen.getByRole("dialog", { name: "Search" }));
};
/** What there is to choose from, by group. A star marks the active one. */
const rows = () =>
  within(palette()!)
    .getAllByRole("group")
    .map((group) => [
      document.getElementById(group.getAttribute("aria-labelledby")!)!.textContent,
      ...within(group)
        .getAllByRole("option")
        .map((row) => `${row.getAttribute("aria-selected") === "true" ? "*" : ""}${row.children[1]!.textContent}`),
    ]);
/** The title of the active row, as a screen reader finds it. */
const active = () => document.getElementById(field().getAttribute("aria-activedescendant")!)!.children[1]!.textContent;
const hit = (code: string, title: string, more: Partial<FoundWorkItem> = {}): FoundWorkItem => ({
  id: `item-${code}`,
  code,
  title,
  status_name: "Backlog",
  status_color: "chart-1",
  status_category: "open",
  found_in: "title",
  title_matches: [],
  ...more,
});
const found = (items: FoundWorkItem[], more = false): Answer => ({ body: { items, has_more: more } });
const projectPage = (names: string[], next?: string): Answer => ({
  body: { items: names.map((name) => ({ ...project(name.slice(0, 3).toUpperCase(), name), item_count: 0, percent_done: 0, updated_at: "2026-12-25T00:00:00Z" })), total: 51, leads: [], next_cursor: next },
});

beforeEach(() => localStorage.clear());
afterEach(() => vi.restoreAllMocks());

describe("opening the search", () => {
  // E09-REQ-06
  test("works with both shortcuts and the buttons, and the shortcut closes it again", async () => {
    await start();
    expect(palette()).toBeNull();
    await openPalette();
    expect(document.activeElement).toBe(field());
    await userEvent.keyboard("{Control>}k{/Control}");
    expect(palette()).toBeNull();
    await userEvent.keyboard("{Meta>}k{/Meta}");
    expect(palette()).not.toBeNull();
    fireEvent(palette()!, new Event("cancel", { cancelable: true }));
    expect(palette()).toBeNull();
    for (const button of [screen.getByRole("button", { name: "Search work items" }), ...screen.getAllByRole("button", { name: "Search" })]) {
      await userEvent.click(button);
      await userEvent.click(within(palette()!).getByRole("button", { name: "Close" }));
      expect(palette()).toBeNull();
    }
  });
  test("waits until another dialog has its answer, and leaves other keys alone", async () => {
    await start();
    await userEvent.keyboard("k{Control>}{Shift>}k{/Shift}{/Control}");
    expect(palette()).toBeNull();
    await userEvent.keyboard("c");
    await screen.findByRole("dialog", { name: "New work item" });
    await userEvent.keyboard("{Control>}k{/Control}");
    expect(palette()).toBeNull();
  });
});

describe("the empty field", () => {
  test("offers what was opened last, in this order, and what the person may do", async () => {
    const { server } = await start({}, "/acme/work-items/WEB-3", "Ship it");
    const dialog = await openPalette();
    await dialog.findByText("Recently opened");
    expect(rows()).toEqual([
      ["Recently opened", "*Ship it"],
      ["Actions", "Create work item", "Go to Cycles", "Go to Views", "Go to Pages", "Go to Home", "Go to Projects", "Go to Settings"],
    ]);
    await userEvent.type(field(), "empty");
    await userEvent.click(await dialog.findByRole("option", { name: /Onboarding/ }));
    await heading("Onboarding empty state");
    await openPalette();
    await waitFor(() => expect(rows()[0]).toEqual(["Recently opened", "*Onboarding empty state", "Ship it"]));
    expect(server.asked(`GET ${base}/work-items/refs`).at(-1)).toBe("?id=item-WEB-1,item-WEB-3");
    // The browser keeps no titles.
    expect(JSON.stringify({ ...localStorage })).not.toContain("Onboarding");
  });

  test("offers a guest without projects nothing that needs more rights", async () => {
    await start({ workspaces: [acmeAs("guest")], projects: [], workItems: [] }, "/acme/archive", "Nothing is archived");
    await openPalette();
    expect(rows()).toEqual([["Actions", "*Go to Home", "Go to Projects", "Go to Settings"]]);
    await userEvent.type(field(), "go to");
    await screen.findByText("No work items found", { selector: "p" });
    expect(rows()).toEqual([["Actions", "*Go to Home", "Go to Projects", "Go to Your work", "Go to Inbox", "Go to Archive"]]);
  });

  test("offers the cycles of the project that the page is about", async () => {
    const { app } = await start({}, "/acme/projects/WEB/work-items", "Work items");
    const dialog = await openPalette();
    expect(rows().at(-1)).toContain("Go to Cycles");
    await userEvent.click(dialog.getByRole("option", { name: "Go to Cycles" }));
    await waitFor(() => expect(app.path()).toBe("/acme/projects/WEB/cycles"));
    expect(palette()).toBeNull();
  });

  test("survives a broken memory", async () => {
    localStorage.setItem(`pacetion-recent-${rafi.id}-${acme.id}`, '{"not": "a list"');
    await start();
    await openPalette();
    expect(rows().map(([name]) => name)).toEqual(["Actions"]);
  });
});

describe("searching", () => {
  // E09-REQ-01
  test("shows where the words are, as text", async () => {
    const { server } = await start();
    server.on(searching, () =>
      found([
        hit("WEB-1", "An <b>empty</b> state 🎉 empty", { title_matches: [{ start: 6, end: 11 }, { start: 25, end: 30 }], status_name: "Not started" }),
        hit("WEB-2", "Something else", { found_in: "comment", excerpt: { text: "…show an empty <i>state</i>…", matches: [{ start: 9, end: 14 }] } }),
        hit("WEB-3", "Another", { found_in: "description", excerpt: { text: "Empty at first", matches: [{ start: 0, end: 5 }] } }),
      ]),
    );
    const dialog = await openPalette();
    await userEvent.type(field(), "empty");
    const list = await dialog.findAllByRole("option", { name: /WEB-/ });
    expect(list.map((row) => row.children[2]!.textContent)).toEqual(["WEB-1 · Not started", "WEB-2 · Comment: “…show an empty <i>state</i>…”", "WEB-3 · Description: “Empty at first”"]);
    expect(list[0]!.children[1]!.textContent).toBe("An <b>empty</b> state 🎉 empty");
    expect(list.map((row) => [...row.querySelectorAll("mark")].map((mark) => mark.textContent))).toEqual([["empty", "empty"], ["empty"], ["Empty"]]);
    expect(dialog.getByRole("status").textContent).toBe("3 work items found");
    expect(rows().at(-1)).toEqual(["Actions", "Create work item", "Go to Projects"]);
  });

  test("says when there are more", async () => {
    const { server } = await start();
    server.on(searching, () => found([hit("WEB-1", "One"), hit("WEB-2", "Two")], true));
    const dialog = await openPalette();
    await userEvent.type(field(), "any");
    await dialog.findByText("Work items · 2+");
    expect(dialog.getByRole("status").textContent).toBe("2 or more work items found");
  });

  test("asks once when the typing pauses, and drops an answer that is out of date", async () => {
    const { server } = await start();
    const answers = new Map<string, (answer: Answer) => void>();
    server.on(searching, ({ url }) => new Promise<Answer>((resolve) => answers.set(url.searchParams.get("search")!, resolve)));
    await openPalette();
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      const type = (value: string) => fireEvent.change(field(), { target: { value } });
      for (const value of ["em", "emp", "  emp ty\t"]) {
        type(value);
        act(() => void vi.advanceTimersByTime(149));
      }
      expect(server.asked(searching)).toEqual([]);
      act(() => void vi.advanceTimersByTime(1));
      await vi.waitFor(() => expect(server.asked(searching)).toEqual(["?search=emp ty&limit=20"]));
      type("ship");
      act(() => void vi.advanceTimersByTime(150));
      await vi.waitFor(() => expect(server.asked(searching)).toHaveLength(2));
    } finally {
      vi.useRealTimers();
    }
    await act(async () => answers.get("ship")!(found([hit("WEB-3", "Ship it")])));
    await screen.findByRole("option", { name: /Ship it/ });
    await act(async () => answers.get("emp ty")!(found([hit("WEB-2", "Too late")])));
    expect(screen.queryByText("Too late")).toBeNull();
  });

  // E09-REQ-03
  test("a single letter only looks at what was opened, a digit also at codes", async () => {
    const { server } = await start({}, "/acme/work-items/WEB-3", "Ship it");
    const dialog = await openPalette();
    await userEvent.type(field(), "s");
    await waitFor(() => expect(rows()).toEqual([["Recently opened", "*Ship it"], ["Actions", "Go to Settings"]]));
    await userEvent.clear(field());
    await userEvent.type(field(), "q");
    await dialog.findByText("Type at least two characters, or a code.");
    expect(server.asked(searching)).toEqual([]);
    await userEvent.clear(field());
    await userEvent.type(field(), "2");
    await dialog.findByRole("option", { name: /WEB-2/ });
    expect(server.asked(searching)).toEqual(["?search=2&limit=20"]);
  });

  test("leads to projects and pages by their names", async () => {
    const { app } = await start();
    await openPalette();
    await userEvent.type(field(), "go docs");
    await waitFor(() => expect(rows()).toEqual([["Actions", "*Go to Docs"]]));
    await userEvent.clear(field());
    await userEvent.type(field(), "go backend");
    await waitFor(() => expect(rows()).toEqual([["Actions", "*Go to Backend"]]));
    await screen.findByText("No work items found", { selector: "p" });
    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(app.path()).toBe("/acme/projects/API"));
    expect(palette()).toBeNull();
  });

  test("leads to a project that is not on the first page", async () => {
    const { server, app } = await start();
    server.on(`GET ${base}/projects`, ({ url }) => {
      const search = url.searchParams.get("search");
      return search === null ? projectPage(["Website", "Backend"], "more") : projectPage(["Payments"].filter((name) => name.toLowerCase().includes(search)));
    });
    server.on(`GET ${base}/projects/PAY`, () => ({ body: project("PAY", "Payments") }));
    await openPalette();
    // Enter also waits for the projects.
    await userEvent.type(field(), "go to paym{Enter}");
    await waitFor(() => expect(app.path()).toBe("/acme/projects/PAY"));
    expect(server.asked(`GET ${base}/projects`)).toContain("?search=paym");
    expect(palette()).toBeNull();
  });

  // E09-REQ-07
  test("without a hit it says so and offers to clear the words", async () => {
    await start();
    const dialog = await openPalette();
    await userEvent.type(field(), "zebra");
    await dialog.findByText("No work items found", { selector: "p" });
    dialog.getByText("Check the spelling, or use fewer words.");
    expect(dialog.queryAllByRole("option")).toEqual([]);
    expect(field().getAttribute("aria-expanded")).toBe("false");
    await userEvent.click(dialog.getByRole("button", { name: "Clear search" }));
    expect(field().value).toBe("");
    expect(document.activeElement).toBe(field());
    expect(rows().map(([name]) => name)).toEqual(["Actions"]);
  });

  test("an error can be tried again", async () => {
    const { server } = await start();
    server.on(searching, () => problem(500, "internal", "The database is asleep."));
    const dialog = await openPalette();
    await userEvent.type(field(), "ship");
    await dialog.findByText("The database is asleep.");
    server.on(searching, () => found([hit("WEB-3", "Ship it")]));
    await userEvent.click(dialog.getByRole("button", { name: "Try again" }));
    await dialog.findByRole("option", { name: /Ship it/ });
    expect(dialog.queryByRole("alert")).toBeNull();
  });

  test("Enter tries again after an error, and does nothing else", async () => {
    const { server, app } = await start();
    server.on(searching, () => problem(500, "internal", "The database is asleep."));
    const dialog = await openPalette();
    // This Enter waits for an answer that does not come.
    await userEvent.type(field(), "ship{Enter}");
    await dialog.findByText("The database is asleep.");
    expect(dialog.queryAllByRole("option")).toEqual([]);
    expect(screen.queryByRole("dialog", { name: "New work item" })).toBeNull();
    expect(server.asked(searching)).toHaveLength(1);

    server.on(searching, () => found([hit("WEB-3", "Ship it")]));
    await userEvent.keyboard("{Enter}");
    await dialog.findByRole("option", { name: /Ship it/ });
    expect(server.asked(searching)).toHaveLength(2);
    expect(palette()).not.toBeNull();
    expect(app.path()).toBe("/acme/projects");
  });
});

describe("the keyboard", () => {
  // E09-REQ-06
  test("moves through the list with the focus in the field, and opens", async () => {
    const { app } = await start();
    const dialog = await openPalette();
    await userEvent.type(field(), "empty");
    await dialog.findByRole("option", { name: /WEB-1/ });
    const list = dialog.getByRole("listbox", { name: "Results" });
    expect(field().getAttribute("aria-controls")).toBe(list.id);
    expect(field().getAttribute("aria-expanded")).toBe("true");
    expect(active()).toBe("Onboarding empty state");
    await userEvent.keyboard("{ArrowDown}");
    expect(active()).toBe("Empty the trash");
    await userEvent.keyboard("{ArrowUp}{ArrowUp}");
    expect(active()).toBe("Go to Projects");
    await userEvent.keyboard("{ArrowDown}{ArrowDown}");
    expect(active()).toBe("Empty the trash");
    expect(list.querySelectorAll("[aria-selected=true]")).toHaveLength(1);
    expect(document.activeElement).toBe(field());
    await userEvent.keyboard("{Enter}");
    await heading("Empty the trash");
    expect(app.path()).toBe("/acme/work-items/WEB-2");
    expect(palette()).toBeNull();
  });

  test("Ctrl+Enter opens a new tab and stays", async () => {
    const { app } = await start();
    const opened = vi.spyOn(window, "open").mockReturnValue(null);
    const dialog = await openPalette();
    await userEvent.type(field(), "ship");
    await dialog.findByRole("option", { name: /WEB-3/ });
    await userEvent.keyboard("{Control>}{Enter}{/Control}");
    expect(opened.mock.calls).toEqual([[`${window.location.origin}/acme/work-items/WEB-3`, "_blank", "noopener"]]);
    expect(app.path()).toBe("/acme/projects");
    expect(palette()).not.toBeNull();
  });

  test("Enter waits for the answer to what was typed", async () => {
    const { app } = await start();
    await openPalette();
    await userEvent.type(field(), "ship{Enter}");
    await heading("Ship it");
    expect(app.path()).toBe("/acme/work-items/WEB-3");
  });

  test("starts a new work item", async () => {
    await start();
    await openPalette();
    await userEvent.type(field(), "create{Enter}");
    await screen.findByRole("dialog", { name: "New work item" });
    expect(palette()).toBeNull();
  });
});

test("words are compared like on the server", () => {
  expect(hasWords("Go to Tim's café", "CAF go")).toBe(true);
  expect(hasWords("Go to Tim's café", "af")).toBe(false);
  expect(hasWords("Go to", "%")).toBe(false);
  expect(oneLine(" two\n\tlines\u0000 ")).toBe("two lines");
});
