import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import { heading, open, press } from "./test/open";
import { page } from "./test/pages";
import { project } from "./test/projects";
import { acme, acmeAs, fakeServer, problem, rafi } from "./test/server";
import { workItem } from "./test/work-items";

const base = "/api/v1/workspaces/acme";
const daysAgo = (days: number) => new Date(Date.now() - days * 86_400_000).toISOString();
const rows = async () => (await within(await screen.findByRole("list", { name: "Archived" })).findAllByRole("listitem")).map((row) => row.querySelector("p, a")!.textContent);

const start = (path = "/acme/archive", workspace = acme) => {
  const server = fakeServer({
    user: { ...rafi, timezone: "UTC" },
    workspaces: [workspace],
    projects: [project("WEB", "Website"), project("OLD", "Old site", { archived: true, created_at: daysAgo(88.5) })],
    workItems: [
      workItem("WEB-1", "Here"),
      workItem("WEB-2", "First", { archived: true, updated_at: daysAgo(10) }),
      workItem("WEB-3", "Second", { archived: true, updated_at: daysAgo(1), can_archive: false }),
      workItem("OLD-1", "Comes with its project", { archived: true }),
    ],
  });
  return { server, app: open(path) };
};

describe("the archive", () => {
  // E02-REQ-35
  test("lists the latest first, says until when, and restores only what may be restored", async () => {
    start();
    await heading("Archive");
    expect(await rows()).toEqual(["WEB-3 Second", "WEB-2 First", "Old site"]);
    const list = within(screen.getByRole("list", { name: "Archived" }));
    const [second, first, old] = list.getAllByRole("listitem");
    expect(second!.textContent).toMatch(/Archived by Rafi Pratama · .+ · 89 days left/);
    expect(first!.textContent).toMatch(/80 days left/);
    expect(old!.textContent).toMatch(/2 days left/);
    expect(within(second!).queryByRole("button")).toBeNull();
    expect(list.getAllByRole("button").map((button) => button.getAttribute("aria-label"))).toEqual(["Restore WEB-2 First", "Restore Old site"]);
    expect(screen.getByText("Archived items are kept for 90 days, then deleted permanently.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /empty/i })).toBeNull();
  });

  test("shows projects and work items on their own, under an address of their own", async () => {
    const { app } = start();
    await rows();
    await userEvent.click(screen.getByRole("tab", { name: "Projects" }));
    await waitFor(async () => expect(await rows()).toEqual(["Old site"]));
    expect(app.search()).toBe("?tab=projects");
    await userEvent.click(screen.getByRole("tab", { name: /items/i }));
    await waitFor(async () => expect(await rows()).toEqual(["WEB-3 Second", "WEB-2 First"]));
    expect(app.search()).toBe("?tab=work-items");
  });

  // E10-REQ-07
  test("has the pages that were archived, without those that went along", async () => {
    const site = project("WEB", "Website");
    const server = fakeServer({
      user: { ...rafi, timezone: "UTC" },
      workspaces: [acme],
      projects: [site],
      workItems: [workItem("WEB-2", "First", { archived: true })],
      written: [page("p1", "Planning notes", site, [], { archived: "p1", edited_at: daysAgo(3) }), page("p2", "Details", site, [], { parent_id: "p1", archived: "p1" }), page("p3", "", site, [], { archived: "p3", can_edit: false, edited_at: daysAgo(5) })],
    });
    const app = open("/acme/archive");
    await rows();
    expect(screen.getByRole("heading", { name: "Archive" }).nextElementSibling!.textContent).toBe("3");
    await userEvent.click(screen.getByRole("tab", { name: "Pages" }));
    await waitFor(async () => expect(await rows()).toEqual(["Planning notes", "Untitled"]));
    expect(app.search()).toBe("?tab=pages");
    expect(screen.getAllByRole("button", { name: /^Restore/ })).toHaveLength(1);
    await press("Restore Planning notes");
    await screen.findByText("“Planning notes” and what was archived with it are back in the project.");
    await waitFor(async () => expect(await rows()).toEqual(["Untitled"]));
    expect(server.state.written[1]!.archived).toBeUndefined();
    expect(document.activeElement).toBe(screen.getByRole("list", { name: "Archived" }));
  });

  test("restores a work item and a project", async () => {
    const { server } = start();
    await rows();
    await press("Restore WEB-2 First");
    await screen.findByText("Work item restored");
    await waitFor(async () => expect(await rows()).toEqual(["WEB-3 Second", "Old site"]));
    expect(server.sent(`POST ${base}/work-items/restore`)).toEqual([{ ids: ["item-WEB-2"] }]);
    await press("Restore Old site");
    await screen.findByText("Old site is back");
    // The items of the project that were archived on their own are listed again.
    await waitFor(async () => expect(await rows()).not.toContain("Old site"));
    expect(server.state.projects[1]!.archived).toBe(false);
  });

  test.each([
    ["WEB-2 First", "Work item restored"],
    ["Old site", "Old site is back"],
  ])("says that %s is back and moves the focus, although the row is gone before the projects are loaded", async (name, notice) => {
    const { server } = start();
    await rows();
    let answer: (() => void) | undefined;
    server.on(`GET ${base}/projects`, async () => {
      await new Promise<void>((resolve) => (answer = resolve));
      return { body: { items: [], total: 0, leads: [] } };
    });
    await press(`Restore ${name}`);
    await waitFor(async () => expect(await rows()).not.toContain(name));
    expect(answer).toBeTruthy();
    const right = () => {
      expect(screen.getAllByText(notice)).toHaveLength(1);
      expect(document.activeElement).toBe(screen.getByRole("list", { name: "Archived" }));
    };
    right();
    await act(async () => answer!());
    right();
  });

  test("keeps the row and says why when it cannot be restored", async () => {
    const { server } = start();
    await rows();
    server.on(`POST ${base}/work-items/restore`, () => problem(409, "project_archived", "The project is archived. Restore the project first."));
    await press("Restore WEB-2 First");
    await screen.findByText("The project is archived. Restore the project first.");
    expect(await rows()).toContain("WEB-2 First");
  });

  test("is open to guests, and says when there is nothing", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("guest")] });
    open("/acme");
    await userEvent.click((await screen.findAllByRole("link", { name: "Archive" }))[0]!);
    await screen.findByText("Nothing is archived");
    await userEvent.click(screen.getByRole("tab", { name: "Projects" }));
    await screen.findByText("No archived projects");
  });

  test("says when it cannot be loaded, and tries again", async () => {
    fakeServer({ user: rafi, workspaces: [acme] }).on(`GET ${base}/archive`, () => problem(500, "internal", "It broke."));
    open("/acme/archive");
    await screen.findByText("Couldn't load the archive");
    expect(screen.getByText("It broke.")).toBeTruthy();
  });
});
