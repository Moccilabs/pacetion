import { infiniteQueryOptions, keepPreviousData, queryOptions } from "@tanstack/react-query";
import { ApiError } from "../api/client";
import { type Group, groupNames } from "./audit-log-text";
import { paidApi } from "./queries";

export const periods = { 7: "Last 7 days", 30: "Last 30 days", 90: "Last 90 days", 0: "All time" };
export type Period = keyof typeof periods;

const usualPeriod: Period = 30;

/** What the page shows. `days` is 0 for all time. */
export type AuditFilter = { people: string[]; groups: Group[]; days: Period };

export const everything: AuditFilter = { people: [], groups: [], days: usualPeriod };

export const isFiltered = ({ people, groups, days }: AuditFilter) => people.length > 0 || groups.length > 0 || days !== usualPeriod;

/** How the filter stands in the address of the page. What is as usual is left out. */
export type AuditSearch = { person?: string; event?: string; time?: "7" | "90" | "all" };

const list = (value: unknown) => (typeof value === "string" ? [...new Set(value.split(","))] : []);

/** Reads the address. What nobody could have chosen on the page is ignored. */
export function filterOf(search: Record<string, unknown>): AuditFilter {
  // The router reads digits as a number.
  const time = String(search.time ?? "");
  return {
    people: list(search.person).filter((ref) => ref === "pacetion" || /^[\da-f]{8}(-[\da-f]{4}){3}-[\da-f]{12}$/.test(ref)).slice(0, 100),
    groups: list(search.event).filter((group): group is Group => Object.hasOwn(groupNames, group)),
    days: time === "7" ? 7 : time === "90" ? 90 : time === "all" ? 0 : usualPeriod,
  };
}

export const searchOf = ({ people, groups, days }: AuditFilter): AuditSearch => ({
  ...(people.length > 0 && { person: people.join(",") }),
  ...(groups.length > 0 && { event: groups.join(",") }),
  ...(days !== usualPeriod && { time: days === 7 ? "7" : days === 90 ? "90" : "all" }),
});

const parametersOf = ({ people, groups, days }: AuditFilter) => ({
  ...(people.length > 0 && { person: people }),
  ...(groups.length > 0 && { group: groups }),
  ...(days > 0 && { days }),
});

/** The address of the CSV file with everything that matches. */
export function exportURL(slug: string, filter: AuditFilter): string {
  // Lists have commas between their values, like everywhere in the API. None of them needs an escape.
  const query = Object.entries(parametersOf(filter)).map(([name, value]) => `${name}=${[value].flat().join(",")}`);
  return `/api/v1/workspaces/${encodeURIComponent(slug)}/audit-log/export${query.length > 0 ? `?${query.join("&")}` : ""}`;
}

/** The entries, page by page. A page is null when this installation never had a license for the log. */
export const auditLogQuery = (slug: string, filter: AuditFilter) =>
  infiniteQueryOptions({
    queryKey: ["workspaces", "audit-log", slug, filter],
    queryFn: async ({ signal, pageParam }) => {
      const query = { ...parametersOf(filter), ...(pageParam && { cursor: pageParam }) };
      try {
        return (await paidApi.GET("/api/v1/workspaces/{slug}/audit-log", { params: { path: { slug }, query }, signal })).data!;
      } catch (error) {
        if (error instanceof ApiError && (error.code === "license_required" || error.code === "plan_feature")) return null;
        throw error;
      }
    },
    initialPageParam: "",
    getNextPageParam: (page) => page?.next_cursor,
    placeholderData: keepPreviousData,
  });

/** How many people the filter offers at once. */
export const maxPeople = 50;

/** Those who are in the log and have or had such a name. */
export const auditPeopleQuery = (slug: string, search: string) =>
  queryOptions({
    queryKey: ["workspaces", "audit-people", slug, search],
    queryFn: async ({ signal }) =>
      (await paidApi.GET("/api/v1/workspaces/{slug}/audit-log/people", { params: { path: { slug }, query: { ...(search && { search }), limit: maxPeople } }, signal })).data!.items,
    placeholderData: keepPreviousData,
  });

/** The names of those who are in the address of the page. */
export const chosenPeopleQuery = (slug: string, refs: string[]) =>
  queryOptions({
    queryKey: ["workspaces", "audit-people", slug, "chosen", refs],
    queryFn: async ({ signal }) => (await paidApi.GET("/api/v1/workspaces/{slug}/audit-log/people", { params: { path: { slug }, query: { id: refs, limit: 100 } }, signal })).data!.items,
    enabled: refs.length > 0,
    placeholderData: keepPreviousData,
    staleTime: 60_000,
  });
