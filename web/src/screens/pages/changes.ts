import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouter } from "@tanstack/react-router";
import type { InfiniteData } from "@tanstack/react-query";
import { api, type ListedPage } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { archiveKey, docsKey, pageQuery, pagesKey, pagesQuery } from "../../api/queries";
import { copyText } from "../../components/copy";
import { useToast } from "../../components/toast";
import { count } from "../../time";
import { below, type Branch, find, type Spot, treeOf, untitled } from "./tree";

export type Place = { slug: string; project: { id: string; name: string } };

const quoted = ({ title }: { title: string }) => `“${title || untitled}”`;

/** Adds a page without a title, below another one if there is one, and opens it. */
export function useNewPage({ slug, project }: Place) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const showToast = useToast();
  return useMutation({
    mutationFn: async (parent: string | undefined) =>
      (await api.POST("/api/v1/workspaces/{slug}/projects/{project}/pages", { params: { path: { slug, project: project.id } }, body: parent ? { parent_id: parent } : {} })).data!,
    onSuccess: async (page) => {
      queryClient.setQueryData(pageQuery(slug, page.id).queryKey, page);
      void loadAgain(queryClient, [...pagesKey(slug), "list"]);
      await navigate({ to: "/$slug/pages/$page", params: { slug, page: page.id } });
    },
    onError: (error) => showToast({ title: "Couldn't add a page", description: error.message, failed: true }),
  });
}

type Move = {
  page: ListedPage;
  /** Decides with the pages as they are when it is this move's turn. */
  to: (branches: Branch[]) => Spot | undefined;
};

type Listed = InfiniteData<{ items: ListedPage[]; tree_version: number }>;

/** Moves pages, one after the other. It says where a page is now, and undefined when it could not go any further. */
export function useMovePage({ slug, project }: Place, { quiet = false } = {}) {
  const queryClient = useQueryClient();
  const showToast = useToast();
  const { queryKey } = pagesQuery(slug, project.id);
  const listed = () => {
    const pages = queryClient.getQueryData<Listed>(queryKey)?.pages ?? [];
    return { branches: treeOf(pages.flatMap(({ items }) => items)), version: pages[0]?.tree_version ?? 0 };
  };
  return useMutation({
    scope: { id: `move pages ${project.id}` },
    mutationFn: async ({ page, to }: Move) => {
      const { branches, version } = listed();
      const spot = to(branches);
      if (!spot) return undefined;
      const { parent, after, first } = spot;
      const body = { tree_version: version, ...(parent && { parent_id: parent }), ...(after && { after_id: after }), ...(first && { first }) };
      try {
        await api.POST("/api/v1/workspaces/{slug}/pages/{page}/move", { params: { path: { slug, page: page.id } }, body });
      } finally {
        // The next move starts from the new order, and after a refusal people see why.
        await loadAgain(queryClient, [...pagesKey(slug), "list"]);
      }
      const now = listed().branches;
      const row = below(now, parent);
      const above = parent && find(now, parent)?.page;
      return `${quoted(page)} is ${above ? `below ${quoted(above)}` : "at the top of the project"} now, ${row.findIndex((one) => one.page.id === page.id) + 1} of ${row.length}.`;
    },
    onSettled: () => void loadAgain(queryClient, [...pagesKey(slug), "detail"]),
    onError: (error) => quiet || showToast({ title: "Couldn't move the page", description: error.message, failed: true }),
  });
}

/** Puts a page on top of the user's own list, or takes it away from there. */
export function useFavorite(slug: string) {
  const queryClient = useQueryClient();
  const showToast = useToast();
  return useMutation({
    mutationFn: async ({ id, favorite }: { id: string; favorite: boolean }) => {
      const params = { params: { path: { slug, page: id } } };
      await (favorite ? api.PUT("/api/v1/workspaces/{slug}/pages/{page}/favorite", params) : api.DELETE("/api/v1/workspaces/{slug}/pages/{page}/favorite", params));
      await loadAgain(queryClient, pagesKey(slug));
    },
    onError: (error) => showToast({ title: "Couldn't change your favorites", description: error.message, failed: true }),
  });
}

/** Brings a page back with everything that was archived together with it. */
export function useRestorePage(slug: string, onRestored?: (id: string) => void) {
  const queryClient = useQueryClient();
  const showToast = useToast();
  return useMutation({
    mutationFn: async (id: string) => (await api.POST("/api/v1/workspaces/{slug}/pages/{page}/restore", { params: { path: { slug, page: id } } })).data!,
    onSuccess: async (page) => {
      onRestored?.(page.id);
      await loadAll(queryClient, slug);
    },
    onError: (error) => showToast({ title: "Couldn't restore the page", description: error.message, failed: true }),
  });
}

const loadAll = (queryClient: ReturnType<typeof useQueryClient>, slug: string) => Promise.all([pagesKey(slug), docsKey(slug), archiveKey(slug)].map((key) => loadAgain(queryClient, key)));

/** Archives a page and everything below it, with a way back. Whoever looks at one of them goes to the pages of the project. */
export function useArchivePage({ slug, project }: Place, isOpen: (id: string) => boolean) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const router = useRouter();
  const showToast = useToast();
  const undo = useRestorePage(slug, (id) => {
    if (wasOpen.has(id)) void navigate({ to: "/$slug/pages/$page", params: { slug, page: wasOpen.get(id)! } });
  });
  return useMutation({
    mutationFn: async (page: ListedPage) => (await api.POST("/api/v1/workspaces/{slug}/pages/{page}/archive", { params: { path: { slug, page: page.id } } })).data!.count,
    onSuccess: async (archived, page) => {
      const inside = archived - 1;
      showToast({
        title: `Archived ${quoted(page)}`,
        description: inside > 0 ? `${count(inside, "page")} inside it went along. The archive keeps them for 90 days.` : "The archive keeps it for 90 days.",
        action: { label: "Undo", run: () => undo.mutate(page.id) },
      });
      const open = router.state.location.pathname.split("/").at(-1)!;
      if (isOpen(page.id)) {
        wasOpen.set(page.id, open);
        // The list leads to its first page, which must not be this one again.
        await loadAgain(queryClient, [...pagesKey(slug), "list"]);
        await navigate({ to: "/$slug/projects/$project/pages", params: { slug, project: project.id }, replace: true });
      }
      await loadAll(queryClient, slug);
    },
    onError: (error) => showToast({ title: "Couldn't archive the page", description: error.message, failed: true }),
  });
}

/** Which page was open when one above it was archived, for the way back. It outlives the screen that did it. */
const wasOpen = new Map<string, string>();

/** Copies the address of a page. */
export function useCopyPageLink(slug: string) {
  const router = useRouter();
  const showToast = useToast();
  return async (id: string) => {
    const { href } = router.buildLocation({ to: "/$slug/pages/$page", params: { slug, page: id } });
    const url = new URL(href, window.location.origin).href;
    try {
      await copyText(url);
      showToast({ title: "Link copied", description: "Everyone in this project can open it." });
    } catch {
      showToast({ title: "Couldn't copy the link", description: url, failed: true });
    }
  };
}
