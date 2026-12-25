import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vitest";
import type { Invitation } from "../api/client";
import { heading, open, press } from "../test/open";
import { acme, fakeServer, problem, rafi, session } from "../test/server";
import * as elsewhere from "./leave";
import type { SAMLSettings } from "./queries";

vi.mock("./leave", () => ({ leave: vi.fn(), openWindow: vi.fn() }));

const page = "/acme/settings/saml";
const get = "GET /api/v1/instance/saml";
const put = "PUT /api/v1/instance/saml";
const startTest = "POST /api/v1/instance/saml/test";
const setSwitches = "PUT /api/v1/instance/saml/switches";
const start = "POST /api/v1/auth/saml/start";
const connect = "POST /api/v1/auth/saml/connect";

const first: SAMLSettings = {
  license: "active",
  version: 0,
  entity_id: "https://pacetion.acme.com/saml",
  acs_url: "https://pacetion.acme.com/api/v1/auth/saml/acs",
  https: true,
  metadata_url: "",
  metadata_xml: "",
  id_attribute: "",
  session_hours: 12,
  test: { state: "none" },
  tested: false,
  enabled: false,
  required: false,
  people: 0,
};
const saved: SAMLSettings = { ...first, version: 1, metadata_url: "https://idp.acme.com/metadata.xml" };
const passed: SAMLSettings = { ...saved, tested: true, test: { state: "passed", at: new Date().toISOString(), id: "maya.arif", email: "maya@acme.com", name: "Maya Arif" } };
const failed: SAMLSettings = { ...saved, test: { state: "failed", at: "2026-12-24T08:09:00Z", problem: "wrong_audience", text: "The answer is meant for another address: https://old.acme.com/saml." } };
const on: SAMLSettings = { ...passed, enabled: true, people: 18 };

/** An installation with paid features. `features` are those that everyone can see. */
function paidServer(settings: SAMLSettings | null, { user = rafi as typeof rafi | null, features = [] as string[] } = {}) {
  const server = fakeServer({ user, workspaces: [acme] });
  let stored = settings;
  const state = { features };
  server.on("GET /api/v1/instance", () => ({ body: { version: "0.1.0", edition: "enterprise", features: state.features, setup_required: false } }));
  server.on("GET /api/v1/instance/license", () => ({
    body: { state: settings?.license ?? "none", version: 1, valid_until: "2027-12-24T23:59:59Z", ends_soon: false, days_left: 0, features: [] },
  }));
  server.on(get, () => (stored ? { body: stored } : problem(403, "license_required", "This is a paid feature.")));
  return { ...server, store: (next: SAMLSettings) => (stored = next) };
}

const popup = { goTo: vi.fn(), close: vi.fn() };
beforeEach(() => {
  vi.mocked(elsewhere.leave).mockReset();
  vi.mocked(elsewhere.openWindow).mockReset().mockReturnValue(popup);
  popup.goTo.mockReset();
  popup.close.mockReset();
  sessionStorage.clear();
});

const step = (name: string) => within(screen.getByRole("region", { name }));
const url = () => screen.getByLabelText<HTMLInputElement>("Metadata URL");
const xml = () => screen.getByLabelText<HTMLTextAreaElement>("Or metadata XML");
const show = () => screen.getByRole<HTMLInputElement>("switch", { name: "Show “Continue with SSO” on the sign-in page" });
const require = () => screen.getByRole<HTMLInputElement>("switch", { name: "Require SSO" });

describe("the SAML page", () => {
  test("explains that it needs a license", async () => {
    paidServer(null);
    open(page);
    await heading("SAML sign-in needs a license");
    expect(screen.getByRole("link", { name: "Go to License" }).getAttribute("href")).toBe("/acme/settings/license");
    expect(screen.queryByRole("switch")).toBeNull();
    expect(screen.queryByRole("region", { name: "Status" })).toBeNull();
  });

  test("does not exist for others", async () => {
    paidServer(first, { user: { ...rafi, is_instance_admin: false } });
    open(page);
    await heading("This page wandered off");
  });

  test("saves, tests in another window and shows what came back", async () => {
    const server = paidServer(first);
    server.on(put, () => {
      server.store(saved);
      return { body: saved };
    });
    server.on(startTest, () => ({ body: { url: "https://idp.acme.com/sso?SAMLRequest=x" } }));
    open(page);
    await heading("SAML sign-in");
    expect(screen.getByLabelText<HTMLInputElement>("Entity ID").value).toBe(first.entity_id);
    expect(screen.getByLabelText<HTMLInputElement>("Sign-in URL (ACS)").value).toBe(first.acs_url);
    expect(step("Status").getByText("Not yet")).toBeTruthy();
    expect(show().disabled && require().disabled).toBe(true);

    await press("Save and test");
    expect(screen.getByText("Enter the metadata URL, or paste the XML below.")).toBeTruthy();
    await userEvent.type(url(), saved.metadata_url);
    await userEvent.type(xml(), "<x/>");
    await press("Save and test");
    expect(screen.getByText("Use the URL or the XML, not both. Empty the other one.")).toBeTruthy();
    expect(elsewhere.openWindow).not.toHaveBeenCalled();
    await userEvent.clear(xml());
    await userEvent.selectOptions(screen.getByLabelText("Sign people out after"), "8 hours");
    await press("Save and test");

    expect(await screen.findByText("Sign in with your company account in the other window.")).toBeTruthy();
    expect(server.sent(put)).toEqual([{ version: 0, metadata_url: saved.metadata_url, metadata_xml: "", id_attribute: "", session_hours: 8 }]);
    expect(server.sent(startTest)).toEqual([{ version: 1, target: page }]);
    expect(popup.goTo).toHaveBeenCalledWith("https://idp.acme.com/sso?SAMLRequest=x");

    server.store(passed);
    const result = within(await screen.findByRole("region", { name: "Result of the test" }, { timeout: 20_000 }));
    expect(result.getByText("Test passed")).toBeTruthy();
    expect(result.getByText(/^Today \d\d:\d\d$/)).toBeTruthy();
    for (const value of ["maya.arif", "maya@acme.com", "Maya Arif"]) expect(result.getByText(value)).toBeTruthy();
    expect(show().disabled || require().disabled).toBe(false);
  });

  test("says why the test failed", async () => {
    paidServer(failed);
    open(page);
    const result = within(await screen.findByRole("region", { name: "Result of the test" }));
    expect(result.getByText("Test failed")).toBeTruthy();
    expect(result.getByText(/^24 Dec 2026/)).toBeTruthy();
    expect(result.getByText(/https:\/\/old\.acme\.com\/saml/)).toBeTruthy();
    expect(step("Status").getByText("Failed")).toBeTruthy();
    expect(show().disabled).toBe(true);
    expect(screen.queryByLabelText("Attribute with the ID of a person")).toBeNull();
  });

  test("offers an attribute when there is no ID", async () => {
    paidServer({ ...failed, test: { ...failed.test, problem: "no_persistent_id" } });
    open(page);
    expect(await screen.findByLabelText("Attribute with the ID of a person")).toBeTruthy();
  });

  test("waits for the test of a new connection, although an earlier one has a result", async () => {
    const old = { ...failed, version: 3, test: { ...failed.test, problem: "no_persistent_id" } };
    const server = paidServer(old);
    const next: SAMLSettings = { ...saved, version: 4, id_attribute: "employee" };
    server.on(put, () => {
      server.store(next);
      return { body: next };
    });
    server.on(startTest, () => ({ body: { url: "https://idp.acme.com/sso?SAMLRequest=x" } }));
    open(page);
    await userEvent.type(await screen.findByLabelText("Attribute with the ID of a person"), "employee");
    await press("Save and test");
    expect(await screen.findByText("Sign in with your company account in the other window.")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Result of the test" })).toBeNull();

    server.store({ ...passed, version: 4, id_attribute: "employee" });
    const result = within(await screen.findByRole("region", { name: "Result of the test" }, { timeout: 20_000 }));
    expect(result.getByText("Test passed")).toBeTruthy();
    expect(screen.queryByText("Sign in with your company account in the other window.")).toBeNull();
  });

  test("closes the window and explains when something is wrong with the metadata", async () => {
    const server = paidServer(saved);
    server.on(put, () => problem(422, "validation_failed", "Check the highlighted fields.", { errors: [{ location: "body.metadata_url", message: "This address is in a private network." }] }));
    open(page);
    await heading("SAML sign-in");
    await press("Save and test");
    expect(await screen.findByText("This address is in a private network.")).toBeTruthy();
    expect(url().getAttribute("aria-invalid")).toBe("true");
    expect(popup.close).toHaveBeenCalled();
    expect(popup.goTo).not.toHaveBeenCalled();
  });

  test("asks to allow pop-ups before it saves anything", async () => {
    vi.mocked(elsewhere.openWindow).mockReturnValue(null);
    const server = paidServer(saved);
    open(page);
    await heading("SAML sign-in");
    await press("Save and test");
    expect(await screen.findByText("Your browser blocked the test window")).toBeTruthy();
    expect(server.sent(put)).toEqual([]);
  });

  // INV-5
  test("shows what somebody else saved instead of overwriting it", async () => {
    const theirs = { ...saved, version: 5, metadata_url: "https://other.acme.com/metadata.xml" };
    const server = paidServer(saved);
    server.on(put, () => problem(409, "version_conflict", "Someone else changed these settings in the meantime.", { current: theirs }));
    open(page);
    await heading("SAML sign-in");
    server.store(theirs);
    await press("Save and test");
    expect(await screen.findByText("Someone else changed these settings in the meantime.")).toBeTruthy();
    expect(url().value).toBe(theirs.metadata_url);
    await press("Save and test");
    await waitFor(() => expect(server.sent(put)).toHaveLength(2));
    expect(server.sent(put)).toMatchObject([{ version: 1 }, { version: 5 }]);
  });

  test("turns SSO on, requires it, and turns all of it off", async () => {
    const server = paidServer(passed);
    server.on(setSwitches, ({ body }) => {
      const { enabled, required, version } = body as SAMLSettings;
      const next = { ...passed, enabled, required, version: version + 1 };
      server.store(next);
      return { body: next };
    });
    open(page);
    await heading("SAML sign-in");
    await userEvent.click(show());
    await waitFor(() => expect(show().checked).toBe(true));
    await userEvent.click(require());
    await waitFor(() => expect(require().checked).toBe(true));
    await userEvent.click(show());
    await waitFor(() => expect(show().checked || require().checked).toBe(false));
    await userEvent.click(require()); // which needs the other one
    await waitFor(() => expect(show().checked && require().checked).toBe(true));
    expect(server.sent(setSwitches)).toEqual([
      { version: 1, enabled: true, required: false },
      { version: 2, enabled: true, required: true },
      { version: 3, enabled: false, required: false },
      { version: 4, enabled: true, required: true },
    ]);
  });

  test("locks everything but turning off when the license has ended", async () => {
    paidServer({ ...on, license: "ended", required: true });
    open(page);
    expect(await screen.findByText("Your license ended on 24 Dec 2027")).toBeTruthy();
    expect(screen.getByText("The license has ended, so these settings are locked.")).toBeTruthy();
    expect(url().matches(":disabled")).toBe(true);
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "Save and test" }).disabled).toBe(true);
    expect(show().disabled || require().disabled).toBe(false);
    expect(step("Status").getByText("18")).toBeTruthy();
  });

  test("cannot be turned on without https", async () => {
    paidServer({ ...passed, https: false });
    open(page);
    expect(await screen.findByText("SAML needs https")).toBeTruthy();
    expect(show().disabled && require().disabled).toBe(true);
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "Save and test" }).disabled).toBe(true);
  });
});

const sso = () => screen.findByRole("button", { name: "Continue with SSO" });
const password = () => screen.getByLabelText<HTMLInputElement>("Password", { selector: "input" });
const offer = (...features: string[]) => {
  const server = paidServer(on, { user: null, features });
  server.on(start, () => ({ body: { url: "https://idp.acme.com/sso?SAMLRequest=y" } }));
  return server;
};

describe("signing in with SSO", () => {
  test("is not offered before it is turned on", async () => {
    offer();
    open("/sign-in");
    await heading("Welcome back");
    expect(screen.queryByRole("button", { name: "Continue with SSO" })).toBeNull();
  });

  test("leaves for the identity provider and remembers the page", async () => {
    const server = offer("saml");
    open("/sign-in?next=/acme/projects");
    expect(screen.queryByLabelText("Email")).toBeNull();
    await userEvent.click(await sso());
    expect(screen.getByLabelText("Email")).toBeTruthy(); // a password works, too
    await waitFor(() => expect(elsewhere.leave).toHaveBeenCalledWith("https://idp.acme.com/sso?SAMLRequest=y"));
    expect(server.sent(start)).toEqual([{ target: "/acme/projects" }]);
  });

  test("says when it cannot start", async () => {
    const server = offer("saml");
    server.on(start, () => problem(409, "saml_off", "Signing in with SSO is turned off. Use your password."));
    open("/sign-in");
    await userEvent.click(await sso());
    expect(await screen.findByText("Signing in with SSO is turned off. Use your password.")).toBeTruthy();
  });

  // E15-REQ-07
  test("comes first when it is required, and leads back from a password", async () => {
    const server = offer("saml", "saml_required");
    server.on("POST /api/v1/auth/login", () => problem(403, "sso_required", "Your organization signs in with SSO."));
    open("/sign-in");
    await sso();
    expect(screen.getByText("Sign in with your company account to continue.")).toBeTruthy();
    expect(screen.queryByLabelText("Email")).toBeNull();
    await press("Sign in with a password");
    expect(screen.queryByRole("button", { name: "Continue with SSO" })).toBeNull();
    await userEvent.type(screen.getByLabelText("Email"), "maya@acme.com");
    await userEvent.type(screen.getByLabelText("Password", { selector: "input" }), "a password");
    await press("Sign in");
    expect(await screen.findByText("Your organization signs in with SSO.")).toBeTruthy();
    expect(await sso()).toBeTruthy();
  });

  const invitation: Invitation = { kind: "invite", workspace_name: "Acme", workspace_slug: "acme", workspace_description: "", role: "member", email: "dina@acme.com", invited_by: "Rafi", expires_at: "2027-01-01T00:00:00Z" };

  test("works from an invite, whose address stays in this tab", async () => {
    const server = offer("saml", "saml_required");
    server.on("POST /api/v1/invites/lookup", () => ({ body: invitation }));
    open("/invite/secret-token");
    await heading("Join Acme");
    expect(screen.queryByLabelText("Password")).toBeNull();
    await userEvent.click(await sso());
    await waitFor(() => expect(elsewhere.leave).toHaveBeenCalled());
    expect(server.sent(start)).toEqual([{ target: "/sign-in/sso/back" }]);
    const app = open("/sign-in/sso/back");
    await waitFor(() => expect(app.path()).toBe("/invite/secret-token"));
  });

  test("connects an account with its password", async () => {
    const server = offer("saml");
    let answer = problem(403, "wrong_password", "This is not the password of that account.");
    server.on(connect, () => answer);
    const app = open("/sign-in/sso/connect#email=maya%40acme.com");
    await heading("Connect your account");
    expect(screen.getByText(/^maya@acme\.com already has a Pacetion account\./)).toBeTruthy();
    await press("Connect and sign in");
    expect(screen.getByText("Enter your password.")).toBeTruthy();
    await userEvent.type(password(), "wrong");
    await press("Connect and sign in");
    expect(await screen.findByText("This is not the password of that account.")).toBeTruthy();
    expect(password().value).toBe("");

    answer = { body: { target: "/acme/projects" } };
    server.on(connect, () => {
      server.state.user = rafi;
      return answer;
    });
    await userEvent.type(password(), "right");
    await press("Connect and sign in");
    await waitFor(() => expect(app.path()).toBe("/acme/projects"));
    expect(server.sent(connect)).toEqual([{ password: "wrong" }, { password: "right" }]);
  });

  test.each([
    ["no_invite", "You need an invite first", /nobody has invited maya@acme\.com to a workspace yet/],
    ["denied", "Your company account can't be used", /may be turned off/],
    ["taken", "This account is already connected", /maya@acme\.com.*has no password yet, choose “Forgot password\?”/],
    ["expired", "This sign-in is no longer valid", /try again/],
    ["no_email", "We don't know who you are yet", /email address/],
    ["refused", "Couldn't sign you in", /Try again/],
    ["constructor", "Couldn't sign you in", /Try again/],
  ])("explains the refusal %s", async (reason, title, text) => {
    offer("saml");
    open(`/sign-in/sso/refused#email=maya%40acme.com&reason=${reason}`);
    await heading(title);
    expect(screen.getByText(text)).toBeTruthy();
    expect(screen.getByRole("link", { name: "Back to sign in" }).getAttribute("href")).toBe("/sign-in");
  });

  test("leads somebody without a password to one", async () => {
    offer("saml");
    open("/sign-in/sso/refused#reason=taken");
    await heading("This account is already connected");
    await userEvent.click(screen.getByRole("link", { name: "Forgot password?" }));
    await heading("Reset your password");
  });

  test("has no other pages", async () => {
    offer("saml");
    await act(async () => void open("/sign-in/sso/toString"));
    await heading("This page wandered off");
  });
});

test("the Security page tells how somebody signed in", async () => {
  const server = paidServer(on, { user: { ...rafi, has_password: false } });
  server.state.sessions = [session("s1", { current: true, provider: "saml" }), session("s2")];
  open("/acme/settings/security");
  expect(await screen.findByText("SSO · Active now")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Change password" })).toBeNull();
  // Without email, only a command on the server makes a link.
  expect(screen.getByText("Not set. You sign in with SSO. To set one, ask the person who manages this server for a link.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Set a password" })).toBeNull();
});

test("the Security page sends a link to somebody without a password", async () => {
  const server = paidServer(on, { user: { ...rafi, has_password: false }, features: ["saml", "email"] });
  open("/acme/settings/security");
  await userEvent.click(await screen.findByRole("button", { name: "Set a password" }));
  expect(await screen.findByText(`An email with a link is on its way to ${rafi.email}.`)).toBeTruthy();
  expect(screen.getByText("Not set. You sign in with SSO.")).toBeTruthy();
  expect(server.sent("POST /api/v1/auth/forgot-password")).toEqual([{ email: rafi.email }]);
});

test("a new password that is only for connecting the account leads to SSO", async () => {
  const server = paidServer(on, { user: null, features: ["saml", "saml_required"] });
  server.on("POST /api/v1/auth/reset-password", () => ({ body: { sso_required: true } }));
  open("/reset-password/token");
  await heading("Choose a new password");
  await userEvent.type(screen.getByLabelText("New password", { selector: "input" }), "a brand new password");
  await userEvent.type(screen.getByLabelText("Confirm new password", { selector: "input" }), "a brand new password");
  await press("Save new password");
  await heading("Password saved");
  await userEvent.click(screen.getByRole("link", { name: "Go to sign in" }));
  expect(await sso()).toBeTruthy();
});

test("a reset link leads to SSO when a password is no longer enough", async () => {
  const server = paidServer(on, { user: null, features: ["saml", "saml_required"] });
  server.on("POST /api/v1/auth/reset-password/check", () => problem(403, "sso_required", ""));
  open("/reset-password/token");
  await heading("You don't need a password");
});
