import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { api, ApiError, type User } from "./api/client";
import { instanceQuery, meQuery } from "./api/queries";
import { askToSignOutAtClerk, forgetDestination, isCloud } from "./cloud";
import { forgetDemo } from "./demo";

/** Forgets everything of the previous user, then opens their page. */
export function useStartSession() {
  const queryClient = useQueryClient();
  return (user: User) => {
    queryClient.clear();
    queryClient.setQueryData(meQuery.queryKey, user);
  };
}

/** Signs out, then opens the sign-in page, or does something else with `afterwards`. */
export function useSignOut(afterwards?: () => Promise<void>) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  return useMutation({
    mutationFn: async () => {
      try {
        await api.POST("/api/v1/auth/logout");
      } catch (error) {
        // The session is already gone, which is what the user wants. The one at Clerk may not be.
        if (!(error instanceof ApiError && error.status === 401)) throw error;
        const instance = queryClient.getQueryData(instanceQuery.queryKey);
        if (!instance || isCloud(instance)) askToSignOutAtClerk();
      }
    },
    onSuccess: async () => {
      const instance = queryClient.getQueryData(instanceQuery.queryKey);
      queryClient.clear();
      forgetDemo(); // it has not ended by itself
      forgetDestination(); // it was theirs
      if (instance) queryClient.setQueryData(instanceQuery.queryKey, instance);
      await (afterwards ? afterwards() : navigate({ to: "/sign-in" }));
    },
  });
}

/**
 * Accepts only paths on this site, so a crafted link cannot send users elsewhere after signing
 * in. What follows the path, such as the filters of a list, cannot change the site anymore.
 */
export function safeNext(next: unknown): string | undefined {
  return typeof next === "string" && /^\/[A-Za-z0-9][A-Za-z0-9_/-]*(\?[^#\s]*)?$/.test(next) ? next : undefined;
}
