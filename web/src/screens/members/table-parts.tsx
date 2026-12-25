import { Search01Icon } from "@hugeicons/core-free-icons";
import { useRouter } from "@tanstack/react-router";
import { type ReactNode, useEffect, useEffectEvent, useState } from "react";
import { ApiError } from "../../api/client";
import type { ListFilter } from "../../api/queries";
import { Button } from "../../components/button";
import { Icon } from "../../components/icon";
import { Select } from "../../components/select";
import { Cell, Row } from "../../components/table";
import { type Role, roles } from "../../roles";

export const isDenied = (error: unknown) => error instanceof ApiError && (error.status === 403 || error.status === 404);

/** Loads the page again when the user got another role, or was removed, while it was open. A page with a form passes its own `onDenied`. */
export function useAccessCheck(error: Error | null, onDenied?: () => Promise<void>) {
  const router = useRouter();
  const denied = isDenied(error);
  const check = useEffectEvent(() => void (onDenied ? onDenied() : router.invalidate()));
  useEffect(() => {
    if (denied) check();
  }, [denied]);
}

/** The search and role filter of one list. The search follows once the typing pauses. */
export function useListFilter() {
  const [typed, setTyped] = useState("");
  const [search, setSearch] = useState("");
  const [role, setRole] = useState<Role | "">("");
  useEffect(() => {
    const timer = setTimeout(() => setSearch(typed.trim()), 300);
    return () => clearTimeout(timer);
  }, [typed]);
  const filter: ListFilter = { search, role };
  return { typed, setTyped, setRole, filter };
}

export function ListToolbar({ list, searchLabel }: { list: ReturnType<typeof useListFilter>; searchLabel: string }) {
  return (
    <div className="flex items-center gap-2">
      <div className="control flex h-[34px] min-w-0 flex-1 items-center gap-2 px-3 sm:max-w-[280px]">
        <Icon icon={Search01Icon} className="text-muted-foreground" />
        <input
          type="search"
          aria-label={searchLabel}
          placeholder={searchLabel}
          maxLength={254}
          value={list.typed}
          onChange={(event) => list.setTyped(event.target.value)}
          className="h-full min-w-0 flex-1 bg-transparent text-[13px] outline-none placeholder:text-muted-foreground"
        />
      </div>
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
