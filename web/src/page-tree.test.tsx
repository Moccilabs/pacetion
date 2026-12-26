import { act, createEvent, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test, vi } from "vitest";
import { heading, open, press } from "./test/open";
import { type FakePage, FakeText, page, withoutLayout } from "./test/pages";
import { project } from "./test/projects";
import { acme, fakeServer, problem, rafi } from "./test/server";
import { streams } from "./test/stream";

vi.mock("./collab/open", () => ({ openPageText: (_slug: string, _page: string, user: { id: string; name: string }) => new FakeText(user) }));
vi.mock("./collab/local-store", () => ({ localStore: { has: async () => false, forget: async () => {} } }));

beforeEach(() => {
  withoutLayout();
  localStorage.clear();
});

const base = "/api/v1/workspaces/acme";
const site = project("WEB", "Website");
/** Design with Colors and Icons below it, then Meetings and Notes. */
const start = (change: Record<string, Partial<FakePage>> = {}, path = "/acme/pages/meetings") => {
  const written = [
    ["design", "Design"],
    ["colors", "Colors", "design"],
    ["icons", "Icons", "design"],
    ["meetings", "Meetings"],
    ["notes", "Notes"],
  ].map(([id, title, parent]) => page(id!, title!, site, [], { ...(parent && { parent_id: parent }), ...change[id!] }));
  const server = fakeServer({ user: rafi, workspaces: [acme], projects: [site], written });
  return { server, app: open(path) };
};
const panel = () => screen.findByRole("navigation", { name: "Pages" });
const all = async () => within(await within(await panel()).findByRole("region", { name: "All pages" }));
/** The rows of the tree from the top to the bottom, with one ">" for each page that they are below. */
const tree = async () =>
  (await all()).getAllByRole("link").map((link) => {
    let depth = -1;
    for (let list: Element | null = link; list; list = list.parentElement!.closest("ul")) depth++;
    return ">".repeat(depth - 1) + link.textContent!.replace(/Alt with.*/, "");
  });
const row = async (name: string) => (await all()).getByRole("link", { name });
const said = async () => (await panel()).querySelector("output")!.textContent;
const choose = async (name: string, action: string) => {
  await userEvent.click((await all()).getByRole("button", { name: `Actions for ${name}` }));
  await userEvent.click(await screen.findByRole("button", { name: action }));
};
const sent = (server: ReturnType<typeof start>["server"], id: string) => server.sent(`POST ${base}/pages/${id}/move`);

// E10-REQ-06
test("the tree shows the pages in their places, and remembers which ones are closed", async () => {
  start();
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Icons", "Meetings", "Notes"]));
  const folder = (await all()).getByRole("button", { name: "Pages inside Design" });
  expect(folder.getAttribute("aria-expanded")).toBe("true");
  await userEvent.click(folder);
  expect(await tree()).toEqual(["Design", "Meetings", "Notes"]);
  document.body.replaceChildren();
  start();
  await waitFor(async () => expect(await tree()).toEqual(["Design", "Meetings", "Notes"]));
});

test("a page that somebody goes to is never hidden, and says where it is", async () => {
  localStorage.setItem(`pacetion.closed-pages.${site.id}`, JSON.stringify(["design"]));
  const { app } = start({}, "/acme/pages/colors");
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Icons", "Meetings", "Notes"]));
  const path = within(screen.getByRole("navigation", { name: "Where this page is" }));
  expect(path.getAllByRole("listitem").map((item) => item.textContent)).toEqual(["Design/", "Colors"]);
  await userEvent.click(path.getByRole("link", { name: "Design" }));
  await waitFor(() => expect(app.path()).toBe("/acme/pages/design"));
});

const move = async (name: string, key: string) => {
  const link = await row(name);
  link.focus();
  fireEvent.keyDown(link, { key, altKey: true });
};

test("the arrows with Alt move a page, which is announced", async () => {
  const { server } = start();
  await waitFor(async () => expect(await tree()).toHaveLength(5));
  await move("Meetings", "ArrowRight");
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Icons", ">Meetings", "Notes"]));
  expect(sent(server, "meetings")).toEqual([{ tree_version: 1, parent_id: "design" }]);
  await waitFor(async () => expect(await said()).toBe("“Meetings” is below “Design” now, 3 of 3."));
  await waitFor(async () => expect(document.activeElement).toBe(await row("Meetings")));

  await move("Meetings", "ArrowUp");
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Meetings", ">Icons", "Notes"]));
  await move("Meetings", "ArrowUp");
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Meetings", ">Colors", ">Icons", "Notes"]));
  expect(sent(server, "meetings").at(-1)).toEqual({ tree_version: 1, parent_id: "design", first: true });
  await move("Meetings", "ArrowUp");
  await waitFor(async () => expect(await said()).toBe("It cannot go any further there."));
  await move("Meetings", "ArrowDown");
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Meetings", ">Icons", "Notes"]));
  await move("Meetings", "ArrowLeft");
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Icons", "Meetings", "Notes"]));
  expect(sent(server, "meetings").at(-1)).toEqual({ tree_version: 1, after_id: "design" });
  expect(await said()).toBe("“Meetings” is at the top of the project now, 2 of 3.");
});

/** The tree of the page that is only a list. The one in the panel is hidden there. */
const list = async () => within((await within(await screen.findByRole("main")).findAllByRole("region", { name: "All pages" })).at(-1)!);

/** Presses a key on the page that has the focus, which it keeps. */
const goOn = async (key: string) => {
  const link = (await list()).getByRole("link", { name: "Meetings" });
  if (document.activeElement === document.body) link.focus();
  fireEvent.keyDown(document.activeElement!, { key, altKey: true });
  await waitFor(async () => expect(document.activeElement).toBe((await list()).getByRole("link", { name: "Meetings" })));
};

test("on a phone the moved page keeps the focus in the list that can be seen", async () => {
  vi.spyOn(window, "matchMedia").mockReturnValue(Object.assign(new EventTarget(), { matches: false }) as unknown as MediaQueryList);
  start({}, "/acme/projects/WEB/pages");
  await goOn("ArrowRight");
  await waitFor(async () => expect((await list()).getAllByRole("link").at(-1)!.textContent).toMatch(/^Notes/));
  await goOn("ArrowUp");
  await waitFor(async () => expect((await list()).getAllByRole("link").map((link) => link.textContent!.replace(/Alt with.*/, ""))).toEqual(["Design", "Colors", "Meetings", "Icons", "Notes"]));
});

const box = async (name: string) => (await row(name)).parentElement!;

/** Drags one row to a place on another one: 0 is its upper edge, and 1 the lower one. */
async function drag(from: string, to: string, at: number) {
  const [source, target] = [await box(from), await box(to)];
  target.getBoundingClientRect = () => new DOMRect(0, 100, 200, 30);
  const dataTransfer = { setData: () => {}, getData: () => "", types: ["application/x-pacetion-page"] };
  fireEvent.dragStart(source, { dataTransfer });
  const send = (type: "dragOver" | "drop") => {
    const event = createEvent[type](target, { dataTransfer });
    Object.defineProperty(event, "clientY", { value: 100 + 30 * at });
    fireEvent(target, event);
    return event.defaultPrevented;
  };
  const isAllowed = send("dragOver");
  if (isAllowed) send("drop");
  fireEvent.dragEnd(source, { dataTransfer });
  return isAllowed;
}

test("a page can be dragged onto another one, and between two, but not into itself", async () => {
  const { server } = start();
  await waitFor(async () => expect(await tree()).toHaveLength(5));
  expect(await drag("Notes", "Design", 0.5)).toBe(true);
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Icons", ">Notes", "Meetings"]));
  expect(await drag("Notes", "Icons", 0.1)).toBe(true);
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Notes", ">Icons", "Meetings"]));
  expect(sent(server, "notes").at(-1)).toEqual({ tree_version: 1, parent_id: "design", after_id: "colors" });
  expect(await drag("Notes", "Meetings", 0.9)).toBe(true);
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Icons", "Meetings", "Notes"]));
  // Below the row of an open folder is above its first page.
  expect(await drag("Notes", "Design", 0.9)).toBe(true);
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Notes", ">Colors", ">Icons", "Meetings"]));
  expect(sent(server, "notes").at(-1)).toEqual({ tree_version: 1, parent_id: "design", first: true });
  expect(await drag("Design", "Colors", 0.5)).toBe(false);
  expect(await drag("Design", "Design", 0.5)).toBe(false);
  expect(sent(server, "design")).toEqual([]);
});

test("the menu moves a page to a place among the others, and says why it cannot", async () => {
  const { server } = start();
  await waitFor(async () => expect(await tree()).toHaveLength(5));
  await choose("Design", "Move…");
  let dialog = within(await screen.findByRole("dialog", { name: "Move “Design”" }));
  // What is below a page goes along, so it cannot go there.
  expect(dialog.getAllByRole("radio").map((radio) => radio.closest("label")!.textContent)).toEqual(["Top of the projectHere now", "Meetings", "Notes"]);
  await userEvent.click(dialog.getByRole("button", { name: "Cancel" }));

  await choose("Notes", "Move…");
  dialog = within(await screen.findByRole("dialog", { name: "Move “Notes”" }));
  expect(dialog.getByRole<HTMLButtonElement>("button", { name: "Move" }).disabled).toBe(true);
  await userEvent.type(dialog.getByRole("searchbox", { name: "Search pages" }), "des");
  await userEvent.click(dialog.getByRole("radio", { name: "Design" }));
  expect(dialog.getAllByRole("option").map((option) => option.textContent)).toEqual(["At the beginning", "After “Colors”", "At the end"]);
  await userEvent.selectOptions(dialog.getByRole("combobox", { name: "Place" }), "After “Colors”");
  server.on(`POST ${base}/pages/notes/move`, () => problem(409, "tree_changed", "Somebody else moved pages here in the meantime."));
  await userEvent.click(dialog.getByRole("button", { name: "Move" }));
  await dialog.findByText("Somebody else moved pages here in the meantime.");
  server.off(`POST ${base}/pages/notes/move`);
  await userEvent.click(dialog.getByRole("button", { name: "Move" }));
  await screen.findByText("“Notes” is below “Design” now, 2 of 3.");
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Notes", ">Icons", "Meetings"]));
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("favorites stand on top, for oneself", async () => {
  const { server } = start();
  await waitFor(async () => expect(await tree()).toHaveLength(5));
  expect(within(await panel()).queryByRole("region", { name: "Favorites" })).toBeNull();
  const star = await screen.findByRole("button", { name: "Favorite" });
  expect(star.getAttribute("aria-pressed")).toBe("false");
  await userEvent.click(star);
  const favorites = within(await within(await panel()).findByRole("region", { name: "Favorites" }));
  expect(favorites.getAllByRole("link").map((link) => link.textContent)).toEqual(["Meetings"]);
  expect(star.getAttribute("aria-pressed")).toBe("true");
  // It stays in its place below, too.
  expect(await tree()).toHaveLength(5);
  await userEvent.click(favorites.getByRole("button", { name: "Actions for Meetings" }));
  await userEvent.click(await screen.findByRole("button", { name: "Remove from favorites" }));
  await waitFor(async () => expect(within(await panel()).queryByRole("region", { name: "Favorites" })).toBeNull());
  expect(server.state.written.some(({ favorite }) => favorite)).toBe(false);
});

test("the search finds pages by their titles and shows where they are", async () => {
  start({ icons: { title: "Colors of icons" } });
  await waitFor(async () => expect(await tree()).toHaveLength(5));
  const field = screen.getByRole("searchbox", { name: "Search pages" });
  await userEvent.type(field, "COLOR");
  const found = within(within(await panel()).getByRole("list", { name: "Pages found" }));
  expect(found.getAllByRole("link").map((link) => link.textContent)).toEqual(["ColorsDesign", "Colors of iconsDesign"]);
  expect(await said()).toBe("2 pages found");
  await userEvent.type(field, "xx");
  await screen.findByText("No page has this in its title.");
  await press("Clear search");
  expect(await tree()).toHaveLength(5);
  expect(document.activeElement).toBe(field);
});

test("a new page can start below another one", async () => {
  const { server, app } = start();
  await waitFor(async () => expect(await tree()).toHaveLength(5));
  await choose("Notes", "New page inside");
  await waitFor(() => expect(app.path()).toBe("/acme/pages/page-6"));
  expect(server.sent(`POST ${base}/projects/${site.id}/pages`)).toEqual([{ parent_id: "notes" }]);
  await waitFor(async () => expect((await tree()).slice(-2)).toEqual(["Notes", ">Untitled"]));
});

// E10-REQ-07
test("archiving takes everything below along, and Undo brings it back", async () => {
  const { server, app } = start({}, "/acme/pages/colors");
  await waitFor(async () => expect(await tree()).toHaveLength(5));
  await choose("Design", "Archive");
  await screen.findByText("Archived “Design”");
  expect(screen.getByText("2 pages inside it went along. The archive keeps them for 90 days.")).toBeTruthy();
  // The page that was open is gone, so the first one opens.
  await waitFor(() => expect(app.path()).toBe("/acme/pages/meetings"));
  await waitFor(async () => expect(await tree()).toEqual(["Meetings", "Notes"]));
  expect((await panel()).textContent).toContain("Trash1 archived");
  await press("Undo");
  await waitFor(() => expect(app.path()).toBe("/acme/pages/colors"));
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors", ">Icons", "Meetings", "Notes"]));
  expect(server.state.written.some(({ archived }) => archived)).toBe(false);
});

test("the last page leaves a way to the trash", async () => {
  const only = page("only", "Only one", site);
  fakeServer({ user: rafi, workspaces: [acme], projects: [site], written: [only] });
  const app = open("/acme/pages/only");
  await userEvent.click(await within(await panel()).findByRole("button", { name: "Actions for Only one" }));
  await userEvent.click(await screen.findByRole("button", { name: "Archive" }));
  await heading("Write the first page");
  await userEvent.click(screen.getByRole("link", { name: "1 page in the trash" }));
  await waitFor(() => expect(app.path() + app.search()).toBe("/acme/archive?tab=pages"));
  await press("Restore Only one");
  await screen.findByText("Page restored");
  await heading("No archived pages");
});

test("whoever only reads has no way to change the tree", async () => {
  const closed = { ...site, archived: true };
  fakeServer({ user: rafi, workspaces: [acme], projects: [closed], written: [page("design", "Design", closed), page("colors", "Colors", closed, [], { parent_id: "design" })] });
  open("/acme/pages/design");
  await waitFor(async () => expect(await tree()).toEqual(["Design", ">Colors"]));
  expect((await row("Colors")).parentElement!.draggable).toBe(false);
  await userEvent.click((await all()).getByRole("button", { name: "Actions for Colors" }));
  await screen.findByRole("button", { name: "Copy link" });
  expect(screen.queryByRole("button", { name: /^(Move…|New page inside|Archive)$/ })).toBeNull();
});

test("a move by somebody else shows without a reload", async () => {
  const { server } = start();
  await waitFor(async () => expect(await tree()).toHaveLength(5));
  await waitFor(() => expect(streams).not.toHaveLength(0));
  act(() => streams.at(-1)!.connect());
  server.state.written.find(({ id }) => id === "notes")!.parent_id = "meetings";
  act(() => streams.at(-1)!.signal("page.moved"));
  await waitFor(async () => expect((await tree()).slice(-2)).toEqual(["Meetings", ">Notes"]));
});
