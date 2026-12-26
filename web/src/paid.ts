import type { QueryClient } from "@tanstack/react-query";
import type { ComponentType } from "react";
import type { Instance, User, Workspace } from "./api/client";
import { isCloud } from "./cloud";
import type { IconSvgElement } from "./components/icon";
import { can, type Permission } from "./roles";

type PageProps = { user: User; workspace: Workspace };

/** A page under Settings that manages the installation. */
type InstallationPage = {
  title: string;
  icon: IconSvgElement;
  /** Loads what the page shows. A 404 means that the user may not know about the page. */
  load: (queryClient: QueryClient) => Promise<unknown>;
  Component: ComponentType<PageProps>;
};

/** A page under Settings about one workspace. */
type WorkspacePage = {
  title: string;
  icon: IconSvgElement;
  /** Who may open the page. */
  permission: Permission;
  /** The server lists its name in the features of the instance once there was a license for it. */
  feature: string;
  /** Only the cloud has it. */
  cloud?: true;
  Component: ComponentType<PageProps>;
};

/** A way to sign in without a password. The server lists its name in the features of the instance when people can use it. */
type SignInMethod = {
  feature: string;
  /** Leaves for the other server. `next` is the page to open after that. */
  Button: ComponentType<{ next: string | undefined; primary?: boolean }>;
  /** Where the other server sends people back to, by the last part of /sign-in/sso/<name>. */
  pages: Record<string, ComponentType>;
};

/** What the code in ee/ adds to the web app. */
export type PaidParts = {
  /** By the last part of their address, /…/settings/<name>. */
  installationPages: Record<string, InstallationPage>;
  /** By the last part of their address, too. */
  workspacePages: Record<string, WorkspacePage>;
  /** Above every page of a workspace, for the admins of the installation. */
  InstallationNotice: ComponentType<{ workspace: Workspace }>;
  signIn: SignInMethod;
  /** Explains what the plan of the workspace refuses, in the cloud. */
  PlanNotice: ComponentType<{ workspace: Workspace }>;
};

// The only place in the core that knows of ee/ (AD-7). Without that directory, the list is empty
// and the core builds on its own.
const found = import.meta.glob<PaidParts>("./ee/index.ts", { eager: true, import: "paid" });

/** Undefined in the core, when the server is one without paid features, and for everyone else than admins of the installation. */
export function installationParts(instance: Instance | undefined, user: User): PaidParts | undefined {
  return instance?.edition === "enterprise" && user.is_instance_admin ? found["./ee/index.ts"] : undefined;
}

export type WorkspacePages = [name: string, WorkspacePage][];

/** The cloud has no licenses that could be missing: it has a page, or nobody hears of it. */
function pagesOf(instance: Instance | undefined): WorkspacePages {
  if (instance?.edition !== "enterprise") return [];
  const all = Object.entries(found["./ee/index.ts"]?.workspacePages ?? {});
  return all.filter(([, page]) => (isCloud(instance) ? instance.features.includes(page.feature) : !page.cloud));
}

/** The pages about the workspace that the menu offers. Without a license, only an admin of the installation can do something about that. */
export function workspacePages(instance: Instance | undefined, user: User, workspace: Workspace): WorkspacePages {
  return pagesOf(instance).filter(([, page]) => can(workspace, page.permission) && (user.is_instance_admin || instance!.features.includes(page.feature)));
}

/** One of them by its address, for everyone who may open it. The page itself explains that it needs a license. */
export function workspacePage(instance: Instance, workspace: Workspace, name: string): WorkspacePage | undefined {
  const page = pagesOf(instance).find(([other]) => other === name)?.[1];
  return page && can(workspace, page.permission) ? page : undefined;
}

/** Undefined where workspaces have no plans. */
export const planNotice = (instance: Instance | undefined) => (instance?.features.includes("billing") ? found["./ee/index.ts"]?.PlanNotice : undefined);

/** What the sign-in page needs of a SignInMethod. */
export type SSO = Pick<SignInMethod, "Button"> & {
  /** Whether most people cannot use a password. */
  required: boolean;
};

/** Undefined in the core, and while nobody can sign in this way. */
export function ssoOf(instance: Instance | undefined): SSO | undefined {
  const signIn = instance?.edition === "enterprise" ? found["./ee/index.ts"]?.signIn : undefined;
  if (!signIn || !instance?.features.includes(signIn.feature)) return undefined;
  return { Button: signIn.Button, required: instance.features.includes(`${signIn.feature}_required`) };
}

/** A page below /sign-in/sso/. People can come back to one after the sign-in was turned off, too. */
export function ssoPage(instance: Instance, name: string): ComponentType | undefined {
  const pages = instance.edition === "enterprise" ? found["./ee/index.ts"]?.signIn.pages : undefined;
  return pages && Object.hasOwn(pages, name) ? pages[name] : undefined;
}
