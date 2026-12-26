import { Notification01Icon, NotificationOff01Icon } from "@hugeicons/core-free-icons";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import { subscriptionQuery } from "../../api/queries";
import { Button } from "../../components/button";
import { useToast } from "../../components/toast";

/** Whether the user follows a work item, and how to change that. Undefined until it is known. */
export function useSubscription(slug: string, item: string) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const query = subscriptionQuery(slug, item);
  const stored = useQuery(query).data?.following;
  const choose = useMutation({
    mutationFn: (following: boolean) => api.PUT("/api/v1/workspaces/{slug}/work-items/{item}/subscription", { params: { path: { slug, item } }, body: { following } }),
    onSuccess: (_, following) => {
      queryClient.setQueryData(query.queryKey, { following });
      toast(
        following
          ? { topic: "subscription", title: "Subscribed", description: "You hear of comments and changes of the status, as your notification settings say." }
          : { topic: "subscription", title: "Unsubscribed", description: "You still hear of this work item when somebody mentions or assigns you." },
      );
    },
    onError: (error) => toast({ failed: true, title: "Couldn't change the subscription", description: error.message }),
  });
  if (stored === undefined) return undefined;
  const following = choose.isPending ? choose.variables : stored;
  return { following, toggle: () => !choose.isPending && choose.mutate(!following) };
}

export const subscriptionIcon = (following: boolean) => (following ? NotificationOff01Icon : Notification01Icon);

/** For the page of a work item. On a phone it only has room for the icon. */
export function SubscribeButton({ slug, item }: { slug: string; item: string }) {
  const subscription = useSubscription(slug, item);
  if (!subscription) return null;
  const { following, toggle } = subscription;
  return (
    <Button variant="outline" size="small" icon={subscriptionIcon(following)} onClick={toggle} className="max-md:w-8 max-md:border-transparent max-md:px-0 max-md:shadow-none">
      <span className="max-md:sr-only">{following ? "Unsubscribe" : "Subscribe"}</span>
    </Button>
  );
}
