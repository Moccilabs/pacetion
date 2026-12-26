import { vi } from "vitest";
import type { Instance, Invite, Label, LatestActivity, Member, Notification, References, Session, User, Workspace } from "../api/client";
import { answerHome } from "./home";
import { answerInbox, changed, settings } from "./inbox";
import type { FakeCycle } from "./cycles";
import { answerProjects, type FakeProject } from "./projects";
import type { FakePage } from "./pages";
import type { Page } from "./work-item-page";
import type { FakeView } from "./views";
import type { FakeWorkItem } from "./work-items";

export type Answer = { status?: number; body?: unknown };
type Handler = (request: { url: URL; body: unknown }) => Answer | Promise<Answer>;

export const rafi: User = {
  id: "u1",
  name: "Rafi Pratama",
  email: "rafi@company.com",
  is_instance_admin: true,
  title: "",
  timezone: "",
  theme: "system",
  password_changed_at: "2026-12-25T00:00:00Z",
  has_password: true,
};
export const permissions = {
  owner: ["workspace.view", "workspace.manage", "workspace.delete", "workspace.export", "audit_log.view", "billing.manage", "project.view", "project.create", "project.manage", "cycle.manage", "label.manage", "member.view", "member.manage", "owner.manage"],
  admin: ["workspace.view", "workspace.manage", "audit_log.view", "project.view", "project.create", "project.manage", "cycle.manage", "label.manage", "member.view", "member.manage"],
  member: ["workspace.view", "project.create", "member.view"],
  guest: ["workspace.view"],
};
export const acme: Workspace = {
  id: "w1",
  name: "Acme",
  slug: "acme",
  role: "owner",
  permissions: permissions.owner,
  description: "",
  timezone: "UTC",
  week_start: "monday",
  version: 1,
  created_at: "2026-12-25T00:00:00Z",
};
/** Acme as someone with another role sees it. */
export const acmeAs = (role: Workspace["role"]): Workspace => ({ ...acme, role, permissions: permissions[role] });

export const member = (user: { id: string; name: string; email: string }, role: Member["role"]): Member => ({
  user_id: user.id,
  name: user.name,
  email: user.email,
  role,
  title: "",
  timezone: "",
  version: 1,
  joined_at: "2026-12-25T00:00:00Z",
});
export const session = (id: string, change: Partial<Session> = {}): Session => ({
  id,
  user_agent: "",
  created_at: "2026-12-25T00:00:00Z",
  last_used_at: "2026-12-25T00:00:00Z",
  provider: "",
  current: false,
  ...change,
});
export const invite = (email: string, role: Invite["role"] = "member"): Invite => ({
  id: `invite-${email.split("@")[0]}`,
  email,
  role,
  invited_by: rafi.name,
  url: `http://localhost:3000/invite/token-of-${email.split("@")[0]}`,
  created_at: new Date().toISOString(),
  expires_at: new Date(Date.now() + 6.5 * 86_400_000).toISOString(),
});

export const problem = (status: number, code: string, detail = "", extra = {}): Answer => ({
  status,
  body: { type: "about:blank", title: "", status, code, detail, request_id: "req_1", ...extra },
});

const respond = ({ status = 200, body }: Answer) => new Response(body === undefined ? null : JSON.stringify(body), { status });

/** An in-memory Pacetion. `pictures` are those of other people, by their ID. Tests replace single operations with `on`. */
export function fakeServer(initial: { user?: User | null; workspaces?: Workspace[]; setupRequired?: boolean; sendsEmail?: boolean; members?: Member[]; invites?: Invite[]; sessions?: Session[]; projects?: FakeProject[]; labels?: Label[]; workItems?: FakeWorkItem[]; cycles?: FakeCycle[]; views?: FakeView[]; pages?: Record<string, Page>; written?: FakePage[]; references?: References; inbox?: Notification[]; latest?: LatestActivity[]; pictures?: Record<string, string> } = {}) {
  const state = {
    user: initial.user ?? null,
    workspaces: (initial.workspaces ?? []).map((workspace) => ({ ...workspace })),
    setupRequired: initial.setupRequired ?? false,
    members: initial.members ?? [member(rafi, "owner")],
    invites: initial.invites ?? [],
    sessions: initial.sessions ?? [session("s1", { current: true })],
    joinToken: "team-token",
    projects: initial.projects ?? [],
    labels: initial.labels ?? [],
    workItems: initial.workItems ?? [],
    cycles: initial.cycles ?? [],
    views: initial.views ?? [],
    pages: initial.pages ?? {},
    written: initial.written ?? [],
    references: initial.references ?? { people: [], items: [] },
    inbox: initial.inbox ?? [],
    following: {} as Record<string, boolean>,
    latest: initial.latest ?? [],
    settings: settings(initial.sendsEmail ? (initial.user ?? rafi).email : undefined),
  };
  const calls: { operation: string; query: string; body: unknown }[] = [];
  let pictures = 0;
  const signedIn = (answer: () => Answer) => () => (state.user ? answer() : problem(401, "unauthenticated"));

  const handlers: Record<string, Handler> = {
    "GET /api/v1/instance": () => {
      const body: Instance = { version: "0.1.0", edition: "core", features: initial.sendsEmail ? ["email"] : [], setup_required: state.setupRequired, max_file_bytes: 50 << 20 };
      return { body };
    },
    "GET /api/v1/me": signedIn(() => ({ body: state.user })),
    "PATCH /api/v1/me": ({ body }) => {
      state.user = { ...state.user!, ...(body as Partial<User>) };
      return { body: state.user };
    },
    "PUT /api/v1/me/picture": () => {
      state.user = { ...state.user!, picture_id: `picture-${++pictures}` };
      return { body: state.user };
    },
    "DELETE /api/v1/me/picture": () => {
      const { picture_id: _, ...user } = state.user!;
      state.user = user;
      return { body: state.user };
    },
    "POST /api/v1/me/password": () => ({ status: 204 }),
    "GET /api/v1/me/sessions": () => ({ body: { items: state.sessions } }),
    "POST /api/v1/me/sessions/end-others": () => {
      state.sessions = state.sessions.filter((s) => s.current);
      return { status: 204 };
    },
    "POST /api/v1/auth/forgot-password": () => ({ status: 204 }),
    "POST /api/v1/auth/reset-password/check": () => ({ status: 204 }),
    "POST /api/v1/auth/reset-password": () => {
      state.user = null;
      return { body: { sso_required: false } };
    },
    "GET /api/v1/workspaces": signedIn(() => ({ body: { items: state.workspaces } })),
    "POST /api/v1/setup": () => {
      state.user = rafi;
      state.setupRequired = false;
      return { status: 201, body: rafi };
    },
    "POST /api/v1/auth/login": () => {
      state.user = rafi;
      return { body: rafi };
    },
    "POST /api/v1/auth/logout": signedIn(() => {
      state.user = null;
      return { status: 204 };
    }),
    "POST /api/v1/workspaces": ({ body }) => {
      const created = { ...acme, ...(body as Partial<Workspace>) };
      state.workspaces.push(created);
      return { status: 201, body: created };
    },
    "GET /api/v1/workspace-slug-availability": ({ url }) => {
      const slug = url.searchParams.get("slug")!;
      const reason = slug === "taken" ? "taken" : slug === "settings" ? "reserved" : slug.length < 2 ? "invalid" : undefined;
      return { body: { slug, available: !reason, reason } };
    },
  };

  /** The pages below a workspace: the operation without the part that names the workspace. */
  const inWorkspace = (operation: string, { url, body }: { url: URL; body: unknown }): Answer | undefined => {
    const [, id] = /\/(?:members|invites)\/([^/]+)$/.exec(operation) ?? [];
    switch (id ? operation.replace(id, "{id}") : operation) {
      case "GET /pictures": {
        const { id: user, picture_id: own } = state.user!;
        const others = Object.entries(initial.pictures ?? {}).map(([user_id, picture_id]) => ({ user_id, picture_id }));
        return { body: { items: own ? [...others, { user_id: user, picture_id: own }] : others } };
      }
      case "PUT /logo":
      case "DELETE /logo": {
        const found = state.workspaces.find((w) => url.pathname.startsWith(`/api/v1/workspaces/${w.slug}/`))!;
        if (Number(url.searchParams.get("version")) !== found.version) return problem(409, "version_conflict", "Someone else changed these settings in the meantime.");
        const { logo_id: _, ...rest } = found;
        const next = { ...rest, version: found.version + 1, ...(operation.startsWith("PUT") && { logo_id: `logo-${++pictures}` }) };
        state.workspaces = state.workspaces.map((w) => (w === found ? next : w));
        return { body: next };
      }
      case "GET /members": {
        const search = url.searchParams.get("search") ?? "";
        const role = url.searchParams.get("role");
        const items = state.members.filter((m) => `${m.name} ${m.email}`.toLowerCase().includes(search.toLowerCase()) && (!role || m.role === role));
        return { body: { items, total: state.members.length } };
      }
      case "PATCH /members/{id}": {
        const found = state.members.find((m) => m.user_id === id)!;
        state.members = state.members.map((m) => (m === found ? { ...m, role: (body as Member).role, version: m.version + 1 } : m));
        return { body: state.members.find((m) => m.user_id === id) };
      }
      case "DELETE /members/{id}":
        state.members = state.members.filter((m) => m.user_id !== id);
        return { status: 204 };
      case "POST /transfer":
        state.workspaces = state.workspaces.map((w) => ({ ...w, role: "admin", permissions: permissions.admin }));
        return { status: 204 };
      case "POST /archive":
        state.workspaces = [];
        return { status: 204 };
      case "GET /roles":
        return { body: { items: Object.entries(permissions).map(([role, granted]) => ({ role, permissions: granted })) } };
      case "GET /invites": {
        const role = url.searchParams.get("role");
        const items = state.invites.filter((i) => i.email.includes(url.searchParams.get("search") ?? "") && (!role || i.role === role));
        return { body: { items, total: state.invites.length } };
      }
      case "POST /invites": {
        const items = (body as { invites: Invite[] }).invites.map(({ email, role }) => invite(email, role));
        state.invites.push(...items);
        return { status: 201, body: { items } };
      }
      case "DELETE /invites/{id}":
        state.invites = state.invites.filter((i) => i.id !== id);
        return { status: 204 };
      case "POST /join-link/reset":
      case "PUT /join-link":
        if (operation.endsWith("reset")) state.joinToken = "fresh-token";
        return { body: { url: `http://localhost:3000/join/${state.joinToken}`, expires_at: new Date(Date.now() + 6.5 * 86_400_000).toISOString() } };
      case "GET /notification-settings":
      case "PATCH /notification-settings":
        return { body: (state.settings = changed(state.settings, body)) };
      default:
        return answerHome(state, operation, url) ?? answerInbox(state, operation.split(" ")[0]!, operation.split("/").slice(1), url, body) ?? answerProjects(state, operation, url, body);
    }
  };

  vi.stubGlobal("fetch", async (request: Request) => {
    const url = new URL(request.url);
    const text = await request.text();
    // Files are sent as they are.
    const body: unknown = request.headers.get("content-type")?.includes("json") && text ? JSON.parse(text) : text || undefined;
    const operation = `${request.method} ${url.pathname}`;
    calls.push({ operation, query: decodeURIComponent(url.search), body });
    const handler = handlers[operation];
    const found = state.workspaces.find((w) => url.pathname === `/api/v1/workspaces/${w.slug}`);
    const outer = state.workspaces.find((w) => url.pathname.startsWith(`/api/v1/workspaces/${w.slug}/`));
    const inner = !handler && outer && inWorkspace(operation.replace(`/api/v1/workspaces/${outer.slug}`, ""), { url, body });
    if (!handler && found && request.method === "PATCH") {
      const { version, ...change } = body as Partial<Workspace>;
      if (version !== found.version) return respond(problem(409, "version_conflict", "Someone else changed these settings in the meantime."));
      Object.assign(found, change, { version: found.version + 1 });
      return respond({ body: found });
    }
    const answer = handler ? await handler({ url, body }) : (inner || (found ? { body: found } : problem(404, "not_found", "Not found.")));
    return respond(answer);
  });

  return {
    state,
    calls,
    on: (operation: string, handler: Handler) => void (handlers[operation] = handler),
    /** Answers as usual again. */
    off: (operation: string) => void delete handlers[operation],
    /** The query parameters of all requests, as they were sent. */
    asked: (operation: string) => calls.filter((call) => call.operation === operation).map((call) => call.query),
    sent: (operation: string) => calls.filter((call) => call.operation === operation).map((call) => call.body),
  };
}
