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

/** What the code in ee/ adds to the web app. */
export type PaidParts = {
  /** By the last part of their address, /…/settings/<name>. */
  installationPages: Record<string, InstallationPage>;
  /** Above every page of a workspace, for the admins of the installation. */
  InstallationNotice: ComponentType<{ workspace: Workspace }>;
};

// The only place in the core that knows of ee/ (AD-7). Without that directory, the list is empty
// and the core builds on its own.
const found = import.meta.glob<PaidParts>("./ee/index.ts", { eager: true, import: "paid" });

/** Undefined in the core, when the server is one without paid features, and for everyone else than admins of the installation. */
export function installationParts(instance: Instance | undefined, user: User): PaidParts | undefined {
  return instance?.edition === "enterprise" && user.is_instance_admin ? found["./ee/index.ts"] : undefined;
}
