import type { Block, Inline } from "@pacetion/editor-schema";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { TextSelection } from "prosemirror-state";
import type { EditorView } from "prosemirror-view";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import * as Y from "yjs";
import type { References } from "./api/client";
import { EmbedView } from "./editor/embeds";
import { open, press } from "./test/open";
import { FakeText, page, paragraph, withoutLayout, write } from "./test/pages";
import { project } from "./test/projects";
import { acme, fakeServer, member, problem, rafi } from "./test/server";
import { fakeUploads, fileOf, transferOf } from "./test/uploads";
import { workItem } from "./test/work-items";

const texts: FakeText[] = [];
vi.mock("./collab/open", () => ({
  openText: (_slug: string, _owner: object, user: { id: string; name: string }) => {
    const text = new FakeText(user);
    texts.push(text);
    return text;
  },
}));
vi.mock("./collab/local-store", () => ({ localStore: { has: async () => false, forget: async () => {} } }));

beforeEach(() => {
  texts.length = 0;
  withoutLayout();
});

afterEach(() => void vi.useRealTimers());

const base = "/api/v1/workspaces/acme";
const site = project("WEB", "Website");
const id = (n: number) => `019aaaaa-0000-7000-8000-${String(n).padStart(12, "0")}`;
const [mei, dina, gone, seen, hidden, file, emil] = [1, 2, 3, 4, 5, 6, 8].map(id) as [string, string, string, string, string, string, string];

const references: References = {
  people: [
    { user_id: mei, name: "Mei Kurniawan", has_access: true },
    { user_id: dina, name: "Dina Putri", has_access: false },
    { user_id: emil, name: "Emil Kurnia", has_access: true },
  ],
  items: [{ id: seen, code: "WEB-41", title: "Onboarding empty state", status_name: "Working on", status_category: "in_progress", status_color: "chart-1", assignee: { user_id: mei, name: "Mei Kurniawan" }, archived: false }],
};
const pasteText = (editor: HTMLElement, address: string) => fireEvent.paste(editor, { clipboardData: { types: ["text/plain"], items: [], files: [], getData: (kind: string) => (kind === "text/plain" ? address : "") } });
const words = (text: string): Inline => ({ type: "text", text, styles: {} });
const mention = (user: string): Inline => ({ type: "mention", props: { id: crypto.randomUUID(), user } });
const link = (item: string): Inline => ({ type: "workItem", props: { item } });
const line = (...content: Inline[]) => ({ ...paragraph(""), content }) as Block;
const content = [
  line(words("Ask "), mention(mei), words(", "), mention(dina), words(" and "), mention(gone), words(" about "), link(seen), words(" and "), link(hidden)),
  line(link(seen)),
  line(link(hidden)),
  { id: crypto.randomUUID(), type: "callout", props: { textColor: "default", backgroundColor: "default" }, content: [words("Rule of thumb")], children: [] } as Block,
  { id: crypto.randomUUID(), type: "image", props: { file, name: "empty.png" }, content: [], children: [] } as Block,
];

const start = (blocks: Block[] = [], prepare?: (server: ReturnType<typeof fakeServer>) => void) => {
  const server = fakeServer({
    user: rafi,
    workspaces: [acme],
    projects: [site],
    written: [page("p1", "Guidelines", site, [], { text: { version: 1, schema_version: 3, content: blocks } })],
    references,
    members: [member(rafi, "owner"), member({ id: mei, name: "Mei Kurniawan", email: "mei@company.com" }, "member"), member({ id: emil, name: "Emil Kurnia", email: "emil@company.com" }, "member")],
    workItems: [workItem("WEB-41", "Onboarding empty state", { id: seen })],
  });
  prepare?.(server);
  return { server, app: open("/acme/pages/p1") };
};
const text = () => screen.findByLabelText("Text");
const arrive = async (blocks: (string | Block)[] = [""]) => {
  await waitFor(() => expect(texts.length).toBeGreaterThan(0));
  act(() => texts.at(-1)!.load(blocks));
  await waitFor(async () => expect((await text()).getAttribute("contenteditable")).toBe("true"));
};
/** What everyone else gets. */
const shared = () => texts.at(-1)!.document.getXmlFragment("blocks").toString();
const type = async (letters: string) => {
  const element = await text();
  act(() => write(element, letters));
  return element;
};
/** Puts the cursor into the empty line at the end. */
const toEnd = async () => {
  await press("Type / for blocks, @ to mention");
  await waitFor(async () => expect((await text()).textContent).toContain("/"));
  fireEvent.keyDown(await text(), { key: "Enter" });
  await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
};

// E10-REQ-08, INV-1
test.each(["for reading", "in the editor"])("people and work items are shown as the reader may see them, %s", async (where) => {
  const { app, server } = start(content);
  if (where === "in the editor") await arrive(content);
  const [chip, card] = await screen.findAllByRole("link", { name: /WEB-41/ });
  const first = chip!.closest("p")!;
  await waitFor(() => expect(first.textContent).toBe("Ask @Mei Kurniawan, @Dina Putri and @Someone about WEB-41 Onboarding empty state, Working on and No access"));
  // Somebody without access is not marked: nobody told them.
  expect([...first.querySelectorAll(".bg-muted")].map((one) => one.textContent)).toEqual(["@Mei Kurniawan", "WEB-41 Onboarding empty state, Working on", "No access"]);
  await waitFor(() => expect(card!.textContent).toBe("WEB-41Onboarding empty stateMKMei KurniawanWorking on"));
  expect(screen.getByText("This work item is in a project that you can’t see.")).toBeTruthy();
  expect(screen.getByText("Rule of thumb")).toBeTruthy();
  expect(screen.getByRole<HTMLImageElement>("img", { name: "empty.png" }).src).toContain(`${base}/page-files/${file}`);
  // The names are asked for with the IDs of the text, which says nothing else about them.
  expect(server.asked(`GET ${base}/documents/page/p1/references`)[0]).toContain(hidden);
  await userEvent.click(card!);
  await waitFor(() => expect(app.path()).toBe("/acme/work-items/WEB-41"));
});

test("names that could not be loaded are not called missing, and come later", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"], shouldAdvanceTime: true });
  const blocks = [line(mention(mei), words(" about "), link(hidden), words(" and "), link(seen))];
  const { server } = start(blocks);
  const operation = `GET ${base}/documents/page/p1/references`;
  const fail = () => server.on(operation, () => problem(500, "internal_error"));
  fail();
  await arrive(blocks);
  await waitFor(() => expect(server.asked(operation).length).toBeGreaterThan(0));
  const editor = await text();
  expect(editor.textContent).toContain("@… about … and …");
  server.off(operation);
  act(() => void vi.advanceTimersByTime(10_000));
  await waitFor(() => expect(editor.textContent).toContain("@Mei Kurniawan about No access and WEB-41 Onboarding empty state"));

  // Another person in the text asks for all of them again. One failure forgets nobody.
  fail();
  const asked = server.asked(operation).length;
  await toEnd();
  await type("@emil");
  await userEvent.click(await screen.findByRole("option", { name: /Emil Kurnia/ }));
  await waitFor(() => expect(server.asked(operation).length).toBeGreaterThan(asked));
  expect(editor.textContent).toContain("@Mei Kurniawan about No access and WEB-41 Onboarding empty state");
  expect(editor.textContent).not.toContain("@Someone");
  server.off(operation);
  act(() => void vi.advanceTimersByTime(10_000));
  await waitFor(() => expect(editor.textContent).toContain("@Emil Kurnia"));
});

/** Lets an image fail once for each of these pauses, after which it has to be asked for again. */
const failThrough = (pauses: number[]) => {
  for (const pause of pauses) {
    fireEvent.error(screen.getByRole("img", { name: "empty.png" }));
    act(() => void vi.advanceTimersByTime(pause - 1));
    expect(screen.queryByRole("img", { name: "empty.png" })).toBeNull();
    act(() => void vi.advanceTimersByTime(1));
  }
};

test("an image that was copied here is asked for again until the server lets people see it", async () => {
  start([content.at(-1)!]);
  await screen.findByRole("img", { name: "empty.png" });
  vi.useFakeTimers();
  failThrough([1000, 2000]);
  fireEvent.load(screen.getByRole("img", { name: "empty.png" }));
  act(() => void vi.advanceTimersByTime(60_000));
  expect(screen.getByRole<HTMLImageElement>("img", { name: "empty.png" }).src).toContain(`${base}/page-files/${file}`);
});

test("an image that cannot be loaded says so after 15 seconds", async () => {
  start([content.at(-1)!]);
  await screen.findByRole("img", { name: "empty.png" });
  vi.useFakeTimers();
  failThrough([1000, 2000, 4000, 8000]);
  expect(screen.queryByText(/can’t be shown/)).toBeNull();
  fireEvent.error(screen.getByRole("img", { name: "empty.png" }));
  expect(screen.getByText("The image “empty.png” can’t be shown.")).toBeTruthy();
  expect(vi.getTimerCount()).toBe(0);
});

test("nobody asks for an image that is gone", () => {
  vi.useFakeTimers();
  const { unmount } = render(<EmbedView embed={{ type: "image", file, name: "empty.png" }} />);
  fireEvent.error(screen.getByRole("img", { name: "empty.png" }));
  expect(vi.getTimerCount()).toBe(1);
  unmount();
  expect(vi.getTimerCount()).toBe(0);
});

test("@ finds a person of the project, and links them with the keyboard alone", async () => {
  start();
  await arrive(["Ask"]);
  await toEnd();
  const editor = await type("Ask @ku");
  const menu = await screen.findByRole("listbox", { name: "People and work items" });
  await waitFor(() => expect(within(menu).getAllByRole("option")).toHaveLength(2));
  expect(within(menu).getAllByRole("option").map((option) => option.textContent)).toEqual(["MKMei Kurniawan", "EKEmil Kurnia"]);
  await type("rniawan");
  await waitFor(() => expect(within(menu).getAllByRole("option")).toHaveLength(1));
  expect(editor.getAttribute("aria-activedescendant")).toBe(within(menu).getByRole("option").id);
  fireEvent.keyDown(editor, { key: "Enter" });
  await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
  await waitFor(() => expect(editor.textContent).toContain("Ask @Mei Kurniawan"));
  await type("today");
  expect(shared()).toMatch(new RegExp(`Ask <mention (id="[0-9a-f-]{36}" user="${mei}"|user="${mei}" id="[0-9a-f-]{36}")></mention> today`));
  expect(shared()).not.toContain("Kurniawan"); // only the ID is stored
});

test("@ finds a work item, which stands as a card in a line of its own", async () => {
  start();
  await arrive();
  await toEnd();
  const editor = await type("@onboard");
  const option = await screen.findByRole("option", { name: "WEB-41 Onboarding empty state" });
  await userEvent.click(option);
  await waitFor(() => expect(shared()).toContain(`<workitem item="${seen}"></workitem>`));
  await waitFor(() => expect(within(editor).getByRole("link").textContent).toContain("Mei Kurniawan"));
  await type(" is next");
  await waitFor(() => expect(within(editor).getByRole("link").textContent).toBe("WEB-41 Onboarding empty state, Working on"));
});

test("@ in the middle of a word is only a letter", async () => {
  start();
  await arrive();
  await toEnd();
  await type("mei@company");
  expect(screen.queryByRole("listbox")).toBeNull();
  expect((await text()).textContent).toContain("mei@company");
});

test("the pasted address of a work item becomes a link that knows its title", async () => {
  start();
  await arrive();
  await toEnd();
  const editor = await type("See ");
  const paste = (address: string) => pasteText(editor, address);
  paste(`${window.location.origin}/acme/work-items/WEB-41`);
  await waitFor(() => expect(within(editor).getByRole("link").textContent).toBe("WEB-41 Onboarding empty state, Working on"));
  // One that the person cannot see stays an address.
  paste(`${window.location.origin}/acme/work-items/HR-1`);
  await waitFor(() => expect(shared()).toContain("/acme/work-items/HR-1"));
  expect(shared().match(/<workitem/g)).toHaveLength(1);
});

/** Pastes an address after "See ", and answers when it is called. */
const pasteSlowly = async () => {
  const { server } = start();
  let answer: (() => void) | undefined;
  const found = new Promise<void>((resolve) => (answer = resolve));
  server.on(`GET ${base}/work-items/WEB-41/details`, async () => {
    await found;
    return { body: { work_item: { id: seen } } };
  });
  await arrive(["Above"]);
  await toEnd();
  const editor = await type("See ");
  pasteText(editor, `${window.location.origin}/acme/work-items/WEB-41`);
  return { editor, answer: () => act(async () => answer!()) };
};
const item = `<workitem item="${seen}"></workitem>`;
const viewOf = (editor: HTMLElement) => (editor as unknown as { editor: { view: EditorView } }).editor.view;

test("a pasted address goes where it was pasted, also when somebody goes on writing", async () => {
  const { editor, answer } = await pasteSlowly();
  await type("for more");
  fireEvent.keyDown(editor, { key: "Enter" });
  await type("Another line");
  // Somebody else writes at the beginning of the same line.
  const { document: mine } = texts.at(-1)!;
  const other = new Y.Doc();
  Y.applyUpdate(other, Y.encodeStateAsUpdate(mine));
  const theirs = [...other.getXmlFragment("blocks").createTreeWalker((node) => node instanceof Y.XmlText)].find((node) => String(node).startsWith("See")) as Y.XmlText;
  theirs.insert(0, "Hint: ");
  act(() => Y.applyUpdate(mine, Y.encodeStateAsUpdate(other)));
  // What is selected when the answer comes stays, too.
  act(() => {
    const { state, dispatch } = viewOf(editor);
    dispatch.call(viewOf(editor), state.tr.setSelection(TextSelection.create(state.doc, state.selection.from - 4, state.selection.from)));
  });
  await answer();
  await waitFor(() => expect(shared()).toContain(`Hint: See ${item} for more`));
  expect(shared()).toContain("Another line");
  const { doc, selection } = viewOf(editor).state;
  expect(doc.textBetween(selection.from, selection.to)).toBe("line");
});

test("a pasted address whose place is gone changes nothing", async () => {
  const { editor, answer } = await pasteSlowly();
  await type("later");
  act(() => {
    const view = viewOf(editor);
    const { $from } = view.state.selection;
    view.dispatch(view.state.tr.insertText("Something else", $from.start(), $from.end()));
  });
  await answer();
  await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
  expect(shared()).toContain("Something else");
  expect(shared()).not.toContain("<workitem");
});

// E18: the demo takes no files.
test("a demo offers no images, and ignores them", async () => {
  const uploads = fakeUploads();
  const { server } = start([], (one) => one.on("GET /api/v1/instance", () => ({ body: { version: "0.1.0", edition: "core", features: ["demo"], setup_required: false, max_file_bytes: 50 << 20 } })));
  server.on("GET /api/v1/demo", () => ({ body: { expires_at: new Date(Date.now() + 3_600_000).toISOString() } }));
  await arrive();
  await press("Type / for blocks, @ to mention");
  await screen.findByRole("listbox", { name: "Blocks" });
  expect(screen.getByRole("option", { name: "Callout" })).toBeTruthy();
  expect(screen.queryByRole("option", { name: "Image" })).toBeNull();
  expect(screen.queryByLabelText("Images")).toBeNull();
  const files = [fileOf("one.png", 1000, "image/png")];
  fireEvent.paste(await text(), { clipboardData: transferOf(files) });
  fireEvent.drop(await text(), { dataTransfer: transferOf(files) });
  await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
  expect(uploads).toHaveLength(0);
  expect(screen.queryByText("one.png")).toBeNull();
});

// E10-REQ-09
test("pasted images are sent one after the other, and stand in the text in their order", async () => {
  const uploads = fakeUploads();
  start();
  await arrive(["First"]);
  await toEnd();
  const editor = await text();
  await waitFor(() => expect(screen.getByRole("button", { name: "Favorite" })).toBeTruthy());
  fireEvent.paste(editor, { clipboardData: transferOf([fileOf("one.png", 1000, "image/png"), fileOf("two.png", 1000, "image/png")]) });
  await waitFor(() => expect(uploads).toHaveLength(1));
  expect(uploads[0]!.url.pathname + uploads[0]!.url.search).toBe(`${base}/pages/p1/files?name=one.png`);
  act(() => uploads[0]!.reach(600));
  expect(await screen.findByText("Uploading, 60%")).toBeTruthy();
  expect(screen.getByText("Waiting")).toBeTruthy();
  // It is on its way in this browser only.
  expect(shared()).not.toContain("one.png");
  act(() => uploads[0]!.answer({ body: { id: file, name: "one.png", size: 1000 } }));
  await waitFor(() => expect(uploads).toHaveLength(2));
  await within(editor).findByRole("img", { name: "one.png" });
  act(() => uploads[1]!.answer({ body: { id: id(7), name: "two.png", size: 1000 } }));
  await within(editor).findByRole("img", { name: "two.png" });
  expect(within(editor).getAllByRole("img").map((image) => image.getAttribute("alt"))).toEqual(["one.png", "two.png"]);
  expect(screen.queryByRole("progressbar")).toBeNull();
  expect(shared()).toContain(`file="${file}"`);
  expect(shared()).not.toContain("http");
});

test("a file that cannot be an image of the page says why", async () => {
  const uploads = fakeUploads();
  start();
  await arrive();
  await toEnd();
  const editor = await text();
  const drop = (...files: File[]) => fireEvent.drop(editor, { dataTransfer: transferOf(files) });
  drop(fileOf("notes.pdf", 1000, "application/pdf"), fileOf("huge.png", 60 << 20, "image/png"));
  await screen.findByText("This file is no image. Choose a PNG, JPEG, GIF or WebP image.");
  await screen.findByText("This file is larger than 50 MB.");
  expect(uploads).toHaveLength(0);
  for (const button of screen.getAllByRole("button", { name: "Remove" })) await userEvent.click(button);
  expect(within(editor).queryByRole("alert")).toBeNull();

  drop(fileOf("photo.png", 1000, "image/png"));
  await waitFor(() => expect(uploads).toHaveLength(1));
  act(() => uploads[0]!.lose());
  await screen.findByText("The connection was lost.");
  await press("Try again");
  await waitFor(() => expect(uploads).toHaveLength(2));
  act(() => uploads[1]!.answer(problem(422, "validation_failed", "This file is no image.")));
  await screen.findByText("This file is no image.");
  expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
  expect(within(editor).queryByRole("img")).toBeNull();
});
