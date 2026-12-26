import { act, cleanup, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, test, vi } from "vitest";
import type { Instance, Invitation, User } from "./api/client";
import { heading, open, press } from "./test/open";
import { acme, fakeServer, member, problem, rafi, session } from "./test/server";

const instance: Instance = { version: "0.1.0", edition: "core", features: ["clerk"], setup_required: false, max_file_bytes: 50 << 20, clerk: { publishable_key: "pk_test_Y2xlcmsuZXhhbXBsZSQ" } };
const maya: User = { ...rafi, id: "u2", name: "Maya", email: "maya@acme.com", is_instance_admin: false, has_password: false };

const unmount = (node: HTMLElement) => node.replaceChildren();

/** Stands for the script of Clerk, which its package finds in the window. Its form is a button that signs in. */
function fakeClerk({ signedIn = false, broken = false } = {}) {
  type Listener = (state: object) => void;
  const listeners = new Set<Listener>();
  const mounted: { form: string; props: { initialValues?: { emailAddress?: string }; appearance?: { elements?: object } } }[] = [];
  let count = 0;
  const newSession = () => ({ id: `sess_${++count}`, status: "active", lastActiveToken: { jwt: { claims: { sid: `sess_${count}`, sub: "user_1" } } }, getToken: () => Promise.resolve<string | null>(`token-${count}`) });
  let current = signedIn ? newSession() : null;
  const state = () => ({ client: {}, session: current, user: current && { id: "user_1" }, organization: null });
  const change = (next: typeof current) => {
    current = next;
    Object.assign(clerk, state());
    for (const tell of listeners) tell(state());
  };
  const mount = (form: string) => (node: HTMLElement, props: (typeof mounted)[number]["props"]) => {
    mounted.push({ form, props });
    const button = Object.assign(document.createElement("button"), { textContent: `Clerk ${form}` });
    button.addEventListener("click", () => act(() => change(newSession())));
    node.replaceChildren(button);
  };
  const signOut = vi.fn(async (afterwards: () => unknown) => {
    act(() => change(null));
    await afterwards();
  });
  const clerk = {
    loaded: false,
    ...state(),
    load: () => {
      if (broken) return Promise.reject(new Error("blocked"));
      clerk.loaded = true;
      return Promise.resolve();
    },
    addListener: (listener: Listener) => {
      listeners.add(listener);
      listener(state());
      return () => listeners.delete(listener);
    },
    mountSignIn: mount("sign-in"),
    mountSignUp: mount("sign-up"),
    unmountSignIn: unmount,
    unmountSignUp: unmount,
    __unstable__updateProps: () => {},
    signOut,
  };
  vi.stubGlobal("Clerk", clerk);
  return { mounted, signOut };
}

/** The cloud. Whoever Clerk vouches for is Maya. */
function start(path: string, initial: Parameters<typeof fakeServer>[0] & { created?: boolean } = {}) {
  const server = fakeServer({ workspaces: [], ...initial });
  server.on("GET /api/v1/instance", () => ({ body: instance }));
  server.on("POST /api/v1/auth/clerk", () => {
    server.state.user = maya;
    return { body: { created: initial.created ?? true } };
  });
  return { server, app: open(path) };
}

beforeEach(() => {
  sessionStorage.clear();
  localStorage.clear();
  vi.unstubAllGlobals();
});

describe("signing up", () => {
  // E17-REQ-02
  test("opens the page for the first workspace", async () => {
    fakeClerk();
    const { server, app } = start("/sign-up");
    await heading("Start with Pacetion");
    expect(screen.getByText("Free for small teams. No server and no card needed.")).toBeTruthy();
    expect(screen.getByText("Plan, track and ship. All in one place.")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Sign in" }).getAttribute("href")).toBe("/sign-in");
    await screen.findByRole("button", { name: "Clerk sign-up" });
    expect(screen.queryByRole("status", { name: "Loading" })).toBeNull();
    await press("Clerk sign-up");
    await heading("Create your workspace");
    expect(app.path()).toBe("/create-workspace");
    expect(server.sent("POST /api/v1/auth/clerk")).toEqual([{ token: "token-1" }]);
  });

  // E17-REQ-02: the invite does not go through Clerk
  test("from an invite joins its workspace", async () => {
    const clerk = fakeClerk();
    const { server, app } = start("/invite/abc123");
    const invitation: Invitation = { kind: "invite", workspace_name: "Acme", workspace_slug: "acme", workspace_description: "", role: "member", invited_by: "Rafi", email: maya.email, expires_at: "2027-01-01T00:00:00Z" };
    server.on("POST /api/v1/invites/lookup", () => ({ body: invitation }));
    server.on("POST /api/v1/invites/accept", () => {
      server.state.workspaces = [acme];
      return { body: acme };
    });
    await heading("Join Acme");
    expect(screen.queryByLabelText("Password")).toBeNull();
    screen.getByRole("link", { name: "Create account" }).click();
    await screen.findByRole("button", { name: "Clerk sign-up" });
    expect([app.path(), app.search()]).toEqual(["/sign-up", ""]);
    expect(clerk.mounted.at(-1)!.props.initialValues).toEqual({ emailAddress: maya.email });
    await press("Clerk sign-up");
    await heading("Welcome to Acme");
    expect(server.sent("POST /api/v1/invites/accept")).toEqual([{ token: "abc123" }]);
  });

  // Nobody joins a workspace that they have not been told about.
  test("from a link to an invite shows it first", async () => {
    fakeClerk();
    const { server, app } = start("/sign-in?next=/join/abc123");
    server.on("POST /api/v1/invites/lookup", () => problem(410, "invite_invalid"));
    await screen.findByRole("button", { name: "Clerk sign-in" });
    await press("Clerk sign-in");
    await heading("This invite no longer works");
    expect(app.path()).toBe("/join/abc123");
    expect(server.sent("POST /api/v1/invites/accept")).toEqual([]);
  });

  // E17-REQ-02: accounts are never connected by address
  test("with the address of another account is explained", async () => {
    const clerk = fakeClerk();
    const { server } = start("/sign-up");
    const detail = "maya@acme.com belongs to another way of signing in. Sign in the way you did before, or use another email.";
    server.on("POST /api/v1/auth/clerk", () => problem(409, "email_in_use", detail));
    await screen.findByRole("button", { name: "Clerk sign-up" });
    await press("Clerk sign-up");
    await heading("This email already has an account");
    expect(screen.getByText(detail)).toBeTruthy();
    await press("Sign in another way");
    await screen.findByRole("button", { name: "Clerk sign-up" });
    expect(clerk.signOut).toHaveBeenCalledOnce();
    await heading("Start with Pacetion");
  });
});

describe("signing in", () => {
  test("goes back to the page that was asked for", async () => {
    fakeClerk();
    const { server, app } = start("/acme/settings/members?tab=invites", { workspaces: [acme], created: false });
    await heading("Welcome back");
    expect([app.path(), app.search()]).toEqual(["/sign-in", ""]);
    expect(screen.queryByLabelText("Password")).toBeNull();
    await screen.findByRole("button", { name: "Clerk sign-in" });
    await press("Clerk sign-in");
    await heading("Members & roles");
    expect([app.path(), app.search()]).toEqual(["/acme/settings/members", "?tab=invites"]);
    expect(server.sent("POST /api/v1/invites/accept")).toEqual([]);
  });

  // E17-REQ-02: the next person on this browser is not signed in
  test("with a session that was ended here asks again", async () => {
    const clerk = fakeClerk({ signedIn: true });
    const { server } = start("/sign-in");
    server.on("POST /api/v1/auth/clerk", () => problem(401, "session_ended"));
    await screen.findByRole("button", { name: "Clerk sign-in" });
    expect(clerk.signOut).toHaveBeenCalledOnce();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("link", { name: "Sign up" })).toBeTruthy();
  });

  // E17-REQ-02: the server cannot end the session at Clerk without the one here
  test("asks again after signing out with a session that had expired", async () => {
    const clerk = fakeClerk({ signedIn: true });
    const { server, app } = start("/acme", { user: maya, workspaces: [acme], created: false });
    server.on("POST /api/v1/auth/logout", () => {
      server.state.user = null;
      return problem(401, "unauthenticated");
    });
    await heading("Welcome to Acme");
    await press("Account of Maya");
    await press("Log out");
    await screen.findByRole("button", { name: "Clerk sign-in" });
    expect(app.path()).toBe("/sign-in");
    expect(clerk.signOut).toHaveBeenCalledOnce();
    expect(server.sent("POST /api/v1/auth/clerk")).toEqual([]);
    // It is asked for once: whoever signs in now stays signed in.
    await press("Clerk sign-in");
    await heading("Welcome to Acme");
    expect(clerk.signOut).toHaveBeenCalledOnce();
  });

  // E17-REQ-03
  test("can be tried again while Clerk does not answer the server", async () => {
    fakeClerk({ signedIn: true });
    const { server } = start("/sign-in", { workspaces: [acme] });
    let failures = 1;
    server.on("POST /api/v1/auth/clerk", () => {
      if (failures-- > 0) return problem(503, "clerk_unavailable", "Signing in doesn't work right now. Try again in a minute.");
      server.state.user = maya;
      return { body: { created: false } };
    });
    expect((await screen.findByRole("alert")).textContent).toContain("Signing in doesn't work right now.");
    await press("Try again");
    await heading("Welcome to Acme");
  });

  test.each(["email_not_verified", "account_closed", "clerk_token_invalid"])("after %s, somebody else can sign in", async (code) => {
    const clerk = fakeClerk({ signedIn: true });
    const { server } = start("/sign-in");
    server.on("POST /api/v1/auth/clerk", () => problem(403, code, "Not with this one."));
    expect((await screen.findByRole("alert")).textContent).toContain("Not with this one.");
    await press("Use another account");
    await screen.findByRole("button", { name: "Clerk sign-in" });
    expect(clerk.signOut).toHaveBeenCalledOnce();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  test("says when the form of Clerk cannot be loaded", async () => {
    fakeClerk({ broken: true });
    vi.spyOn(console, "error").mockImplementation(() => {});
    start("/sign-in");
    expect((await screen.findByRole("alert")).textContent).toContain("Couldn't load the form");
  });
});

// E17-REQ-01
test.each(["/setup", "/forgot-password", "/reset-password/abc", "/sign-in/sso/connect"])("%s does not exist in the cloud", async (path) => {
  start(path);
  await heading("This page wandered off");
});

// E17-REQ-01: nobody here could add the license that it needs
test("the cloud has no audit log", async () => {
  const { server } = start("/acme/settings/audit-log", { user: maya, workspaces: [acme] });
  server.on("GET /api/v1/instance", () => ({ body: { ...instance, edition: "enterprise" } }));
  await heading("This page wandered off");
  cleanup();
  open("/acme/settings/general");
  await heading("General");
  expect(screen.queryByRole("link", { name: "Audit log" })).toBeNull();
  await press("Delete workspace");
  expect((await screen.findByRole("dialog")).textContent).toContain("For 90 days, our support can restore it.");
});

test("nobody has a password in the cloud", async () => {
  start("/acme/settings/security", { user: maya, workspaces: [acme], sessions: [session("s1", { current: true, provider: "clerk" })] });
  await heading("Active sessions");
  await screen.findByText("Active now");
  expect(screen.queryByRole("heading", { name: "Password" })).toBeNull();
  expect(screen.getByText("Keep an eye on where you're signed in.")).toBeTruthy();
});

// E17-REQ-04
test("a closed account stays with its name, and cannot get the workspace", async () => {
  const closed = member({ id: "u3", name: "Jon", email: "" }, "member");
  start("/acme/settings/members", { user: maya, workspaces: [acme], members: [member(maya, "owner"), closed] });
  expect(await screen.findByText("Jon")).toBeTruthy();
  expect(screen.getByText("Account closed")).toBeTruthy();
  cleanup();
  open("/acme/settings/general");
  await heading("General");
  await press("Transfer");
  expect((await screen.findByLabelText("New owner")).textContent).toBe("Choose a member");
  expect(await screen.findByText("Nobody else is in this workspace yet. Invite someone first.")).toBeTruthy();
});

// E17-REQ-01
describe("on a server of one's own", () => {
  test("there is no page to sign up", async () => {
    fakeServer();
    open("/sign-up");
    await heading("This page wandered off");
  });

  test("the sign-in page loads nothing of Clerk", async () => {
    const clerk = fakeClerk();
    fakeServer();
    open("/sign-in");
    await screen.findByLabelText("Password");
    expect(screen.getByText("Plan, track and ship. On your own server.")).toBeTruthy();
    await waitFor(() => expect(clerk.mounted).toEqual([]));
  });
});
