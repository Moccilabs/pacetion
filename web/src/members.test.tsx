import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import type { Invitation } from "./api/client";
import { heading, open, press } from "./test/open";
import { acme, acmeAs, fakeServer, invite, member, permissions, problem, rafi } from "./test/server";

const dina = member({ id: "u2", name: "Dina Kusuma", email: "dina@company.com" }, "member");
const bayu = member({ id: "u3", name: "Bayu Santoso", email: "bayu@partner.com" }, "guest");
const everyone = [member(rafi, "owner"), dina, bayu];
/** The row of a member or an invite. A name is also in the account menu, so the table comes first. */
const rowOf = async (text: string) => {
  const list = within((await screen.findAllByRole("table"))[0]!);
  return (await list.findByText(text)).closest("tr")!;
};
const dead = () => problem(410, "invite_invalid", "This invite no longer works.");
const dialog = () => within(screen.getByRole("dialog", { name: /./ }));

describe("inviting", () => {
  test("without SMTP the form hands out links and never speaks of sending", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    const app = open("/acme/onboarding/invite");
    await heading("Invite your team");
    expect(screen.getByRole("button", { name: "Create invite links" })).toHaveProperty("disabled", true);
    await userEvent.type(screen.getByLabelText("Email address 1"), "dina@company.com");
    await userEvent.type(screen.getByLabelText("Email address 3"), "bayu@partner.com");
    await userEvent.selectOptions(screen.getByLabelText("Role 3"), "guest");
    await press("Create 2 invite links");

    await heading("Share the invite links");
    expect(server.sent("POST /api/v1/workspaces/acme/invites")).toEqual([
      { invites: [{ email: "dina@company.com", role: "member" }, { email: "bayu@partner.com", role: "guest" }] },
    ]);
    expect(screen.getByLabelText("Invite link for dina@company.com")).toHaveProperty("value", "http://localhost:3000/invite/token-of-dina");
    expect(document.body.textContent).toContain("Email isn't set up on this server.");
    expect(document.body.textContent).not.toMatch(/\bsen[dt]\b/i);
    await userEvent.click(screen.getByRole("link", { name: "Continue" }));
    await heading("Acme is ready");
    expect(app.path()).toBe("/acme/onboarding/start");
  });

  test("with SMTP the invites are sent and the next step opens", async () => {
    fakeServer({ user: rafi, workspaces: [acme], sendsEmail: true });
    open("/acme/onboarding/invite");
    await heading("Invite your team");
    await userEvent.type(screen.getByLabelText("Email address 1"), "dina@company.com");
    await userEvent.click(await screen.findByRole("button", { name: "Send 1 invite" }));
    await heading("Acme is ready");
  });

  test("a wrong address is marked at its own row, whoever finds it", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open("/acme/onboarding/invite");
    await heading("Invite your team");
    const second = screen.getByLabelText("Email address 2");
    await userEvent.type(second, "nobody");
    await press("Create 1 invite link");
    await screen.findByText("Enter a valid email address.");
    expect(document.activeElement).toBe(second);
    expect(server.sent("POST /api/v1/workspaces/acme/invites")).toEqual([]);

    server.on("POST /api/v1/workspaces/acme/invites", () =>
      problem(422, "validation_failed", "", { errors: [{ location: "body.invites[0].email", message: "already a member" }] }),
    );
    await userEvent.type(second, "@company.com");
    await press("Create 1 invite link");
    await screen.findByText("Already a member.");
    expect(second.getAttribute("aria-invalid")).toBe("true");
  });

  test("only an owner can invite owners, and members cannot open the step", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("admin")] });
    open("/acme/onboarding/invite");
    await heading("Invite your team");
    expect(within(screen.getByLabelText("Role 1")).queryByRole("option", { name: "Owner" })).toBeNull();
  });

  test("a member is led away from the step", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("member")] });
    open("/acme/onboarding/invite");
    await heading("Welcome to Acme");
  });
});

describe("members", () => {
  test("an owner sees everyone, and changes a role", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], members: everyone });
    open("/acme/settings/members");
    await heading("Members & roles");
    const own = within(await rowOf("Rafi Pratama"));
    expect(own.getByText("You")).toBeTruthy();
    expect(own.queryByRole("combobox")).toBeNull();
    expect(within(await rowOf("Bayu Santoso")).getByText("External")).toBeTruthy();

    await userEvent.selectOptions(screen.getByLabelText("Role of Dina Kusuma"), "guest");
    await waitFor(() => expect(screen.getByLabelText("Role of Dina Kusuma")).toHaveProperty("value", "guest"));
    expect(server.sent("PATCH /api/v1/workspaces/acme/members/u2")).toEqual([{ role: "guest", version: 1 }]);
    await waitFor(async () => expect(within(await rowOf("Dina Kusuma")).getByText("External")).toBeTruthy());
  });

  test("a refused change says why and shows the role again that still holds", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], members: everyone });
    server.on("PATCH /api/v1/workspaces/acme/members/u2", () => problem(409, "version_conflict", "Someone else changed this member."));
    open("/acme/settings/members");
    await userEvent.selectOptions(await screen.findByLabelText("Role of Dina Kusuma"), "admin");
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("Couldn't change the role of Dina Kusuma");
    expect(alert.textContent).toContain("Someone else changed this member.");
    await waitFor(() => expect(screen.getByLabelText("Role of Dina Kusuma")).toHaveProperty("value", "member"));
  });

  test("removing several people reports who could not be removed", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], members: everyone });
    server.on("DELETE /api/v1/workspaces/acme/members/u3", () => problem(500, "internal_error", "Something broke."));
    open("/acme/settings/members");
    await rowOf("Dina Kusuma");
    expect(screen.getByLabelText("Select Rafi Pratama")).toHaveProperty("disabled", true);
    await userEvent.click(screen.getByLabelText("Select everyone"));
    expect(screen.getByText("2 selected")).toBeTruthy();
    await press("Remove");
    await heading("Remove 2 members?");
    await userEvent.click(dialog().getByRole("button", { name: "Remove" }));

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("Couldn't remove 1 of 2 members");
    expect(alert.textContent).toContain("Bayu Santoso: Something broke.");
    await waitFor(() => expect(screen.queryByText("dina@company.com")).toBeNull());
    expect(screen.getByText("1 selected")).toBeTruthy();
  });

  test("removing an admin warns about the invites that end with it", async () => {
    const admin = member({ id: "u4", name: "Priya Nair", email: "priya@company.com" }, "admin");
    fakeServer({ user: rafi, workspaces: [acme], members: [...everyone, admin] });
    open("/acme/settings/members");
    await rowOf("Priya Nair");
    await userEvent.click(within(await rowOf("Dina Kusuma")).getByRole("button", { name: "Remove from workspace", hidden: true }));
    await heading("Remove Dina Kusuma?");
    expect(dialog().queryByText(/Pending invites/)).toBeNull();
    await userEvent.click(dialog().getByRole("button", { name: "Cancel" }));
    await userEvent.click(within(await rowOf("Priya Nair")).getByRole("button", { name: "Remove from workspace", hidden: true }));
    await heading("Remove Priya Nair?");
    expect(dialog().getByText(/open invites they could see stop working too. You can renew the invites under Pending invites/)).toBeTruthy();
    await userEvent.click(dialog().getByRole("button", { name: "Cancel" }));

    await userEvent.click(within(await rowOf("Rafi Pratama")).getByRole("button", { name: "Leave workspace", hidden: true }));
    await heading("Leave Acme?");
    expect(dialog().getByText(/Other admins can renew the invites under Pending invites/)).toBeTruthy();
  });

  test("the list can be searched and filtered by role", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], members: everyone });
    open("/acme/settings/members");
    await rowOf("Dina Kusuma");
    await userEvent.type(screen.getByLabelText("Search by name or email"), "partner");
    await waitFor(() => expect(screen.queryByText("Dina Kusuma")).toBeNull());
    expect(screen.getByText("Bayu Santoso")).toBeTruthy();
    await userEvent.selectOptions(screen.getByLabelText("Filter by role"), "admin");
    await screen.findByText("Nobody matches this search.");
    expect(server.calls.length).toBeGreaterThan(0);
  });

  test("a member sees the list and the roles, but nothing to change", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("member")], members: [member(rafi, "member"), dina] });
    open("/acme/settings/members?tab=invites");
    await rowOf("Dina Kusuma");
    await heading("Role permissions");
    expect(screen.queryByRole("button", { name: /Invite/ })).toBeNull();
    expect(screen.queryByRole("tab", { name: /Pending invites/ })).toBeNull();
    expect(screen.queryByLabelText("Role of Dina Kusuma")).toBeNull();
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(screen.queryByRole("button", { name: "Actions for Dina Kusuma" })).toBeNull();
  });

  test("a guest has no way to the list", async () => {
    fakeServer({ user: rafi, workspaces: [acmeAs("guest")] });
    open("/acme/settings/members");
    await heading("This page wandered off");
  });

  test("leaving leads to what is left", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acmeAs("member")], members: [member(rafi, "member"), dina] });
    server.on("DELETE /api/v1/workspaces/acme/members/u1", () => {
      server.state.workspaces = [];
      return { status: 204 };
    });
    const app = open("/acme/settings/members");
    await rowOf("Dina Kusuma");
    await userEvent.click(screen.getByRole("button", { name: "Leave workspace", hidden: true }));
    await heading("Leave Acme?");
    await userEvent.click(dialog().getByRole("button", { name: "Leave" }));
    await heading("Create your workspace");
    expect(app.path()).toBe("/create-workspace");
  });

  test("someone who was removed meanwhile no longer sees the page", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], members: everyone });
    open("/acme/settings/members");
    await rowOf("Dina Kusuma");
    server.state.workspaces = [];
    await userEvent.type(screen.getByLabelText("Search by name or email"), "x");
    await heading("This page wandered off");
  });
});

describe("pending invites", () => {
  test("show their links, and can be revoked", async () => {
    fakeServer({ user: rafi, workspaces: [acme], invites: [invite("dina@company.com"), invite("bayu@partner.com")] });
    open("/acme/settings/members?tab=invites");
    const row = within(await rowOf("dina@company.com"));
    expect(row.getByText("in 6 days")).toBeTruthy();
    expect(row.getByRole("button", { name: "Copy link for dina@company.com" })).toBeTruthy();
    await press("Revoke the invite for dina@company.com");
    await waitFor(() => expect(screen.queryByText("dina@company.com")).toBeNull());
    expect(screen.getByText("bayu@partner.com")).toBeTruthy();
  });

  test("can be searched and filtered, and an empty list says why", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme], invites: [invite("dina@company.com"), invite("bayu@partner.com", "guest")] });
    open("/acme/settings/members?tab=invites");
    await rowOf("dina@company.com");
    await userEvent.type(screen.getByLabelText("Search by email"), "partner");
    await waitFor(() => expect(screen.queryByText("dina@company.com")).toBeNull());
    expect(screen.getByText("bayu@partner.com")).toBeTruthy();
    expect(screen.getByRole("tab", { name: /^Pending invites ?2$/ })).toBeTruthy();
    await userEvent.selectOptions(screen.getByLabelText("Filter by role"), "admin");
    await screen.findByText("No invite matches this search.");
    server.state.invites = [];
    await userEvent.selectOptions(screen.getByLabelText("Filter by role"), "member");
    await screen.findByText(/^No pending invites/);
  });

  test("an expired one gets a new link", async () => {
    const old = { ...invite("dina@company.com"), expires_at: "2026-01-01T00:00:00Z" };
    const server = fakeServer({ user: rafi, workspaces: [acme], invites: [old] });
    server.on(`POST /api/v1/workspaces/acme/invites/${old.id}/renew`, () => {
      server.state.invites = [invite("dina@company.com")];
      return { body: server.state.invites[0] };
    });
    open("/acme/settings/members?tab=invites");
    await screen.findByText("Expired");
    await press("New link");
    await screen.findByText("in 6 days");
  });

  test("the invite dialog shows the links it made", async () => {
    fakeServer({ user: rafi, workspaces: [acme] });
    open("/acme/settings/members");
    await rowOf("Rafi Pratama");
    await press("Invite members");
    await userEvent.type(screen.getByLabelText("Email address 1"), "dina@company.com");
    await press("Create 1 invite link");
    await screen.findByLabelText("Invite link for dina@company.com");
    await press("Done");
    await rowOf("dina@company.com");
    expect(screen.queryByRole("dialog", { name: "Share the invite links" })).toBeNull();
  });
});

describe("the join link", () => {
  test("is also in the invite dialog, where it can be reset", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acme] });
    open("/acme/settings/members");
    await rowOf("Rafi Pratama");
    await press("Invite members");
    const link = await screen.findByLabelText("Join link");
    await waitFor(() => expect(link).toHaveProperty("value", "http://localhost:3000/join/team-token"));
    expect(screen.getByText(/Resetting ends the old link/)).toBeTruthy();
    await press("Reset link");
    await waitFor(() => expect(link).toHaveProperty("value", "http://localhost:3000/join/fresh-token"));
    expect(server.sent("POST /api/v1/workspaces/acme/join-link/reset")).toHaveLength(1);

    server.on("POST /api/v1/workspaces/acme/join-link/reset", () => problem(500, "internal_error", "Something broke."));
    await press("Reset link");
    expect((await screen.findByRole("alert")).textContent).toBe("Something broke.");
    expect(link).toHaveProperty("value", "http://localhost:3000/join/fresh-token");
  });
});

describe("joining", () => {
  const invitation: Invitation = {
    kind: "invite",
    workspace_name: "Acme",
    workspace_description: "",
    workspace_slug: "acme",
    role: "member",
    invited_by: "Rafi Pratama",
    email: "dina@company.com",
    expires_at: "2027-01-01T00:00:00Z",
  };

  test("a new person makes an account and lands in the workspace", async () => {
    const server = fakeServer();
    server.on("POST /api/v1/invites/lookup", () => ({ body: invitation }));
    server.on("POST /api/v1/auth/register", () => {
      server.state.user = { ...rafi, id: "u2", name: "Dina", email: "dina@company.com", is_instance_admin: false };
      server.state.workspaces = [{ ...acme, role: "member", permissions: permissions.member }];
      return { status: 201, body: server.state.user };
    });
    const app = open("/invite/some_Token");
    await heading("Join Acme");
    expect(screen.getByText("Rafi Pratama invited you to join Acme as a Member.")).toBeTruthy();
    expect(screen.getByLabelText("Email")).toHaveProperty("readOnly", true);
    await userEvent.type(screen.getByLabelText("Full name"), "Dina");
    await userEvent.type(screen.getByLabelText("Password"), "correct horse");
    await press("Create account and join");
    await heading("Welcome to Acme");
    expect(app.path()).toBe("/acme");
    expect(server.sent("POST /api/v1/auth/register")).toEqual([
      { token: "some_Token", email: "dina@company.com", name: "Dina", password: "correct horse" },
    ]);
  });

  test("someone signed in joins with one click", async () => {
    const server = fakeServer({ user: rafi });
    server.on("POST /api/v1/invites/lookup", () => ({ body: { ...invitation, email: undefined } }));
    server.on("POST /api/v1/invites/accept", () => {
      server.state.workspaces = [acme];
      return { body: acme };
    });
    open("/join/team_token");
    await userEvent.click(await screen.findByRole("button", { name: "Join Acme" }));
    await heading("Welcome to Acme");
    expect(server.sent("POST /api/v1/invites/accept")).toEqual([{ token: "team_token" }]);
  });

  test("an invite for another address says so", async () => {
    const server = fakeServer({ user: rafi });
    server.on("POST /api/v1/invites/lookup", () => ({ body: invitation }));
    open("/invite/some_Token");
    await heading("This invite is for someone else");
    expect(screen.queryByRole("button", { name: "Join Acme" })).toBeNull();
    await press("Log out");
    await heading("Join Acme");
  });

  test("a dead link says that it no longer works", async () => {
    const server = fakeServer();
    server.on("POST /api/v1/invites/lookup", dead);
    open("/invite/old");
    await heading("This invite no longer works");
  });

  test("a link that dies while the form is open turns into the same page", async () => {
    const server = fakeServer({ user: rafi });
    server.on("POST /api/v1/invites/lookup", () => ({ body: { ...invitation, email: rafi.email } }));
    open("/invite/some_Token");
    await screen.findByRole("button", { name: "Join Acme" });
    server.on("POST /api/v1/invites/lookup", dead);
    server.on("POST /api/v1/invites/accept", dead);
    await press("Join Acme");
    await heading("This invite no longer works");
  });
});
