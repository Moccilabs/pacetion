import { useRouter } from "@tanstack/react-router";
import { type ReactNode, useEffect, useEffectEvent, useState } from "react";
import { ApiError, isPlanRefusal } from "../../api/client";
import type { ListFilter } from "../../api/queries";
import { Button } from "../../components/button";
import { SearchField, useSearch } from "../../components/search-field";
import { Select } from "../../components/select";
import { Cell, Row } from "../../components/table";
import { type Role, roles } from "../../roles";

/** Not when the plan of the workspace is the reason, which has nothing to do with the user. */
export const isDenied = (error: unknown) => error instanceof ApiError && (error.status === 403 || error.status === 404) && !isPlanRefusal(error);

/** Loads the page again when the user got another role, or was removed, while it was open. A page with a form passes its own `onDenied`. */
export function useAccessCheck(error: Error | null, onDenied?: () => Promise<void>) {
  const router = useRouter();
  const denied = isDenied(error);
  const check = useEffectEvent(() => void (onDenied ? onDenied() : router.invalidate()));
  useEffect(() => {
    if (denied) check();
  }, [denied]);
}

/** The search and role filter of one list. */
export function useListFilter() {
  const { search, ...field } = useSearch();
  const [role, setRole] = useState<Role | "">("");
  const filter: ListFilter = { search, role };
  return { ...field, setRole, filter };
}

export function ListToolbar({ list, searchLabel }: { list: ReturnType<typeof useListFilter>; searchLabel: string }) {
  return (
    <div className="flex items-center gap-2">
      <SearchField label={searchLabel} search={list} maxLength={254} className="h-[34px] flex-1 text-[13px] sm:max-w-[280px]" />
      <Select aria-label="Filter by role" size="medium" className="w-[110px] shrink-0 sm:w-[150px]" value={list.filter.role} onChange={(event) => list.setRole(event.target.value as Role | "")}>
        <option value="">All roles</option>
        {Object.entries(roles).map(([value, { name }]) => (
          <option key={value} value={value}>
            {name}
          </option>
        ))}
      </Select>
    </div>
  );
}

export function TableMessage({ columns, children }: { columns: number; children: ReactNode }) {
  return (
    <Row>
      <Cell colSpan={columns} className="text-center text-muted-foreground">
        {children}
      </Cell>
    </Row>
  );
}

type Pages = { hasNextPage: boolean; isFetchingNextPage: boolean; fetchNextPage: () => unknown };

export function LoadMore({ query }: { query: Pages }) {
  if (!query.hasNextPage) return null;
  return (
    <Button variant="outline" size="small" loading={query.isFetchingNextPage} onClick={() => query.fetchNextPage()} className="self-center">
      Show more
    </Button>
  );
}
