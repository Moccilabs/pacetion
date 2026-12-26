import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";
import { fileSize } from "./file-size";
import { heading, open, press } from "./test/open";
import { project } from "./test/projects";
import { acme, fakeServer, member, problem, rafi } from "./test/server";
import { fakeUploads, fileOf, transferOf } from "./test/uploads";
import { attachment, comment, type Page } from "./test/work-item-page";
import { workItem } from "./test/work-items";

const maya = { id: "11111111-1111-4111-8111-111111111111", name: "Maya Sari", email: "maya@company.com" };
const mayas = { user_id: maya.id, name: maya.name };
const base = "/api/v1/workspaces/acme";
const megabyte = 1 << 20;

const start = async (page: Page = {}, initial: Parameters<typeof fakeServer>[0] = {}) => {
  const uploads = fakeUploads();
  const server = fakeServer({
    user: rafi,
    workspaces: [acme],
    members: [member(rafi, "owner"), member(maya, "member")],
    projects: [project("WEB", "Website")],
    workItems: [workItem("WEB-1", "Fix the header")],
    pages: { "item-WEB-1": page },
    ...initial,
  });
  const app = open("/acme/work-items/WEB-1");
  await heading("Fix the header");
  return { server, app, uploads };
};
const archived = () => ({ workItems: [workItem("WEB-1", "Fix the header", { archived: true })] });
const section = () => screen.getByRole("region", { name: "Attachments" });
const area = () => within(section()).findByRole("button", { name: "Drop files here or choose them. Up to 50 MB each." });
const drop = async (files: File[], folders: File[] = []) => {
  await area(); // the limit is known
  fireEvent.drop(section(), { dataTransfer: transferOf(files, ["Files"], folders) });
};
const choose = (within_: HTMLElement, files: File[]) => userEvent.upload(within(within_).getByLabelText("Files", { selector: "input" }), files);
const rows = () => within(screen.getByRole("list", { name: "Attachments" })).queryAllByRole("listitem").map((row) => row.textContent);
const waitForRows = (expected: string[]) => waitFor(() => expect(rows()).toEqual(expected));

const field = () => screen.getByRole("textbox", { name: "Comment" });
const send = () => screen.getByRole("button", { name: "Comment" }) as HTMLButtonElement;
const entry = (id: string, type: string, name: string) => ({ id, type, at: "2026-12-25T01:00:00Z", actor: mayas, file_name: name });
/** The addresses of all pictures on the page. */
const sources = () => [...document.querySelectorAll("img")].map((image) => new URL(image.src).pathname);

test("says how large files are", () => {
  expect([0, 1023, 1024, 860 * 1024, megabyte - 1, 2.4 * megabyte, 48 * megabyte].map(fileSize)).toEqual(["0 B", "1023 B", "1 KB", "860 KB", "1 MB", "2.4 MB", "48 MB"]);
});

describe("the files of a work item", () => {
  // E08-REQ-01, E08-REQ-03
  test("are there to save, and images also to look at", async () => {
    await start({ attachments: [attachment("a1", "plan.pdf"), attachment("a2", "shot.png", { size: 860 * 1024, is_image: true, uploaded_by: mayas, can_delete: false })] });
    await waitForRows(["plan.pdf2.4 MB · Rafi PratamaDownload", "shot.png860 KB · Maya SariDownload"]);
    expect(within(section()).getByText("2")).toBeTruthy();
    const link = screen.getByRole("link", { name: "Download plan.pdf" }) as HTMLAnchorElement;
    expect([link.pathname, link.download]).toEqual([`${base}/attachments/a1/file`, "plan.pdf"]);
    expect(screen.queryByRole("link", { name: "plan.pdf" })).toBeNull();
    expect(screen.getByRole("link", { name: "shot.png" }).getAttribute("target")).toBe("_blank");
    expect(screen.getByRole("button", { name: "Delete plan.pdf" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Delete shot.png" })).toBeNull();
  });

  // E08-REQ-01
  test("show how far they are while they are uploaded, three at once", async () => {
    const { server, uploads } = await start();
    await drop([fileOf("a & b.mp4", 48 * megabyte), fileOf("two.txt", 10), fileOf("three.txt", 10), fileOf("four.txt", 10)]);
    expect(uploads.map(({ url }) => url.pathname + url.search)[0]).toBe(`${base}/work-items/item-WEB-1/attachments?name=a+%26+b.mp4`);
    expect(uploads).toHaveLength(3);
    act(() => uploads[0]!.reach(0.625 * 48 * megabyte));
    await waitForRows(["a & b.mp462% of 48 MBCancel", "two.txt0% of 10 BCancel", "three.txt0% of 10 BCancel", "four.txt10 B, waitingCancel"]);
    expect(screen.getByRole("progressbar", { name: "Uploading a & b.mp4" }).getAttribute("aria-valuenow")).toBe("62");

    server.state.pages["item-WEB-1"]!.attachments = [attachment("a1", "two.txt", { size: 10 })];
    act(() => uploads[1]!.succeed(attachment("a1", "two.txt", { size: 10 })));
    await waitForRows(["two.txt10 B · Rafi PratamaDownload", "a & b.mp462% of 48 MBCancel", "three.txt0% of 10 BCancel", "four.txt0% of 10 BCancel"]);
    expect(uploads[3]!.file.name).toBe("four.txt");
    expect(screen.getByText("two.txt is uploaded.")).toBeTruthy();
  });

  // E08-REQ-01: also with the keyboard.
  test("can be chosen, canceled and sent again", async () => {
    const { uploads } = await start();
    const button = await area();
    const input = within(section()).getByLabelText("Files", { selector: "input" });
    const opened = vi.spyOn(input as HTMLInputElement, "click");
    button.focus();
    await userEvent.keyboard("{Enter}");
    expect(opened).toHaveBeenCalled();
    await choose(section(), [fileOf("one.txt", 10), fileOf("two.txt", 10)]);
    await press("Cancel: one.txt");
    expect(uploads[0]!.aborted).toBe(true);
    expect(document.activeElement).toBe(button);
    act(() => uploads[1]!.lose());
    await waitForRows(["two.txtThe connection was lost.Try againDismiss"]);
    expect(within(section()).getByRole("alert").textContent).toBe("The connection was lost.");
    await press("Try again: two.txt");
    expect(uploads).toHaveLength(3);
    expect(uploads[2]!.file.name).toBe("two.txt");
    act(() => uploads[2]!.answer(problem(507, "disk_full", "The server has no space left for this file.")));
    await screen.findByText("The server has no space left for this file.");
    await press("Dismiss: two.txt");
    await waitForRows([]);
  });

  // E08-REQ-02
  test("are refused before anything is sent when they are too large", async () => {
    const { uploads } = await start();
    await drop([fileOf("backup.iso", 50 * megabyte + 1), fileOf("fits.iso", 50 * megabyte), fileOf("photos", 4096)], []);
    expect(uploads.map(({ file }) => file.name)).toEqual(["fits.iso", "photos"]);
    expect(rows()[0]).toBe("backup.isoThis file is larger than 50 MBDismiss");
    // A proxy may allow less, and answers with a page.
    act(() => uploads[0]!.answer({ status: 413, body: "<html>" }));
    await screen.findByText("The server refuses files of this size.");
    expect(screen.queryByRole("button", { name: "Try again: fits.iso" })).toBeNull();
  });

  test("cannot be folders", async () => {
    const { uploads } = await start();
    const folder = fileOf("photos", 4096);
    await drop([folder], [folder]);
    await waitForRows(["photosFolders can't be attached. Choose the files in it.Dismiss"]);
    expect(uploads).toHaveLength(0);
  });

  // E08-REQ-01
  test("can be pasted into the page, but not into a text", async () => {
    const { uploads } = await start();
    await area();
    const image = fileOf("image.png", 10);
    fireEvent.paste(document.body, { clipboardData: transferOf([image]) });
    expect(uploads).toHaveLength(1);
    // Office programs add a picture of the text.
    fireEvent.paste(document.body, { clipboardData: transferOf([image], ["text/plain", "Files"]) });
    await press("Fix the header");
    fireEvent.paste(screen.getByRole("textbox", { name: "Title" }), { clipboardData: transferOf([image]) });
    expect(uploads).toHaveLength(1);
  });

  // E08-REQ-07
  test("can be deleted after a question", async () => {
    const { server } = await start({ attachments: [attachment("a1", "plan.pdf"), attachment("a2", "other.pdf")] });
    await userEvent.click(await screen.findByRole("button", { name: "Delete plan.pdf" }));
    server.on(`DELETE ${base}/attachments/a1`, () => problem(403, "forbidden", "You may not do this."));
    const dialog = within(screen.getByRole("dialog", { name: "Delete this file?" }));
    await userEvent.click(dialog.getByRole("button", { name: "Delete" }));
    await dialog.findByText("You may not do this.");
    server.state.pages["item-WEB-1"]!.attachments = [attachment("a2", "other.pdf")];
    // Somebody else was faster.
    server.on(`DELETE ${base}/attachments/a1`, () => problem(404, "not_found"));
    await userEvent.click(dialog.getByRole("button", { name: "Delete" }));
    await waitForRows(["other.pdf2.4 MB · Rafi PratamaDownload"]);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  test("cannot change on an archived work item", async () => {
    await start({ attachments: [attachment("a1", "plan.pdf")] }, archived());
    await waitForRows(["plan.pdf2.4 MB · Rafi PratamaDownload"]);
    expect(within(section()).queryByRole("button")).toBeNull();
  });

  test("are not mentioned on an archived work item without any", async () => {
    await start({}, archived());
    await waitFor(() => expect(screen.queryByRole("region", { name: "Attachments" })).toBeNull());
  });

  test("ask before the page goes away while they are uploaded", async () => {
    const { app, uploads } = await start();
    await drop([fileOf("one.txt", 10)]);
    await userEvent.click(screen.getByRole("link", { name: "Work items" }));
    const dialog = within(await screen.findByRole("dialog", { name: "Leave this page?" }));
    expect(dialog.getByText("Your files are not uploaded or sent yet, and will be lost.")).toBeTruthy();
    await userEvent.click(dialog.getByRole("button", { name: "Leave" }));
    await heading("Work items");
    expect(app.path()).toBe("/acme/projects/WEB/work-items");
    expect(uploads[0]!.aborted).toBe(true);
  });
});

describe("the files of a comment", () => {
  // E08-REQ-01
  test("go with its text", async () => {
    const { server, uploads } = await start();
    await userEvent.type(field(), "Here is the recording.");
    const files = [fileOf("empty-state.png", 860 * 1024), fileOf("notes.txt", 10)];
    fireEvent.paste(field(), { clipboardData: transferOf(files) });
    expect(uploads.map(({ url }) => url.search)).toEqual(["?name=empty-state.png&draft=true", "?name=notes.txt&draft=true"]);
    expect(screen.getByText("Wait until the files are uploaded.")).toBeTruthy();
    expect(send().disabled).toBe(true);
    const drafts = [attachment("a1", "empty-state.png", { size: 860 * 1024, is_image: true }), attachment("a2", "notes.txt", { size: 10 })];
    server.state.pages["item-WEB-1"]!.drafts = drafts;
    act(() => uploads[0]!.succeed(drafts[0]!));
    act(() => uploads[1]!.lose());
    await screen.findByText("Remove the files that failed, or try again.");
    // Nor with the keyboard.
    await userEvent.type(field(), "{Control>}{Enter}{/Control}");
    expect(server.sent(`POST ${base}/work-items/item-WEB-1/comments`)).toEqual([]);
    await press("Try again: notes.txt");
    act(() => uploads[2]!.succeed(drafts[1]!));
    await waitFor(() => expect(send().disabled).toBe(false));
    await userEvent.click(send());
    const bubble = within(await screen.findByRole("article", { name: "Comment by Rafi Pratama" }));
    expect(server.sent(`POST ${base}/work-items/item-WEB-1/comments`)).toEqual([{ body: "Here is the recording.", attachment_ids: ["a1", "a2"] }]);
    expect((bubble.getByRole("img", { name: "empty-state.png" }) as HTMLImageElement).src).toContain(`${base}/attachments/a1/file`);
    expect(bubble.getByRole("link", { name: "Download notes.txt" })).toBeTruthy();
    expect(screen.queryByRole("list", { name: "Files for the comment" })).toBeNull();
    expect((field() as HTMLTextAreaElement).value).toBe("");
  });

  test("need a text, and go away again", async () => {
    const { server, uploads } = await start();
    await press("Attach files");
    await choose(field().closest("form")!, [fileOf("notes.txt", 10)]);
    act(() => uploads[0]!.succeed(attachment("a1", "notes.txt")));
    await screen.findByText("Write something about the files.");
    await press("Remove: notes.txt");
    expect(screen.queryByText("Write something about the files.")).toBeNull();
    await waitFor(() => expect(server.calls.some(({ operation }) => operation === `DELETE ${base}/attachments/a1`)).toBe(true));
  });

  test("stay reachable when an image cannot be shown", async () => {
    await start({ activity: [comment("c1", mayas, "Look", { attachments: [attachment("a1", "shot.png", { is_image: true })] })] });
    fireEvent.error(await screen.findByRole("img", { name: "shot.png" }));
    expect(screen.queryByRole("img", { name: "shot.png" })).toBeNull();
    expect(screen.getByRole("link", { name: "Download shot.png" }).textContent).toBe("Download");
  });

  test("are in the history", async () => {
    await start({ activity: [entry("e1", "attachment.added", "plan.pdf"), entry("e2", "attachment.removed", "plan.pdf")] });
    await screen.findByText(/Maya Sari attached plan.pdf/);
    expect(screen.getByText(/Maya Sari deleted the file plan.pdf/)).toBeTruthy();
  });
});

describe("pictures", () => {
  // E08-REQ-09
  test("of people stand next to their names", async () => {
    await start({ activity: [comment("c1", mayas, "Hello")] }, { user: { ...rafi, picture_id: "p1" }, pictures: { [maya.id]: "p2" } });
    await waitFor(() => expect(sources()).toEqual(expect.arrayContaining([`${base}/pictures/p1`, `${base}/pictures/p2`])));
    // Without a connection the letters come back.
    for (const image of document.querySelectorAll("img")) fireEvent.error(image);
    expect(sources()).toEqual([]);
    expect(screen.getAllByText("MS").length).toBeGreaterThan(0);
  });

  // E08-REQ-09
  test("can be set and removed on the page of the account", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open("/acme/settings/profile");
    await heading("Photo");
    expect(screen.queryByRole("button", { name: "Remove the photo" })).toBeNull();
    const input = screen.getByLabelText("File for the photo", { selector: "input" });
    await userEvent.upload(input, fileOf("me.png", 5 * megabyte + 1, "image/png"));
    expect(screen.getByRole("alert").textContent).toBe("This picture is larger than 5 MB.");
    server.on("PUT /api/v1/me/picture", () => problem(422, "validation_failed", "This picture has too many pixels."));
    await userEvent.upload(input, fileOf("me.png", 10, "image/png"));
    await screen.findByText("This picture has too many pixels.");
    server.on("PUT /api/v1/me/picture", () => ({ body: (server.state.user = { ...rafi, picture_id: "p9" }) }));
    await userEvent.upload(input, fileOf("me.png", 10, "image/png"));
    await screen.findByRole("button", { name: "Remove the photo" });
    // On the card, in the public profile and in the rail.
    await waitFor(() => expect(sources()).toEqual(Array(3).fill(`${base}/pictures/p9`)));
    await press("Remove the photo");
    await waitFor(() => expect(sources()).toEqual([]));
  });

  // E08-REQ-09, INV-5
  test("of the workspace are its logo", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open("/acme/settings/general");
    await heading("Workspace logo");
    const input = screen.getByLabelText("File for the logo", { selector: "input" });
    await userEvent.upload(input, fileOf("logo.png", 10, "image/png"));
    await waitFor(() => expect(sources()).toEqual(Array(2).fill(`${base}/logo/logo-1`)));
    expect(server.asked(`PUT ${base}/logo`)).toEqual(["?version=1"]);
    // A change of the texts is based on the version that the logo has made.
    await userEvent.type(screen.getByRole("textbox", { name: "Workspace name" }), "!");
    await press("Save changes");
    await screen.findByText(/^Saved/);
    server.state.workspaces[0]!.version++;
    await press("Remove the logo");
    await screen.findByText("Someone else changed these settings");
    expect(sources()).toHaveLength(2);
  });
});
