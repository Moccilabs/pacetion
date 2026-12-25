import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { buildRouter } from "./router";
import { acme, fakeServer, problem, rafi } from "./test/server";

function open(path: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = buildRouter(queryClient, createMemoryHistory({ initialEntries: [path] }));
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { path: () => router.state.location.pathname };
}

const heading = (name: string) => screen.findByRole("heading", { name });
const press = (name: string) => userEvent.click(screen.getByRole("button", { name }));

test("a new installation leads from setup to the first workspace", async () => {
  const server = fakeServer({ setupRequired: true });
  const app = open("/");
  await heading("Set up Pacetion");
  expect(app.path()).toBe("/setup");

  await userEvent.type(screen.getByLabelText("Setup token"), " secret-token ");
  await userEvent.type(screen.getByLabelText("Full name"), "Rafi Pratama");
  await userEvent.type(screen.getByLabelText("Email"), "rafi@company.com");
  await userEvent.type(screen.getByLabelText("Password"), "correct horse");
  await press("Create account");

  await heading("Create your workspace");
  expect(server.sent("POST /api/v1/setup")).toEqual([
    { token: "secret-token", name: "Rafi Pratama", email: "rafi@company.com", password: "correct horse" },
  ]);

  await userEvent.type(screen.getByLabelText("Workspace name"), "Acme Café");
  expect(screen.getByLabelText("Workspace URL")).toHaveProperty("value", "acme-cafe");
  await screen.findByText(/acme-cafe is available/);
  await userEvent.selectOptions(screen.getByLabelText("Team size"), "6-20");
  await press("Product");
  await press("Design");
  await press("Product");
  await press("Continue");

  await heading("Welcome to Acme Café");
  expect(app.path()).toBe("/acme-cafe");
  expect(server.sent("POST /api/v1/workspaces")).toEqual([
    { name: "Acme Café", slug: "acme-cafe", team_size: "6-20", use_cases: ["design"] },
  ]);
});

test("setup explains a wrong token and keeps what was typed", async () => {
  const server = fakeServer({ setupRequired: true });
  server.on("POST /api/v1/setup", () => problem(403, "setup_token_invalid", "This setup token is not valid."));
  open("/setup");
  await heading("Set up Pacetion");
  await press("Create account");
  expect(screen.getByText("Paste the setup token.")).toBeTruthy();
  expect(screen.getByText("Use at least 10 characters.")).toBeTruthy();
  expect(document.activeElement).toBe(screen.getByLabelText("Setup token"));
  expect(server.sent("POST /api/v1/setup")).toEqual([]);

  await userEvent.type(screen.getByLabelText("Setup token"), "wrong");
  await userEvent.type(screen.getByLabelText("Full name"), "Rafi");
  await userEvent.type(screen.getByLabelText("Email"), "rafi@company.com");
  await userEvent.type(screen.getByLabelText("Password"), "correct horse");
  await press("Create account");
  await screen.findByText("This setup token is not valid.");
  expect(screen.getByLabelText("Full name")).toHaveProperty("value", "Rafi");
  await userEvent.type(screen.getByLabelText("Setup token"), "x");
  expect(screen.queryByText("This setup token is not valid.")).toBeNull();
});

test("a finished installation asks to sign in, then opens the workspace", async () => {
  const server = fakeServer({ workspaces: [acme] });
  const app = open("/setup");
  await heading("Welcome back");
  await userEvent.type(screen.getByLabelText("Email"), "rafi@company.com");
  await userEvent.type(screen.getByLabelText("Password"), "correct horse");
  await userEvent.click(screen.getByLabelText("Remember me"));
  await press("Sign in");
  await heading("Welcome to Acme");
  expect(app.path()).toBe("/acme");
  expect(server.sent("POST /api/v1/auth/login")).toEqual([{ email: "rafi@company.com", password: "correct horse", remember: false }]);
});

test("sign-in shows one message for wrong credentials and the wait after too many attempts", async () => {
  const server = fakeServer();
  server.on("POST /api/v1/auth/login", () => problem(401, "invalid_credentials", "Wrong email or password."));
  open("/sign-in");
  await heading("Welcome back");
  await userEvent.type(screen.getByLabelText("Email"), "rafi@company.com");
  await userEvent.type(screen.getByLabelText("Password"), "wrong password");
  await press("Sign in");
  expect((await screen.findByRole("alert")).textContent).toContain("Wrong email or password");
  expect(screen.getByLabelText("Password")).toHaveProperty("value", "");

  server.on("POST /api/v1/auth/login", () => problem(429, "too_many_attempts", "Too many failed attempts. Try again in 15 minutes."));
  await userEvent.type(screen.getByLabelText("Password"), "correct horse");
  await press("Sign in");
  await screen.findByText("Too many failed attempts. Try again in 15 minutes.");
});

test("the password can be shown", async () => {
  fakeServer();
  open("/sign-in");
  await heading("Welcome back");
  const input = screen.getByLabelText("Password");
  expect(input).toHaveProperty("type", "password");
  await press("Show password");
  expect(input).toHaveProperty("type", "text");
});

test.each([
  ["/acme", "/acme"],
  ["//evil.example", "/other"],
  ["https://evil.example", "/other"],
  ["/\\evil.example", "/other"],
])("after signing in, next=%s leads to %s", async (next, expected) => {
  fakeServer({ workspaces: [{ ...acme, slug: "other" }, acme] });
  const app = open(`/sign-in?next=${encodeURIComponent(next)}`);
  await heading("Welcome back");
  await userEvent.type(screen.getByLabelText("Email"), "rafi@company.com");
  await userEvent.type(screen.getByLabelText("Password"), "correct horse");
  await press("Sign in");
  await waitFor(() => expect(app.path()).toBe(expected));
});

test("the workspace form says why a URL cannot be used before it is sent", async () => {
  const server = fakeServer({ user: rafi });
  open("/create-workspace");
  await heading("Create your workspace");
  const url = screen.getByLabelText("Workspace URL");
  await userEvent.type(screen.getByLabelText("Workspace name"), "Taken");
  await screen.findByText("This URL is already taken. Choose another one.");
  await press("Continue");
  expect(document.activeElement).toBe(url);
  expect(server.sent("POST /api/v1/workspaces")).toEqual([]);

  await userEvent.clear(url);
  await userEvent.type(url, "settings");
  await screen.findByText("This URL is reserved. Choose another one.");
  await userEvent.clear(url);
  await userEvent.type(url, "x");
  await screen.findByText("Use 2 to 48 lowercase letters, numbers and single hyphens.");
  await userEvent.clear(url);
  await userEvent.type(url, "Free");
  await screen.findByText(/\/free is available/);

  // Someone else was faster.
  server.on("POST /api/v1/workspaces", () => problem(409, "slug_taken", "This URL is already taken."));
  await press("Continue");
  await screen.findByText("This URL is already taken. Choose another one.");
});

test("logging out ends the session and returns to sign-in", async () => {
  const server = fakeServer({ user: rafi, workspaces: [acme] });
  const app = open("/acme");
  await heading("Welcome to Acme");
  await userEvent.click(screen.getByRole("button", { name: "Log out", hidden: true }));
  await heading("Welcome back");
  expect(app.path()).toBe("/sign-in");
  expect(server.sent("POST /api/v1/auth/logout")).toHaveLength(1);
});

test("a workspace the user is not in looks like a missing page", async () => {
  fakeServer({ user: rafi, workspaces: [acme] });
  open("/secret");
  await heading("This page wandered off");
  await userEvent.click(screen.getByRole("link", { name: "Back to dashboard" }));
  await heading("Welcome to Acme");
});

test("a server error shows its ID and can be retried", async () => {
  const server = fakeServer({ user: rafi, workspaces: [acme] });
  server.on("GET /api/v1/workspaces/acme", () => problem(500, "internal_error", "", { request_id: "req_42" }));
  open("/acme");
  await heading("Something went wrong on our end");
  expect(screen.getByText("req_42")).toBeTruthy();
  expect(screen.getByText("GET /api/v1/workspaces/acme → 500")).toBeTruthy();
  server.on("GET /api/v1/workspaces/acme", () => ({ body: acme }));
  await press("Try again");
  await heading("Welcome to Acme");
});

test("a server that does not answer is not reported as an error of the server", async () => {
  const server = fakeServer({ user: rafi });
  server.on("GET /api/v1/me", () => {
    throw new TypeError("Failed to fetch");
  });
  open("/acme");
  await heading("The server doesn't answer");
});

test("an address with more parts than any page is not found", async () => {
  fakeServer({ user: rafi });
  open("/acme/no/such/page");
  await heading("This page wandered off");
});
