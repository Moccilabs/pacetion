import {
  Add01Icon,
  Archive01Icon,
  ArrowLeft01Icon,
  BookOpen01Icon,
  CheckmarkCircle02Icon,
  CubeIcon,
  DashboardSquare01Icon,
  Download01Icon,
  File02Icon,
  Folder01Icon,
  Home01Icon,
  InboxIcon,
  Logout01Icon,
  Menu01Icon,
  Notification01Icon,
  Plug01Icon,
  PreferenceHorizontalIcon,
  RefreshIcon,
  Search01Icon,
  SecurityCheckIcon,
  Settings01Icon,
  Tag01Icon,
  UserCircleIcon,
  UserIcon,
  UserMultipleIcon,
  ViewIcon,
} from "@hugeicons/core-free-icons";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useMatchRoute } from "@tanstack/react-router";
import { Fragment, type ReactNode, useRef } from "react";
import type { Project, User, Workspace } from "../api/client";
import { inboxCountsQuery, instanceQuery, openWork, projectsQuery, yourWorkGroupsQuery } from "../api/queries";
import { useDemo } from "../demo";
import { modifierKey } from "../device";
import { installationParts, type PaidParts, type WorkspacePages, workspacePages } from "../paid";
import { can } from "../roles";
import { PaletteProvider, useOpenPalette } from "../screens/search/provider";
import { NewWorkItemProvider, useNewWorkItem } from "../screens/work-items/new-work-item";
import { initials, Picture } from "./avatar";
import { WorkspaceLogo } from "./brand";
import { DemoNotice } from "./demo-notice";
import { Icon, type IconSvgElement } from "./icon";
import { usePicture } from "./pictures";
import { useSignOut } from "./sign-out";

const accountMenuId = "account-menu";

type Section = "home" | "your-work" | "projects" | "inbox" | "archive" | "docs" | "settings";

type ShellProps = {
  user: User;
  workspace: Workspace;
  title: string;
  section?: Section;
  /** The one that the page is about. */
  project?: Project;
  /** Stands before the title in the header. */
  parent?: ReactNode;
  /** Buttons at the right end of the header. */
  actions?: ReactNode;
  /** Says something about the whole page, below the header. */
  banner?: ReactNode;
  children: ReactNode;
};

/** The frame around every page of a workspace. Entries appear once their page exists. */
export function AppShell({ user, workspace, title, section = "home", project, parent, actions, banner, children }: ShellProps) {
  const instance = useQuery({ ...instanceQuery, staleTime: 60_000 }).data;
  const parts = installationParts(instance, user);
  const pages = workspacePages(instance, user, workspace);
  const demo = useDemo();
  return (
    <NewWorkItemProvider user={user} workspace={workspace} project={project}>
      <PaletteProvider user={user} workspace={workspace} project={project}>
        <div className="flex h-dvh flex-col md:flex-row md:gap-2 md:bg-canvas md:p-2">
          <IconRail user={user} workspace={workspace} section={section} />
          <div className="flex min-h-0 min-w-0 flex-1 flex-col bg-background md:overflow-hidden md:rounded-[14px] md:border md:border-border">
            {demo && <DemoNotice />}
            {parts && <parts.InstallationNotice workspace={workspace} />}
            <Header workspace={workspace} title={title} section={section} parent={parent} actions={actions} />
            <MobileTopBar workspace={workspace} title={title} section={section} project={project} parts={parts} pages={pages} />
            {banner}
            <div className="flex min-h-0 flex-1">
              <Sidebar workspace={workspace} section={section} project={project} parts={parts} pages={pages} className="hidden border-r border-border md:flex" />
              <main className="flex min-w-0 flex-1 flex-col overflow-y-auto">{children}</main>
            </div>
          </div>
          <TabBar workspace={workspace} section={section} />
          <AccountMenu user={user} />
        </div>
      </PaletteProvider>
    </NewWorkItemProvider>
  );
}

const railItem = (active: boolean) =>
  `flex size-10 items-center justify-center rounded-[10px] ${active ? "border border-border bg-background text-info" : "text-muted-foreground"}`;

function IconRail({ user, workspace, section }: { user: User; workspace: Workspace; section: Section }) {
  const picture = usePicture(user.id);
  const unread = useUnread(workspace);
  return (
    <nav aria-label="Main" className="hidden w-12 shrink-0 flex-col items-center gap-1.5 py-1 md:flex">
      <Link to="/$slug" activeOptions={{ exact: true }} params={{ slug: workspace.slug }} aria-label="Pacetion home" className="mb-4 rounded-[10px]">
        <WorkspaceLogo workspace={workspace} size={40} radius={10} />
      </Link>
      <Link
        to="/$slug"
        activeOptions={{ exact: true }}
        params={{ slug: workspace.slug }}
        aria-label={workspace.name}
        className={railItem(section === "home" || section === "your-work" || section === "projects")}
      >
        <Icon icon={Folder01Icon} size={18} />
      </Link>
      <button
        type="button"
        popoverTarget={accountMenuId}
        aria-label={`Account of ${user.name}`}
        className="flex size-10 items-center justify-center rounded-[10px]"
      >
        {picture ? (
          <Picture key={picture} url={picture} className="size-[26px] border border-border text-[10px]" fallback={initials(user.name)} />
        ) : (
          <span className="flex size-[26px] items-center justify-center rounded-full border border-border bg-background text-[10px] font-semibold text-muted-foreground">
            {initials(user.name)}
          </span>
        )}
      </button>
      <span className="h-px w-4 bg-border" />
      <Link to="/$slug/inbox" params={{ slug: workspace.slug }} aria-label={unread ? `Inbox, ${unread} unread` : "Inbox"} className={railItem(section === "inbox")}>
        <Icon icon={InboxIcon} size={18} />
      </Link>
      <Link to="/$slug/archive" params={{ slug: workspace.slug }} aria-label="Archive" className={railItem(section === "archive")}>
        <Icon icon={Archive01Icon} size={18} />
      </Link>
      <Link to="/$slug/docs" params={{ slug: workspace.slug }} aria-label="Docs" className={railItem(section === "docs")}>
        <Icon icon={BookOpen01Icon} size={18} />
      </Link>
      <Link to={firstSettingsPage(workspace)} params={{ slug: workspace.slug }} aria-label="Settings" className={railItem(section === "settings")}>
        <Icon icon={Settings01Icon} size={18} />
      </Link>
      <Bell workspace={workspace} size={18} className="mt-auto size-10 rounded-[10px] text-muted-foreground" />
    </nav>
  );
}

/** How many notifications the user has not read yet. Undefined until it is known. */
const useUnread = (workspace: Workspace) => useQuery(inboxCountsQuery(workspace.slug)).data?.unread;

/** Leads to what is new in the inbox, which is the only page about notifications. */
function Bell({ workspace, size, className }: { workspace: Workspace; size: number; className: string }) {
  const unread = useUnread(workspace);
  return (
    <Link
      to="/$slug/inbox"
      params={{ slug: workspace.slug }}
      search={{ tab: "unread" }}
      aria-label={unread ? `Notifications, ${unread} unread` : "Notifications"}
      className={`flex shrink-0 items-center justify-center ${className}`}
    >
      <span className="relative">
        <Icon icon={Notification01Icon} size={size} />
        {unread ? <span className="absolute -top-[2px] -right-[2px] size-[7px] rounded-full bg-destructive outline-[1.5px] outline-background md:outline-canvas" /> : null}
      </span>
    </Link>
  );
}

function Header({ workspace, title, section, parent, actions }: Pick<ShellProps, "workspace" | "title" | "parent" | "actions"> & { section: Section }) {
  return (
    <header className="hidden h-[60px] shrink-0 items-center gap-3 border-b border-border px-4 text-[15px] md:flex">
      <div className="flex min-w-0 flex-1 items-center gap-1">
        <span className="truncate text-muted-foreground">{workspace.name}</span>
        {section === "settings" && <span className="text-muted-foreground">/ Settings</span>}
        {parent && <span className="flex shrink-0 gap-1 text-muted-foreground">/ {parent}</span>}
        <span className="text-muted-foreground">/</span>
        <span className="truncate font-medium">{title}</span>
      </div>
      <SearchButton />
      <div className="flex shrink-0 justify-end gap-2 lg:min-w-0 lg:flex-1 lg:shrink">{actions}</div>
    </header>
  );
}

/** Looks like the field that it opens. */
function SearchButton() {
  return (
    <button
      type="button"
      aria-label="Search work items"
      aria-haspopup="dialog"
      aria-keyshortcuts="Control+K Meta+K"
      onClick={useOpenPalette()}
      className="flex h-10 w-48 shrink-0 items-center gap-2 rounded-md bg-muted px-3 text-[14px] text-muted-foreground lg:w-[360px] xl:w-[500px]"
    >
      <Icon icon={Search01Icon} />
      <span className="flex-1 truncate text-left">Search work items</span>
      <span aria-hidden className="text-[11px] font-medium max-lg:hidden">
        {modifierKey === "⌘" ? "⌘K" : "Ctrl K"}
      </span>
    </button>
  );
}

/** The workspace's settings for those who can change them. Everyone has their own account. */
const firstSettingsPage = (workspace: Workspace) => (can(workspace, "workspace.manage") ? "/$slug/settings/general" : "/$slug/settings/profile");

type SidebarProps = {
  workspace: Workspace;
  section: Section;
  project: Project | undefined;
  parts: PaidParts | undefined;
  /** Those of the paid features about this workspace. */
  pages: WorkspacePages;
  /** On a phone the sidebar also has to lead to what the rail shows on larger screens. */
  withRail?: boolean;
  className?: string;
};

function Sidebar({ workspace, section, project, parts, pages, withRail = false, className }: SidebarProps) {
  return (
    <nav
      aria-label={section === "settings" ? "Settings" : workspace.name}
      className={`w-56 shrink-0 flex-col gap-0.5 overflow-y-auto bg-background px-3 py-3.5 ${className ?? "flex"}`}
    >
      {section === "settings" ? (
        <>
          <p className="mb-2.5 flex h-8 items-center gap-2 px-1 text-[16px] font-semibold">
            <Link to="/$slug" activeOptions={{ exact: true }} params={{ slug: workspace.slug }} aria-label={`Back to ${workspace.name}`} className="rounded-sm">
              <Icon icon={ArrowLeft01Icon} />
            </Link>
            Settings
          </p>
          <SidebarHeading>Account</SidebarHeading>
          <SidebarLink to="/$slug/settings/profile" workspace={workspace} icon={UserIcon}>
            Profile
          </SidebarLink>
          <SidebarLink to="/$slug/settings/preferences" workspace={workspace} icon={PreferenceHorizontalIcon}>
            Preferences
          </SidebarLink>
          <SidebarLink to="/$slug/settings/notifications" workspace={workspace} icon={Notification01Icon}>
            Notifications
          </SidebarLink>
          <SidebarLink to="/$slug/settings/security" workspace={workspace} icon={SecurityCheckIcon}>
            Security
          </SidebarLink>
          {can(workspace, "member.view") && (
            <div className="mt-3 flex flex-col gap-0.5">
              <SidebarHeading>Workspace</SidebarHeading>
              {can(workspace, "workspace.manage") && (
                <SidebarLink to="/$slug/settings/general" workspace={workspace} icon={Settings01Icon}>
                  General
                </SidebarLink>
              )}
              <SidebarLink to="/$slug/settings/members" workspace={workspace} icon={UserMultipleIcon}>
                Members
              </SidebarLink>
              <SidebarLink to="/$slug/settings/labels" workspace={workspace} icon={Tag01Icon}>
                Labels
              </SidebarLink>
              <IntegrationsLink workspace={workspace} />
              <ImportLink workspace={workspace} />
              <PaidLinks workspace={workspace} pages={pages} />
            </div>
          )}
          {parts && (
            <div className="mt-3 flex flex-col gap-0.5">
              <SidebarHeading>Installation</SidebarHeading>
              <PaidLinks workspace={workspace} pages={Object.entries(parts.installationPages)} />
            </div>
          )}
          <ProjectLinks workspace={workspace} settings />
        </>
      ) : (
        <>
          <p className="flex h-8 items-center gap-2 px-1 text-[16px] font-semibold">
            {/* On larger screens the rail shows it. */}
            {withRail && workspace.logo_id && <WorkspaceLogo workspace={workspace} size={24} radius={6} />}
            <span className="truncate">{workspace.name}</span>
          </p>
          <NewWorkItemButton />
          <SidebarLink to="/$slug" workspace={workspace} icon={Home01Icon}>
            Home
          </SidebarLink>
          <YourWorkLink workspace={workspace} />
          {withRail && (
            <SidebarLink to="/$slug/inbox" workspace={workspace} icon={InboxIcon}>
              Inbox
            </SidebarLink>
          )}
          {withRail && (
            <SidebarLink to="/$slug/archive" workspace={workspace} icon={Archive01Icon}>
              Archive
            </SidebarLink>
          )}
          {withRail && (
            <SidebarLink to="/$slug/docs" workspace={workspace} icon={BookOpen01Icon}>
              Docs
            </SidebarLink>
          )}
          {withRail && (
            <SidebarLink to={firstSettingsPage(workspace)} workspace={workspace} icon={Settings01Icon}>
              Settings
            </SidebarLink>
          )}
          <div className="mt-3 flex flex-col gap-0.5">
            <SidebarHeading>Workspace</SidebarHeading>
            <SidebarLink to="/$slug/projects" workspace={workspace} icon={Folder01Icon}>
              Projects
            </SidebarLink>
          </div>
          <ProjectLinks workspace={workspace} current={project} />
        </>
      )}
    </nav>
  );
}

function IntegrationsLink({ workspace }: { workspace: Workspace }) {
  const demo = useDemo();
  if (demo || !can(workspace, "workspace.manage")) return null;
  return (
    <SidebarLink to="/$slug/settings/integrations" workspace={workspace} icon={Plug01Icon} withSubpages>
      Integrations
    </SidebarLink>
  );
}

/** With how much the user still has to do. */
function YourWorkLink({ workspace }: { workspace: Workspace }) {
  const open = useQuery({ ...yourWorkGroupsQuery(workspace.slug, openWork), staleTime: 60_000 }).data?.total;
  return (
    <SidebarLink to="/$slug/your-work" workspace={workspace} icon={UserCircleIcon}>
      <span className="flex-1">Your work</span>
      {open !== undefined && open > 0 && (
        <>
          <span aria-hidden className="text-[12px] font-normal text-muted-foreground">
            {open}
          </span>
          <span className="sr-only">, {open} open</span>
        </>
      )}
    </SidebarLink>
  );
}

/** For those who may import into every project, or into their own. */
function ImportLink({ workspace }: { workspace: Workspace }) {
  const demo = useDemo();
  const own = useInfiniteQuery(projectsQuery(workspace.slug, { manage: true }));
  if (demo) return null;
  if (!can(workspace, "project.manage") && !own.data?.pages[0]?.items.length) return null;
  return (
    <SidebarLink to="/$slug/settings/import-export" workspace={workspace} icon={Download01Icon} withSubpages>
      Import & export
    </SidebarLink>
  );
}

function PaidLinks({ workspace, pages }: { workspace: Workspace; pages: [name: string, { title: string; icon: IconSvgElement }][] }) {
  return pages.map(([name, { title, icon }]) => (
    <Link
      key={name}
      to="/$slug/settings/$page"
      params={{ slug: workspace.slug, page: name }}
      activeOptions={{ includeSearch: false }}
      className={`${sidebarLink} aria-[current=page]:bg-muted aria-[current=page]:font-medium`}
    >
      <Icon icon={icon} />
      {title}
    </Link>
  ));
}

function NewWorkItemButton() {
  const open = useNewWorkItem();
  if (!open) return null;
  return (
    <button
      type="button"
      data-leaves-navigation
      aria-keyshortcuts="C"
      onClick={() => open()}
      className="my-2 flex h-9 shrink-0 items-center gap-2 rounded-md border border-border bg-background px-3 text-[14px] font-medium shadow-control transition-colors duration-150 hover:bg-accent"
    >
      <Icon icon={Add01Icon} />
      New work item
    </button>
  );
}

function SidebarHeading({ children }: { children: string }) {
  return <p className="flex h-8 shrink-0 items-center px-2 text-[11px] font-medium tracking-[0.6px] text-muted-foreground uppercase">{children}</p>;
}

type ProjectLinksProps = {
  workspace: Workspace;
  /** Leads to their settings, and leaves out the projects whose settings the user may not change. */
  settings?: boolean;
  /** Shows what there is in this project. */
  current?: Project | undefined;
};

function ProjectLinks({ workspace, settings = false, current }: ProjectLinksProps) {
  const query = useInfiniteQuery(projectsQuery(workspace.slug, { manage: settings }));
  const projects = query.data?.pages.flatMap((page) => page.items) ?? [];
  // Every other page about a project belongs to its work items.
  const matches = useMatchRoute();
  const inPages = matches({ to: "/$slug/projects/$project/pages" }) || matches({ to: "/$slug/pages/$page" });
  const inList = !inPages && !matches({ to: "/$slug/projects/$project" }) && !matches({ to: "/$slug/projects/$project/cycles", fuzzy: true }) && !matches({ to: "/$slug/projects/$project/views", fuzzy: true });
  if (projects.length === 0) return null;
  return (
    <div className="mt-3 flex flex-col gap-0.5">
      <SidebarHeading>Projects</SidebarHeading>
      {projects.map((project) => (
        <Fragment key={project.id}>
          <Link
            activeOptions={{ exact: true }}
            to={settings ? "/$slug/settings/projects/$project" : "/$slug/projects/$project"}
            params={{ slug: workspace.slug, project: project.identifier }}
            className={`${sidebarLink} ${settings ? "aria-[current=page]:bg-muted aria-[current=page]:font-medium" : ""}`}
          >
            <Icon icon={CubeIcon} />
            <span className="truncate">{project.name}</span>
          </Link>
          {project.id === current?.id && (
            <div className="ml-[15px] flex flex-col gap-0.5 border-l border-border py-0.5 pl-2.5">
              <Link to="/$slug/projects/$project" params={{ slug: workspace.slug, project: project.identifier }} activeOptions={{ exact: true }} className={projectPage}>
                <Icon icon={DashboardSquare01Icon} className="text-warning" />
                Overview
              </Link>
              <Link to="/$slug/projects/$project/work-items" params={{ slug: workspace.slug, project: project.identifier }} className={`${projectPage} ${inList ? "bg-muted font-medium" : ""}`}>
                <Icon icon={CheckmarkCircle02Icon} className="text-success" />
                <span className="flex-1">Work items</span>
                <span className="text-[12px] font-normal text-muted-foreground">{project.item_count}</span>
              </Link>
              <Link to="/$slug/projects/$project/cycles" params={{ slug: workspace.slug, project: project.identifier }} className={projectPage}>
                <Icon icon={RefreshIcon} className="text-destructive" />
                Cycles
              </Link>
              <Link to="/$slug/projects/$project/views" params={{ slug: workspace.slug, project: project.identifier }} className={projectPage}>
                <Icon icon={ViewIcon} className="text-success" />
                Views
              </Link>
              <Link to="/$slug/projects/$project/pages" params={{ slug: workspace.slug, project: project.identifier }} className={`${projectPage} ${inPages ? "bg-muted font-medium" : ""}`}>
                <Icon icon={File02Icon} className="text-destructive" />
                Pages
              </Link>
            </div>
          )}
        </Fragment>
      ))}
      {query.hasNextPage && (
        <button type="button" onClick={() => void query.fetchNextPage()} className={`${sidebarLink} text-muted-foreground`}>
          Show more
        </button>
      )}
    </div>
  );
}

const projectPage = "flex h-[30px] shrink-0 items-center gap-2 rounded-md px-2 text-[14px] transition-colors duration-150 hover:bg-accent aria-[current=page]:bg-muted aria-[current=page]:font-medium";
const sidebarLink = "flex h-8 shrink-0 items-center gap-2 rounded-md px-2 text-[14px] transition-colors duration-150 hover:bg-accent";

type SidebarLinkProps = {
  to: "/$slug" | "/$slug/your-work" | "/$slug/projects" | "/$slug/inbox" | "/$slug/archive" | "/$slug/docs" | `/$slug/settings/${"general" | "members" | "labels" | "integrations" | "import-export" | "profile" | "preferences" | "notifications" | "security"}`;
  workspace: Workspace;
  icon: IconSvgElement;
  /** Whether it is also the current one on the pages below it. */
  withSubpages?: boolean;
  children: ReactNode;
};

function SidebarLink({ to, workspace, icon, withSubpages = false, children }: SidebarLinkProps) {
  return (
    <Link
      to={to}
      params={{ slug: workspace.slug }}
      activeOptions={{ exact: !withSubpages, includeSearch: false }}
      className={`${sidebarLink} ${
        to === "/$slug" ? "" : "aria-[current=page]:bg-muted aria-[current=page]:font-medium"
      }`}
    >
      <Icon icon={icon} />
      {children}
    </Link>
  );
}

function MobileTopBar({ workspace, title, section, project, parts, pages }: Pick<ShellProps, "title"> & SidebarProps) {
  const drawer = useRef<HTMLDialogElement>(null);
  const close = () => drawer.current?.close();
  return (
    <header className="flex h-[52px] shrink-0 items-center gap-1.5 border-b border-border px-2.5 md:hidden">
      <button
        type="button"
        aria-label="Open navigation"
        onClick={() => drawer.current?.showModal()}
        className="flex size-9 items-center justify-center rounded-full hover:bg-accent"
      >
        <Icon icon={Menu01Icon} size={20} />
      </button>
      <span className="min-w-0 flex-1 truncate text-[17px] font-semibold">{title}</span>
      <button type="button" aria-label="Search" aria-haspopup="dialog" onClick={useOpenPalette()} className="flex size-9 shrink-0 items-center justify-center rounded-full hover:bg-accent">
        <Icon icon={Search01Icon} size={20} />
      </button>
      <Bell workspace={workspace} size={20} className="size-9 rounded-full hover:bg-accent" />
      {/* A click on the dialog itself is a click on its backdrop; Escape closes it natively. */}
      {/* oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-noninteractive-element-interactions */}
      <dialog
        ref={drawer}
        aria-label="Navigation"
        onClick={(event) => {
          if (event.target === event.currentTarget || (event.target as Element).closest("a, [data-leaves-navigation]")) close();
        }}
        className="open:animate-sheet m-0 h-dvh max-h-none border-r border-border bg-background text-foreground backdrop:bg-overlay"
      >
        <Sidebar workspace={workspace} section={section} project={project} parts={parts} pages={pages} withRail />
      </dialog>
    </header>
  );
}

function TabBar({ workspace, section }: { workspace: Workspace; section: Section }) {
  const item = "flex flex-1 flex-col items-center gap-1 py-1 text-[10px] font-medium";
  const unread = useUnread(workspace);
  return (
    <nav aria-label="Main" className="flex h-[84px] shrink-0 border-t border-border bg-background px-2 pt-2 pb-7 md:hidden">
      <Link to="/$slug" activeOptions={{ exact: true }} params={{ slug: workspace.slug }} className={`${item} ${section === "home" || section === "docs" ? "" : "text-muted-foreground"}`}>
        <Icon icon={Home01Icon} size={22} />
        Home
      </Link>
      <Link to="/$slug/your-work" params={{ slug: workspace.slug }} activeOptions={{ includeSearch: false }} className={`${item} ${section === "your-work" || section === "projects" ? "" : "text-muted-foreground"}`}>
        <Icon icon={CheckmarkCircle02Icon} size={22} />
        Work
      </Link>
      <Link to="/$slug/inbox" params={{ slug: workspace.slug }} aria-label={unread ? `Inbox, ${unread} unread` : "Inbox"} className={`${item} ${section === "inbox" ? "" : "text-muted-foreground"}`}>
        <span className="relative">
          <Icon icon={InboxIcon} size={22} />
          {unread ? (
            <span className="absolute -top-1.5 left-3 flex h-[15px] min-w-[15px] items-center justify-center rounded-full bg-destructive px-1 text-[9px] font-semibold text-on-destructive">
              {unread > 99 ? "99+" : unread}
            </span>
          ) : null}
        </span>
        Inbox
      </Link>
      <button type="button" aria-haspopup="dialog" onClick={useOpenPalette()} className={`${item} text-muted-foreground`}>
        <Icon icon={Search01Icon} size={22} />
        Search
      </button>
      <button type="button" popoverTarget={accountMenuId} className={`${item} ${section === "settings" || section === "archive" ? "" : "text-muted-foreground"}`}>
        <Icon icon={UserIcon} size={22} />
        Me
      </button>
    </nav>
  );
}

function AccountMenu({ user }: { user: User }) {
  const signOut = useSignOut(user);
  return (
    <>
      <div
        id={accountMenuId}
        popover="auto"
        className="open:animate-menu inset-auto right-2 bottom-[92px] m-0 w-58 rounded-md border border-border bg-card p-1 text-foreground shadow-menu md:top-[120px] md:right-auto md:bottom-auto md:left-[60px]"
      >
        <div className="px-2 py-1.5">
          <p className="truncate text-[13px] font-medium">{user.name}</p>
          <p className="truncate text-[12px] text-muted-foreground">{user.email}</p>
        </div>
        <hr className="-mx-1 my-1 border-border" />
        <button
          type="button"
          disabled={signOut.isPending}
          onClick={signOut.start}
          className="flex h-8 w-full items-center gap-2 rounded-sm px-2 text-[13px] text-destructive hover:bg-destructive-muted focus-visible:outline-offset-[-2px]"
        >
          <Icon icon={Logout01Icon} />
          Log out
        </button>
        {signOut.error && (
          <p role="alert" className="px-2 py-1.5 text-[12px] text-destructive">
            {signOut.error.message}
          </p>
        )}
      </div>
      {signOut.question}
    </>
  );
}
