import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { heading, open, press } from "./test/open";
import { page } from "./test/pages";
import { project } from "./test/projects";
import { acme, fakeServer, problem, rafi } from "./test/server";
import { streams } from "./test/stream";

const base = "/api/v1/workspaces/acme";
const [web, ops] = [project("WEB", "Website"), project("OPS", "Operations")];
const at = (day: string) => `2026-12-${day}T09:00:00Z`;
const doc = (id: string, title: string) => ({ id, title, project: { id: web.id, name: web.name, identifier: "WEB" }, edited_at: at("14") });
const start = () => {
  const server = fakeServer({
    user: { ...rafi, timezone: "UTC" },
    workspaces: [acme],
    projects: [web, ops],
    written: [
      page("p1", "Product principles", web, [], { edited_at: at("14"), opened: at("20") }),
      page("p2", "Runbook", ops, [], { edited_at: at("16"), opened: at("22") }),
      page("p3", "", ops, [], { edited_at: at("10") }),
    ],
  });
  return { server, app: open("/acme/docs") };
};
const rows = async () => within(await screen.findByRole("table")).getAllByRole("row").slice(1).map((row) => within(row).getAllByRole("cell").map((cell) => cell.textContent));

// E10-REQ-10
test("Docs lists the pages of all projects, and on top those that the user opened last", async () => {
  const { app } = start();
  await heading("Docs");
  expect(await rows()).toEqual([
    ["Runbook", "Operations", "PNPriya Nair", "Dec 16"],
    ["Product principles", "Website", "PNPriya Nair", "Dec 14"],
    ["Untitled", "Operations", "PNPriya Nair", "Dec 10"],
  ]);
  const recent = within(screen.getByRole("region", { name: "Recently viewed" }));
  expect(recent.getAllByRole("link").map((link) => link.textContent)).toEqual(["RunbookOperations · Dec 22", "Product principlesWebsite · Dec 20"]);
  expect(screen.queryByRole("button", { name: /import|new doc/i })).toBeNull();
  await userEvent.click(within(screen.getByRole("table")).getByRole("link", { name: "Untitled" }));
  await waitFor(() => expect(app.path()).toBe("/acme/pages/p3"));
});

test("Docs has further pages, and follows what others change", async () => {
  const { server } = start();
  let first = "First";
  server.on(`GET ${base}/docs`, ({ url }) => (url.searchParams.get("cursor") ? { body: { items: [doc("b", "Second")], recent: [], total: 2 } } : { body: { items: [doc("a", first)], recent: [], total: 2, next_cursor: "more" } }));
  await userEvent.click(await screen.findByRole("button", { name: "Show more" }));
  await waitFor(async () => expect((await rows()).map(([title]) => title)).toEqual(["First", "Second"]));
  expect(screen.queryByRole("region", { name: "Recently viewed" })).toBeNull();
  first = "Renamed";
  await waitFor(() => expect(streams).not.toHaveLength(0));
  act(() => streams.at(-1)!.connect());
  act(() => streams.at(-1)!.signal("page.updated"));
  await waitFor(async () => expect((await rows())[0]![0]).toBe("Renamed"));
});

test("Docs says when there is nothing, and when it cannot load", async () => {
  const server = fakeServer({ user: rafi, workspaces: [acme], projects: [web] });
  server.on(`GET ${base}/docs`, () => problem(500, "internal", "Something broke."));
  const app = open("/acme/docs");
  await screen.findByText("Something broke.");
  server.off(`GET ${base}/docs`);
  await press("Try again");
  await heading("No pages yet");
  await userEvent.click(screen.getByRole("link", { name: "Go to projects" }));
  await waitFor(() => expect(app.path()).toBe("/acme/projects"));
});
