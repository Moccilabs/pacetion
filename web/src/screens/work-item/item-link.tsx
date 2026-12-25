import { Link, useRouterState } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { type ListSearch, parseSearch } from "../work-items/view";

declare module "@tanstack/react-router" {
  interface HistoryState {
    /** The list or board that the page of a work item was opened from, for the ones before and after it. */
    list?: ListSearch;
  }
}

type Props = { slug: string; code: string; list?: ListSearch | undefined; className?: string; tabIndex?: number; children: ReactNode };

/** Leads to the page of a work item. */
export function ItemLink({ slug, code, list, children, ...look }: Props) {
  return (
    <Link to="/$slug/work-items/$item" params={{ slug, item: code }} state={list ? { list } : {}} {...look}>
      {children}
    </Link>
  );
}

/** The list that led to this page. It is not in the URL, because it means nothing to those who get a link. */
export function useListState(): ListSearch | undefined {
  const list = useRouterState({ select: ({ location }) => location.state.list });
  return list && parseSearch(list);
}
