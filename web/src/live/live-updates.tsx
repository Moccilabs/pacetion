import { type QueryClient, type QueryKey, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { useEffect, useEffectEvent } from "react";
import { ApiError, type Project, type User, type Workspace } from "../api/client";
import { findWorkspace } from "../api/find-workspace";
import { loadAgain } from "../api/load-again";
import { meQuery, projectQuery, workspaceQuery } from "../api/queries";
import { follow, type Message } from "./connection";
import { isHeld } from "./hold";
import { everything, type Outdated, outdatedBy } from "./signals";

/** How long signals are collected, so that a change of 100 work items is loaded once. */
const collectFor = 200;

/** Loads what other people change while a page of the workspace is open (AD-5). */
export function LiveUpdates({ user, workspace }: { user: User; workspace: Workspace }) {
  const queryClient = useQueryClient();
  const checkRoute = useRouteCheck(user, workspace);
  const load = useEffectEvent(async ({ queries, route }: Outdated) => {
    const routeIsFine = route ? await checkRoute() : true;
    // Otherwise the page is about to change, and would only collect refusals.
    if (routeIsFine) await Promise.all(distinct(queries).map((queryKey) => loadAgain(queryClient, queryKey)));
  });
  const outdated = useEffectEvent((message: Message): Outdated => {
    if (message === "reload") return everything;
    return message === "refused" ? { queries: [], route: true } : outdatedBy(message.signal, workspace.slug);
  });

  useEffect(() => {
    const stop = new AbortController();
    const collect = collector(queryClient, (next) => load(next), stop.signal);
    // Tabs in which somebody else signed in before belong to them until they are loaded again.
    follow(`pacetion ${workspace.id} ${user.id}`, `/api/v1/workspaces/${encodeURIComponent(workspace.slug)}/events`, (message) => collect(outdated(message)), stop.signal);
    return () => stop.abort();
  }, [queryClient, workspace.id, workspace.slug, user.id]);
  return null;
}

/** Returns a function that waits a moment and then loads everything it was called with at once. */
function collector(queryClient: QueryClient, load: (outdated: Outdated) => Promise<void>, stopped: AbortSignal) {
  let waiting: Outdated | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let loading = false;
  const flush = async () => {
    timer = undefined;
    // A change on its way shows already, and what is stored now would hide it for a moment. A load
    // that a newer one keeps interrupting would never end. The next page of a list would be stopped,
    // as if nobody had asked for it. So all of these come first.
    if (loading || isHeld() || queryClient.isMutating() > 0 || isLoadingMore(queryClient)) {
      schedule();
      return;
    }
    const next = waiting!;
    waiting = undefined;
    loading = true;
    try {
      await load(next);
    } finally {
      loading = false;
    }
  };
  const schedule = () => {
    if (!stopped.aborted) timer ??= setTimeout(() => void flush(), collectFor);
  };
  stopped.addEventListener("abort", () => clearTimeout(timer));
  return ({ queries, route }: Outdated) => {
    if (queries.length === 0 && !route) return;
    waiting = { queries: [...(waiting?.queries ?? []), ...queries], ...((route || waiting?.route) && { route: true }) };
    schedule();
  };
}

/** Whether a list is being loaded further, as with "Load older entries". */
const isLoadingMore = (queryClient: QueryClient) => queryClient.isFetching({ predicate: ({ state }) => Boolean(state.fetchMeta?.fetchMore) }) > 0;

const covers = (a: QueryKey, b: QueryKey) => a.length <= b.length && a.every((part, n) => part === b[n]);

/** Leaves out keys that another one in the list covers. */
function distinct(keys: QueryKey[]): QueryKey[] {
  return keys.filter((key, n) => !keys.some((other, m) => m !== n && covers(other, key) && (!covers(key, other) || m < n)));
}

const isRefused = (error: unknown) => error instanceof ApiError && [401, 403, 404].includes(error.status);

/**
 * Returns a function that looks whether the user, the workspace and the project of the page are
 * still the same, and opens the page again if not. It keeps forms as they are when nothing
 * changed, and also when the server gives no answer. False means that the page will change.
 */
function useRouteCheck(user: User, workspace: Workspace) {
  const queryClient = useQueryClient();
  const router = useRouter();
  return async (): Promise<boolean> => {
    const project = (router.state.matches.at(-1)?.context as { project?: Project } | undefined)?.project;
    try {
      const [nextUser, nextWorkspace, nextProject] = await Promise.all([
        queryClient.fetchQuery(meQuery),
        queryClient.fetchQuery(workspaceQuery(workspace.slug)),
        project && queryClient.fetchQuery(projectQuery(workspace.slug, project.id)),
      ]);
      if (same(nextUser, user) && same(nextWorkspace, workspace) && same(nextProject, project)) return true;
    } catch (error) {
      if (!isRefused(error)) return true;
      const found = await findWorkspace(workspace.id).catch(() => undefined);
      // Someone changed the URL of the workspace: the same page at its new address.
      if (found && found.slug !== workspace.slug) {
        await router.navigate({ to: ".", params: { slug: found.slug } as never, search: true, replace: true });
        return false;
      }
      const { href } = router.state.location;
      await router.invalidate();
      // A text can still be read when its project was archived. Everything else is gone.
      return router.state.location.href === href && router.state.matches.every(({ status }) => status === "success");
    }
    await router.invalidate();
    return true;
  };
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
