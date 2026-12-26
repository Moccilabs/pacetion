import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test, vi } from "vitest";
import { heading, open, press } from "./test/open";
import { FakeText, page, paragraph } from "./test/pages";
import { project } from "./test/projects";
import { acme, fakeServer, problem, rafi } from "./test/server";
import { streams } from "./test/stream";

/** The texts that screens have opened, the last one at the end. */
const texts: FakeText[] = [];
vi.mock("./collab/open", () => ({
  openPageText: (_slug: string, _page: string, user: { id: string; name: string }) => {
    const text = new FakeText(user);
    texts.push(text);
    return text;
  },
}));
/** What this browser keeps, by person. */
const kept = new Set<string>();
vi.mock("./collab/local-store", () => ({
  localStore: { has: async (person: string) => kept.has(person), forget: async (person: string) => void kept.delete(person) },
}));

beforeEach(() => {
  texts.length = 0;
  kept.clear();
  // jsdom has no layout.
  Range.prototype.getBoundingClientRect = () => new DOMRect();
  Element.prototype.getBoundingClientRect = () => Object.assign(new DOMRect(), { toJSON: () => ({ left: 0, right: 0, top: 0, bottom: 0 }) });
  Range.prototype.getClientRects = () => [] as unknown as DOMRectList;
  Element.prototype.scrollIntoView = () => {};
  document.elementFromPoint = () => null;
});

const web = () => project("WEB", "Website");
const start = (projects = [web()], written = [page("p1", "Guidelines", projects[0]!, ["Keep it short."])]) => fakeServer({ user: rafi, workspaces: [acme], projects, written });

const title = () => screen.findByRole<HTMLTextAreaElement>("textbox", { name: "Title" });
const text = () => screen.findByLabelText("Text");
/** Waits until the screen has opened the text, and lets it arrive. */
const arrive = async (...lines: string[]) => {
  await waitFor(() => expect(texts.length).toBeGreaterThan(0));
  act(() => texts.at(-1)!.load(lines));
  await waitFor(async () => expect((await text()).getAttribute("contenteditable")).toBe("true"));
};
/** The choice in the slash menu that Enter takes. */
const chosen = () => screen.getByRole("option", { selected: true });
const now = (change: Parameters<FakeText["set"]>[0]) => act(() => texts.at(-1)!.set(change));

test("the first page of a project starts with its title", async () => {
  const server = start([web()], []);
  const { path } = open("/acme/projects/WEB/pages");
  await heading("Write the first page");
  expect(screen.getByText("No pages in this project yet.")).toBeTruthy();
  await userEvent.click(within(screen.getByRole("main")).getAllByRole("button", { name: "New page" }).at(-1)!);
  expect(document.activeElement).toBe(await title());
  expect(path()).toBe("/acme/pages/page-1");
  expect(await screen.findByText("Rafi Pratama · Created just now")).toBeTruthy();
  await arrive("");

  await userEvent.type(await title(), "Meeting notes{Enter}");
  expect(document.activeElement).toBe(await text());
  // Leaving the field saves at once, without waiting for more keys.
  await waitFor(() => expect(server.sent("PATCH /api/v1/workspaces/acme/pages/page-1")).toEqual([{ title: "Meeting notes", version: 1 }]));
  expect(await screen.findByRole("link", { name: "Meeting notes" })).toBeTruthy();
  expect(await screen.findByText("Saved")).toBeTruthy();
});

test("the list opens the first page where there is room for both, and on a phone it is a page of its own", async () => {
  const site = web();
  start([site], [page("p1", "Guidelines", site), page("p2", "", site)]);
  const wide = open("/acme/projects/WEB/pages");
  await title();
  expect(wide.path()).toBe("/acme/pages/p1");
  document.body.replaceChildren();

  vi.spyOn(window, "matchMedia").mockReturnValue(Object.assign(new EventTarget(), { matches: false }) as unknown as MediaQueryList);
  const narrow = open("/acme/projects/WEB/pages");
  const main = await screen.findByRole("main");
  await userEvent.click((await within(main).findAllByRole("link", { name: "Untitled" })).at(-1)!);
  await waitFor(() => expect(narrow.path()).toBe("/acme/pages/p2"));
});

test("a page can be read before anybody can write, and says when everything is saved", async () => {
  start();
  open("/acme/pages/p1");
  expect(await screen.findByText("Keep it short.")).toBeTruthy();
  expect((await text()).getAttribute("contenteditable")).toBe("false");
  await arrive("Keep it short.");
  expect(screen.getByText("Saved")).toBeTruthy();
  now({ isSaved: false });
  expect(screen.getByText("Saving…")).toBeTruthy();
  now({ isSaved: true });
  expect(screen.getByText("Saved")).toBeTruthy();
});

test("a phone or a laptop without a connection goes on writing", async () => {
  start();
  open("/acme/pages/p1");
  await arrive("Keep it short.");
  now({ status: "offline", isSaved: false });
  expect(screen.getByText(/^You are offline\. Keep writing/)).toBeTruthy();
  expect(screen.getByText("Saved in this browser")).toBeTruthy();
  expect((await text()).getAttribute("contenteditable")).toBe("true");
  expect((await title()).readOnly).toBe(true);
  await press("Try now");
  expect(texts[0]!.calls).toEqual(["retry"]);
  now({ isKept: false });
  expect(screen.getByText(/cannot keep your changes, so leave this tab open/)).toBeTruthy();
  expect(screen.getByText("Not saved")).toBeTruthy();
});

test.each([
  ["paused", /^Editing is paused while Pacetion reconnects/, "Try now"],
  ["outdated", /^Pacetion was updated\. Reload to keep editing/, "Reload"],
  ["newer", /^A newer version of Pacetion wrote this page/, undefined],
  ["missing", /^This installation has no collab service yet/, undefined],
] as const)("a page that is %s can only be read", async (status, message, button) => {
  start();
  open("/acme/pages/p1");
  await arrive("Keep it short.");
  now({ status });
  expect(screen.getByText(message)).toBeTruthy();
  if (button) expect(screen.getByRole("button", { name: button })).toBeTruthy();
  await waitFor(async () => expect((await text()).getAttribute("contenteditable")).toBe("false"));
  expect(screen.getByText("Keep it short.")).toBeTruthy();
  expect((await title()).readOnly).toBe(true);
  expect(screen.queryByRole("button", { name: "Type / for blocks" })).toBeNull();
});

test("a change that makes the page too large can be given up", async () => {
  start();
  open("/acme/pages/p1");
  await arrive("Keep it short.");
  now({ status: "too_large", isSaved: false });
  expect(screen.getByText(/too large for your last change/)).toBeTruthy();
  expect(screen.getByText("Not saved")).toBeTruthy();
  await press("Discard my changes");
  await press("Discard");
  await waitFor(() => expect(texts).toHaveLength(2)); // opened again
  expect(texts[0]!.calls[0]).toBe("discard");
});

test("the pages of an archived project can be read", async () => {
  const site = { ...web(), archived: true };
  start([site], [page("p1", "Guidelines", site, ["Keep it short."])]);
  open("/acme/projects/WEB/pages");
  expect(await screen.findByText("This project is archived. You can read its pages, but not change them.")).toBeTruthy();
  expect(await screen.findByText("Keep it short.")).toBeTruthy();
  expect((await title()).readOnly).toBe(true);
  expect(screen.queryByRole("button", { name: "New page" })).toBeNull();
  await waitFor(() => expect(texts).toHaveLength(1));
  act(() => texts[0]!.load(["Keep it short."]));
  now({ canWrite: false });
  expect((await text()).getAttribute("contenteditable")).toBe("false");
  expect(screen.queryByText("Saved")).toBeNull();
});

test("an open page follows when its project is archived", async () => {
  const server = start();
  open("/acme/pages/p1");
  await arrive("Keep it short.");
  await waitFor(() => expect(streams).toHaveLength(1));
  await screen.findByRole("button", { name: "New page" });
  server.state.projects[0]!.archived = true;
  streams[0]!.signal("project.archived");
  expect(await screen.findByText("This project is archived. You can read its pages, but not change them.")).toBeTruthy();
  await waitFor(() => expect(screen.queryByRole("button", { name: "New page" })).toBeNull());
  expect((await text()).textContent).toContain("Keep it short.");
});

test("whoever loses access finds nothing", async () => {
  const server = start();
  open("/acme/pages/p1");
  await arrive("Keep it short.");
  server.on("GET /api/v1/workspaces/acme/pages/p1", () => problem(404, "not_found"));
  now({ status: "ended" });
  await screen.findByText("Error 404");
  open("/acme/pages/unknown");
  await waitFor(() => expect(screen.getAllByText("Error 404")).toHaveLength(2));
});

test("the slash menu makes blocks with the keyboard alone", async () => {
  start();
  open("/acme/pages/p1");
  await arrive("");
  await userEvent.click(screen.getByRole("button", { name: "Type / for blocks" }));
  const menu = await screen.findByRole("listbox", { name: "Blocks" });
  expect(within(menu).getAllByRole("option").map((option) => option.textContent)).toEqual([
    "Text", "Heading 1#", "Heading 2##", "Heading 3###", "Bulleted list-", "Numbered list1.", "Checklist[ ]", "Quote>", "Code```", "Table",
  ]);
  expect(chosen().textContent).toContain("Text");
  const editor = await text();
  expect(editor.getAttribute("aria-activedescendant")).toBe(chosen().id);
  fireEvent.keyDown(editor, { key: "ArrowUp" });
  expect(chosen().textContent).toContain("Table");
  fireEvent.keyDown(editor, { key: "ArrowDown" });
  fireEvent.keyDown(editor, { key: "ArrowDown" });
  expect(chosen().textContent).toContain("Heading 1");
  fireEvent.keyDown(editor, { key: "Enter" });
  expect(await within(editor).findByRole("heading", { level: 1 })).toBeTruthy();
  expect(editor.textContent).not.toContain("/");
  expect(screen.queryByRole("listbox")).toBeNull();
  // Escape leads out of the text, because Tab moves list items.
  fireEvent.keyDown(editor, { key: "Escape" });
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Type / for blocks" }));
});

test("nobody overwrites a title that somebody else has changed", async () => {
  const server = start();
  open("/acme/pages/p1");
  await arrive("Keep it short.");
  Object.assign(server.state.written[0]!, { title: "Rules", version: 2 });
  await userEvent.clear(await title());
  await userEvent.type(await title(), "Principles");
  expect(await screen.findByText("Priya Nair changed the title while you were typing")).toBeTruthy();
  expect(screen.getByText(/It is “Rules” now/)).toBeTruthy();
  expect(server.state.written[0]!.title).toBe("Rules");
  await press("Keep mine");
  await waitFor(() => expect(server.state.written[0]!.title).toBe("Principles"));

  Object.assign(server.state.written[0]!, { title: "Rules again", version: 9 });
  await userEvent.type(await title(), "!");
  await screen.findByText(/It is “Rules again” now/);
  await press("Use theirs");
  expect((await title()).value).toBe("Rules again");
});

test("a title follows what others write, but not while somebody types", async () => {
  const server = start();
  open("/acme/pages/p1");
  await arrive("Keep it short.");
  act(() => streams[0]!.connect());
  server.state.written[0] = { ...server.state.written[0]!, title: "Rules", version: 2 };
  act(() => streams[0]!.signal("page.updated"));
  await waitFor(async () => expect((await title()).value).toBe("Rules"));
  expect(await screen.findByRole("link", { name: "Rules" })).toBeTruthy();
});

test("everyone else who has the page open is shown", async () => {
  start();
  open("/acme/pages/p1");
  await arrive("Keep it short.");
  const { awareness } = texts[0]!;
  act(() => {
    awareness.states.set(7, { user: { id: "u2", name: "Priya Nair", color: "#15803d" } });
    awareness.states.set(8, { user: { id: "u2", name: "Priya Nair", color: "#15803d" } });
    awareness.emit("change", [{ added: [7, 8], updated: [], removed: [] }, "test"]);
  });
  const people = within(screen.getByRole("list", { name: "Also here" })).getAllByRole("listitem");
  expect(people.map((one) => one.title)).toEqual(["Priya Nair"]);
});

test("logging out says what would be lost, and leaves nothing for the next person", async () => {
  const server = start();
  kept.add(rafi.id);
  const { path } = open("/acme/pages/p1");
  await arrive("Keep it short.");
  await userEvent.click(screen.getByRole("button", { name: `Account of ${rafi.name}` }));
  await press("Log out");
  expect(await screen.findByText(/only in this browser and not saved yet/)).toBeTruthy();
  expect(server.sent("POST /api/v1/auth/logout")).toHaveLength(0);
  await userEvent.click(within(screen.getByRole("dialog", { name: "Log out?" })).getByRole("button", { name: "Log out" }));
  await waitFor(() => expect(path()).toBe("/sign-in"));
  expect(kept.size).toBe(0);
});

test.each([
  ["an invite", "/invite/some_token", "/invite/some_token"],
  ["the first steps", "/acme/onboarding/invite", "/sign-in"],
])("logging out on the page of %s asks the same", async (_, from, to) => {
  const server = start();
  server.on("POST /api/v1/invites/lookup", () => ({ body: { workspace_name: "Acme", workspace_slug: "acme", role: "member", email: "dina@company.com", invited_by: "Priya Nair" } }));
  kept.add(rafi.id);
  const { path } = open(from);
  await userEvent.click(await screen.findByRole("button", { name: "Log out" }));
  const question = within(await screen.findByRole("dialog", { name: "Log out?" }));
  await userEvent.click(question.getByRole("button", { name: "Stay" }));
  expect(server.sent("POST /api/v1/auth/logout")).toHaveLength(0);
  expect(kept.size).toBe(1);
  await press("Log out");
  await userEvent.click(within(await screen.findByRole("dialog", { name: "Log out?" })).getByRole("button", { name: "Log out" }));
  await waitFor(() => expect(kept.size).toBe(0));
  expect(server.sent("POST /api/v1/auth/logout")).toHaveLength(1);
  await waitFor(() => expect(path()).toBe(to));
});

test("a text of a newer version is shown without the blocks that this one does not know", async () => {
  const site = web();
  const content = [paragraph("Known."), { ...paragraph("Unknown."), type: "hologram" }];
  start([site], [page("p1", "Guidelines", site, [], { text: { version: 1, schema_version: 99, content } })]);
  open("/acme/pages/p1");
  expect(await screen.findByText("Known.")).toBeTruthy();
  await waitFor(() => expect(texts).toHaveLength(1));
  now({ status: "newer" });
  expect(screen.getByText(/^A newer version/)).toBeTruthy();
  expect(screen.queryByLabelText("Text")).toBeNull();
});
