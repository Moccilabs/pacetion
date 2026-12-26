import { File02Icon, FileAddIcon, NoteEditIcon, ReloadIcon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { api } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { pageQuery, pagesKey, pagesQuery } from "../../api/queries";
import { Button, Spinner } from "../../components/button";
import { Icon } from "../../components/icon";
import { useToast } from "../../components/toast";

/** What the screens show for a page without a title. */
export const untitled = "Untitled";

export type Place = { slug: string; project: { id: string; name: string } };

export function usePages({ slug, project }: Place) {
  const query = useInfiniteQuery(pagesQuery(slug, project.id));
  return { query, pages: query.data?.pages.flatMap(({ items }) => items) ?? [], canCreate: query.data?.pages[0]?.can_create === true };
}

/** Adds a page without a title, and opens it. */
export function useNewPage({ slug, project }: Place) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const showToast = useToast();
  return useMutation({
    mutationFn: async () => (await api.POST("/api/v1/workspaces/{slug}/projects/{project}/pages", { params: { path: { slug, project: project.id } }, body: {} })).data!,
    onSuccess: async (page) => {
      queryClient.setQueryData(pageQuery(slug, page.id).queryKey, page);
      void loadAgain(queryClient, [...pagesKey(slug), "list"]);
      await navigate({ to: "/$slug/pages/$page", params: { slug, page: page.id } });
    },
    onError: (error) => showToast({ title: "Couldn't add a page", description: error.message, failed: true }),
  });
}

/** The pages of the project next to the one that is open, where that leaves enough room for the text. */
export function PagesPanel({ place, current }: { place: Place; current?: string }) {
  const { query, pages, canCreate } = usePages(place);
  const newPage = useNewPage(place);
  return (
    <nav aria-label="Pages" className="hidden w-[250px] shrink-0 flex-col overflow-y-auto border-r border-border bg-sidebar px-3 py-3.5 lg:flex">
      <div className="flex h-9 shrink-0 items-center justify-between pr-0 pl-1">
        <p className="text-[15px] font-semibold">Pages</p>
        {canCreate && (
          <button
            type="button"
            aria-label="New page"
            title="New page"
            disabled={newPage.isPending}
            onClick={() => newPage.mutate()}
            className="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-accent disabled:opacity-50"
          >
            {newPage.isPending ? <Spinner /> : <Icon icon={FileAddIcon} />}
          </button>
        )}
      </div>
      {query.isSuccess && pages.length === 0 && <p className="mt-2.5 px-1 text-[13px] text-muted-foreground">No pages in this project yet.</p>}
      {query.isError && !query.data && (
        <div className="mt-2.5 flex flex-col items-start gap-2 px-1 text-[13px]">
          <p role="alert">Couldn't load the pages.</p>
          <Button variant="outline" size="tiny" icon={ReloadIcon} onClick={() => void query.refetch()}>
            Try again
          </Button>
        </div>
      )}
      {pages.length > 0 && (
        <>
          <PagesHeading className="mt-3 h-[26px] px-2" />
          <PageLinks place={place} current={current} className="h-[30px] gap-2 rounded-md px-2 hover:bg-accent" />
        </>
      )}
    </nav>
  );
}

export const PagesHeading = ({ className }: { className: string }) => (
  <p className={`flex shrink-0 items-center text-[11px] font-medium tracking-[0.6px] text-muted-foreground uppercase ${className}`}>All pages</p>
);

/** One link for each page, and a button for more of them. */
export function PageLinks({ place, current, className }: { place: Place; current?: string | undefined; className: string }) {
  const { query, pages } = usePages(place);
  return (
    <ul className="flex flex-col gap-0.5">
      {pages.map(({ id, title }) => (
        <li key={id}>
          <Link
            to="/$slug/pages/$page"
            params={{ slug: place.slug, page: id }}
            className={`flex items-center text-[13px] transition-colors duration-150 focus-visible:outline-offset-[-2px] ${className} ${id === current ? "bg-muted font-medium" : ""}`}
          >
            <Icon icon={id === current ? NoteEditIcon : File02Icon} className={id === current ? "text-info" : "text-muted-foreground"} />
            <span className="truncate">{title || untitled}</span>
          </Link>
        </li>
      ))}
      {query.hasNextPage && (
        <li>
          <button type="button" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()} className={`flex w-full items-center text-[13px] text-muted-foreground ${className}`}>
            Show more
          </button>
        </li>
      )}
    </ul>
  );
}
