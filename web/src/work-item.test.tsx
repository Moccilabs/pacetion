import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";
import type { Activity } from "./api/client";
import { emptyDraft, mention, moved, partsOf, searchAt, toBody, toDraft } from "./screens/work-item/mentions";
import { heading, open, press } from "./test/open";
import { label, project } from "./test/projects";
import { acme, fakeServer, member, problem, rafi } from "./test/server";
import { streams } from "./test/stream";
import { comment, type Page, paragraph } from "./test/work-item-page";
import { workItem } from "./test/work-items";

const maya = { id: "11111111-1111-4111-8111-111111111111", name: "Maya Sari", email: "maya@company.com" };
const mayas = { user_id: maya.id, name: maya.name };
const me = { user_id: rafi.id, name: rafi.name };
const base = "/api/v1/workspaces/acme";
const description = `${base}/documents/work_item/item-WEB-1`;

const items = () => [
  workItem("WEB-1", "Fix the header", { due_date: "2026-01-02", priority: "high", status_id: "working-on", assignee: mayas, label_ids: ["label-Bug"], estimate: 5, created_by: me }),
  workItem("WEB-2", "Write the docs", { parent_id: "item-WEB-1", assignee: mayas }),
  workItem("WEB-3", "Ship it", { parent_id: "item-WEB-1", status_id: "completed" }),
  workItem("WEB-4", "Tell everyone"),
];
const start = async (page: Page = {}, initial: Parameters<typeof fakeServer>[0] = {}, path = "/acme/work-items/WEB-1") => {
  const server = fakeServer({
    user: { ...rafi, timezone: "UTC" },
    workspaces: [acme],
    members: [member(rafi, "owner"), member(maya, "member")],
    projects: [project("WEB", "Website"), project("API", "Backend")],
    labels: [label("type", "Bug")],
    workItems: [...items(), workItem("API-1", "Answer faster")],
    pages: { "item-WEB-1": page },
    ...initial,
  });
  const app = open(path);
  if (path.includes("/work-items/")) await heading("Fix the header");
  return { server, app };
};
const text = (value: string): Page => ({ description: { version: 1, schema_version: 3, content: [paragraph(value)] } });
const properties = () => within(screen.getByRole("complementary", { name: "Properties" }));
/** An answer that comes when the test says so. */
function later<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => (resolve = done));
  return { promise, resolve };
}
/** Chooses something in a menu. */
const fromMenu = async (menu: string, item: string) => {
  await press(menu);
  await press(item);
};
/** Opens a popover and returns what is in it. */
const openPopover = async (name: string | RegExp) => {
  const trigger = screen.getByRole("button", { name });
  await userEvent.click(trigger);
  return within(document.getElementById(trigger.getAttribute("popovertarget")!)!);
};
const edit = async () => {
  await userEvent.click(await screen.findByRole("button", { name: "Edit description" }));
  return screen.findByRole("textbox", { name: "Description" });
};
/** Turns the paragraph into a heading: a change that needs no typing, which jsdom cannot do here. */
const change = async () => userEvent.click((await openPopover("Style: Text")).getByRole("button", { name: "Heading 2" }));
const block = (id: string, type: string, content: unknown[], props = {}, children: unknown[] = []) => ({ id, type, props, content, children });
const words = (value: string, styles = {}) => ({ type: "text", text: value, styles });
const titleField = async () => {
  await press("Fix the header");
  return screen.getByRole("textbox", { name: "Title" });
};
const commentField = () => screen.getByRole("textbox", { name: "Comment" }) as HTMLTextAreaElement;
const talk = (): Page => ({
  activity: [comment("c1", mayas, "Look at https://pacetion.example/a.", { can_edit: false }), comment("c2", me, `<b>Yes</b> <@${maya.id}>`, { mentions: [mayas], edited_at: "2026-12-25T01:30:00Z" })],
});
const lines = () => within(screen.getByRole("list", { name: "Activity" })).getAllByRole("listitem").map((line) => line.textContent);

describe("the page", () => {
  // E02-REQ-26
  test("shows a work item by its code, also by a former one", async () => {
    const { server, app } = await start(text("Every page has one."));
    expect(document.title).toBe("WEB-1 Fix the header · Pacetion");
    await screen.findByText("Every page has one.");
    expect(screen.getByText("High priority")).toBeTruthy();
    for (const name of ["Status: Working on", "Priority: High", "Assignee: Maya Sari", "Labels: Bug", "Due date: 2 Jan 2026", "Estimate: 5 points"]) expect(await properties().findByRole("button", { name })).toBeTruthy();
    expect(properties().getByText("25 Dec 2026")).toBeTruthy();
    expect(app.path()).toBe("/acme/work-items/WEB-1");
    // Nobody came from a list.
    expect(screen.queryByText(/ of 4/)).toBeNull();
    expect(server.calls.some(({ operation }) => operation.endsWith("/neighbors"))).toBe(false);
  });

  // E02-REQ-26
  test("leads from a former code to the present one", async () => {
    const { app } = await start({}, { projects: [project("WEB", "Website", { former: ["OLD"] })] }, "/acme/work-items/OLD-1");
    expect(app.path()).toBe("/acme/work-items/WEB-1");
  });

  // E02-REQ-26
  test("does not exist for a work item that is not there", async () => {
    await start({}, {}, "/acme/projects");
    open("/acme/work-items/WEB-99");
    await heading("This page wandered off");
  });

  // E02-REQ-26
  test("knows the work items before and after it in the list that led to it", async () => {
    const { server, app } = await start({}, {}, "/acme/projects/WEB/work-items?priority=high,none&group=priority");
    await userEvent.click(await screen.findByRole("link", { name: "Write the docs" }));
    await heading("Write the docs");
    await screen.findByText("2 of 4");
    expect(server.asked(`GET ${base}/work-items/item-WEB-2/neighbors`)).toEqual(["?priority=high,none&group_by=priority&sort=due_date"]);
    await userEvent.click(screen.getByRole("link", { name: "Next: WEB-3" }));
    await heading("Ship it");
    await screen.findByText("3 of 4");
    // The focus stays on the button, for going on.
    await waitFor(() => expect(document.activeElement?.textContent).toBe("Next: WEB-4"));
    await userEvent.click(screen.getByRole("link", { name: "Work items" }));
    await heading("Work items");
    expect(app.search()).toBe("?group=priority&priority=high%2Cnone");
  });

  // E02-REQ-26
  test("of an archived work item only shows it, and offers to restore it", async () => {
    const { server } = await start(text("Old plans"), { workItems: items().map((item) => ({ ...item, archived: item.id === "item-WEB-1" })) });
    await screen.findByText("This work item is archived");
    await screen.findByText("Old plans");
    expect(screen.queryByRole("button", { name: /Edit|Status|Add sub-task|Comment$|Link a work item/ })).toBeNull();
    await press("Restore");
    await screen.findByRole("button", { name: "Edit description" });
    expect(server.sent(`POST ${base}/work-items/restore`)).toEqual([{ ids: ["item-WEB-1"] }]);
    expect(screen.queryByText("This work item is archived")).toBeNull();
  });

  test("offers no restoring to those who may not", async () => {
    await start({}, { workItems: items().map((item) => ({ ...item, archived: true, can_archive: false })) });
    await screen.findByText(/an admin can restore it/);
    expect(screen.queryByRole("button", { name: "Restore" })).toBeNull();
  });
});

describe("the fields", () => {
  test("change where they stand", async () => {
    const { server } = await start();
    const patch = `PATCH ${base}/work-items/item-WEB-1`;
    await userEvent.click((await openPopover("Priority: High")).getByRole("button", { name: "Low" }));
    await screen.findByRole("button", { name: "Priority: Low" });
    const estimate = await openPopover("Estimate: 5 points");
    const input = estimate.getByRole("textbox", { name: "Estimate in points" });
    await userEvent.clear(input);
    await userEvent.type(input, "101{Enter}");
    expect(estimate.getByRole("alert").textContent).toBe("Use a whole number from 0 to 100.");
    await userEvent.clear(input);
    await userEvent.type(input, "1{Enter}");
    await screen.findByRole("button", { name: "Estimate: 1 point" });
    await userEvent.click((await openPopover("Estimate: 1 point")).getByRole("button", { name: "Remove" }));
    await screen.findByRole("button", { name: "Estimate: none" });
    await waitFor(() =>
      expect(server.sent(patch)).toEqual([
        { version: 1, priority: "low" },
        { version: 2, estimate: 1 },
        { version: 3, estimate: null },
      ]),
    );
  });

  test("the title is saved with Enter, and left as it was with Escape", async () => {
    const { server } = await start();
    const patch = `PATCH ${base}/work-items/item-WEB-1`;
    await userEvent.type(await titleField(), " now{Escape}");
    await heading("Fix the header");
    expect(server.sent(patch)).toEqual([]);
    await userEvent.type(await titleField(), " now{Enter}");
    await heading("Fix the header now");
    expect(server.sent(patch)).toEqual([{ version: 1, title: "Fix the header now" }]);
  });

  test("a title that is refused comes back into its field", async () => {
    const { server } = await start();
    Object.assign(server.state.workItems[0]!, { title: "Their title", version: 2 });
    server.on(`PATCH ${base}/work-items/item-WEB-1`, () => problem(409, "version_conflict", "Changed.", { current: server.state.workItems[0] }));
    await press("Fix the header");
    await userEvent.type(screen.getByRole("textbox", { name: "Title" }), " now{Enter}");
    await screen.findByText("WEB-1 was changed by someone else");
    expect((screen.getByRole("textbox", { name: "Title" }) as HTMLTextAreaElement).value).toBe("Fix the header now");
    await userEvent.keyboard("{Escape}");
    await heading("Their title");
  });

  test("another parent can be chosen, and removed", async () => {
    const { server } = await start();
    const patch = `PATCH ${base}/work-items/item-WEB-1`;
    await fromMenu("Actions for WEB-1", "Set parent");
    const dialog = within(screen.getByRole("dialog", { name: "Choose a parent" }));
    await userEvent.type(dialog.getByRole("searchbox", { name: "Find a work item" }), "e");
    await userEvent.click(await dialog.findByRole("button", { name: /WEB-4/ }));
    await screen.findByRole("link", { name: "Sub-task of WEB-4 Tell everyone" });
    expect(server.asked(`GET ${base}/work-items/search`)).toEqual(["?search=e&limit=10&project=project-WEB"]);
    await fromMenu("Actions for WEB-1", "Remove from parent");
    await waitFor(() => expect(screen.queryByRole("link", { name: /Sub-task of/ })).toBeNull());
    expect(server.sent(patch)).toEqual([
      { version: 1, parent_id: "item-WEB-4" },
      { version: 2, parent_id: null },
    ]);
  });
});

describe("the description", () => {
  // E02-REQ-27
  test("shows blocks, and what looks like HTML as text", async () => {
    await start({
      description: {
        version: 1,
        schema_version: 3,
        content: [
          block("a", "heading", [words("Plan")], { level: 1 }),
          paragraph("<img src=x onerror=alert(1)>", "b"),
          block("c", "bulletListItem", [words("first")]),
          block("d", "bulletListItem", [words("second", { bold: true })], {}, [block("e", "bulletListItem", [words("below")])]),
          block("f", "numberedListItem", [words("third")], { start: 3 }),
          block("g", "checkListItem", [words("fourth")], { checked: true }),
          block("h", "codeBlock", [words("a <b>")], { language: "" }),
          block("i", "paragraph", [
            { type: "link", href: "https://good.example", content: [words("good")] },
            { type: "link", href: "javascript:alert(1)", content: [words("bad")] },
          ]),
          block("j", "video", [words("later")]),
        ],
      },
    });
    await heading("Plan");
    expect(screen.getByText("<img src=x onerror=alert(1)>")).toBeTruthy();
    expect(screen.getByText("first").closest("ul")!.children).toHaveLength(2);
    expect(screen.getByText("below").closest("ul")!.closest("li")!.textContent).toBe("secondbelow");
    expect(screen.getByText("third").closest("ol")!.start).toBe(3);
    expect((screen.getByRole("checkbox", { name: "fourth" }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByText("a <b>").tagName).toBe("CODE");
    expect(screen.getByRole("link", { name: "good" }).getAttribute("rel")).toContain("noopener");
    expect(screen.queryByRole("link", { name: "bad" })).toBeNull();
    expect(screen.getByText("bad")).toBeTruthy();
    expect(screen.queryByText("later")).toBeNull();
  });

  // E02-REQ-27
  test("is saved with its version, and an unchanged one is not", async () => {
    const { server } = await start(text("Every page has one."));
    await edit();
    await press("Save");
    await waitFor(() => expect(screen.queryByRole("textbox", { name: "Description" })).toBeNull());
    expect(server.sent(`PUT ${description}`)).toEqual([]);
    // Back where it was opened.
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "Edit description" })));
    await edit();
    await change();
    await userEvent.keyboard("{Control>}{Enter}{/Control}");
    await heading("Every page has one.");
    expect(server.sent(`PUT ${description}`)).toMatchObject([{ version: 1, schema_version: 3, content: [{ type: "heading", props: { level: 2 }, content: [{ text: "Every page has one." }] }] }]);
  });

  test("starts empty, and the Escape key leads out of the text", async () => {
    await start();
    await userEvent.click(await screen.findByRole("button", { name: "Add a description…" }));
    const field = await screen.findByRole("textbox", { name: "Description" });
    act(() => field.focus());
    await userEvent.keyboard("{Escape}");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Style: Text" }));
    await press("Cancel");
    await screen.findByRole("button", { name: "Add a description…" });
  });

  // E02-REQ-28
  test("that someone else saved meanwhile is not overwritten, and no text gets lost", async () => {
    const { server } = await start(text("Mine"));
    const clipboard = vi.fn<(text: string) => Promise<void>>(async () => {});
    vi.stubGlobal("navigator", Object.assign(Object.create(navigator) as Navigator, { clipboard: { writeText: clipboard } }));
    const field = await edit();
    await change();
    server.state.pages["item-WEB-1"]!.description = { version: 2, schema_version: 3, content: [paragraph("Theirs")], updated_by: mayas };
    await press("Save");
    await screen.findByText("Maya Sari changed this description while you were editing");
    expect(field.textContent).toContain("Mine");
    expect((screen.getByRole("button", { name: "Save" }) as HTMLButtonElement).disabled).toBe(true);
    await press("Copy my text");
    await waitFor(() => expect(clipboard).toHaveBeenCalledWith("## Mine"));
    await press("Load latest");
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Description" }).textContent).toContain("Theirs"));
    expect(screen.queryByText(/while you were editing/)).toBeNull();
    await change();
    await press("Save");
    await heading("Theirs");
    expect(server.sent(`PUT ${description}`)).toMatchObject([{ version: 1 }, { version: 2 }]);
  });

  // INV-5
  test("cannot be changed while it is being saved, and goes on when that fails", async () => {
    const { server } = await start(text("Mine"));
    const answer = later<ReturnType<typeof problem>>();
    server.on(`PUT ${description}`, () => answer.promise);
    const field = await edit();
    await change();
    await press("Save");
    expect(field.getAttribute("contenteditable")).toBe("false");
    for (const name of ["Style: Heading 2", "Bold", "Link"]) expect(screen.getByRole("button", { name }).matches(":disabled")).toBe(true);
    expect((screen.getByRole("button", { name: "Cancel" }) as HTMLButtonElement).disabled).toBe(true);
    await waitFor(() => expect(server.sent(`PUT ${description}`)).toHaveLength(1));
    answer.resolve(problem(500, "internal", "Something broke."));
    await screen.findByText("Couldn't save the description");
    expect(field.getAttribute("contenteditable")).toBe("true");
    expect(document.activeElement).toBe(field);
    expect(field.textContent).toContain("Mine");
    expect(screen.getByRole("button", { name: "Bold" }).matches(":disabled")).toBe(false);
  });

  // E02-REQ-28
  test("after a conflict, Cancel shows what is stored, and the next edit starts there", async () => {
    const { server } = await start(text("Mine"));
    await edit();
    await change();
    server.state.pages["item-WEB-1"]!.description = { version: 2, schema_version: 3, content: [paragraph("Theirs")], updated_by: mayas };
    await press("Save");
    await screen.findByText("Maya Sari changed this description while you were editing");
    await press("Cancel");
    await userEvent.click(await screen.findByRole("button", { name: "Discard" }));
    await screen.findByText("Theirs");
    await edit();
    await change();
    await press("Save");
    await heading("Theirs");
    expect(server.sent(`PUT ${description}`)).toMatchObject([{ version: 1 }, { version: 2 }]);
  });

  test("a signal leaves the text in the editor alone, and says what happened", async () => {
    const { server } = await start(text("Mine"));
    await waitFor(() => expect(streams).toHaveLength(1));
    const field = await edit();
    server.state.pages["item-WEB-1"]!.description = { version: 2, schema_version: 3, content: [paragraph("Theirs")] };
    streams[0]!.signal("document.updated");
    await screen.findByText("Someone changed this description while you were editing");
    expect(screen.getByRole("textbox", { name: "Description" })).toBe(field);
    expect(field.textContent).toContain("Mine");
    expect(server.sent(`PUT ${description}`)).toEqual([]);
  });

  // E02-REQ-27
  test("asks to reload a page that is too old for the server", async () => {
    const { server } = await start(text("Mine"));
    server.on(`PUT ${description}`, () => problem(409, "editor_outdated", "Reload."));
    await edit();
    await change();
    await press("Save");
    await screen.findByText("This page is out of date");
    expect(screen.getByRole("button", { name: "Reload page" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Copy my text" })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "Description" }).textContent).toContain("Mine");
  });

  test("of a newer version is only shown", async () => {
    await start({ description: { version: 1, schema_version: 4, content: [paragraph("From tomorrow")] } });
    await screen.findByText("From tomorrow");
    expect(screen.getByRole("button", { name: "Reload page" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Edit description" })).toBeNull();
  });

  test("asks before unsaved text goes away", async () => {
    const { app } = await start(text("Mine"));
    await edit();
    await change();
    await userEvent.click(screen.getByRole("link", { name: "Work items" }));
    await screen.findByRole("dialog", { name: "Leave this page?" });
    await press("Keep editing");
    expect(app.path()).toBe("/acme/work-items/WEB-1");
    expect(screen.getByRole("textbox", { name: "Description" }).textContent).toContain("Mine");
    await press("Cancel");
    await userEvent.click(await screen.findByRole("button", { name: "Discard" }));
    await screen.findByRole("button", { name: "Edit description" });
    await userEvent.click(screen.getByRole("link", { name: "Work items" }));
    await waitFor(() => expect(app.path()).toBe("/acme/projects/WEB/work-items"));
  });
});

describe("sub-tasks and links", () => {
  // E02-REQ-29
  test("sub-tasks are counted, completed and added", async () => {
    const { server } = await start();
    const list = within(await screen.findByRole("list", { name: "Sub-tasks" }));
    expect(list.getAllByRole("link").map((link) => link.textContent)).toEqual(["Write the docs", "Ship it"]);
    expect(screen.getByRole("heading", { name: "Sub-tasks" }).nextElementSibling!.textContent).toBe("1 / 2 done");
    await userEvent.click(list.getByRole("checkbox", { name: "WEB-2 is done" }));
    await screen.findByText("2 / 2");
    expect(server.sent(`PATCH ${base}/work-items/item-WEB-2`)).toEqual([{ version: 1, status_id: "completed" }]);
    await press("Add sub-task");
    await userEvent.type(screen.getByRole("textbox", { name: "Title of the sub-task" }), "Check it{Enter}");
    await list.findByRole("link", { name: "Check it" });
    await screen.findByText("2 / 3");
    expect(server.sent(`POST ${base}/projects/project-WEB/work-items`)).toEqual([{ title: "Check it", priority: "none", parent_id: "item-WEB-1" }]);
    // For the next one.
    expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "Title of the sub-task" }));
    await userEvent.keyboard("{Escape}");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Add sub-task" }));
  });

  test("a title that is being typed stays readable when someone archives the work item", async () => {
    const { server, app } = await start({}, { workItems: items().filter(({ parent_id: parent }) => !parent) });
    await waitFor(() => expect(streams).toHaveLength(1));
    await press("Add sub-task");
    await userEvent.type(screen.getByRole("textbox", { name: "Title of the sub-task" }), "Half a ti");
    server.state.workItems[0]!.archived = true;
    streams[0]!.signal("work_item.archived");
    await screen.findByText(/so nothing can be added to it/);
    const field = screen.getByRole("textbox", { name: "Title of the sub-task" }) as HTMLInputElement;
    expect(field.value).toBe("Half a ti");
    expect((screen.getByRole("button", { name: "Add" }) as HTMLButtonElement).disabled).toBe(true);
    await userEvent.type(field, "{Enter}");
    expect(server.sent(`POST ${base}/projects/project-WEB/work-items`)).toEqual([]);
    // Without the text there is nothing to ask about.
    await press("Close");
    expect(screen.queryByRole("heading", { name: "Sub-tasks" })).toBeNull();
    await userEvent.click(screen.getByRole("link", { name: "Work items" }));
    await waitFor(() => expect(app.path()).toBe("/acme/projects/WEB/work-items"));
  });

  // E02-REQ-30
  test("work items of every project can be linked, and links removed", async () => {
    const { server } = await start({ links: ["item-WEB-4"] });
    await properties().findByRole("link", { name: /WEB-4.*Tell everyone/ });
    const panel = await openPopover("Link a work item");
    await userEvent.type(panel.getByRole("searchbox"), "e");
    await userEvent.click(await panel.findByRole("button", { name: /API-1/ }));
    await properties().findByRole("link", { name: /API-1.*Answer faster/ });
    expect(server.sent(`POST ${base}/work-items/item-WEB-1/links`)).toEqual([{ item: "item-API-1" }]);
    await press("Remove the link to WEB-4");
    await waitFor(() => expect(properties().queryByRole("link", { name: /WEB-4/ })).toBeNull());
  });

  test("a link that is refused says why", async () => {
    const { server } = await start();
    server.on(`POST ${base}/work-items/item-WEB-1/links`, () => problem(404, "not_found", "Not found."));
    const panel = await openPopover("Link a work item");
    await userEvent.type(panel.getByRole("searchbox"), "API");
    await userEvent.click(await panel.findByRole("button", { name: /API-1/ }));
    await screen.findByText("Couldn't link API-1");
  });
});

const mine = (): Page => ({ activity: [comment("c1", me, "First"), comment("c2", me, "Second")] });
const bubble = (n: number) => within(screen.getAllByRole("article")[n]!);
/** Begins to edit the first comment. */
const editFirst = async () => {
  await userEvent.click(bubble(0).getByRole("button", { name: /^Actions/ }));
  await userEvent.click(bubble(0).getByRole("button", { name: "Edit" }));
  await userEvent.type(screen.getByRole("textbox", { name: "Edit comment" }), "!");
};
const editField = () => screen.getByRole("textbox", { name: "Edit comment" }) as HTMLTextAreaElement;

describe("comments", () => {
  // E02-REQ-31, E02-REQ-32
  test("mention people who see the project", async () => {
    const { server } = await start();
    await userEvent.type(commentField(), "Can you look, @may");
    await screen.findByRole("option", { name: "Maya Sari" });
    await userEvent.keyboard("{Enter}today?");
    expect(commentField().value).toBe("Can you look, @Maya Sari today?");
    expect(screen.queryByRole("listbox")).toBeNull();
    await userEvent.keyboard("{Control>}{Enter}{/Control}");
    await waitFor(() => expect(lines()).toHaveLength(1));
    expect(screen.getByText("@Maya Sari")).toBeTruthy();
    expect(commentField().value).toBe("");
    expect(server.sent(`POST ${base}/work-items/item-WEB-1/comments`)).toEqual([{ body: `Can you look, <@${maya.id}> today?` }]);
  });

  test("the button offers everyone, the arrow keys choose, and Escape closes the list", async () => {
    await start();
    await press("Mention someone");
    expect((await screen.findAllByRole("option")).map((option) => [option.textContent, option.getAttribute("aria-selected")])).toEqual([
      ["RPRafi Pratama", "true"],
      ["MSMaya Sari", "false"],
    ]);
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("listbox")).toBeNull();
    await userEvent.keyboard(" @{ArrowDown}{Tab}");
    expect(commentField().value).toBe("@ @Maya Sari ");
  });

  // E02-REQ-31
  test("show text as text, and offer changes only to those who can make them", async () => {
    const { server } = await start(talk());
    await screen.findByText(/<b>Yes<\/b>/);
    expect(screen.getByRole("link", { name: "https://pacetion.example/a" }).getAttribute("href")).toBe("https://pacetion.example/a");
    expect(screen.getByText(/· edited/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Actions for the comment by Maya Sari" })).toBeNull();
    await fromMenu("Actions for the comment by Rafi Pratama", "Edit");
    const edited = screen.getByRole("textbox", { name: "Edit comment" }) as HTMLTextAreaElement;
    expect(edited.value).toBe("<b>Yes</b> @Maya Sari");
    await userEvent.type(edited, "!");
    await press("Save");
    await waitFor(() => expect(screen.getByRole("article", { name: "Comment by Rafi Pratama" }).textContent).toContain("<b>Yes</b> @Maya Sari!"));
    expect(server.sent(`PATCH ${base}/comments/c2`)).toEqual([{ version: 1, body: `<b>Yes</b> <@${maya.id}>!` }]);
    await fromMenu("Actions for the comment by Rafi Pratama", "Delete");
    const dialog = within(await screen.findByRole("dialog", { name: "Delete this comment?" }));
    await userEvent.click(dialog.getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(lines()).toHaveLength(1));
  });

  test("that are being written stay when others change something, and are not left by accident", async () => {
    const { server, app } = await start(talk());
    await waitFor(() => expect(streams).toHaveLength(1));
    await screen.findByText(/<b>Yes<\/b>/);
    await userEvent.type(commentField(), "Half a sen");
    await fromMenu("Actions for the comment by Rafi Pratama", "Edit");
    await userEvent.type(screen.getByRole("textbox", { name: "Edit comment" }), "!");
    server.state.pages["item-WEB-1"]!.activity!.push(comment("c3", mayas, "Me too"));
    streams[0]!.signal("comment.created");
    await screen.findByText("Me too");
    expect(commentField().value).toBe("Half a sen");
    expect((screen.getByRole("textbox", { name: "Edit comment" }) as HTMLTextAreaElement).value).toBe("<b>Yes</b> @Maya Sari!");
    await userEvent.click(screen.getByRole("link", { name: "Work items" }));
    await screen.findByRole("dialog", { name: "Leave this page?" });
    await press("Leave");
    await waitFor(() => expect(app.path()).toBe("/acme/projects/WEB/work-items"));
  });

  // E02-REQ-32
  test("a person who was chosen stays, also when a longer name begins with theirs", async () => {
    const jon = { id: "22222222-2222-4222-8222-222222222222", name: "Jon", email: "jon@company.com" };
    const jonDoe = { id: "33333333-3333-4333-8333-333333333333", name: "Jon Doe", email: "doe@company.com" };
    await start({}, { members: [member(rafi, "owner"), member(jon, "member"), member(jonDoe, "member")] });
    await userEvent.type(commentField(), "Hi @jon");
    await screen.findAllByRole("option");
    await userEvent.keyboard("{Enter}");
    expect(commentField().value).toBe("Hi @Jon ");
    expect(screen.queryByRole("listbox")).toBeNull();
    await userEvent.keyboard("{Enter}and @jon d");
    await userEvent.click(await screen.findByRole("option", { name: "Jon Doe" }));
    expect(commentField().value).toBe("Hi @Jon \nand @Jon Doe ");
    // Nor does the list of the first one open again after a change before it.
    await userEvent.type(commentField(), "Oh. ", { initialSelectionStart: 0, initialSelectionEnd: 0 });
    act(() => commentField().setSelectionRange(12, 12));
    await userEvent.keyboard("{Enter}");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(commentField().value).toBe("Oh. Hi @Jon \n\nand @Jon Doe ");
  });

  test("are edited one at a time, and saving one closes no other", async () => {
    const { server } = await start(mine());
    await screen.findByText("Second");
    await editFirst();
    expect(bubble(1).queryByRole("button", { name: "Edit", hidden: true })).toBeNull();
    expect(bubble(1).getByRole("button", { name: "Delete", hidden: true })).toBeTruthy();
    // The answer is there, and the list is still loading.
    const answer = later<{ body: unknown }>();
    server.on(`GET ${base}/work-items/item-WEB-1/activity`, () => answer.promise);
    await press("Save");
    await waitFor(() => expect(server.sent(`PATCH ${base}/comments/c1`)).toHaveLength(1));
    await press("Cancel");
    await userEvent.click(bubble(1).getByRole("button", { name: /^Actions/ }));
    await userEvent.click(bubble(1).getByRole("button", { name: "Edit" }));
    await userEvent.type(editField(), "?");
    answer.resolve({ body: { items: mine().activity!.toReversed() } });
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(editField().value).toBe("Second?");
  });

  // E02-REQ-31, INV-5
  test("that changed meanwhile are shown next to the own text, which can be sent again", async () => {
    const { server } = await start(mine());
    await screen.findByText("Second");
    await editFirst();
    server.state.pages["item-WEB-1"]!.activity![0]!.comment = { ...comment("c1", me, "From my phone").comment!, version: 2 };
    await press("Save");
    await screen.findByText("This comment has changed while you were editing it");
    expect(bubble(0).getByText("From my phone")).toBeTruthy();
    expect(editField().value).toBe("First!");
    await press("Save");
    await screen.findByText("First!");
    expect(screen.queryByRole("textbox", { name: "Edit comment" })).toBeNull();
    expect(server.sent(`PATCH ${base}/comments/c1`)).toEqual([
      { version: 1, body: "First!" },
      { version: 2, body: "First!" },
    ]);
  });

  test.each(["a signal", "the answer to Save"])("that are gone end their edit with %s", async (how) => {
    const { server, app } = await start(mine());
    await waitFor(() => expect(streams).toHaveLength(1));
    await screen.findByText("Second");
    await editFirst();
    server.state.pages["item-WEB-1"]!.activity!.shift();
    if (how === "a signal") streams[0]!.signal("comment.deleted");
    else await press("Save");
    await screen.findByText("The comment is gone");
    expect(screen.queryByRole("textbox", { name: "Edit comment" })).toBeNull();
    await userEvent.click(screen.getByRole("link", { name: "Work items" }));
    await waitFor(() => expect(app.path()).toBe("/acme/projects/WEB/work-items"));
  });

  test("an edit stays while its comment is only among the earlier ones", async () => {
    const { server } = await start(mine());
    await waitFor(() => expect(streams).toHaveLength(1));
    await screen.findByText("Second");
    await editFirst();
    server.state.pages["item-WEB-1"]!.activity!.push(...Array.from({ length: 30 }, (_, n) => ({ ...comment(`n${n}`, mayas, `New ${n}`), at: "2026-12-25T02:00:00Z" })));
    streams[0]!.signal("comment.created");
    await screen.findByText("New 29");
    expect(screen.queryByText("First")).toBeNull();
    await press("Show earlier");
    await waitFor(() => expect(editField().value).toBe("First!"));
  });

  test("that are being written stay readable when someone archives the work item", async () => {
    const { server } = await start(mine());
    await waitFor(() => expect(streams).toHaveLength(1));
    await screen.findByText("Second");
    await userEvent.type(commentField(), "Half a sen");
    await editFirst();
    server.state.workItems[0]!.archived = true;
    streams[0]!.signal("work_item.archived");
    await waitFor(() => expect(screen.getAllByText(/so your comment can't be sent/)).toHaveLength(2));
    expect([commentField().value, editField().value]).toEqual(["Half a sen", "First!"]);
    for (const name of ["Comment", "Save"]) expect((screen.getByRole("button", { name }) as HTMLButtonElement).disabled).toBe(true);
    await userEvent.type(commentField(), "{Control>}{Enter}{/Control}");
    await userEvent.type(editField(), "{Control>}{Enter}{/Control}");
    expect(server.calls.filter(({ operation }) => /^(POST|PATCH) .*comments/.test(operation))).toEqual([]);
    await userEvent.clear(commentField());
    expect(screen.queryByRole("textbox", { name: "Comment" })).toBeNull();
  });

  test("a refused comment stays in its field", async () => {
    const { server } = await start();
    server.on(`POST ${base}/work-items/item-WEB-1/comments`, () => problem(422, "validation_failed", "", { errors: [{ location: "body.body", message: "Maya Sari does not see this project" }] }));
    await userEvent.type(commentField(), "Hello");
    await press("Comment");
    await screen.findByText("Maya Sari does not see this project");
    expect(commentField().value).toBe("Hello");
  });
});

const event = (id: string, type: string, fields: Partial<Activity> = {}): Activity => ({ id, type, at: "2026-11-04T10:00:00Z", actor: me, ...fields });

// E02-REQ-33
test("the history says who changed what, and when", async () => {
  const other = { id: "item-WEB-4", code: "WEB-4", title: "Tell everyone" };
  await start({
    activity: [
      event("1", "work_item.created"),
      event("2", "work_item.updated", {
        actor: mayas,
        changes: [
          { field: "status", from: ["Not started"], to: ["Working on"] },
          { field: "assignee", from: [], to: ["Jon"] },
          { field: "priority", from: ["none"], to: ["high"] },
          { field: "labels", from: ["Bug", "Docs"], to: ["Docs", "Web"] },
          { field: "due_date", from: [], to: ["2026-11-12"] },
          { field: "estimate", from: ["1"], to: [] },
          { field: "cycle", from: [], to: ["Sprint 1"] },
          { field: "cycle", from: ["Sprint 1"], to: ["Sprint 2"] },
          { field: "cycle", from: ["Sprint 2"], to: [] },
          { field: "title", from: ["Old"], to: ["New"] },
        ],
      }),
      // E06-REQ-08
      event("2a", "work_item.updated", { cause: "cycle.completed", changes: [{ field: "cycle", from: ["Sprint 2"], to: ["Sprint 3"] }] }),
      event("2b", "work_item.updated", { cause: "cycle.completed", changes: [{ field: "cycle", from: ["Sprint 3"], to: [] }] }),
      event("3", "work_item.linked", { work_item: other }),
      event("4", "document.updated", { at: new Date(Date.now() - 2 * 3_600_000).toISOString() }),
      event("5", "comment.deleted", { actor: undefined }),
      event("6", "weather.changed"),
      comment("c1", mayas, "Hello"),
    ],
  });
  await screen.findByText("Hello");
  await press("History");
  await waitFor(() => expect(screen.queryByText("Hello")).toBeNull());
  await screen.findByRole("list", { name: "Activity" });
  expect(lines()).toEqual([
    "Rafi Pratama created this work item · 4 Nov",
    [
      "Maya Sari changed status from Not started to Working on · 4 Nov",
      "Maya Sari assigned Jon · 4 Nov",
      "Maya Sari changed priority from No priority to High · 4 Nov",
      "Maya Sari added the label Web and removed the label Bug · 4 Nov",
      "Maya Sari set the due date to 12 Nov 2026 · 4 Nov",
      "Maya Sari removed the estimate 1 point · 4 Nov",
      "Maya Sari added this to Sprint 1 · 4 Nov",
      "Maya Sari moved this from Sprint 1 to Sprint 2 · 4 Nov",
      "Maya Sari took this out of Sprint 2 · 4 Nov",
      "Maya Sari changed title from “Old” to “New” · 4 Nov",
    ].join(""),
    "Rafi Pratama completed Sprint 2 and moved this to Sprint 3 · 4 Nov",
    "Rafi Pratama completed Sprint 3 and took this out of it · 4 Nov",
    "Rafi Pratama linked WEB-4 Tell everyone · 4 Nov",
    "Rafi Pratama changed the description · 2h ago",
    "Someone deleted a comment · 4 Nov",
  ]);
  await press("Comments");
  await screen.findByText("Hello");
  expect(lines()).toHaveLength(1);
});

test("earlier activity is loaded when somebody asks for it", async () => {
  await start({ activity: Array.from({ length: 35 }, (_, n) => comment(`c${n}`, mayas, `Comment ${n}`)) });
  await screen.findByText("Comment 34");
  expect(screen.queryByText("Comment 4")).toBeNull();
  await press("Show earlier");
  await screen.findByText("Comment 0");
  expect(lines()).toHaveLength(35);
  expect(screen.queryByRole("button", { name: "Show earlier" })).toBeNull();
});

describe("list and board", () => {
  const counted = { workItems: [workItem("WEB-1", "Fix the header", { sub_task_count: 4, done_sub_task_count: 2, comment_count: 1 }), workItem("WEB-2", "Write the docs")] };

  test("count comments and sub-tasks", async () => {
    await start({}, counted, "/acme/projects/WEB/work-items");
    const row = within((await screen.findByText("WEB-1")).closest("tr")!);
    expect(row.getByText("2 of 4 sub-tasks done")).toBeTruthy();
    expect(row.getByText("1 comment")).toBeTruthy();
    expect(within(screen.getByText("WEB-2").closest("tr")!).queryByText(/comment|sub-task/)).toBeNull();
  });

  test("a card opens its page with a click or the Enter key", async () => {
    const { server } = await start({}, counted, "/acme/projects/WEB/work-items?layout=board");
    const card = await screen.findByRole("button", { name: "Fix the header" });
    expect(within(card.closest("li")!).getByText("2 of 4 sub-tasks done")).toBeTruthy();
    await userEvent.click(card);
    await screen.findByText("1 of 2");
    expect(server.asked(`GET ${base}/work-items/item-WEB-1/neighbors`)).toEqual(["?group_by=status&sort=manual"]);
    await userEvent.click(screen.getByRole("link", { name: "Work items" }));
    act(() => undefined);
    (await screen.findByRole("button", { name: "Write the docs" })).focus();
    await userEvent.keyboard("{Enter}");
    await screen.findByText("2 of 2");
  });
});

describe("mentions", () => {
  test("become IDs in the stored text, and names again", () => {
    const jon = { user_id: "22222222-2222-4222-8222-222222222222", name: "Jon" };
    const jonDoe = { user_id: "33333333-3333-4333-8333-333333333333", name: "Jon Doe" };
    const namesake = { user_id: "44444444-4444-4444-8444-444444444444", name: "Jon" };
    let next = mention({ ...emptyDraft, text: "@" }, jon, 0, 1).draft;
    next = mention({ ...next, text: `${next.text}@` }, jonDoe, next.text.length, next.text.length + 1).draft;
    next = mention({ ...next, text: `${next.text}@` }, namesake, next.text.length, next.text.length + 1).draft;
    expect(next.text).toBe("@Jon @Jon Doe @Jon (2) ");
    const body = toBody({ ...next, text: `${next.text}and @Jonathan` });
    expect(body).toBe(`<@${jon.user_id}> <@${jonDoe.user_id}> <@${namesake.user_id}> and @Jonathan`);
    expect(toBody(toDraft(body, [jon, jonDoe, namesake]))).toBe(body);
    expect(toDraft(body, [jon]).text).toContain(`<@${jonDoe.user_id}>`);
  });

  test("are looked for only after an @ that begins a word", () => {
    expect(searchAt("Hi @ma", 6)).toEqual({ from: 3, search: "ma" });
    expect(searchAt("@", 1)).toEqual({ from: 0, search: "" });
    expect(searchAt("mail@ma", 7)).toBeUndefined();
    expect(searchAt("Hi @ ma", 7)).toBeUndefined();
    expect(searchAt("Hi @ma\nnext", 11)).toBeUndefined();
  });

  test("keep their closed lists while the text around them changes", () => {
    const before = "Hi @Jon and @Maya";
    expect(moved([3, 12], before, `Oh. ${before}`)).toEqual([7, 16]);
    expect(moved([3, 12], before, "Hi @Jon, you and @Maya")).toEqual([3, 17]);
    expect(moved([3, 12], before, "Hi and @Maya")).toEqual([7]);
    expect(moved([3, 12], before, "")).toEqual([]);
    expect(moved([3], "", "Hi @")).toEqual([]);
  });

  test("addresses end before the punctuation around them", () => {
    const parts = partsOf("See https://a.b/c, (https://a.b/d) and https://a.b/e_(f). Not javascript:alert(1) or http://", []);
    expect(parts.flatMap((part) => (part.type === "link" ? part.href : []))).toEqual(["https://a.b/c", "https://a.b/d", "https://a.b/e_(f)"]);
  });
});
