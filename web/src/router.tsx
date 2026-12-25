import type { QueryClient } from "@tanstack/react-query";
import { createRootRouteWithContext, createRoute, createRouter, notFound, redirect, type RouterHistory } from "@tanstack/react-router";
import { ApiError } from "./api/client";
import { firstWorkspaceQuery, instanceQuery, invitationQuery, meQuery, resetLinkQuery, workspaceQuery } from "./api/queries";
import { PageLoading } from "./components/feedback";
import { can } from "./roles";
import { CreateWorkspaceScreen } from "./screens/create-workspace";
import { DashboardScreen } from "./screens/dashboard";
import { NotFoundScreen, ServerErrorScreen } from "./screens/errors";
import { ForgotPasswordScreen } from "./screens/forgot-password";
import { GetStartedScreen } from "./screens/get-started";
import { InviteTeamScreen } from "./screens/invite-team";
import { JoinScreen } from "./screens/join";
import { MembersScreen } from "./screens/members";
import { ResetPasswordScreen } from "./screens/reset-password";
import { GeneralScreen } from "./screens/settings/general";
import { PreferencesScreen } from "./screens/settings/preferences";
import { ProfileScreen } from "./screens/settings/profile";
import { SecurityScreen } from "./screens/settings/security";
import { SetupScreen } from "./screens/setup";
import { SignInScreen } from "./screens/sign-in";
import { safeNext } from "./session";
import { applyTheme } from "./theme";

type Context = { queryClient: QueryClient };

/** Returns the signed-in user, or sends the visitor to setup or sign-in. */
async function requireUser({ queryClient }: Context, next?: string) {
  const user = await queryClient.fetchQuery(meQuery);
  if (user) {
    applyTheme(user.theme);
    return user;
  }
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

/** Everything about someone who opened /invite/… or /join/…. */
async function loadInvitation({ queryClient }: Context, token: string) {
  const [user, invitation] = await Promise.all([queryClient.fetchQuery(meQuery), queryClient.fetchQuery(invitationQuery(token))]);
  if (user && invitation && (!invitation.email || invitation.email === user.email)) {
    const workspace = await findWorkspace(queryClient, invitation.workspace_slug);
    if (workspace) throw redirect({ to: "/$slug", params: { slug: workspace.slug }, replace: true });
  }
  return { user, invitation };
}

const inviteRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/invite/$token",
  loader: ({ context, params }) => loadInvitation(context, params.token),
  component: function Invite() {
    const { token } = inviteRoute.useParams();
    return <JoinScreen {...inviteRoute.useLoaderData()} token={token} path={`/invite/${token}`} />;
  },
});

const joinRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/join/$token",
  loader: ({ context, params }) => loadInvitation(context, params.token),
  component: function Join() {
    const { token } = joinRoute.useParams();
    return <JoinScreen {...joinRoute.useLoaderData()} token={token} path={`/join/${token}`} />;
  },
});

const forgotPasswordRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/forgot-password",
  loader: ({ context }) => context.queryClient.fetchQuery(instanceQuery),
  component: function ForgotPassword() {
    return <ForgotPasswordScreen sendsEmail={forgotPasswordRoute.useLoaderData().features.includes("email")} />;
  },
});

const resetPasswordRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/reset-password/$token",
  loader: ({ context, params }) => context.queryClient.fetchQuery(resetLinkQuery(params.token)),
  component: function ResetPassword() {
    const { token } = resetPasswordRoute.useParams();
    return <ResetPasswordScreen key={token} token={token} works={resetPasswordRoute.useLoaderData()} />;
  },
});

/** Returns the workspace, or null if it does not exist or the user is not in it. */
async function findWorkspace(queryClient: QueryClient, slug: string) {
  try {
    return await queryClient.fetchQuery(workspaceQuery(slug));
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) return null;
    throw error;
  }
}

/** The parent of all pages in a workspace. They get the user and the workspace from its context. */
const workspaceRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/$slug",
  beforeLoad: async ({ context, location, params }) => {
    const user = await requireUser(context, location.pathname);
    const workspace = await findWorkspace(context.queryClient, params.slug);
    if (!workspace) throw notFound();
    return { user, workspace };
  },
});

const dashboardRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/",
  component: function Dashboard() {
    const { user, workspace } = dashboardRoute.useRouteContext();
    return <DashboardScreen user={user} workspace={workspace} />;
  },
});

const generalRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/general",
  beforeLoad: ({ context }) => {
    if (!can(context.workspace, "workspace.manage")) throw notFound();
  },
  component: function General() {
    const { user, workspace } = generalRoute.useRouteContext();
    return <GeneralScreen key={workspace.id} user={user} workspace={workspace} />;
  },
});

const profileRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/profile",
  component: function Profile() {
    const { user, workspace } = profileRoute.useRouteContext();
    return <ProfileScreen key={workspace.id} user={user} workspace={workspace} />;
  },
});

const preferencesRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/preferences",
  component: function Preferences() {
    const { user, workspace } = preferencesRoute.useRouteContext();
    return <PreferencesScreen key={workspace.id} user={user} workspace={workspace} />;
  },
});

const securityRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/security",
  component: function Security() {
    const { user, workspace } = securityRoute.useRouteContext();
    return <SecurityScreen key={workspace.id} user={user} workspace={workspace} />;
  },
});

const membersRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/members",
  validateSearch: (search: Record<string, unknown>): { tab?: "invites" } => (search.tab === "invites" ? { tab: "invites" } : {}),
  beforeLoad: ({ context }) => {
    if (!can(context.workspace, "member.view")) throw notFound();
  },
  component: function Members() {
    const { user, workspace } = membersRoute.useRouteContext();
    return <MembersScreen user={user} workspace={workspace} tab={membersRoute.useSearch().tab ?? "members"} />;
  },
});

const inviteTeamRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/onboarding/invite",
  beforeLoad: ({ context, params }) => {
    if (!can(context.workspace, "member.manage")) throw redirect({ to: "/$slug", params });
  },
  component: function InviteTeam() {
    const { user, workspace } = inviteTeamRoute.useRouteContext();
    return <InviteTeamScreen user={user} workspace={workspace} />;
  },
});

const getStartedRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/onboarding/start",
  beforeLoad: ({ context, params }) => {
    if (!can(context.workspace, "member.manage")) throw redirect({ to: "/$slug", params });
  },
  component: function GetStarted() {
    const { user, workspace } = getStartedRoute.useRouteContext();
    return <GetStartedScreen user={user} workspace={workspace} />;
  },
});

const routeTree = rootRoute.addChildren([
  homeRoute,
  setupRoute,
  signInRoute,
  createWorkspaceRoute,
  inviteRoute,
  joinRoute,
  forgotPasswordRoute,
  resetPasswordRoute,
  workspaceRoute.addChildren([dashboardRoute, generalRoute, profileRoute, preferencesRoute, securityRoute, membersRoute, inviteTeamRoute, getStartedRoute]),
]);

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
