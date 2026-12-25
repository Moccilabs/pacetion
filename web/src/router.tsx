import type { QueryClient } from "@tanstack/react-query";
import { createRootRouteWithContext, createRoute, createRouter, notFound, redirect, type RouterHistory } from "@tanstack/react-router";
import { ApiError } from "./api/client";
import { firstWorkspaceQuery, instanceQuery, meQuery, workspaceQuery } from "./api/queries";
import { PageLoading } from "./components/feedback";
import { CreateWorkspaceScreen } from "./screens/create-workspace";
import { DashboardScreen } from "./screens/dashboard";
import { NotFoundScreen, ServerErrorScreen } from "./screens/errors";
import { SetupScreen } from "./screens/setup";
import { SignInScreen } from "./screens/sign-in";
import { safeNext } from "./session";

type Context = { queryClient: QueryClient };

/** Returns the signed-in user, or sends the visitor to setup or sign-in. */
async function requireUser({ queryClient }: Context, next?: string) {
  const user = await queryClient.fetchQuery(meQuery);
  if (user) return user;
  const instance = await queryClient.fetchQuery(instanceQuery);
  if (instance.setup_required) throw redirect({ to: "/setup" });
  throw redirect({ to: "/sign-in", search: next ? { next } : {} });
}

const rootRoute = createRootRouteWithContext<Context>()();

const homeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/",
  beforeLoad: async ({ context }) => {
    await requireUser(context);
    const workspace = await context.queryClient.fetchQuery(firstWorkspaceQuery);
    if (workspace) throw redirect({ to: "/$slug", params: { slug: workspace.slug } });
    throw redirect({ to: "/create-workspace" });
  },
});

const setupRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/setup",
  beforeLoad: async ({ context }) => {
    const instance = await context.queryClient.fetchQuery(instanceQuery);
    if (!instance.setup_required) throw redirect({ to: "/" });
  },
  component: SetupScreen,
});

const signInRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/sign-in",
  // The router keeps rejected parameters, so the page checks `next` again by itself.
  validateSearch: (search: Record<string, unknown>): { next?: string | undefined } => ({ next: safeNext(search.next) }),
  beforeLoad: async ({ context }) => {
    const [user, instance] = await Promise.all([context.queryClient.fetchQuery(meQuery), context.queryClient.fetchQuery(instanceQuery)]);
    if (user) throw redirect({ to: "/" });
    if (instance.setup_required) throw redirect({ to: "/setup" });
  },
  component: function SignIn() {
    return <SignInScreen next={safeNext(signInRoute.useSearch().next)} />;
  },
});

const createWorkspaceRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/create-workspace",
  beforeLoad: async ({ context }) => ({ user: await requireUser(context) }),
  component: function CreateWorkspace() {
    return <CreateWorkspaceScreen user={createWorkspaceRoute.useRouteContext().user} />;
  },
});

const workspaceRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/$slug",
  beforeLoad: async ({ context, location }) => ({ user: await requireUser(context, location.pathname) }),
  loader: async ({ context, params }) => {
    try {
      return await context.queryClient.fetchQuery(workspaceQuery(params.slug));
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) throw notFound();
      throw error;
    }
  },
  component: function Dashboard() {
    return <DashboardScreen user={workspaceRoute.useRouteContext().user} workspace={workspaceRoute.useLoaderData()} />;
  },
});

const routeTree = rootRoute.addChildren([homeRoute, setupRoute, signInRoute, createWorkspaceRoute, workspaceRoute]);

export function buildRouter(queryClient: QueryClient, history?: RouterHistory) {
  const router = createRouter({
    routeTree,
    context: { queryClient },
    ...(history && { history }),
    defaultPendingComponent: PageLoading,
    defaultNotFoundComponent: NotFoundScreen,
    defaultErrorComponent: ({ error }) => <ServerErrorScreen error={error instanceof Error ? error : new Error(String(error))} retry={() => void router.invalidate()} />,
  });
  return router;
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof buildRouter>;
  }
}
