import { type InfiniteData, type QueryClient, useMutation, useQueryClient } from "@tanstack/react-query";
import { api, type InboxCounts, type Notification } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { inboxCountsQuery, inboxKey, notificationQuery } from "../../api/queries";
import { useToast } from "../../components/toast";

/** What the user does with a notification. */
export type InboxChange = { read?: boolean; done?: boolean; snoozed_until?: string };

type Pages = InfiniteData<{ items: Notification[] }>;

/** What is being loaded may be from before a change, and would undo what the page already shows. */
const stopLoading = (queryClient: QueryClient, slug: string) => queryClient.cancelQueries({ queryKey: inboxKey(slug), predicate: ({ state }) => state.data !== undefined });

/** Changes notifications where the page shows them. Those that `change` returns nothing for leave the lists. */
function edit(queryClient: QueryClient, slug: string, change: (item: Notification) => Notification | undefined) {
  queryClient.setQueriesData<Pages>({ queryKey: inboxKey(slug, "list") }, (data) => data && { ...data, pages: data.pages.map((page) => ({ ...page, items: page.items.flatMap((item) => change(item) ?? []) })) });
}

/** The numbers without the notification, and with it as it is afterwards. */
function counted(counts: InboxCounts, before: Notification, after: Notification | undefined): InboxCounts {
  const next = { ...counts };
  for (const [item, step] of [[before, -1], [after, 1]] as const) {
    if (!item) continue;
    next.all += step;
    if (item.reason === "mention") next.mentions += step;
    if (item.reason === "assignment") next.assigned += step;
    if (!item.read) next.unread += step;
  }
  return next;
}

/** Loads what the server has, unless another change is still on its way. The last one does it for all. */
function useReload(slug: string) {
  const queryClient = useQueryClient();
  return () => {
    if (queryClient.isMutating({ mutationKey: ["inbox", slug] }) === 1) void loadAgain(queryClient, inboxKey(slug));
  };
}

/** Changes one notification. The page shows it at once. */
export function useInboxChange(slug: string) {
  const queryClient = useQueryClient();
  const reload = useReload(slug);
  return useMutation({
    mutationKey: ["inbox", slug],
    mutationFn: ({ item, change }: { item: Notification; change: InboxChange }) =>
      api.PATCH("/api/v1/workspaces/{slug}/inbox/{notification}", { params: { path: { slug, notification: item.id } }, body: change }),
    onMutate: async ({ item, change }) => {
      // A time that the server may refuse. And what comes back, it knows the place of.
      if (change.snoozed_until || change.done === false) return;
      await stopLoading(queryClient, slug);
      const after = change.done ? undefined : { ...item, read: change.read ?? item.read };
      edit(queryClient, slug, (other) => (other.id === item.id ? after : other));
      if (!item.done && !item.snoozed_until) queryClient.setQueryData(inboxCountsQuery(slug).queryKey, (counts) => counts && counted(counts, item, after));
      queryClient.setQueryData(notificationQuery(slug, item.id).queryKey, (one) => one && { ...one, ...(after ?? { done: true, read: true }) });
    },
    onSettled: reload,
  });
}

/** Marks as done, and offers the way back. */
export function useFinish(slug: string) {
  const { mutateAsync } = useInboxChange(slug);
  const toast = useToast();
  const failed = (title: string) => (error: Error) => toast({ failed: true, title, description: error.message });
  // Not with the callbacks of mutate, which only the last of several changes gets.
  const undo = (item: Notification) => void mutateAsync({ item, change: { done: false, read: item.read } }).catch(failed("Couldn't bring it back"));
  return (item: Notification) =>
    void mutateAsync({ item, change: { done: true } }).then(
      () =>
        toast({
          topic: "inbox-done",
          title: "Marked as done",
          description: (item.cycle?.name ?? `${item.work_item?.code ?? ""} ${item.work_item?.title ?? ""}`.trim()) || "The notification is out of your inbox.",
          action: { label: "Undo", run: () => undo(item) },
        }),
      failed("Couldn't mark it as done"),
    );
}

/** Marks everything as read that had arrived when the numbers on the page were counted. */
export function useReadAll(slug: string) {
  const queryClient = useQueryClient();
  const reload = useReload(slug);
  const toast = useToast();
  return useMutation({
    mutationKey: ["inbox", slug],
    mutationFn: (until: string) => api.POST("/api/v1/workspaces/{slug}/inbox/read", { params: { path: { slug } }, body: { until } }),
    onMutate: async (until) => {
      await stopLoading(queryClient, slug);
      edit(queryClient, slug, (item) => (Date.parse(item.at) <= Date.parse(until) ? { ...item, read: true } : item));
      queryClient.setQueryData(inboxCountsQuery(slug).queryKey, (counts) => counts && { ...counts, unread: 0 });
    },
    onError: (error) => toast({ failed: true, title: "Couldn't mark everything as read", description: error.message }),
    onSettled: reload,
  });
}
