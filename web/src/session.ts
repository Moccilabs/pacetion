import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { api, ApiError, type User } from "./api/client";
import { instanceQuery, meQuery } from "./api/queries";

/** Forgets everything of the previous user, then opens their page. */
export function useStartSession() {
  const queryClient = useQueryClient();
  return (user: User) => {
    queryClient.clear();
    queryClient.setQueryData(meQuery.queryKey, user);
  };
}

export function useSignOut() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  return useMutation({
    mutationFn: async () => {
      try {
        await api.POST("/api/v1/auth/logout");
      } catch (error) {
        // The session is already gone, which is what the user wants.
        if (!(error instanceof ApiError && error.status === 401)) throw error;
      }
    },
    onSuccess: async () => {
      const instance = queryClient.getQueryData(instanceQuery.queryKey);
      queryClient.clear();
      if (instance) queryClient.setQueryData(instanceQuery.queryKey, instance);
      await navigate({ to: "/sign-in" });
    },
  });
}

/** Accepts only paths on this site, so a crafted link cannot send users elsewhere after signing in. */
export function safeNext(next: unknown): string | undefined {
  return typeof next === "string" && /^\/[a-z0-9][a-z0-9/-]*$/.test(next) ? next : undefined;
}
