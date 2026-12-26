import { type QueryClient, useQuery } from "@tanstack/react-query";
import { createRootRouteWithContext, createRoute, createRouter, isNotFound, notFound, Outlet, redirect, type RouterHistory } from "@tanstack/react-router";
import { ApiError, type Instance, type Page, type Project, type WorkItemDetails } from "./api/client";
import { cycleProgressQuery, descriptionQuery, firstWorkspaceQuery, instanceQuery, importQuery, invitationQuery, meQuery, pageQuery, pagesQuery, pageTextQuery, projectQuery, projectsQuery, resetLinkQuery, unsubscribeQuery, viewQuery, workItemDetailsQuery, workspaceQuery } from "./api/queries";
import { PageLoading } from "./components/feedback";
import { isCloud, rememberDestination } from "./cloud";
import { isDemo } from "./demo";
import { PicturesProvider } from "./components/pictures";
import { ToastProvider } from "./components/toast";
import { LiveUpdates } from "./live/live-updates";
import { installationParts, planNotice, ssoOf, ssoPage, workspacePage } from "./paid";
import { can, canManageProject } from "./roles";
import { CloudEntrance } from "./screens/cloud-entrance";
import { CreateWorkspaceScreen } from "./screens/create-workspace";
import { ArchiveScreen } from "./screens/archive";
import { CompletedCycleScreen } from "./screens/cycles/completed-cycle";
import { type CyclesSearch, CyclesScreen, parseCyclesSearch } from "./screens/cycles/cycles";
import { DemoScreen } from "./screens/demo";
import { DocsScreen } from "./screens/docs";
import { NotFoundScreen, ServerErrorScreen } from "./screens/errors";
import { ForgotPasswordScreen } from "./screens/forgot-password";
import { GetStartedScreen } from "./screens/get-started";
import { HomeScreen } from "./screens/home/home";
import { parseHomeSearch } from "./screens/home/period";
import { ChooseFileScreen } from "./screens/imports/choose-file";
import { ImportScreen } from "./screens/imports/import";
import { ImportExportScreen } from "./screens/imports/import-export";
import { InboxScreen } from "./screens/inbox/inbox";
import { parseInboxSearch } from "./screens/inbox/view";
import { GitHubScreen, parseReturn } from "./screens/integrations/github";
import { IntegrationsScreen } from "./screens/integrations/integrations";
import { SlackScreen } from "./screens/integrations/slack";
import { InviteTeamScreen } from "./screens/invite-team";
import { JoinScreen } from "./screens/join";
import { MembersScreen } from "./screens/members";
import { PageScreen } from "./screens/pages/page";
import { PagesScreen } from "./screens/pages/pages";
import { ProjectOverviewScreen } from "./screens/projects/overview";
import { ProjectsScreen } from "./screens/projects/projects";
import { ResetPasswordScreen } from "./screens/reset-password";
import { GeneralScreen } from "./screens/settings/general";
import { LabelsScreen } from "./screens/settings/labels";
import { NotificationsScreen } from "./screens/settings/notifications";
import { PreferencesScreen } from "./screens/settings/preferences";
import { ProfileScreen } from "./screens/settings/profile";
import { ProjectSettingsScreen } from "./screens/settings/project";
import { SecurityScreen } from "./screens/settings/security";
import { SetupScreen } from "./screens/setup";
import { SignInScreen } from "./screens/sign-in";
import { WorkItemScreen } from "./screens/work-item/item";
import { isBuiltIn, parseViewSearch, type ViewSearch } from "./screens/views/settings";
import { ViewsScreen } from "./screens/views/views";
import { WorkItemsScreen } from "./screens/work-items/list";
import { type ListSearch, parseSearch } from "./screens/work-items/view";
import { UnsubscribeScreen } from "./screens/unsubscribe";
import { parseWorkSearch } from "./screens/your-work/view";
import { YourWorkScreen } from "./screens/your-work/your-work";
import { safeNext } from "./session";
import { applyTheme } from "./theme";

type Context = { queryClient: QueryClient };

/** Returns the signed-in user, or null. */
async function findUser({ queryClient }: Context) {
  const user = await queryClient.fetchQuery(meQuery);
  if (user) applyTheme(user.theme);
  return user;
}

/** Where somebody without a session gets one. */
function entrance(instance: Instance, next?: string) {
  if (isDemo(instance)) return redirect({ to: "/" });
  if (instance.setup_required) return redirect({ to: "/setup" });
  return redirect({ to: "/sign-in", search: next ? { next } : {} });
}

/** Returns the signed-in user, or sends the visitor to setup or sign-in. */
async function requireUser(context: Context, next?: string) {
  const user = await findUser(context);
  if (user) return user;
  throw entrance(await context.queryClient.fetchQuery(instanceQuery), next);
}

/** For the pages about accounts, passwords and invites. In demo mode there is only the front page instead. */
async function leaveInDemo({ queryClient }: Context) {
  if (isDemo(await queryClient.ensureQueryData(instanceQuery))) throw redirect({ to: "/" });
}

/** For the pages of the built-in sign-in, which do not exist in the cloud. */
async function hideInCloud({ queryClient }: Context) {
  if (isCloud(await queryClient.ensureQueryData(instanceQuery))) throw notFound();
}

const rootRoute = createRootRouteWithContext<Context>()({
  component: () => (
    <ToastProvider>
      <Outlet />
    </ToastProvider>
  ),
});

const homeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/",
  beforeLoad: async ({ context }) => {
    const user = await findUser(context);
    const workspace = user && (await context.queryClient.fetchQuery(firstWorkspaceQuery));
    if (workspace) throw redirect({ to: "/$slug", params: { slug: workspace.slug } });
    const instance = await context.queryClient.fetchQuery(instanceQuery);
    if (isDemo(instance)) return;
    throw user ? redirect({ to: "/create-workspace" }) : entrance(instance);
  },
  component: DemoScreen,
});

const setupRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/setup",
  beforeLoad: async ({ context }) => {
    const instance = await context.queryClient.fetchQuery(instanceQuery);
    if (isCloud(instance)) throw notFound();
    if (!instance.setup_required) throw redirect({ to: "/" });
  },
  component: SetupScreen,
});

const signInRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/sign-in",
  // The router keeps rejected parameters, so the page checks `next` again by itself.
  validateSearch: (search: Record<string, unknown>): { next?: string | undefined } => ({ next: safeNext(search.next) }),
  beforeLoad: async ({ context, search }) => {
    const [user, instance] = await Promise.all([context.queryClient.fetchQuery(meQuery), context.queryClient.fetchQuery(instanceQuery)]);
    if (user || isDemo(instance)) throw redirect({ to: "/" });
    if (instance.setup_required) throw redirect({ to: "/setup" });
    if (isCloud(instance) && search.next) {
      rememberDestination({ next: safeNext(search.next) });
      throw redirect({ to: "/sign-in", search: {}, replace: true });
    }
    return { sso: ssoOf(instance), clerk: instance.clerk };
  },
  component: function SignIn() {
    const { clerk } = signInRoute.useRouteContext();
    if (clerk) return <CloudEntrance form="sign-in" publishableKey={clerk.publishable_key} />;
    return <SignInScreen next={safeNext(signInRoute.useSearch().next)} sso={signInRoute.useRouteContext().sso} />;
  },
});

/** Only in the cloud. Elsewhere people join with an invite, and the first one with the setup. */
const signUpRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/sign-up",
  beforeLoad: async ({ context }) => {
    const [user, { clerk }] = await Promise.all([context.queryClient.fetchQuery(meQuery), context.queryClient.fetchQuery(instanceQuery)]);
    if (!clerk) throw notFound();
    if (user) throw redirect({ to: "/" });
    return { clerk };
  },
  component: function SignUp() {
    return <CloudEntrance form="sign-up" publishableKey={signUpRoute.useRouteContext().clerk.publishable_key} />;
  },
});

/** The pages that somebody comes back to from a sign-in elsewhere, which only builds with paid features have. */
const ssoRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/sign-in/sso/$page",
  beforeLoad: async ({ context, params }) => {
    await leaveInDemo(context);
    await hideInCloud(context);
    const Page = ssoPage(await context.queryClient.fetchQuery(instanceQuery), params.page);
    if (!Page) throw notFound();
    return { Page };
  },
  component: function SSO() {
    const { Page } = ssoRoute.useRouteContext();
    return <Page />;
  },
});

const createWorkspaceRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/create-workspace",
  beforeLoad: async ({ context }) => {
    await leaveInDemo(context);
    return { user: await requireUser(context) };
  },
  component: function CreateWorkspace() {
    return <CreateWorkspaceScreen user={createWorkspaceRoute.useRouteContext().user} />;
  },
});

/** Everything about someone who opened /invite/… or /join/…. */
async function loadInvitation({ queryClient }: Context, token: string) {
  const [user, invitation, instance] = await Promise.all([queryClient.fetchQuery(meQuery), queryClient.fetchQuery(invitationQuery(token)), queryClient.fetchQuery(instanceQuery)]);
  if (user && invitation && (!invitation.email || invitation.email === user.email)) {
    const workspace = await findWorkspace(queryClient, invitation.workspace_slug);
    if (workspace) throw redirect({ to: "/$slug", params: { slug: workspace.slug }, replace: true });
  }
  return { user, invitation, sso: ssoOf(instance), cloud: isCloud(instance) };
}

const inviteRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/invite/$token",
  beforeLoad: ({ context }) => leaveInDemo(context),
  loader: ({ context, params }) => loadInvitation(context, params.token),
  component: function Invite() {
    const { token } = inviteRoute.useParams();
    return <JoinScreen {...inviteRoute.useLoaderData()} token={token} path={`/invite/${token}`} />;
  },
});

const joinRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/join/$token",
  beforeLoad: ({ context }) => leaveInDemo(context),
  loader: ({ context, params }) => loadInvitation(context, params.token),
  component: function Join() {
    const { token } = joinRoute.useParams();
    return <JoinScreen {...joinRoute.useLoaderData()} token={token} path={`/join/${token}`} />;
  },
});

const forgotPasswordRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/forgot-password",
  beforeLoad: async ({ context }) => {
    await leaveInDemo(context);
    await hideInCloud(context);
  },
  loader: ({ context }) => context.queryClient.fetchQuery(instanceQuery),
  component: function ForgotPassword() {
    return <ForgotPasswordScreen sendsEmail={forgotPasswordRoute.useLoaderData().features.includes("email")} />;
  },
});

const resetPasswordRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/reset-password/$token",
  beforeLoad: async ({ context }) => {
    await leaveInDemo(context);
    await hideInCloud(context);
  },
  loader: ({ context, params }) => context.queryClient.fetchQuery(resetLinkQuery(params.token)),
  component: function ResetPassword() {
    const { token } = resetPasswordRoute.useParams();
    return <ResetPasswordScreen key={token} token={token} works={resetPasswordRoute.useLoaderData()} />;
  },
});

/** From an email, for people who may not be signed in here. */
const unsubscribeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/unsubscribe/$token",
  beforeLoad: ({ context }) => leaveInDemo(context),
  loader: ({ context, params }) => context.queryClient.fetchQuery(unsubscribeQuery(params.token)),
  component: function Unsubscribe() {
    const { token } = unsubscribeRoute.useParams();
    return <UnsubscribeScreen key={token} token={token} link={unsubscribeRoute.useLoaderData()} />;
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
    // Without an answer about the installation, the page is as on any other one.
    const [user] = await Promise.all([requireUser(context, location.pathname + location.searchStr), context.queryClient.prefetchQuery({ ...instanceQuery, staleTime: Infinity })]);
    const workspace = await findWorkspace(context.queryClient, params.slug);
    if (!workspace) throw notFound();
    return { user, workspace };
  },
  component: function InWorkspace() {
    const { user, workspace } = workspaceRoute.useRouteContext();
    const PlanNotice = planNotice(useQuery({ ...instanceQuery, staleTime: 60_000 }).data);
    return (
      <PicturesProvider slug={workspace.slug}>
        <LiveUpdates user={user} workspace={workspace} />
        <Outlet />
        {PlanNotice && <PlanNotice key={workspace.id} workspace={workspace} />}
      </PicturesProvider>
    );
  },
});

const dashboardRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/",
  validateSearch: parseHomeSearch,
  component: function Home() {
    const { user, workspace } = dashboardRoute.useRouteContext();
    // The router keeps rejected parameters.
    return <HomeScreen key={workspace.id} user={user} workspace={workspace} search={parseHomeSearch(dashboardRoute.useSearch())} />;
  },
});

const yourWorkRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/your-work",
  validateSearch: parseWorkSearch,
  component: function YourWork() {
    const { user, workspace } = yourWorkRoute.useRouteContext();
    return <YourWorkScreen key={workspace.id} user={user} workspace={workspace} search={parseWorkSearch(yourWorkRoute.useSearch())} />;
  },
});

const projectsRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/projects",
  component: function Projects() {
    const { user, workspace } = projectsRoute.useRouteContext();
    return <ProjectsScreen key={workspace.id} user={user} workspace={workspace} />;
  },
});

type ProjectPage = "/$slug/projects/$project" | "/$slug/projects/$project/work-items" | "/$slug/projects/$project/cycles" | "/$slug/projects/$project/cycles/$cycle" | "/$slug/projects/$project/views" | "/$slug/projects/$project/views/$view" | "/$slug/projects/$project/pages" | "/$slug/settings/projects/$project";

/** Returns the project. Its former identifiers also lead to it, and keep what the page shows. */
async function requireProject({ queryClient }: Context, params: { slug: string; project: string; cycle?: string; view?: string }, to: ProjectPage, search: ListSearch | CyclesSearch | ViewSearch = {}) {
  let project: Project;
  try {
    project = await queryClient.fetchQuery(projectQuery(params.slug, params.project));
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) throw notFound();
    throw error;
  }
  if (project.identifier !== params.project) throw redirect({ to, params: { ...params, project: project.identifier }, search, replace: true });
  return project;
}

const projectRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/projects/$project",
  beforeLoad: async ({ context, params, search }) => {
    const list = parseSearch(search);
    // The list was here before there was an overview. Links to one with filters still lead to it.
    if (Object.keys(list).length > 0) throw redirect({ to: "/$slug/projects/$project/work-items", params, search: list, replace: true });
    return { project: await requireProject(context, params, "/$slug/projects/$project") };
  },
  component: function ProjectOverview() {
    const { user, workspace, project } = projectRoute.useRouteContext();
    return <ProjectOverviewScreen key={project.id} user={user} workspace={workspace} project={project} />;
  },
});

const workItemsRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/projects/$project/work-items",
  validateSearch: parseSearch,
  beforeLoad: async ({ context, params, search }) => ({ project: await requireProject(context, params, "/$slug/projects/$project/work-items", search) }),
  component: function WorkItems() {
    const { user, workspace, project } = workItemsRoute.useRouteContext();
    // The router keeps rejected parameters.
    const search = parseSearch(workItemsRoute.useSearch());
    return <WorkItemsScreen key={project.id} user={user} workspace={workspace} project={project} search={search} />;
  },
});

const cyclesRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/projects/$project/cycles",
  validateSearch: parseCyclesSearch,
  beforeLoad: async ({ context, params, search }) => ({ project: await requireProject(context, params, "/$slug/projects/$project/cycles", search) }),
  component: function Cycles() {
    const { user, workspace, project } = cyclesRoute.useRouteContext();
    return <CyclesScreen key={project.id} user={user} workspace={workspace} project={project} state={cyclesRoute.useSearch().state} />;
  },
});

const completedCycleRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/projects/$project/cycles/$cycle",
  beforeLoad: async ({ context, params }) => {
    const project = await requireProject(context, params, "/$slug/projects/$project/cycles/$cycle");
    try {
      const { cycle } = await context.queryClient.fetchQuery(cycleProgressQuery(params.slug, project.id, params.cycle));
      // The others are on the page with all of them.
      if (cycle.state !== "completed") throw redirect({ to: "/$slug/projects/$project/cycles", params: { slug: params.slug, project: project.identifier }, replace: true });
      return { project, cycle };
    } catch (error) {
      // 422: no ID.
      if (error instanceof ApiError && (error.status === 404 || error.status === 422)) throw notFound();
      throw error;
    }
  },
  component: function CompletedCycle() {
    const { user, workspace, project, cycle } = completedCycleRoute.useRouteContext();
    return <CompletedCycleScreen key={cycle.id} user={user} workspace={workspace} project={project} cycle={cycle} />;
  },
});

const viewsRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/projects/$project/views",
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/$slug/projects/$project/views/$view", params: { ...params, view: "all-work" }, replace: true });
  },
});

const viewRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/projects/$project/views/$view",
  validateSearch: parseViewSearch,
  beforeLoad: async ({ context, params, search }) => {
    const project = await requireProject(context, params, "/$slug/projects/$project/views/$view", search);
    if (isBuiltIn(params.view)) return { project };
    try {
      await context.queryClient.fetchQuery(viewQuery(params.slug, project.id, params.view));
    } catch (error) {
      // 422: no ID.
      if (error instanceof ApiError && (error.status === 404 || error.status === 422)) throw notFound();
      throw error;
    }
    return { project };
  },
  component: function View() {
    const { user, workspace, project } = viewRoute.useRouteContext();
    // The router keeps rejected parameters.
    return <ViewsScreen key={project.id} user={user} workspace={workspace} project={project} view={viewRoute.useParams().view} search={parseViewSearch(viewRoute.useSearch())} />;
  },
});

/** Also for an archived project, which has no other pages. */
const pagesRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/projects/$project/pages",
  beforeLoad: async ({ context, params }) => {
    try {
      const project = await requireProject(context, params, "/$slug/projects/$project/pages");
      return { project, about: project };
    } catch (error) {
      if (!isNotFound(error)) throw error;
      const list = await context.queryClient.fetchInfiniteQuery(pagesQuery(params.slug, params.project)).catch(() => undefined);
      const about = list?.pages[0]?.project;
      if (!about?.archived_at) throw error;
      return { project: undefined, about };
    }
  },
  component: function Pages() {
    const { user, workspace, project, about } = pagesRoute.useRouteContext();
    return <PagesScreen key={about.id} user={user} workspace={workspace} project={project} about={about} />;
  },
});

const pageRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/pages/$page",
  beforeLoad: async ({ context: { queryClient }, params: { slug, page } }) => {
    let found: Page;
    try {
      found = await queryClient.fetchQuery(pageQuery(slug, page));
    } catch (error) {
      // 422: not an ID.
      if (error instanceof ApiError && (error.status === 404 || error.status === 422)) throw notFound();
      throw error;
    }
    void queryClient.prefetchQuery(pageTextQuery(slug, page));
    return { project: found.project.archived_at ? undefined : await queryClient.fetchQuery(projectQuery(slug, found.project.id)) };
  },
  component: function PageOfProject() {
    const { user, workspace, project } = pageRoute.useRouteContext();
    const { page } = pageRoute.useParams();
    return <PageScreen key={page} user={user} workspace={workspace} project={project} id={page} />;
  },
});

const workItemRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/work-items/$item",
  beforeLoad: async ({ context: { queryClient }, params: { slug, item } }) => {
    let details: WorkItemDetails;
    try {
      details = await queryClient.fetchQuery(workItemDetailsQuery(slug, item));
    } catch (error) {
      // 422: no code.
      if (error instanceof ApiError && (error.status === 404 || error.status === 422)) throw notFound();
      throw error;
    }
    const { code, id } = details.work_item;
    // Codes with a former identifier also lead to it.
    if (code !== item) throw redirect({ to: "/$slug/work-items/$item", params: { slug, item: code }, state: (state) => state, replace: true });
    void queryClient.prefetchQuery(descriptionQuery(slug, id));
    return { project: await queryClient.fetchQuery(projectQuery(slug, details.project.id)) };
  },
  component: function WorkItemPage() {
    const { user, workspace, project } = workItemRoute.useRouteContext();
    return <WorkItemScreen user={user} workspace={workspace} project={project} code={workItemRoute.useParams().item} />;
  },
});

const archiveRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/archive",
  validateSearch: ({ tab }: Record<string, unknown>): { tab?: "projects" | "work-items" | "pages" } => (tab === "projects" || tab === "work-items" || tab === "pages" ? { tab } : {}),
  component: function Archive() {
    const { user, workspace } = archiveRoute.useRouteContext();
    return <ArchiveScreen key={workspace.id} user={user} workspace={workspace} tab={archiveRoute.useSearch().tab ?? "all"} />;
  },
});

const docsRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/docs",
  component: function Docs() {
    const { user, workspace } = docsRoute.useRouteContext();
    return <DocsScreen key={workspace.id} user={user} workspace={workspace} />;
  },
});

const inboxRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/inbox",
  validateSearch: parseInboxSearch,
  component: function Inbox() {
    const { user, workspace } = inboxRoute.useRouteContext();
    // The router keeps rejected parameters.
    const { tab = "all", notification } = parseInboxSearch(inboxRoute.useSearch());
    return <InboxScreen key={workspace.id} user={user} workspace={workspace} tab={tab} open={notification} />;
  },
});

const projectSettingsRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/projects/$project",
  beforeLoad: async ({ context, params }) => {
    const project = await requireProject(context, params, "/$slug/settings/projects/$project");
    if (!canManageProject(project)) throw notFound();
    return { project };
  },
  component: function ProjectSettings() {
    const { user, workspace, project } = projectSettingsRoute.useRouteContext();
    return <ProjectSettingsScreen key={project.id} user={user} workspace={workspace} project={project} />;
  },
});

const labelsRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/labels",
  beforeLoad: ({ context }) => {
    if (!can(context.workspace, "member.view")) throw notFound();
  },
  component: function Labels() {
    const { user, workspace } = labelsRoute.useRouteContext();
    return <LabelsScreen key={workspace.id} user={user} workspace={workspace} />;
  },
});

/** The pages for those who manage the workspace. */
const integrationsRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/integrations",
  beforeLoad: async ({ context: { queryClient, workspace } }) => {
    if (!can(workspace, "workspace.manage") || isDemo(await queryClient.ensureQueryData(instanceQuery))) throw notFound();
  },
});

const allIntegrationsRoute = createRoute({
  getParentRoute: () => integrationsRoute,
  path: "/",
  component: function Integrations() {
    const { user, workspace } = allIntegrationsRoute.useRouteContext();
    return <IntegrationsScreen key={workspace.id} user={user} workspace={workspace} />;
  },
});

const gitHubRoute = createRoute({
  getParentRoute: () => integrationsRoute,
  path: "/github",
  validateSearch: parseReturn,
  component: function GitHub() {
    const { user, workspace } = gitHubRoute.useRouteContext();
    return <GitHubScreen key={workspace.id} user={user} workspace={workspace} returned={gitHubRoute.useSearch()} />;
  },
});

const slackRoute = createRoute({
  getParentRoute: () => integrationsRoute,
  path: "/slack",
  component: function Slack() {
    const { user, workspace } = slackRoute.useRouteContext();
    return <SlackScreen key={workspace.id} user={user} workspace={workspace} />;
  },
});

/** The pages for those who may import into every project, or into their own. */
const importsRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/import-export",
  beforeLoad: async ({ context: { queryClient, workspace } }) => {
    if (isDemo(await queryClient.ensureQueryData(instanceQuery))) throw notFound();
    if (can(workspace, "project.manage")) return;
    const own = await queryClient.fetchInfiniteQuery(projectsQuery(workspace.slug, { manage: true }));
    if (!own.pages[0]?.items.length) throw notFound();
  },
});

const importExportRoute = createRoute({
  getParentRoute: () => importsRoute,
  path: "/",
  component: function ImportExport() {
    const { user, workspace } = importExportRoute.useRouteContext();
    return <ImportExportScreen key={workspace.id} user={user} workspace={workspace} />;
  },
});

const chooseFileRoute = createRoute({
  getParentRoute: () => importsRoute,
  path: "/csv",
  validateSearch: ({ project }: Record<string, unknown>): { project?: string } => (typeof project === "string" ? { project } : {}),
  component: function ChooseFile() {
    const { user, workspace } = chooseFileRoute.useRouteContext();
    return <ChooseFileScreen key={workspace.id} user={user} workspace={workspace} project={chooseFileRoute.useSearch().project} />;
  },
});

const importRoute = createRoute({
  getParentRoute: () => importsRoute,
  path: "/$import",
  validateSearch: ({ step }: Record<string, unknown>): { step?: "preview" } => (step === "preview" ? { step } : {}),
  beforeLoad: async ({ context: { queryClient }, params }) => {
    try {
      await queryClient.fetchQuery(importQuery(params.slug, params.import));
    } catch (error) {
      // 422: not an ID.
      if (error instanceof ApiError && (error.status === 404 || error.status === 422)) throw notFound();
      throw error;
    }
  },
  component: function Import() {
    const { user, workspace } = importRoute.useRouteContext();
    const { import: id } = importRoute.useParams();
    return <ImportScreen key={id} user={user} workspace={workspace} id={id} preview={importRoute.useSearch().step === "preview"} />;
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

const notificationsRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/notifications",
  component: function Notifications() {
    const { user, workspace } = notificationsRoute.useRouteContext();
    return <NotificationsScreen key={workspace.id} user={user} workspace={workspace} />;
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

/** The pages that only builds with paid features have: about the workspace, and for admins of the installation. */
const paidPageRoute = createRoute({
  getParentRoute: () => workspaceRoute,
  path: "/settings/$page",
  beforeLoad: async ({ context: { queryClient, user, workspace }, params }) => {
    const instance = await queryClient.fetchQuery(instanceQuery);
    const about = workspacePage(instance, workspace, params.page);
    if (about) return { page: about };
    const pages = installationParts(instance, user)?.installationPages;
    const page = pages && Object.hasOwn(pages, params.page) ? pages[params.page] : undefined;
    if (!page) throw notFound();
    try {
      await page.load(queryClient);
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) throw notFound();
      throw error;
    }
    return { page };
  },
  component: function PaidPage() {
    const { user, workspace, page } = paidPageRoute.useRouteContext();
    return <page.Component key={workspace.id} user={user} workspace={workspace} />;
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
  signUpRoute,
  ssoRoute,
  createWorkspaceRoute,
  inviteRoute,
  joinRoute,
  forgotPasswordRoute,
  resetPasswordRoute,
  unsubscribeRoute,
  workspaceRoute.addChildren([
    dashboardRoute,
    yourWorkRoute,
    projectsRoute,
    projectRoute,
    workItemsRoute,
    cyclesRoute,
    completedCycleRoute,
    viewsRoute,
    viewRoute,
    pagesRoute,
    pageRoute,
    workItemRoute,
    archiveRoute,
    docsRoute,
    inboxRoute,
    generalRoute,
    profileRoute,
    preferencesRoute,
    notificationsRoute,
    securityRoute,
    membersRoute,
    labelsRoute,
    integrationsRoute.addChildren([allIntegrationsRoute, gitHubRoute, slackRoute]),
    importsRoute.addChildren([importExportRoute, chooseFileRoute, importRoute]),
    projectSettingsRoute,
    paidPageRoute,
    inviteTeamRoute,
    getStartedRoute,
  ]),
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
