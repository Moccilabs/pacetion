import type { Query, QueryClient, QueryKey } from "@tanstack/react-query";

/**
 * Queries that are being loaded for the first time. TanStack Query does not start those again when
 * they become outdated, so their answer may be from before a change.
 */
const firstLoads = (queryClient: QueryClient, queryKey: QueryKey) =>
  queryClient.getQueryCache().findAll({ queryKey, fetchStatus: "fetching", predicate: ({ state }) => state.data === undefined });

/** Waits until a query that is being loaded has its answer, or none. */
const landed = (query: Query) => query.fetch().then(
  () => {},
  () => {},
);

/** Waits for everything that is being loaded for the first time. */
export const firstLoadsLanded = (queryClient: QueryClient, queryKey: QueryKey) => Promise.all(firstLoads(queryClient, queryKey).map(landed));

/**
 * Loads what the page shows again after a change. What is being loaded for the first time follows
 * once it is there. It is not stopped, because a route may be waiting for it.
 */
export async function loadAgain(queryClient: QueryClient, queryKey: QueryKey) {
  const again = firstLoads(queryClient, queryKey).map(async (query) => {
    await landed(query);
    if (query.state.data !== undefined) await queryClient.invalidateQueries({ queryKey: query.queryKey, exact: true });
  });
  await Promise.all([queryClient.invalidateQueries({ queryKey }), ...again]);
}
