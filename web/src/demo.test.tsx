import { act, cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vitest";
import type { Instance, User } from "./api/client";
import { heading, open, press } from "./test/open";
import { project } from "./test/projects";
import { acme, acmeAs, fakeServer, member, problem, rafi, session } from "./test/server";
import { workItem } from "./test/work-items";

const visitor: User = { ...rafi, id: "v1", name: "You", email: "you@demo.invalid", is_instance_admin: false, has_password: false };
const instance: Instance = { version: "0.1.0", edition: "core", features: ["demo"], setup_required: false, max_file_bytes: 50 << 20 };
const inHours = (hours: number) => new Date(Date.now() + hours * 3_600_000 - 1000).toISOString();
const website = () => project("WEB", "Website", { permissions: ["project.view", "project.manage"] });

/** An installation in demo mode. `user` is somebody whose demo is open. */
const start = (path: string, initial: Parameters<typeof fakeServer>[0] = {}) => {
  const server = fakeServer({ workspaces: [acmeAs("member")], members: [member(visitor, "member")], projects: [website()], workItems: [workItem("WEB-1", "Fix the header")], ...initial });
  const expires_at = inHours(24);
  server.on("GET /api/v1/instance", () => ({ body: instance }));
  server.on("GET /api/v1/demo", () => (server.state.user ? { body: { expires_at } } : problem(401, "unauthenticated")));
  server.on("POST /api/v1/demo", () => {
    server.state.user = visitor;
    return { status: 201, body: { expires_at, workspace_slug: "acme", project: "WEB" } };
  });
  return { server, app: open(path) };
};
const notice = () => screen.findByRole("complementary", { name: "Demo" });

beforeEach(() => localStorage.clear());

// E18-REQ-02, E18-REQ-08
test("a visitor opens a demo, and comes back to the same one", async () => {
  const { server, app } = start("/");
  await heading("Try Pacetion");
  expect(screen.getByText("You get your own sample workspace, without signing up. It is deleted after 24 hours.")).toBeTruthy();
  await press("Open the demo");
  await heading("Work items");
  expect(app.path()).toBe("/acme/projects/WEB/work-items");
  expect(app.search()).toBe("?layout=board");
  expect(server.sent("POST /api/v1/demo")).toEqual([{ timezone: Intl.DateTimeFormat().resolvedOptions().timeZone }]);
  await waitFor(async () => expect((await notice()).textContent).toContain("This is your own demo workspace. It is deleted in 23 hours."));
  expect(screen.getByRole("link", { name: "Install Pacetion" }).getAttribute("href")).toBe("https://github.com/Moccilabs/pacetion#install");
  cleanup();
  const later = open("/");
  await heading("Welcome to Acme");
  expect(later.path()).toBe("/acme");
});

// E18-REQ-02
test("an ended demo is explained, until the visitor signs out by themselves", async () => {
  const { server } = start("/");
  await heading("Try Pacetion");
  await press("Open the demo");
  await heading("Work items");
  server.state.user = null; // the time is over
  cleanup();
  open("/acme/projects/WEB/work-items");
  await heading("Your demo has ended");
  expect(screen.getByText("Demos are deleted after 24 hours. You can open a new one, or install Pacetion on your own server.")).toBeTruthy();
  await press("Open a new demo");
  await heading("Work items");
  await userEvent.click(screen.getByRole("button", { name: "Log out", hidden: true }));
  await heading("Try Pacetion");
});

// E18-REQ-05
test("a page that stays open notices the end", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] });
  try {
    const { server, app } = start("/acme", { user: visitor });
    await heading("Welcome to Acme");
    const end = inHours(2);
    server.on("GET /api/v1/demo", () => (server.state.user ? { body: { expires_at: end } } : problem(401, "unauthenticated")));
    const text = async () => (await notice()).textContent;
    await waitFor(async () => expect(await text()).toContain("23 hours"));
    act(() => void vi.advanceTimersByTime(23 * 3_600_000 + 60_000));
    await waitFor(async () => expect(await text()).toMatch(/deleted in 5\d minutes\./));
    act(() => void vi.advanceTimersByTime(58.5 * 60_000));
    await waitFor(async () => expect(await text()).toContain("deleted in less than a minute."));
    localStorage.setItem("pacetion-demo", "opened");
    server.state.user = null;
    act(() => void vi.advanceTimersByTime(2 * 60_000));
    await heading("Your demo has ended");
    expect(app.path()).toBe("/");
  } finally {
    vi.useRealTimers();
  }
});

// E18-REQ-08
describe("the notice on error pages", () => {
  test.each(["/acme/work-items/WEB-99", "/acme/projects/NONE", "/acme/no/such/page"])("%s has it during a demo", async (path) => {
    start(path, { user: visitor });
    await heading("This page wandered off");
    expect((await notice()).textContent).toContain("It is deleted in 23 hours.");
  });

  test("a failure of the server has it, also when only the demo still answers", async () => {
    const { server } = start("/acme", { user: visitor });
    server.on("GET /api/v1/workspaces/acme", () => problem(500, "internal_error"));
    await heading("Something went wrong on our end");
    expect((await notice()).textContent).toContain("It is deleted in 23 hours.");
  });

  test("the page stays as it is without a demo, and when nobody can tell", async () => {
    const { server } = start("/setup/no/such/page");
    await heading("This page wandered off");
    await waitFor(() => expect(server.asked("GET /api/v1/demo")).toHaveLength(1));
    expect(screen.queryByRole("complementary", { name: "Demo" })).toBeNull();
    cleanup();
    const failing = start("/acme", { user: visitor });
    for (const path of ["instance", "demo", "me"]) failing.server.on(`GET /api/v1/${path}`, () => problem(500, "internal_error"));
    await heading("Something went wrong on our end");
    expect(screen.queryByRole("complementary", { name: "Demo" })).toBeNull();
  });
});

// E18-REQ-07
describe("without a free place", () => {
  test.each([
    [503, "demos_full", "Many people are trying Pacetion right now. Try again in 20 minutes, or install it on your own server."],
    [429, "too_many_demos", "Many people are trying Pacetion from your network. Try again in 35 minutes, or install it on your own server."],
  ])("%i says when to try again", async (status, code, detail) => {
    const { server } = start("/");
    let free = false;
    server.on("POST /api/v1/demo", () => {
      if (!free) return problem(status, code, detail);
      server.state.user = visitor;
      return { status: 201, body: { expires_at: inHours(24), workspace_slug: "acme", project: "WEB" } };
    });
    await heading("Try Pacetion");
    await press("Open the demo");
    await heading("All demos are in use");
    expect(screen.getByText(detail)).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    free = true;
    await press("Try again");
    await heading("Work items");
  });

  test("another failure is not called a limit", async () => {
    const { server } = start("/");
    server.on("POST /api/v1/demo", () => problem(500, "internal_error", "Something went wrong. Try again in a minute."));
    await heading("Try Pacetion");
    await press("Open the demo");
    expect((await screen.findByRole("alert")).textContent).toBe("Couldn't open the demoSomething went wrong. Try again in a minute.");
    expect(screen.getByRole("heading", { name: "Try Pacetion" })).toBeTruthy();
  });
});

// E18-REQ-01
describe("pages about accounts", () => {
  test.each(["/sign-in", "/setup", "/create-workspace", "/forgot-password", "/reset-password/abc", "/invite/abc", "/join/abc", "/sign-in/sso/failed", "/acme/projects/WEB"])("%s leads to the front page", async (path) => {
    const { app } = start(path);
    await heading("Try Pacetion");
    expect(app.path()).toBe("/");
  });

  test("without demo mode, nothing of it is there", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open("/");
    await heading("Welcome to Acme");
    expect(screen.queryByRole("complementary", { name: "Demo" })).toBeNull();
    expect(server.asked("GET /api/v1/demo")).toEqual([]);
  });
});

// E18-REQ-06
describe("what the mode turns off is not offered", () => {
  test("files of a work item", async () => {
    start("/acme/work-items/WEB-1", { user: visitor });
    await heading("Fix the header");
    await screen.findByRole("button", { name: "Mention someone" });
    expect(screen.queryByRole("button", { name: "Attach files" })).toBeNull();
    await waitFor(() => expect(screen.queryByRole("region", { name: "Attachments" })).toBeNull());
    expect(screen.queryByLabelText("Files", { selector: "input" })).toBeNull();
  });

  test("in the settings", async () => {
    start("/acme/settings/members", { user: visitor });
    await heading("Members & roles");
    await screen.findByText("You");
    await screen.findByRole("link", { name: "Website" }); // whoever manages a project could import into it
    expect(screen.queryByRole("link", { name: "Import & export" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Leave workspace", hidden: true })).toBeNull();
  });

  test("on the pages about the account", async () => {
    start("/acme/settings/profile", { user: visitor });
    await heading("Personal details");
    expect(screen.queryByRole("heading", { name: "Photo" })).toBeNull();
    cleanup();
    start("/acme/settings/security", { user: visitor, sessions: [session("s1", { current: true, provider: "demo" })] });
    await screen.findByText("Active now");
    expect(screen.queryByRole("heading", { name: "Password" })).toBeNull();
  });

  test("an import has no page, and an empty project does not lead to one", async () => {
    start("/acme/settings/import-export", { user: visitor });
    await heading("This page wandered off");
    cleanup();
    start("/acme/projects/WEB/work-items", { user: visitor, workItems: [] });
    await heading("No work items yet");
    expect(screen.queryByRole("link", { name: "Import a CSV" })).toBeNull();
  });
});
