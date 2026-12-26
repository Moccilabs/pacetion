import type { Block } from "@pacetion/editor-schema";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test, vi } from "vitest";
import { heading, open, press } from "./test/open";
import { FakeText, paragraph, withoutLayout, write } from "./test/pages";
import { project } from "./test/projects";
import { acme, fakeServer, problem, rafi } from "./test/server";
import { fakeUploads, fileOf, transferOf } from "./test/uploads";
import { workItem } from "./test/work-items";

/** The texts that screens have opened, the last one at the end. */
const texts: { owner: object; text: FakeText }[] = [];
vi.mock("./collab/open", () => ({
  openText: (_slug: string, owner: object, user: { id: string; name: string }) => {
    const text = new FakeText(user);
    texts.push({ owner, text });
    return text;
  },
}));
vi.mock("./collab/local-store", () => ({ localStore: { has: async () => false, forget: async () => {} } }));

beforeEach(() => {
  texts.length = 0;
  withoutLayout();
});

const base = "/api/v1/workspaces/acme";
const hint = "Type / for blocks, @ to mention";

const start = async (lines: string[] = ["Every page has one."], change: object = {}) => {
  const server = fakeServer({
    user: rafi,
    workspaces: [acme],
    projects: [project("WEB", "Website")],
    workItems: [workItem("WEB-1", "Fix the header", change), workItem("WEB-2", "Write the docs")],
    pages: { "item-WEB-1": { description: { version: lines.length > 0 ? 1 : 0, schema_version: 3, content: lines.map(paragraph) } } },
  });
  const app = open("/acme/work-items/WEB-1");
  await heading("Fix the header");
  return { server, app };
};
const editor = () => screen.findByLabelText("Description");
/** Waits until the screen has opened the text, and lets it arrive. */
const arrive = async (...lines: (string | Block)[]) => {
  await waitFor(() => expect(texts.length).toBeGreaterThan(0));
  act(() => texts.at(-1)!.text.load(lines));
  const element = await editor();
  await waitFor(() => expect(element.getAttribute("contenteditable")).toBe("true"));
  return element;
};
const now = (change: Parameters<FakeText["set"]>[0]) => act(() => texts.at(-1)!.text.set(change));

// E10-REQ-12
test("the description is written in place, and nobody has to save it", async () => {
  const { server } = await start();
  // The copy for reading does not wait for anything.
  await screen.findByText("Every page has one.");
  expect(screen.queryByLabelText("Description")).toBeNull();
  const element = await arrive("Every page has two.");
  expect(texts[0]!.owner).toEqual({ type: "work_item", id: "item-WEB-1" });
  expect(element.textContent).toBe("Every page has two.");
  expect(screen.queryByText("Every page has one.")).toBeNull();
  // Opening it says nothing about saving.
  expect(screen.queryByText("Saved")).toBeNull();
  act(() => element.focus());
  act(() => write(element, "Really. "));
  expect(texts[0]!.text.document.getXmlFragment("blocks").toString()).toContain("Really.");
  now({ isSaved: false });
  await screen.findByText("Saving…");
  now({ isSaved: true });
  await screen.findByText("Saved");
  expect(screen.queryByRole("button", { name: /^(Save|Cancel|Edit description)$/ })).toBeNull();
  expect(server.calls.filter(({ operation }) => operation.startsWith("PUT") && operation.includes("documents"))).toEqual([]);
});

test("an empty description asks to write one, and the keyboard gets in and out", async () => {
  await start([]);
  await screen.findByText("Add a description…");
  const element = await arrive("");
  expect(element.querySelector("[style]")?.getAttribute("style")).toContain("Add a description…");
  act(() => element.focus());
  fireEvent.keyDown(element, { key: "Escape" });
  expect(document.activeElement).toBe(screen.getByRole("button", { name: hint }));
  await userEvent.click(screen.getByRole("button", { name: hint }));
  await screen.findByRole("listbox", { name: "Blocks" });
});

// E10-REQ-12
test.each([
  ["paused", /^Editing the description is paused while Pacetion reconnects/, "Try now"],
  ["outdated", /^Pacetion was updated\. Reload to keep editing this description/, "Reload"],
  ["newer", /^A newer version of Pacetion wrote this description/, undefined],
  ["missing", /^This installation has no collab service yet/, undefined],
  ["unreadable", /^This description can’t be opened for editing without changing it/, undefined],
] as const)("a description that is %s can be read, and everything else can still be changed", async (status, message, button) => {
  await start();
  await waitFor(() => expect(texts).toHaveLength(1));
  now({ status });
  expect(screen.getByText(message)).toBeTruthy();
  if (button) expect(screen.getByRole("button", { name: button })).toBeTruthy();
  await screen.findByText("Every page has one.");
  expect(screen.queryByLabelText("Description")).toBeNull();
  await press("Fix the header");
  expect(screen.getByRole("textbox", { name: "Title" })).toBeTruthy();
  expect(screen.getByRole("button", { name: /^Status: / })).toBeTruthy();
});

test("a description of a newer version is only shown", async () => {
  const { server } = await start();
  server.state.pages["item-WEB-1"]!.description!.schema_version = 4;
  open("/acme/work-items/WEB-1");
  await waitFor(() => expect(texts.length).toBeGreaterThan(1));
  act(() => texts.at(-1)!.text.load(["Every page has two."]));
  now({ canWrite: false, status: "newer" });
  expect(await screen.findAllByText("Every page has one.")).toBeTruthy();
  expect(screen.queryByText("Every page has two.")).toBeNull();
});

test("nobody is asked to write where that does not work", async () => {
  await start([]);
  await screen.findByText("Add a description…");
  await waitFor(() => expect(texts).toHaveLength(1));
  now({ status: "paused" });
  expect(screen.queryByText("Add a description…")).toBeNull();
});

test("without a connection, writing goes on", async () => {
  await start();
  const element = await arrive("Every page has one.");
  now({ status: "offline", isSaved: false });
  expect(screen.getByText(/^You are offline\. Keep writing/)).toBeTruthy();
  expect(screen.getByText("Saved in this browser")).toBeTruthy();
  expect(element.getAttribute("contenteditable")).toBe("true");
  now({ status: "paused" });
  await waitFor(() => expect(element.getAttribute("contenteditable")).toBe("false"));
  await press("Try now");
  expect(texts[0]!.text.calls).toEqual(["retry"]);
});

// INV-5
test("a change that nobody keeps is not lost without a question", async () => {
  const { app } = await start();
  await arrive("Every page has one.");
  now({ status: "too_large", isSaved: false, isKept: false });
  expect(screen.getByText(/^This description is too large for your last change/)).toBeTruthy();
  await userEvent.click(screen.getByRole("link", { name: "Work items" }));
  await screen.findByRole("dialog", { name: "Leave this page?" });
  await press("Keep editing");
  expect(app.path()).toBe("/acme/work-items/WEB-1");
  await press("Discard my changes");
  await press("Discard");
  await waitFor(() => expect(texts).toHaveLength(2)); // opened again
  expect(texts[0]!.text.calls[0]).toBe("discard");
});

test("the description of an archived work item is only read", async () => {
  await start(["Old plans"], { archived: true });
  await screen.findByText("Old plans");
  await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
  expect(texts).toHaveLength(0);
  await press("Restore");
  await arrive("Old plans");
});

test("whoever loses access finds nothing", async () => {
  const { server } = await start();
  await arrive("Every page has one.");
  server.on(`GET ${base}/work-items/WEB-1/details`, () => problem(404, "not_found"));
  now({ status: "ended" });
  await screen.findByText("Error 404");
});

// The images of a description are attachments of its work item.
test("a pasted image becomes an attachment", async () => {
  const uploads = fakeUploads();
  await start();
  const element = await arrive("Every page has one.");
  act(() => element.focus());
  fireEvent.paste(element, { clipboardData: transferOf([fileOf("one.png", 1000, "image/png")]) });
  await waitFor(() => expect(uploads).toHaveLength(1));
  expect(uploads[0]!.url.pathname + uploads[0]!.url.search).toBe(`${base}/work-items/item-WEB-1/attachments?name=one.png`);
  const id = "019aaaaa-0000-7000-8000-000000000001";
  act(() => uploads[0]!.answer({ body: { id, name: "one.png", size: 1000 } }));
  const image = await screen.findByRole<HTMLImageElement>("img", { name: "one.png" });
  expect(new URL(image.src).pathname).toBe(`${base}/attachments/${id}/file`);
});
