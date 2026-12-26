import { Add01Icon, ArrowDown01Icon, ArrowRight01Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { type ReactNode, type RefObject, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import type { Label, Status, WorkItem } from "../../api/client";
import { workItemsQuery } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { ItemRow } from "./item-row";
import { filtersOf, type ListSearch, type View } from "./view";

const pageSize = 50;
const rowHeight = 44;

type GroupProps = {
  place: { slug: string; project: string };
  view: View;
  /** The same for the pages of its work items. */
  list: ListSearch;
  /** The key of the group on the server. */
  id: string;
  icon: ReactNode;
  name: string;
  /** On the server, also if fewer rows are loaded. */
  count: number;
  columns: number;
  open: boolean;
  onToggle: (id: string) => void;
  /** Reports the rows that can be selected. */
  onShow: (id: string, items: WorkItem[]) => void;
  onAdd: (() => void) | undefined;
  statuses: Status[];
  labels: Label[];
  today: string;
  selected: ReadonlySet<string>;
  onSelect: (id: string) => void;
  /** No more can be selected. */
  full: boolean;
};

const none: WorkItem[] = [];

/** One group of the list. It loads its rows when it is open and comes into view, page by page. */
export function Group(props: GroupProps) {
  const { place, view, list, id, icon, name, count, columns, open, onToggle, onShow, onAdd, statuses, labels, today, selected, onSelect, full } = props;
  const top = useRef<HTMLTableRowElement>(null);
  const end = useRef<HTMLTableRowElement>(null);
  const near = useNear(top, open);
  const [seen, setSeen] = useState(false);
  if (near && !seen) setSeen(true);

  const query = useInfiniteQuery({
    ...workItemsQuery(place.slug, place.project, { ...filtersOf(view), group_by: view.group, group: id, sort: view.sort, limit: pageSize }),
    enabled: open && seen,
    placeholderData: keepPreviousData,
  });
  const { data, isError, isFetching, fetchNextPage } = query;
  const items = useMemo(() => (open ? (data?.pages.flatMap((page) => page.items) ?? none) : none), [open, data]);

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

  const labelsById = useMemo(() => new Map(labels.map((label) => [label.id, label])), [labels]);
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
              <span className="ml-0.5 flex min-w-[14px] justify-center">{icon}</span>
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
      {items.map((item) => (
        <ItemRow
          key={item.id}
          place={place}
          list={list}
          item={item}
          statuses={statuses}
          labels={labelsById}
          today={today}
          selected={selected.has(item.id)}
          selectable={!full || selected.has(item.id)}
          onSelect={onSelect}
        />
      ))}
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

/** The breakpoint `md`, from which on the columns of the board scroll by themselves. */
const wide = "(min-width: 48rem)";
const onWidthChange = (listener: () => void) => {
  const query = window.matchMedia(wide);
  query.addEventListener("change", listener);
  return () => query.removeEventListener("change", listener);
};

/** Whether an element is in the window or less than a screen below it, as long as somebody wants to know. */
export function useNear(ref: RefObject<HTMLElement | null>, wanted: boolean): boolean {
  const [near, setNear] = useState(false);
  const isWide = useSyncExternalStore(onWidthChange, () => window.matchMedia(wide).matches);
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
