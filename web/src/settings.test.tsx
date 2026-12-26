import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import themeScript from "../public/theme.js?raw";
import { heading, open, press } from "./test/open";
import { acme, acmeAs, fakeServer, member, problem, rafi, session } from "./test/server";

const dina = member({ id: "u2", name: "Dina Kusuma", email: "dina@company.com" }, "member");
const dialog = () => within(screen.getByRole("dialog", { name: /./ }));
const field = (label: string) => screen.getByLabelText<HTMLInputElement>(label);
const retype = async (label: string, text: string) => {
  await userEvent.clear(field(label));
  await userEvent.type(field(label), text);
};

/** Queries load again when someone comes back to the tab. */
const comeBack = () => window.dispatchEvent(new Event("visibilitychange"));

describe("the settings menu", () => {
  test.each([
    ["owner", ["Profile", "Preferences", "Notifications", "Security", "General", "Members", "Labels", "Integrations", "Import & export"], "/acme/settings/general"],
    ["admin", ["Profile", "Preferences", "Notifications", "Security", "General", "Members", "Labels", "Integrations", "Import & export"], "/acme/settings/general"],
    ["member", ["Profile", "Preferences", "Notifications", "Security", "Members", "Labels"], "/acme/settings/profile"],
    ["guest", ["Profile", "Preferences", "Notifications", "Security"], "/acme/settings/profile"],
  ] as const)("lists what an %s can open", async (role, pages, first) => {
    fakeServer({ user: rafi, workspaces: [acmeAs(role)] });
    const app = open("/acme");
    await heading("Welcome to Acme");
    await userEvent.click(screen.getByRole("link", { name: "Settings" }));
    await waitFor(() => expect(app.path()).toBe(first));
    const menu = within(await screen.findByRole("navigation", { name: "Settings" }));
    expect(menu.getAllByRole("link").map((link) => link.textContent).filter(Boolean)).toEqual(pages);
    expect(menu.getByRole("link", { current: "page" }).textContent).toBe(first.endsWith("general") ? "General" : "Profile");
  });

  test("the general page does not exist for members", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("member")] });
    open("/acme/settings/general");
    await heading("This page wandered off");
  });
});

describe("general", () => {
  test("saves the profile with the version that was read", async () => {
    const server = fakeServer({ user: rafi, workspaces: [{ ...acme, version: 7 }] });
    open("/acme/settings/general");
    await heading("General");
    await retype("Workspace name", " Acme Corp ");
    await userEvent.type(field("Description"), "We build things.");
    await press("Save changes");
    await screen.findByText("Saved. Everyone in the workspace sees the changes.");
    expect(server.sent("PATCH /api/v1/workspaces/acme")).toEqual([{ version: 7, name: "Acme Corp", slug: "acme", description: "We build things." }]);
    expect(field("Workspace name").value).toBe("Acme Corp");
    // The next change builds on the version that the server returned.
    await userEvent.selectOptions(field("Week starts on"), "sunday");
    await waitFor(() => expect(server.sent("PATCH /api/v1/workspaces/acme")[1]).toEqual({ version: 8, week_start: "sunday" }));
  });

  test("two quick changes are not a conflict with oneself", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open("/acme/settings/general");
    await heading("General");
    await Promise.all([userEvent.selectOptions(field("Default timezone"), "Asia/Jakarta"), userEvent.selectOptions(field("Week starts on"), "sunday")]);
    await waitFor(() => expect(server.state.workspaces[0]).toMatchObject({ version: 3, timezone: "Asia/Jakarta", week_start: "sunday" }));
    expect(screen.queryByRole("alert")).toBeNull();
  });

  test("a new URL moves the page", async () => {
    fakeServer({ user: rafi, workspaces: [acme] });
    const app = open("/acme/settings/general");
    await heading("General");
    await retype("Workspace URL", "Acme-Corp");
    await screen.findByText(/localhost:3000\/acme-corp is available/);
    await press("Save changes");
    await waitFor(() => expect(app.path()).toBe("/acme-corp/settings/general"));
    await heading("General");
    expect(field("Workspace URL").value).toBe("acme-corp");
  });

  test("a URL that someone else takes first is marked at its field", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    server.on("PATCH /api/v1/workspaces/acme", () => problem(409, "slug_taken", "This URL is already taken."));
    open("/acme/settings/general");
    await heading("General");
    await retype("Workspace URL", "free");
    await press("Save changes");
    await screen.findByText("This URL is already taken. Choose another one.");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  test("a refused change stays on the page until the user loads the latest version", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open("/acme/settings/general");
    await heading("General");
    Object.assign(server.state.workspaces[0]!, { name: "Acme Inc", description: "By Dina", version: 2 });
    await retype("Workspace name", "Acme Corp");
    await press("Save changes");

    const notice = await screen.findByRole("alert");
    expect(notice.textContent).toContain("Someone else changed these settings");
    expect(notice.textContent).toContain("Everyone in Acme already sees the newer version.");
    expect(field("Workspace name").value).toBe("Acme Corp");
    expect(server.state.workspaces[0]!.name).toBe("Acme Inc");
    // Trying again does not get around it, and keeps the text too.
    await press("Save changes");
    await waitFor(() => expect(server.sent("PATCH /api/v1/workspaces/acme")).toHaveLength(2));
    expect(field("Workspace name").value).toBe("Acme Corp");

    await press("Load latest");
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    expect(field("Workspace name").value).toBe("Acme Inc");
    expect(field("Description").value).toBe("By Dina");
    await retype("Workspace name", "Acme Corp");
    await press("Save changes");
    await screen.findByText(/^Saved\./);
    expect(server.state.workspaces[0]).toMatchObject({ name: "Acme Corp", description: "By Dina", version: 3 });
  });

  test("a URL that someone else changed is a conflict, not a missing page", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    const app = open("/acme/settings/general");
    await heading("General");
    Object.assign(server.state.workspaces[0]!, { slug: "acme-inc", version: 2 });
    await userEvent.type(field("Description"), "Typed for a while");
    await press("Save changes");
    await screen.findByText("Someone else changed these settings");
    expect(field("Description").value).toBe("Typed for a while");
    await press("Load latest");
    await waitFor(() => expect(app.path()).toBe("/acme-inc/settings/general"));
    expect(field("Workspace URL").value).toBe("acme-inc");
  });

  test("a new URL that the members card finds out about does not cost the typed text", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    const app = open("/acme/settings/general");
    await heading("General");
    await screen.findByText("1 member in this workspace.");
    await userEvent.type(field("Description"), "Typed for a while");
    // While the server cannot tell what happened, nothing happens to the page.
    server.on("GET /api/v1/workspaces", () => problem(500, "internal_error", "Something broke."));
    Object.assign(server.state.workspaces[0]!, { slug: "acme-inc", version: 2 });
    comeBack();
    await screen.findByText("Couldn't load the members");
    await waitFor(() => expect(server.sent("GET /api/v1/workspaces")).toHaveLength(1));
    expect(field("Description").value).toBe("Typed for a while");
    server.on("GET /api/v1/workspaces", () => ({ body: { items: server.state.workspaces } }));
    await press("Save changes");
    await screen.findByText("Someone else changed these settings");
    expect(field("Description").value).toBe("Typed for a while");
    await press("Load latest");
    await waitFor(() => expect(app.path()).toBe("/acme-inc/settings/general"));
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  });

  test.each([
    ["a refetch", async () => comeBack()],
    ["a role change", () => userEvent.selectOptions(field("Role of Dina Kusuma"), "admin")],
    [
      "a removal",
      async () => {
        await press("Actions for Dina Kusuma");
        await userEvent.click(screen.getByText("Remove from workspace"));
        await userEvent.click(dialog().getByRole("button", { name: "Remove" }));
      },
    ],
    [
      "a transfer",
      async () => {
        await press("Transfer");
        await userEvent.selectOptions(dialog().getByLabelText("New owner"), "u2");
        await userEvent.click(dialog().getByRole("button", { name: "Transfer ownership" }));
      },
    ],
    [
      "a deletion",
      async () => {
        await press("Delete workspace");
        await userEvent.type(dialog().getByLabelText("Type “Acme” to confirm"), "Acme");
        await userEvent.click(dialog().getByRole("button", { name: "Delete workspace" }));
      },
    ],
  ])("%s that meets a new URL is a conflict", async (_name, act) => {
    const server = fakeServer({ user: rafi, workspaces: [acme], members: [member(rafi, "owner"), dina] });
    open("/acme/settings/general");
    await screen.findByText("Dina Kusuma");
    await userEvent.type(field("Description"), "Typed for a while");
    Object.assign(server.state.workspaces[0]!, { slug: "acme-inc", version: 2 });
    await act();
    await screen.findByText("Someone else changed these settings");
    expect(field("Description").value).toBe("Typed for a while");
  });

  test("a refused role change keeps the typed text while the user may still edit", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], members: [member(rafi, "owner"), dina] });
    server.on("PATCH /api/v1/workspaces/acme/members/u2", () => problem(403, "forbidden", "You may not do this."));
    open("/acme/settings/general");
    await screen.findByText("Dina Kusuma");
    await userEvent.type(field("Description"), "Typed for a while");
    Object.assign(server.state.workspaces[0]!, acmeAs("admin"));
    await userEvent.selectOptions(field("Role of Dina Kusuma"), "admin");
    await waitFor(() => expect(screen.queryByText("Danger zone")).toBeNull());
    expect(field("Description").value).toBe("Typed for a while");
  });

  test("someone who was removed leaves the page", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open("/acme/settings/general");
    await screen.findByText("1 member in this workspace.");
    server.state.workspaces = [];
    comeBack();
    await heading("This page wandered off");
  });

  test("a preference that cannot be saved goes back to the newest version", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], members: [member(rafi, "owner"), dina] });
    server.on("PATCH /api/v1/workspaces/acme/members/u2", () => problem(403, "forbidden", "You may not do this."));
    server.on("PATCH /api/v1/workspaces/acme", () => problem(500, "internal_error", "Something broke."));
    open("/acme/settings/general");
    await screen.findByText("Dina Kusuma");
    // Loading the page again brings the change of someone else.
    Object.assign(server.state.workspaces[0]!, { week_start: "saturday", version: 2 });
    await userEvent.selectOptions(field("Role of Dina Kusuma"), "admin");
    await waitFor(() => expect(field("Week starts on").value).toBe("saturday"));
    await userEvent.selectOptions(field("Week starts on"), "sunday");
    await screen.findByText("Something broke.");
    expect(field("Week starts on").value).toBe("saturday");
  });

  test("a preference that cannot be saved shows what applies", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    server.on("PATCH /api/v1/workspaces/acme", () => problem(500, "internal_error", "Something broke."));
    open("/acme/settings/general");
    await heading("General");
    await userEvent.selectOptions(field("Week starts on"), "sunday");
    expect((await screen.findByRole("alert")).textContent).toContain("Something broke.");
    expect(field("Week starts on").value).toBe("monday");
  });

  test("invites one person and hands out the link", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open("/acme/settings/general");
    await heading("General");
    await userEvent.type(field("Invite by email"), "bayu@partner.com");
    await userEvent.selectOptions(field("Role of the new member"), "guest");
    await userEvent.click(within(screen.getByRole("region", { name: "Members" })).getByRole("button", { name: "Invite" }));
    await heading("Share the invite links");
    expect(server.sent("POST /api/v1/workspaces/acme/invites")).toEqual([{ invites: [{ email: "bayu@partner.com", role: "guest" }] }]);
    await press("Done");
    expect(field("Invite by email").value).toBe("");
  });

  test("only the owner sees the danger zone", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("admin")], members: [member(rafi, "admin"), dina] });
    open("/acme/settings/general");
    await heading("General");
    expect(screen.queryByText("Danger zone")).toBeNull();
    expect(screen.queryByRole("button", { name: "Delete workspace" })).toBeNull();
  });

  test("deleting needs the exact name", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    const app = open("/acme/settings/general");
    await heading("General");
    await press("Delete workspace");
    await heading("Delete workspace?");
    expect(dialog().getByText(/For 90 days, .* can restore it\./)).toBeTruthy();
    const button = dialog().getByRole("button", { name: "Delete workspace" });
    const input = dialog().getByLabelText("Type “Acme” to confirm");
    for (const wrong of ["acme", "Acm"]) {
      await userEvent.clear(input);
      await userEvent.type(input, `${wrong}{Enter}`);
      expect(button).toHaveProperty("disabled", true);
    }
    expect(server.sent("POST /api/v1/workspaces/acme/archive")).toEqual([]);
    await userEvent.clear(input);
    await userEvent.type(input, "Acme");
    await userEvent.click(button);
    await heading("Create your workspace");
    expect(app.path()).toBe("/create-workspace");
    expect(server.sent("POST /api/v1/workspaces/acme/archive")).toEqual([{ name: "Acme" }]);
  });

  test("handing over the workspace takes the danger zone away", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], members: [member(rafi, "owner"), dina] });
    open("/acme/settings/general");
    await heading("General");
    await press("Transfer");
    const confirm = dialog().getByRole("button", { name: "Transfer ownership" });
    expect(confirm).toHaveProperty("disabled", true);
    await dialog().findByRole("option", { name: /Dina/ });
    expect(dialog().queryByRole("option", { name: /Rafi/ })).toBeNull();
    await userEvent.selectOptions(dialog().getByLabelText("New owner"), "u2");
    await userEvent.click(confirm);
    await waitFor(() => expect(screen.queryByText("Danger zone")).toBeNull());
    expect(server.sent("POST /api/v1/workspaces/acme/transfer")).toEqual([{ user_id: "u2" }]);
  });
});

describe("profile", () => {
  test("saves name, title and timezone, and cancel takes back what was typed", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acmeAs("guest")] });
    open("/acme/settings/profile");
    await heading("Profile");
    expect(field("Email").readOnly).toBe(true);
    await retype("Full name", "Someone Else");
    await press("Cancel");
    expect(field("Full name").value).toBe("Rafi Pratama");
    await userEvent.type(field("Title"), "Product Lead ");
    await userEvent.selectOptions(field("Timezone"), "Asia/Jakarta");
    await press("Save changes");
    await screen.findByText("Saved.");
    expect(server.sent("PATCH /api/v1/me")).toEqual([{ title: "Product Lead", timezone: "Asia/Jakarta" }]);
    expect(within(screen.getByRole("region", { name: "Public profile" })).getByText("Product Lead · Jakarta")).toBeTruthy();
    await userEvent.clear(field("Full name"));
    await press("Save changes");
    await screen.findByText("Enter your name.");
    expect(server.sent("PATCH /api/v1/me")).toHaveLength(1);
  });
});

describe("a profile that was changed in another tab", () => {
  test("keeps what this tab did not touch", async () => {
    const server = fakeServer({ user: { ...rafi, timezone: "Asia/Tokyo" }, workspaces: [acme] });
    open("/acme/settings/profile");
    await heading("Profile");
    server.state.user!.timezone = "Asia/Jakarta";
    await userEvent.type(field("Title"), "Product Lead");
    await press("Save changes");
    await screen.findByText("Saved.");
    expect(server.sent("PATCH /api/v1/me")).toEqual([{ title: "Product Lead" }]);
    expect(field("Timezone").value).toBe("Asia/Jakarta");
  });
});

const shown = () => document.documentElement.dataset.theme;

/** What public/theme.js shows when the browser opens a page, before the app runs. */
const atReload = () => {
  delete document.documentElement.dataset.theme;
  // oxlint-disable-next-line no-implied-eval, no-new-func
  new Function(themeScript)();
  return shown();
};

describe("the theme", () => {
  afterEach(() => {
    localStorage.clear();
    delete document.documentElement.dataset.theme;
  });

  test("follows the account to a browser that has never seen it", async () => {
    fakeServer({ user: { ...rafi, theme: "dark" }, workspaces: [acme] });
    expect(atReload()).toBeUndefined();
    open("/acme");
    await heading("Welcome to Acme");
    expect(shown()).toBe("dark");
    expect(atReload()).toBe("dark");
  });

  test("changes at once, is saved, and is there before the first paint of the next visit", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open("/acme/settings/preferences");
    await heading("Preferences");
    expect(screen.getByRole("radio", { name: "System" })).toHaveProperty("checked", true);
    await userEvent.click(screen.getByRole("radio", { name: "Dark" }));
    expect(shown()).toBe("dark");
    await waitFor(() => expect(server.sent("PATCH /api/v1/me")).toEqual([{ theme: "dark" }]));
    await waitFor(() => expect(screen.getByRole("radio", { name: "Dark" })).toHaveProperty("checked", true));
    expect(atReload()).toBe("dark");
    await userEvent.click(screen.getByRole("radio", { name: "System" }));
    await waitFor(() => expect(server.state.user!.theme).toBe("system"));
    expect(atReload()).toBeUndefined();
  });

  test.each([
    ["saved", 200, "dark"],
    ["refused", 500, "system"],
  ] as const)("a first choice that is %s does not show over the second one", async (_name, status, before) => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    const refused = problem(500, "internal_error", "Something broke.");
    const held: (() => void)[] = [];
    server.on("PATCH /api/v1/me", async ({ body }) => {
      await new Promise<void>((resolve) => held.push(resolve));
      if (status !== 200 || (body as { theme: string }).theme === "light") return refused;
      server.state.user = { ...server.state.user!, theme: "dark" };
      return { body: server.state.user };
    });
    open("/acme/settings/preferences");
    await heading("Preferences");
    const seen: (string | undefined)[] = [];
    const observer = new MutationObserver(() => seen.push(shown()));
    await userEvent.click(screen.getByRole("radio", { name: "Dark" }));
    await userEvent.click(screen.getByRole("radio", { name: "Light" }));
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    held[0]!();
    await waitFor(() => expect(server.sent("PATCH /api/v1/me")).toEqual([{ theme: "dark" }, { theme: "light" }]));
    observer.disconnect();
    expect(new Set([...seen, shown()])).toEqual(new Set(["light"]));
    expect(screen.getByRole("radio", { name: "Light" })).toHaveProperty("checked", true);
    // When the second one fails too, the last saved one applies.
    held[1]!();
    await screen.findByRole("alert");
    expect(shown() ?? "system").toBe(before);
    await waitFor(() => expect(screen.getByRole("radio", { name: before === "dark" ? "Dark" : "System" })).toHaveProperty("checked", true));
  });

  test("goes back when it cannot be saved", async () => {
    const server = fakeServer({ user: { ...rafi, theme: "light" }, workspaces: [acme] });
    server.on("PATCH /api/v1/me", () => problem(500, "internal_error", "Something broke."));
    open("/acme/settings/preferences");
    await heading("Preferences");
    await userEvent.click(screen.getByRole("radio", { name: "Dark" }));
    expect((await screen.findByRole("alert")).textContent).toContain("Something broke.");
    expect(shown()).toBe("light");
    expect(screen.getByRole("radio", { name: "Light" })).toHaveProperty("checked", true);
  });
});

const input = (label: string) => dialog().getByLabelText<HTMLInputElement>(label);
const save = () => userEvent.click(dialog().getByRole("button", { name: "Change password" }));
const row = async (name: string) => within((await screen.findByRole("heading", { name })).closest("li")!);

describe("security", () => {
  test("changes the password, and explains a wrong one at its field", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    server.on("POST /api/v1/me/password", ({ body }) =>
      (body as { current_password: string }).current_password === "right password" ? { status: 204 } : problem(403, "wrong_password", "This is not your current password."),
    );
    open("/acme/settings/security");
    await heading("Security");
    await press("Change password");
    await userEvent.type(input("Current password"), "wrong password");
    await userEvent.type(input("New password"), "a new password");
    await userEvent.type(input("Confirm new password"), "another password");
    await save();
    await screen.findByText("The two passwords are not the same.");
    expect(server.sent("POST /api/v1/me/password")).toEqual([]);
    await userEvent.clear(input("Confirm new password"));
    await userEvent.type(input("Confirm new password"), "a new password");
    await save();
    await screen.findByText("This is not your current password.");
    await userEvent.clear(input("Current password"));
    await userEvent.type(input("Current password"), "right password");
    await save();
    await screen.findByText("Password changed. All other devices are signed out.");
    expect(server.sent("POST /api/v1/me/password").at(-1)).toEqual({ current_password: "right password", new_password: "a new password" });
    expect(screen.queryByRole("dialog", { name: "Change password" })).toBeNull();
  });

  test("lists the sessions, and signs one or all others out", async () => {
    const chrome = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36";
    const phone = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1";
    const server = fakeServer({
      user: rafi,
      workspaces: [acme],
      sessions: [
        session("s3", { user_agent: phone, last_used_at: new Date(Date.now() - 2 * 3_600_000).toISOString() }),
        session("s2"),
        session("s1", { user_agent: chrome, current: true }),
      ],
    });
    server.on("DELETE /api/v1/me/sessions/s3", () => {
      server.state.sessions = server.state.sessions.filter(({ id }) => id !== "s3");
      return { status: 204 };
    });
    open("/acme/settings/security");
    expect((await row("Chrome on macOS")).getByText("This device")).toBeTruthy();
    expect((await row("Chrome on macOS")).queryByRole("button")).toBeNull();
    expect((await row("Safari on iPhone")).getByText("Last used 2 hours ago")).toBeTruthy();
    expect(await row("Unknown device")).toBeTruthy();
    await press("Sign out Safari on iPhone");
    await waitFor(() => expect(screen.queryByRole("heading", { name: "Safari on iPhone" })).toBeNull());
    await press("Sign out all others");
    await waitFor(() => expect(screen.queryByRole("heading", { name: "Unknown device" })).toBeNull());
    expect(await row("Chrome on macOS")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Sign out all others" })).toBeNull();
  });
});

const dead = () => problem(410, "reset_invalid", "This link has expired.");

describe("a forgotten password", () => {
  test("without SMTP the page says who can help", async () => {
    fakeServer();
    open("/sign-in");
    await heading("Welcome back");
    await userEvent.click(screen.getByRole("link", { name: "Forgot password?" }));
    await heading("Reset your password");
    expect(document.body.textContent).toContain("Ask the admin of this installation for a reset link.");
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  test("with SMTP it sends a link, and does not tell whether the account exists", async () => {
    const server = fakeServer({ sendsEmail: true });
    open("/forgot-password");
    await heading("Reset your password");
    await press("Send reset link");
    await screen.findByText("Enter your email.");
    await userEvent.type(field("Email"), " rafi@company.com ");
    await press("Send reset link");
    await heading("Check your email");
    expect(document.body.textContent).toContain("If rafi@company.com has an account");
    expect(server.sent("POST /api/v1/auth/forgot-password")).toEqual([{ email: "rafi@company.com" }]);
  });

  test("a link sets a new password, which then has to be used to sign in", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    const app = open("/reset-password/some_Token");
    await heading("Choose a new password");
    await userEvent.type(field("New password"), "short");
    await press("Save new password");
    expect(screen.getAllByText(/at least 10 characters\.$/i)).toHaveLength(1);
    await retype("New password", "a brand new password");
    await userEvent.type(field("Confirm new password"), "a brand new password");
    await press("Save new password");
    await heading("Password changed");
    expect(server.sent("POST /api/v1/auth/reset-password")).toEqual([{ token: "some_Token", password: "a brand new password" }]);
    await userEvent.click(screen.getByRole("link", { name: "Go to sign in" }));
    await heading("Welcome back");
    expect(app.path()).toBe("/sign-in");
  });

  test("a dead link leads to a new one, also when it dies while the page is open", async () => {
    const server = fakeServer();
    open("/reset-password/some_Token");
    await heading("Choose a new password");
    server.on("POST /api/v1/auth/reset-password", dead);
    server.on("POST /api/v1/auth/reset-password/check", dead);
    await userEvent.type(field("New password"), "a brand new password");
    await userEvent.type(field("Confirm new password"), "a brand new password");
    await press("Save new password");
    await heading("This link no longer works");
    await userEvent.click(screen.getByRole("link", { name: "Get a new link" }));
    await heading("Reset your password");
  });
});
