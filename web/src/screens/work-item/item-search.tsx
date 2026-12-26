import { keepPreviousData, useQuery } from "@tanstack/react-query";
import type { WorkItemRef } from "../../api/client";
import { foundWorkItemsQuery } from "../../api/queries";
import { Alert } from "../../components/feedback";
import { SearchField, useSearch } from "../../components/search-field";
import { refStatus, StatusIcon } from "../work-items/fields";
import { choiceClass } from "../work-items/pickers";
import { maxTitle } from "../work-items/view";

type Props = {
  slug: string;
  /** Only in this project. */
  project?: string;
  /** The IDs of work items that make no sense here. */
  without: ReadonlySet<string>;
  disabled?: boolean;
  onPick: (item: WorkItemRef) => void;
};

/** Finds a work item by its code or by words. */
export function ItemSearch({ slug, project, without, disabled = false, onPick }: Props) {
  const { search, ...field } = useSearch();
  const found = useQuery({ ...foundWorkItemsQuery(slug, search, project), enabled: search !== "", placeholderData: keepPreviousData });
  const items = search ? (found.data?.filter(({ id }) => !without.has(id)) ?? []) : [];
  return (
    <div className="flex flex-col gap-1">
      <SearchField label="Find a work item" placeholder="Code or words…" search={field} maxLength={maxTitle} className="h-8 w-full text-[13px]" />
      {found.error && search ? (
        <Alert title="Couldn't search">{found.error.message}</Alert>
      ) : (
        <ul className="flex flex-col">
          {items.map((item) => (
            <li key={item.id}>
              <button type="button" disabled={disabled} onClick={() => onPick(item)} className={`${choiceClass} text-[13px]! focus-visible:outline-offset-[-2px]`}>
                <StatusIcon status={refStatus(item)} />
                <span className="shrink-0 font-mono text-[12px] text-muted-foreground">{item.code}</span>
                <span className="min-w-0 flex-1 truncate text-left">{item.title}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {items.length === 0 && !found.error && (
        <p aria-live="polite" className="px-2 py-1.5 text-[13px] text-muted-foreground">
          {!search ? "Type a code or some words." : found.isFetching ? "Searching…" : search.length === 1 && !/^[1-9]$/.test(search) ? "Type at least two characters." : "Nothing matches."}
        </p>
      )}
    </div>
  );
}
