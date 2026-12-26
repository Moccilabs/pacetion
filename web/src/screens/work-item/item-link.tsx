import { Link, useRouterState } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { changedSheet, parseViewSearch, type Sheet, type ViewSearch } from "../views/settings";
import { type ListSearch, parseSearch } from "../work-items/view";

/** The view that the page of a work item was opened from. */
export type ViewOrigin = {
  /** An ID, or the name of a built-in one. */
  id: string;
  /** What its URL has for changes that are not saved. */
  search: ViewSearch;
  /** Everything that it showed, in the same form. */
  shown: ViewSearch;
};

declare module "@tanstack/react-router" {
  interface HistoryState {
    /** The list or board that the page of a work item was opened from, for the ones before and after it. */
    list?: ListSearch;
    /** The same for a view. */
    view?: ViewOrigin;
  }
}

export type Origin = { list?: ListSearch | undefined; view?: ViewOrigin | undefined };

type Props = Origin & { slug: string; code: string; className?: string; tabIndex?: number; "data-focus"?: true; children: ReactNode };

/** Leads to the page of a work item. */
export function ItemLink({ slug, code, list, view, children, ...look }: Props) {
  return (
    <Link to="/$slug/work-items/$item" params={{ slug, item: code }} state={{ ...(list && { list }), ...(view && { view }) }} {...look}>
      {children}
    </Link>
  );
}

/** What led to this page. It is not in the URL, because it means nothing to those who get a link. */
export function useOrigin(): { list?: ListSearch; view?: ViewOrigin & { sheet: Sheet } } {
  const { list, view } = useRouterState({ select: ({ location }) => location.state });
  if (view) {
    const shown = parseViewSearch(view.shown);
    const sheet = changedSheet(shown);
    if (sheet) return { view: { id: view.id, search: parseViewSearch(view.search), shown, sheet } };
  }
  return list ? { list: parseSearch(list) } : {};
}
