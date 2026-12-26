import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { api, ApiError, type User } from "../api/client";
import { instanceQuery } from "../api/queries";
import { askToSignOutAtClerk, forgetDestination, isCloud } from "../cloud";
import { localStore } from "../collab/local-store";
import { forgetDemo } from "../demo";
import { Button } from "./button";
import { Modal, ModalActions } from "./modal";

type SignOut = {
  /** Signs out, or asks first when that would lose something. */
  start: () => void;
  /** Has to be on the page: it asks, and is nothing otherwise. */
  question: ReactNode;
  isPending: boolean;
  error: Error | null;
};

/** Signs out, then opens the sign-in page, or does something else with `afterwards`. */
export function useSignOut(user: User, afterwards?: () => Promise<void>): SignOut {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [asking, setAsking] = useState(false);
  const { mutate, isPending, error } = useMutation({
    mutationFn: async () => {
      try {
        await api.POST("/api/v1/auth/logout");
      } catch (failure) {
        // The session is already gone, which is what the user wants. The one at Clerk may not be.
        if (!(failure instanceof ApiError && failure.status === 401)) throw failure;
        const instance = queryClient.getQueryData(instanceQuery.queryKey);
        if (!instance || isCloud(instance)) askToSignOutAtClerk();
      }
    },
    onSuccess: async () => {
      // Nobody else who uses this browser can get at it.
      await localStore.forget(user.id).catch(() => {});
      const instance = queryClient.getQueryData(instanceQuery.queryKey);
      queryClient.clear();
      forgetDemo(); // it has not ended by itself
      forgetDestination(); // it was theirs
      if (instance) queryClient.setQueryData(instanceQuery.queryKey, instance);
      await (afterwards ? afterwards() : navigate({ to: "/sign-in" }));
    },
  });
  const start = async () => {
    // What somebody typed into a page without a connection is only here.
    if (await localStore.has(user.id).catch(() => false)) setAsking(true);
    else mutate();
  };
  const question = asking && (
    <Modal compact title="Log out?" description="Some of what you typed into pages is only in this browser and not saved yet. It will be lost. To keep it, open those pages while you are online." onClose={() => setAsking(false)}>
      <ModalActions>
        <Button variant="outline" onClick={() => setAsking(false)}>
          Stay
        </Button>
        <Button
          variant="destructive"
          onClick={() => {
            setAsking(false);
            mutate();
          }}
        >
          Log out
        </Button>
      </ModalActions>
    </Modal>
  );
  return { start: () => void start(), question, isPending, error };
}
