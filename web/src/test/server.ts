import { vi } from "vitest";
import type { Instance, User, Workspace } from "../api/client";

type Answer = { status?: number; body?: unknown };
type Handler = (request: { url: URL; body: unknown }) => Answer;

export const rafi: User = { id: "u1", name: "Rafi Pratama", email: "rafi@company.com", is_instance_admin: true };
export const acme: Workspace = { id: "w1", name: "Acme", slug: "acme", role: "owner", created_at: "2026-12-25T00:00:00Z" };

export const problem = (status: number, code: string, detail = "", extra = {}): Answer => ({
  status,
  body: { type: "about:blank", title: "", status, code, detail, request_id: "req_1", ...extra },
});

/** An in-memory Pacetion. Tests replace single operations with `on`. */
export function fakeServer(initial: { user?: User | null; workspaces?: Workspace[]; setupRequired?: boolean } = {}) {
  const state = { user: initial.user ?? null, workspaces: initial.workspaces ?? [], setupRequired: initial.setupRequired ?? false };
  const calls: { operation: string; body: unknown }[] = [];
  const signedIn = (answer: () => Answer) => () => (state.user ? answer() : problem(401, "unauthenticated"));

  const handlers: Record<string, Handler> = {
    "GET /api/v1/instance": () => {
      const body: Instance = { version: "0.1.0", edition: "core", features: [], setup_required: state.setupRequired };
      return { body };
    },
    "GET /api/v1/me": signedIn(() => ({ body: state.user })),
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

  vi.stubGlobal("fetch", async (request: Request) => {
    const url = new URL(request.url);
    const text = await request.text();
    const body: unknown = text ? JSON.parse(text) : undefined;
    const operation = `${request.method} ${url.pathname}`;
    calls.push({ operation, body });
    const handler = handlers[operation];
    const found = state.workspaces.find((w) => url.pathname === `/api/v1/workspaces/${w.slug}`);
    const answer = handler ? handler({ url, body }) : found ? { body: found } : problem(404, "not_found", "Not found.");
    return new Response(answer.body === undefined ? null : JSON.stringify(answer.body), { status: answer.status ?? 200 });
  });

  return {
    calls,
    on: (operation: string, handler: Handler) => void (handlers[operation] = handler),
    sent: (operation: string) => calls.filter((call) => call.operation === operation).map((call) => call.body),
  };
}
