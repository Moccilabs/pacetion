import { type InfiniteData, infiniteQueryOptions, keepPreviousData, queryOptions, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import type { Role } from "../roles";
import { api, ApiError, type Cycle, type Label } from "./client";
import type { operations } from "./schema";

export const instanceQuery = queryOptions({
  queryKey: ["instance"],
  queryFn: async ({ signal }) => (await api.GET("/api/v1/instance", { signal })).data!,
});

/** The signed-in user, or null when nobody is signed in. */
export const meQuery = queryOptions({
  queryKey: ["me"],
  queryFn: async ({ signal }) => {
    try {
      return (await api.GET("/api/v1/me", { signal })).data!;
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) return null;
      throw error;
    }
  },
});

/** The demo of the visitor, on an installation in demo mode. */
export const demoQuery = queryOptions({
  queryKey: ["demo"],
  queryFn: async ({ signal }) => (await api.GET("/api/v1/demo", { signal })).data!,
});

/** The workspace to open after signing in: the one the user joined first. */
export const firstWorkspaceQuery = queryOptions({
  queryKey: ["workspaces", "first"],
  queryFn: async ({ signal }) => {
    const { data } = await api.GET("/api/v1/workspaces", { params: { query: { limit: 1 } }, signal });
    return data!.items[0] ?? null;
  },
});

export const workspaceQuery = (slug: string) =>
  queryOptions({
    queryKey: ["workspaces", "detail", slug],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspaces/{slug}", { params: { path: { slug } }, signal })).data!,
  });

export const slugAvailabilityQuery = (slug: string) =>
  queryOptions({
    queryKey: ["slug-availability", slug],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspace-slug-availability", { params: { query: { slug } }, signal })).data!,
  });

/** Members and pending invites are searched the same way. */
export type ListFilter = { search: string; role: Role | "" };

export const membersQuery = (slug: string, { search, role }: ListFilter) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "members", slug, search, role],
    queryFn: async ({ signal, pageParam }) => {
      const query = { ...(search && { search }), ...(role && { role }), ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/members", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

type Pages<T> = {
  data: InfiniteData<{ items: T[] }> | undefined;
  error: Error | null;
  hasNextPage: boolean;
  isFetching: boolean;
  fetchNextPage: () => Promise<unknown>;
};

/** Loads all pages of a list, however many there are, for a choice among its items. */
function useAllPages<T>({ data, error, hasNextPage, isFetching, fetchNextPage }: Pages<T>) {
  useEffect(() => {
    if (hasNextPage && !isFetching && !error) void fetchNextPage();
  }, [hasNextPage, isFetching, error, fetchNextPage]);
  return { pages: data?.pages, items: data?.pages.flatMap((page) => page.items) ?? [], error, isComplete: data !== undefined && !hasNextPage };
}

/** Every member of the workspace. */
export function useEveryone(slug: string) {
  const { items, ...rest } = useAllPages(useInfiniteQuery(membersQuery(slug, { search: "", role: "" })));
  return { members: items, ...rest };
}

const picturesQuery = (slug: string) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "pictures", slug],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 100, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/pictures", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** The pictures of everyone in the workspace who has one. */
export const usePictures = (slug: string) => useAllPages(useInfiniteQuery(picturesQuery(slug)));

/** The size of the largest file that people can attach. Undefined until it is known. */
export const useMaxFileSize = (): number | undefined => useQuery({ ...instanceQuery, staleTime: 60_000 }).data?.max_file_bytes;

export const rolesQuery = (slug: string) =>
  queryOptions({
    queryKey: ["workspaces", "roles", slug],
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/roles", { params: { path: { slug } }, signal })).data!.items,
  });

export const invitesQuery = (slug: string, { search, role }: ListFilter) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "invites", slug, search, role],
    queryFn: async ({ signal, pageParam }) => {
      const query = { ...(search && { search }), ...(role && { role }), ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/invites", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** The link that lets anyone join. The server makes one if there is none. */
export const joinLinkQuery = (slug: string) =>
  queryOptions({
    queryKey: ["workspaces", "join-link", slug],
    queryFn: async ({ signal }) => (await api.PUT("/api/v1/workspaces/{slug}/join-link", { params: { path: { slug } }, signal })).data!,
  });

/** What a link from an invite leads to, or null when it no longer works. */
export const invitationQuery = (token: string) =>
  queryOptions({
    queryKey: ["invitation", token],
    queryFn: async ({ signal }) => {
      try {
        return (await api.POST("/api/v1/invites/lookup", { body: { token }, signal })).data!;
      } catch (error) {
        // 422: longer than any token.
        if (error instanceof ApiError && (error.status === 410 || error.status === 422)) return null;
        throw error;
      }
    },
  });

/** Where the user is signed in: this session first, then the newest. */
export const sessionsQuery = infiniteQueryOptions({
  queryKey: ["sessions"],
  queryFn: async ({ signal, pageParam }) =>
    (await api.GET("/api/v1/me/sessions", { params: { query: pageParam ? { cursor: pageParam } : {} }, signal })).data!,
  initialPageParam: "",
  getNextPageParam: (page) => page.next_cursor,
});

/** Whether a link for a new password still works, or its owner has to sign in with SSO by now. */
export const resetLinkQuery = (token: string) =>
  queryOptions({
    queryKey: ["reset-link", token],
    queryFn: async ({ signal }): Promise<boolean | "sso_required"> => {
      try {
        await api.POST("/api/v1/auth/reset-password/check", { body: { token }, signal });
        return true;
      } catch (error) {
        // 422: longer than any token.
        if (error instanceof ApiError && (error.status === 410 || error.status === 422)) return false;
        if (error instanceof ApiError && error.code === "sso_required") return "sso_required";
        throw error;
      }
    },
  });

/** What a link to stop emails is about. Null when it does not work. */
export const unsubscribeQuery = (token: string) =>
  queryOptions({
    queryKey: ["unsubscribe", token],
    queryFn: async ({ signal }) => {
      try {
        return (await api.POST("/api/v1/unsubscribe/lookup", { body: { token }, signal })).data!;
      } catch (error) {
        // 422: longer than any token.
        if (error instanceof ApiError && (error.status === 400 || error.status === 422)) return null;
        throw error;
      }
    },
  });

/** Whether this installation sends invites by email. Without it, people pass the links on. */
export function useSendsEmail(): boolean {
  return useQuery({ ...instanceQuery, staleTime: 60_000 }).data?.features.includes("email") ?? false;
}

export type ProjectFilter = { search?: string; lead?: string; manage?: boolean };

/** The projects that the user sees, or only those whose settings they may change. */
export const projectsQuery = (slug: string, { search = "", lead = "", manage = false }: ProjectFilter = {}) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "projects", slug, search, lead, manage],
    queryFn: async ({ signal, pageParam }) => {
      const query = { ...(search && { search }), ...(lead && { lead }), ...(manage && { manage }), ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/projects", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** `project` is an ID, or any identifier that the project has or had. */
export const projectQuery = (slug: string, project: string) =>
  queryOptions({
    queryKey: ["workspaces", "project", slug, project],
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/projects/{project}", { params: { path: { slug, project } }, signal })).data!,
  });

/** How far projects are, for every project of the workspace or for one. */
export const overviewKey = (slug: string, ...project: [] | [string]) => ["workspaces", "overview", slug, ...project];

/** Late is what was due before today, where this browser is unless the user has chosen a timezone. */
export const overviewQuery = (slug: string, project: string) =>
  queryOptions({
    queryKey: overviewKey(slug, project),
    queryFn: async ({ signal }) => {
      const query = { timezone: Intl.DateTimeFormat().resolvedOptions().timeZone };
      return (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/overview", { params: { path: { slug, project }, query }, signal })).data!;
    },
  });

/** Everything about the pages of a workspace, except their texts. */
export const pagesKey = (slug: string) => ["workspaces", "pages", slug];

/** The pages of a project, also of an archived one, in the order in which they were made. */
export const pagesQuery = (slug: string, project: string) =>
  infiniteQueryOptions({
    queryKey: [...pagesKey(slug), "list", project],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 100, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/pages", { params: { path: { slug, project }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** All pages of a project. The first page of the list says how new the tree is. */
export function useAllProjectPages(slug: string, project: string) {
  const query = useInfiniteQuery(pagesQuery(slug, project));
  return { query, ...useAllPages(query) };
}

export const pageQuery = (slug: string, page: string) =>
  queryOptions({
    queryKey: [...pagesKey(slug), "detail", page],
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/pages/{page}", { params: { path: { slug, page } }, signal })).data!,
  });

/** The copy of a page's text for reading, which is there even when nobody can write. */
export const pageTextQuery = (slug: string, page: string) =>
  queryOptions({
    queryKey: ["workspaces", "documents", slug, "page", page],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspaces/{slug}/documents/{owner_type}/{owner_id}", { params: { path: { slug, owner_type: "page", owner_id: page } }, signal })).data!,
  });

export const docsKey = (slug: string) => ["workspaces", "docs", slug];

/** The pages of all projects, the latest change first. The first part also has what the user opened last. */
export const docsQuery = (slug: string) =>
  infiniteQueryOptions({
    queryKey: docsKey(slug),
    queryFn: async ({ signal, pageParam }) => (await api.GET("/api/v1/workspaces/{slug}/docs", { params: { path: { slug }, query: pageParam ? { cursor: pageParam } : {} }, signal })).data!,
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** What a formatted text belongs to. */
export type TextOwner = { type: "page" | "work_item"; id: string };

export const referencesKey = (slug: string) => ["workspaces", "references", slug];

/** The names of people and work items that a text only has the IDs of: at most 100 of each. */
export const referencesQuery = (slug: string, { type, id }: TextOwner, user: string[], item: string[]) =>
  queryOptions({
    queryKey: [...referencesKey(slug), type, id, user, item],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspaces/{slug}/documents/{owner_type}/{owner_id}/references", { params: { path: { slug, owner_type: type, owner_id: id }, query: { user, item } }, signal })).data!,
  });

/** Everything about the cycles of a workspace, or of one project. */
export const cyclesKey = (slug: string, ...project: [] | [string]) => ["workspaces", "cycles", slug, ...project];

export type CycleFilter = { state?: Cycle["state"] | undefined; search?: string; limit?: number };

/** The active cycles, then the upcoming ones from the next on, then the completed ones from the last on. */
export const cyclesQuery = (slug: string, project: string, { state, search = "", limit = 50 }: CycleFilter = {}) =>
  infiniteQueryOptions({
    queryKey: [...cyclesKey(slug, project), "list", { state, search, limit }],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit, ...(state && { state }), ...(search && { search }), ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/cycles", { params: { path: { slug, project }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** All cycles of a project, for choosing some of them. */
export const useAllCycles = (slug: string, project: string, enabled = true) =>
  useAllPages(useInfiniteQuery({ ...cyclesQuery(slug, project, { limit: 100 }), enabled }));

/** Everything that the page says about one cycle, from one moment. */
export const cycleProgressQuery = (slug: string, project: string, cycle: string) =>
  queryOptions({
    queryKey: [...cyclesKey(slug, project), "progress", cycle],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/cycles/{cycle}/progress", { params: { path: { slug, project, cycle } }, signal })).data!,
  });

/** Everything about the saved views of a workspace, or of one project. */
export const viewsKey = (slug: string, ...project: [] | [string]) => ["workspaces", "views", slug, ...project];

const viewsQuery = (slug: string, project: string) =>
  infiniteQueryOptions({
    queryKey: [...viewsKey(slug, project), "list"],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 100, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/views", { params: { path: { slug, project }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** All views of a project that the user may see: their own and the shared ones. */
export const useAllViews = (slug: string, project: string) => useAllPages(useInfiniteQuery(viewsQuery(slug, project)));

export const viewQuery = (slug: string, project: string, view: string) =>
  queryOptions({
    queryKey: [...viewsKey(slug, project), "one", view],
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/views/{view}", { params: { path: { slug, project, view } }, signal })).data!.view,
  });

export type ArchiveTab = "all" | "projects" | "work-items" | "pages";

export const archiveKey = (slug: string) => ["workspaces", "archive", slug];

export const archiveQuery = (slug: string, tab: ArchiveTab) =>
  infiniteQueryOptions({
    queryKey: [...archiveKey(slug), tab],
    queryFn: async ({ signal, pageParam }) => {
      const type = { all: undefined, projects: "project" as const, "work-items": "work_item" as const, pages: "page" as const }[tab];
      const query = { ...(type && { type }), ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/archive", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

export type InboxTab = "all" | "mentions" | "assigned" | "unread";

/** Everything about the inbox of the user, and what they follow. */
export const inboxKey = (slug: string, ...part: string[]) => ["workspaces", "inbox", slug, ...part];

/** What is neither done nor snoozed, the latest first. */
export const inboxQuery = (slug: string, tab: InboxTab) =>
  infiniteQueryOptions({
    queryKey: inboxKey(slug, "list", tab),
    queryFn: async ({ signal, pageParam }) => {
      const query = { tab, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/inbox", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** How many there are in each tab. Every page shows the unread ones, and signals keep them right. */
export const inboxCountsQuery = (slug: string) =>
  queryOptions({
    queryKey: inboxKey(slug, "counts"),
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/inbox/counts", { params: { path: { slug } }, signal })).data!,
    staleTime: 60_000,
  });

/** One notification, also when it is done or snoozed. */
export const notificationQuery = (slug: string, id: string) =>
  queryOptions({
    queryKey: inboxKey(slug, "one", id),
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/inbox/{notification}", { params: { path: { slug, notification: id } }, signal })).data!,
  });

/** Whether the user follows a work item. */
export const subscriptionQuery = (slug: string, item: string) =>
  queryOptions({
    queryKey: inboxKey(slug, "subscription", item),
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/work-items/{item}/subscription", { params: { path: { slug, item } }, signal })).data!,
  });

/** What the home page says about the user and their team. */
export const homeKey = (slug: string, ...part: string[]) => ["workspaces", "home", slug, ...part];

/** Days are those where this browser is, unless the user has chosen a timezone. */
const here = () => ({ timezone: Intl.DateTimeFormat().resolvedOptions().timeZone });

export type Period = NonNullable<NonNullable<operations["get-home"]["parameters"]["query"]>["within"]>;

export const homeQuery = (slug: string, within: Period) =>
  queryOptions({
    queryKey: homeKey(slug, "numbers", within),
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/home", { params: { path: { slug }, query: { within, ...here() } }, signal })).data!,
  });

/** Without a project, it is about the one in which the user has the most work items. */
export const teamQuery = (slug: string, within: Period, project: string) =>
  queryOptions({
    queryKey: homeKey(slug, "team", within, project),
    queryFn: async ({ signal }) => {
      const query = { within, ...(project && { project }), ...here() };
      return (await api.GET("/api/v1/workspaces/{slug}/home/team", { params: { path: { slug }, query }, signal })).data!;
    },
  });

export type LatestFilter = "all" | "mentions" | "comments";

/** What happened to work items in all projects, the latest first. */
export const latestActivityQuery = (slug: string, show: LatestFilter, limit: number) =>
  infiniteQueryOptions({
    queryKey: homeKey(slug, "activity", show, String(limit)),
    queryFn: async ({ signal, pageParam }) => {
      const query = { show, limit, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/home/activity", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** The work items of the user in all projects. */
export const yourWorkKey = (slug: string, ...part: string[]) => ["workspaces", "your-work", slug, ...part];

export type YourWorkFilters = Omit<NonNullable<operations["list-your-work-groups"]["parameters"]["query"]>, "timezone">;

export const yourWorkGroupsQuery = (slug: string, filters: YourWorkFilters) =>
  queryOptions({
    queryKey: [...yourWorkKey(slug, "groups"), filters],
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/your-work/groups", { params: { path: { slug }, query: { ...filters, ...here() } }, signal })).data!,
  });

/** What the user still has to do. Every page shows how much that is. */
export const openWork: YourWorkFilters = { list: "assigned", completed: false };

export const yourWorkQuery = (slug: string, filters: YourWorkFilters, limit: number) =>
  infiniteQueryOptions({
    queryKey: [...yourWorkKey(slug, "list"), filters],
    queryFn: async ({ signal, pageParam }) => {
      const query = { ...filters, ...here(), limit, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/your-work", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** All projects that the user sees, for choosing one. */
export const useAllProjects = (slug: string) => useAllPages(useInfiniteQuery(projectsQuery(slug)));

/** What the user hears about, and where. */
export const notificationSettingsQuery = (slug: string) =>
  queryOptions({
    queryKey: inboxKey(slug, "settings"),
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/notification-settings", { params: { path: { slug } }, signal })).data!,
  });

/** The projects that the user may import into. */
export const useOwnProjects = (slug: string) => useAllPages(useInfiniteQuery(projectsQuery(slug, { manage: true })));

export const statusesQuery = (slug: string, project: string) =>
  queryOptions({
    queryKey: ["workspaces", "project", slug, project, "statuses"],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/statuses", { params: { path: { slug, project } }, signal })).data!,
  });

export const projectMembersQuery = (slug: string, project: string, role: Role | "") =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "project", slug, project, "members", role],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 100, ...(role && { role }), ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/members", { params: { path: { slug, project }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

export const labelsQuery = (slug: string, group: Label["group"], search: string) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "labels", slug, group, search],
    queryFn: async ({ signal, pageParam }) => {
      const query = { group, ...(search && { search }), ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/labels", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** Of both groups. */
const allLabelsQuery = (slug: string) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "labels", slug, "all"],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 100, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/labels", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** All labels of the workspace, for choosing some of them. */
export const useAllLabels = (slug: string) => useAllPages(useInfiniteQuery(allLabelsQuery(slug)));

const projectPeopleQuery = (slug: string, project: string) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "project", slug, project, "people"],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 100, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/people", { params: { path: { slug, project }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** Everyone who sees a project: the people that work items can be assigned to. */
export const useProjectPeople = (slug: string, project: string) => useAllPages(useInfiniteQuery(projectPeopleQuery(slug, project)));

type GroupQuery = NonNullable<operations["list-work-item-groups"]["parameters"]["query"]>;
type ListQuery = NonNullable<operations["list-work-items"]["parameters"]["query"]>;

/** All sub-tasks of a work item, the oldest first. */
export function useSubTasks(slug: string, project: string, parent: string) {
  const { items, ...rest } = useAllPages(useInfiniteQuery(workItemsQuery(slug, project, { parent, sort: "created", limit: 100 })));
  return { items: items.toReversed(), ...rest };
}

/** Everything about the work items of a workspace, or of one project. */
export const workItemsKey = (slug: string, ...project: [] | [string] | [string, "list"]) => ["workspaces", "work-items", slug, ...project];

export const workItemGroupsQuery = (slug: string, project: string, query: GroupQuery) =>
  queryOptions({
    queryKey: [...workItemsKey(slug, project), "groups", query],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/work-item-groups", { params: { path: { slug, project }, query }, signal })).data!,
  });

export const workItemsQuery = (slug: string, project: string, query: Omit<ListQuery, "cursor">) =>
  infiniteQueryOptions({
    queryKey: [...workItemsKey(slug, project, "list"), query],
    queryFn: async ({ signal, pageParam }) => {
      const params = { path: { slug, project }, query: { ...query, ...(pageParam && { cursor: pageParam }) } };
      return (await api.GET("/api/v1/workspaces/{slug}/projects/{project}/work-items", { params, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** What the page of a work item shows about it. Without an ID: the pages of all of them. */
export const workItemKey = (slug: string, ...id: [] | [string]) => ["workspaces", "work-item", slug, ...id];

/** Its key begins like this, whatever the code is. */
export const workItemDetailsKey = (slug: string) => [...workItemKey(slug), "details"];

/** `item` is any code that the work item has or had. */
export const workItemDetailsQuery = (slug: string, item: string) =>
  queryOptions({
    queryKey: [...workItemDetailsKey(slug), item],
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/work-items/{item}/details", { params: { path: { slug, item } }, signal })).data!,
  });

const workItemLinksQuery = (slug: string, id: string) =>
  infiniteQueryOptions({
    queryKey: [...workItemKey(slug, id), "links"],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 100, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/work-items/{item}/links", { params: { path: { slug, item: id }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** All work items that one is linked to. */
export const useWorkItemLinks = (slug: string, id: string) => useAllPages(useInfiniteQuery(workItemLinksQuery(slug, id)));

const attachmentsQuery = (slug: string, id: string) =>
  infiniteQueryOptions({
    queryKey: [...workItemKey(slug, id), "attachments"],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 100, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/work-items/{item}/attachments", { params: { path: { slug, item: id }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** All files of a work item, without those in its comments. */
export const useAttachments = (slug: string, id: string) => useAllPages(useInfiniteQuery(attachmentsQuery(slug, id)));

const pullRequestsQuery = (slug: string, id: string) =>
  infiniteQueryOptions({
    queryKey: [...workItemKey(slug, id), "pull-requests"],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 100, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/work-items/{item}/pull-requests", { params: { path: { slug, item: id }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** All pull requests that name a work item, the latest first. */
export const usePullRequests = (slug: string, id: string) => useAllPages(useInfiniteQuery(pullRequestsQuery(slug, id)));

type NeighborQuery = NonNullable<operations["get-work-item-neighbors"]["parameters"]["query"]>;

/** The place of a work item in a list, and the ones before and after it. */
export const neighborsQuery = (slug: string, id: string, query: NeighborQuery) =>
  queryOptions({
    queryKey: [...workItemKey(slug, id), "neighbors", query],
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/work-items/{item}/neighbors", { params: { path: { slug, item: id }, query }, signal })).data!,
  });

export type ActivityFilter = "all" | "comments" | "history";

/** Comments and changes, the newest first. */
export const activityQuery = (slug: string, id: string, show: ActivityFilter) =>
  infiniteQueryOptions({
    queryKey: [...workItemKey(slug, id), "activity", show],
    queryFn: async ({ signal, pageParam }) => {
      const query = { show, limit: 30, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/work-items/{item}/activity", { params: { path: { slug, item: id }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** The work items that a code or some words lead to, in one project or in every one that the user sees. */
export const foundWorkItemsQuery = (slug: string, search: string, project?: string) =>
  queryOptions({
    queryKey: [...workItemKey(slug), "found", project, search],
    queryFn: async ({ signal }) => {
      const query = { search, limit: 10, ...(project && { project }) };
      return (await api.GET("/api/v1/workspaces/{slug}/work-items/search", { params: { path: { slug }, query }, signal })).data!.items;
    },
  });

/** The same for the search over every page, which shows more of them and says whether there are others. */
export const searchQuery = (slug: string, search: string) =>
  queryOptions({
    queryKey: [...workItemKey(slug), "search", search],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspaces/{slug}/work-items/search", { params: { path: { slug }, query: { search, limit: 20 } }, signal })).data!,
  });

/** What to call the work items with these IDs. Those that the user may not see are missing. */
export const workItemRefsQuery = (slug: string, ids: string[]) =>
  queryOptions({
    queryKey: [...workItemKey(slug), "refs", ids],
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/work-items/refs", { params: { path: { slug }, query: { id: ids } }, signal })).data!.items,
  });

/** The description of a work item. */
export const descriptionQuery = (slug: string, id: string) =>
  queryOptions({
    queryKey: ["workspaces", "documents", slug, "work_item", id],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspaces/{slug}/documents/{owner_type}/{owner_id}", { params: { path: { slug, owner_type: "work_item", owner_id: id } }, signal })).data!,
  });

/** One import, until it has ended as it changes on the server. */
export const importQuery = (slug: string, id: string) =>
  queryOptions({
    queryKey: ["workspaces", "imports", slug, "one", id],
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/imports/{import}", { params: { path: { slug, import: id } }, signal })).data!,
    refetchInterval: (query) => (query.state.data?.state === "running" ? 1000 : false),
  });

/** The imports that were started, the latest first. */
export const importsQuery = (slug: string) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "imports", slug, "list"],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 20, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/imports", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
    refetchInterval: (query) => (query.state.data?.pages.some((page) => page.items.some((item) => item.state === "running")) ? 3000 : false),
  });

/** The exports of the whole workspace, the latest first. Only owners may see them. */
export const exportsQuery = (slug: string) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "exports", slug],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 20, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/exports", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
    refetchInterval: (query) => (query.state.data?.pages.some((page) => page.items.some((item) => item.state === "running")) ? 3000 : false),
  });

/** What a draft would create. Every version of its mapping has its own preview. */
export const importPreviewQuery = (slug: string, id: string, version: number) =>
  queryOptions({
    queryKey: ["workspaces", "imports", slug, "one", id, "preview", version],
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/imports/{import}/preview", { params: { path: { slug, import: id } }, signal })).data!,
  });

/** The rows of a draft that cannot be imported, with the reasons. */
export const importProblemsQuery = (slug: string, id: string, version: number) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "imports", slug, "one", id, "problems", version],
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 50, ...(pageParam && { after: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/imports/{import}/problems", { params: { path: { slug, import: id }, query }, signal })).data!;
    },
    initialPageParam: 0,
    getNextPageParam: (page) => page.next_after,
  });

export const integrationsKey = (slug: string, ...part: string[]) => ["workspaces", "integrations", slug, ...part];

/** What can be connected, and whether it works. */
export const integrationsQuery = (slug: string) =>
  queryOptions({
    queryKey: integrationsKey(slug, "all"),
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/integrations", { params: { path: { slug } }, signal })).data!.items,
  });

/** The connection with GitHub. The first look makes a draft, which has the address for webhooks. */
export const gitHubQuery = (slug: string) =>
  queryOptions({
    queryKey: integrationsKey(slug, "github"),
    queryFn: async ({ signal }) => {
      const request = { params: { path: { slug } }, signal };
      try {
        return (await api.GET("/api/v1/workspaces/{slug}/integrations/github", request)).data!;
      } catch (error) {
        if (!(error instanceof ApiError && error.status === 404)) throw error;
        return (await api.PUT("/api/v1/workspaces/{slug}/integrations/github", request)).data!;
      }
    },
    // The repositories come a moment after the connection.
    refetchInterval: ({ state }) => (state.data?.state === "connected" && !state.data.is_loaded ? 2_000 : false),
  });

/** The connection with Slack. Without one it is a draft. */
export const slackQuery = (slug: string) =>
  queryOptions({
    queryKey: integrationsKey(slug, "slack"),
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/integrations/slack", { params: { path: { slug } }, signal })).data!,
    // The members are looked up a moment after the connection.
    refetchInterval: ({ state }) => (state.data?.state === "connected" && !state.data.is_matched ? 2_000 : false),
  });

/** Who is in Slack, by name. The list is another one once everybody was looked up. */
export const slackPeopleQuery = (slug: string, isMatched: boolean) =>
  infiniteQueryOptions({
    queryKey: integrationsKey(slug, "slack", "people", isMatched ? "matched" : "waiting"),
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 50, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/integrations/slack/people", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
    placeholderData: keepPreviousData,
  });

const repositoriesQuery = (slug: string) =>
  infiniteQueryOptions({
    queryKey: integrationsKey(slug, "github", "repositories"),
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 100, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/integrations/github/repositories", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

/** All repositories that GitHub shares or that have a project, by name. Before the first ones are there, it waits. */
export const useRepositories = (slug: string, isReady: boolean) => useAllPages(useInfiniteQuery({ ...repositoriesQuery(slug), enabled: isReady }));

/** What pull requests do to work items, for every project that has a repository. */
export const statusChangesQuery = (slug: string) =>
  queryOptions({
    queryKey: integrationsKey(slug, "github", "status-changes"),
    queryFn: async ({ signal }) => (await api.GET("/api/v1/workspaces/{slug}/integrations/github/status-changes", { params: { path: { slug } }, signal })).data!.items,
  });

/** The webhooks of the last 30 days, the latest first. No event tells of them, so an open page asks. */
export const deliveriesQuery = (slug: string) =>
  infiniteQueryOptions({
    queryKey: integrationsKey(slug, "github", "deliveries"),
    queryFn: async ({ signal, pageParam }) => {
      const query = { limit: 20, ...(pageParam && { cursor: pageParam }) };
      return (await api.GET("/api/v1/workspaces/{slug}/integrations/github/deliveries", { params: { path: { slug }, query }, signal })).data!;
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
    refetchInterval: 5_000,
  });
