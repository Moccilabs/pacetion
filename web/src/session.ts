import { useQueryClient } from "@tanstack/react-query";
import type { User } from "./api/client";
import { meQuery } from "./api/queries";

/** Forgets everything of the previous user, then opens their page. */
export function useStartSession() {
  const queryClient = useQueryClient();
  return (user: User) => {
    queryClient.clear();
    queryClient.setQueryData(meQuery.queryKey, user);
  };
}

/**
 * Accepts only paths on this site, so a crafted link cannot send users elsewhere after signing
 * in. What follows the path, such as the filters of a list, cannot change the site anymore.
 */
export function safeNext(next: unknown): string | undefined {
  return typeof next === "string" && /^\/[A-Za-z0-9][A-Za-z0-9_/-]*(\?[^#\s]*)?$/.test(next) ? next : undefined;
}
