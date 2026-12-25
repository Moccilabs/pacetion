import type { QueryClient } from "@tanstack/react-query";
import type { ComponentType } from "react";
import type { Instance, User, Workspace } from "./api/client";
import type { IconSvgElement } from "./components/icon";

type PageProps = { user: User; workspace: Workspace };

/** A page under Settings that manages the installation. */
type InstallationPage = {
  title: string;
  icon: IconSvgElement;
  /** Loads what the page shows. A 404 means that the user may not know about the page. */
  load: (queryClient: QueryClient) => Promise<unknown>;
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
  /** Above every page of a workspace, for the admins of the installation. */
  InstallationNotice: ComponentType<{ workspace: Workspace }>;
  signIn: SignInMethod;
};

// The only place in the core that knows of ee/ (AD-7). Without that directory, the list is empty
// and the core builds on its own.
const found = import.meta.glob<PaidParts>("./ee/index.ts", { eager: true, import: "paid" });

/** Undefined in the core, when the server is one without paid features, and for everyone else than admins of the installation. */
export function installationParts(instance: Instance | undefined, user: User): PaidParts | undefined {
  return instance?.edition === "enterprise" && user.is_instance_admin ? found["./ee/index.ts"] : undefined;
}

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
