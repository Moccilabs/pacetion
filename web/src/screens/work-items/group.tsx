import { Add01Icon, ArrowDown01Icon, ArrowRight01Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { type InfiniteData, keepPreviousData, type QueryKey, useInfiniteQuery, type UseInfiniteQueryOptions } from "@tanstack/react-query";
import { type ReactNode, type RefObject, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import type { WorkItem } from "../../api/client";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";

/** How many work items a group loads at a time. */
export const pageSize = 50;
const rowHeight = 44;

type Page<Item> = { items: Item[]; next_cursor?: string };
type Pages<Item, Key extends QueryKey> = UseInfiniteQueryOptions<Page<Item>, Error, InfiniteData<Page<Item>>, Key, string>;

type GroupProps<Item extends WorkItem, Key extends QueryKey> = {
  /** Loads its work items, `pageSize` at a time. */
  pages: Pages<Item, Key>;
  /** The key of the group on the server. */
  id: string;
  icon?: ReactNode;
  name: string;
  /** On the server, also if fewer rows are loaded. */
  count: number;
  columns: number;
  open: boolean;
  onToggle: (id: string) => void;
  /** Reports the rows that can be selected. */
  onShow: (id: string, items: Item[]) => void;
  onAdd?: (() => void) | undefined;
  renderRow: (item: Item) => ReactNode;
};

const none: never[] = [];

/** One group of the list. It loads its rows when it is open and comes into view, page by page. */
export function Group<Item extends WorkItem, Key extends QueryKey>({ pages, id, icon, name, count, columns, open, onToggle, onShow, onAdd, renderRow }: GroupProps<Item, Key>) {
  const top = useRef<HTMLTableRowElement>(null);
  const end = useRef<HTMLTableRowElement>(null);
  const near = useNear(top, open);
  const [seen, setSeen] = useState(false);
  if (near && !seen) setSeen(true);

  const query = useInfiniteQuery({ ...pages, enabled: open && seen, placeholderData: keepPreviousData });
  const { data, isError, isFetching, fetchNextPage } = query;
  const items: Item[] = useMemo(() => (open ? (data?.pages.flatMap((page) => page.items) ?? none) : none), [open, data]);

  // Not `hasNextPage`: it stays the same from page to page, and a fast answer comes before anybody sees `isFetching`.
  const next = isError ? undefined : data?.pages.at(-1)?.next_cursor;
  const hasMore = items.length > 0 && next !== undefined;
  const atEnd = useNear(end, hasMore);
  useEffect(() => {
    if (atEnd && next !== undefined && !isFetching) void fetchNextPage();
  }, [atEnd, next, isFetching, fetchNextPage]);

  useEffect(() => {
    onShow(id, items);
    return () => onShow(id, none);
  }, [id, items, onShow]);

  return (
    <tbody>
      <tr ref={top} className="h-10 border-t border-border bg-sidebar">
        <th scope="rowgroup" colSpan={columns} className="px-4 text-left font-normal">
          <div className="flex items-center gap-2">
            <button
              type="button"
              aria-expanded={open}
              onClick={() => onToggle(id)}
              className="-ml-1 flex min-w-0 items-center gap-2 rounded-sm py-1 pl-1 text-[13px] font-semibold"
            >
              <Icon icon={open ? ArrowDown01Icon : ArrowRight01Icon} size={14} className="text-muted-foreground" />
              {icon && <span className="ml-0.5 flex min-w-[14px] justify-center">{icon}</span>}
              <span className="truncate">{name}</span>
              <span className="pr-1 pl-0.5 font-normal text-muted-foreground">{count}</span>
            </button>
            {onAdd && (
              <button
                type="button"
                aria-label={`New work item: ${name}`}
                onClick={onAdd}
                className="-mr-1.5 ml-auto flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
              >
                <Icon icon={Add01Icon} />
              </button>
            )}
          </div>
        </th>
      </tr>
      {items.map(renderRow)}
      {open && !data && !isError && (
        <>
          <SkeletonRows count={Math.min(count, 5)} columns={columns} />
          {/* As high as the page that is coming, so that the groups below are not loaded for nothing. */}
          {count > 5 && (
            <tr>
              <td colSpan={columns} style={{ height: (Math.min(count, pageSize) - 5) * rowHeight }} className="align-top text-transparent">
                Loading…
              </td>
            </tr>
          )}
        </>
      )}
      {open && isError && (
        <tr className="border-t border-border">
          <td colSpan={columns} className="p-4">
            <Alert
              title="Couldn't load work items"
              action={
                <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void (data ? fetchNextPage() : query.refetch())}>
                  Try again
                </Button>
              }
            >
              {query.error.message}
            </Alert>
          </td>
        </tr>
      )}
      {hasMore && (
        <tr ref={end} className="h-11 border-t border-border">
          <td colSpan={columns} className="text-center">
            {/* Scrolling does the same. */}
            <Button variant="ghost" size="small" loading={query.isFetchingNextPage} onClick={() => void fetchNextPage()}>
              Show more
            </Button>
          </td>
        </tr>
      )}
    </tbody>
  );
}

/** The breakpoint `md`. */
const wide = "(min-width: 48rem)";
const onWidthChange = (listener: () => void) => {
  const query = window.matchMedia(wide);
  query.addEventListener("change", listener);
  return () => query.removeEventListener("change", listener);
};

/** Whether the window is wider than that of a phone, for what CSS alone cannot decide. */
export const useIsWide = () => useSyncExternalStore(onWidthChange, () => window.matchMedia(wide).matches);

/** Whether an element is in the window or less than a screen below it, as long as somebody wants to know. */
export function useNear(ref: RefObject<HTMLElement | null>, wanted: boolean): boolean {
  const [near, setNear] = useState(false);
  const isWide = useIsWide(); // from there on the columns of the board scroll by themselves
  useEffect(() => {
    const element = ref.current;
    if (!wanted || !element) return;
    const observer = new IntersectionObserver((entries) => setNear(entries.at(-1)!.isIntersecting), { root: scrollerOf(element, isWide), rootMargin: "0px 0px 600px" });
    observer.observe(element);
    return () => {
      observer.disconnect();
      setNear(false);
    };
  }, [ref, wanted, isWide]);
  return near;
}

/** What scrolls the element: a column of the board, a table with its own bars, or the page. */
const scrollerOf = (element: HTMLElement, isWide: boolean): HTMLElement | null =>
  element.closest<HTMLElement>("[data-scrolls=always]") || (isWide && element.closest<HTMLElement>("[data-scrolls]")) || element.closest("main");

/** Grey bars in place of rows that are on their way. */
export function SkeletonRows({ count, columns }: { count: number; columns: number }) {
  const bar = "h-2.5 shrink-0 rounded-full bg-muted motion-safe:animate-pulse";
  return Array.from({ length: count }, (_, n) => (
    <tr key={n} className="h-11 border-t border-border">
      <td aria-hidden colSpan={columns} className="px-4">
        <span className="flex items-center gap-3">
          <span className={`${bar} hidden w-4 @min-[400px]:block`} />
          <span className={`${bar} w-3.5`} />
          <span className={`${bar} w-16`} />
          <span className={`${bar} w-3.5`} />
          <span className="flex-1">
            <span className={`${bar} block`} style={{ width: `${[62, 45, 74, 53, 38][n % 5]}%` }} />
          </span>
          <span className={`${bar} hidden w-28 @min-[760px]:block`} />
          <span className={`${bar} hidden w-14 @min-[560px]:block`} />
          <span className={`${bar} h-6! w-6`} />
        </span>
      </td>
    </tr>
  ));
}
