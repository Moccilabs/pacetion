import { queryOptions } from "@tanstack/react-query";
import { api, ApiError } from "./client";

export const instanceQuery = queryOptions({
  queryKey: ["instance"],
  queryFn: async ({ signal }) => (await api.GET("/api/v1/instance", { signal })).data!,
});

/** The signed-in user, or null when nobody is signed in. */
export const meQuery = queryOptions({
  queryKey: ["me"],
  queryFn: async ({ signal }) => {
    try {
      return (await api.GET("/api/v1/me", { signal })).data!;
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) return null;
      throw error;
    }
  },
});

/** The workspace to open after signing in: the one the user joined first. */
export const firstWorkspaceQuery = queryOptions({
  queryKey: ["workspaces", "first"],
  queryFn: async ({ signal }) => {
    const { data } = await api.GET("/api/v1/workspaces", { params: { query: { limit: 1 } }, signal });
    return data!.items[0] ?? null;
  },
});

export const workspaceQuery = (slug: string) =>
  queryOptions({
    queryKey: ["workspaces", "detail", slug],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspaces/{slug}", { params: { path: { slug } }, signal })).data!,
  });

export const slugAvailabilityQuery = (slug: string) =>
  queryOptions({
    queryKey: ["slug-availability", slug],
    queryFn: async ({ signal }) =>
      (await api.GET("/api/v1/workspace-slug-availability", { params: { query: { slug } }, signal })).data!,
  });
