import { type InfiniteData, type QueryClient, useMutation, useQueryClient } from "@tanstack/react-query";
import { useRef } from "react";
import { api, ApiError, type SavedWorkItem, type WorkItem, type WorkItemDetails, type YourWorkItem } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { archiveKey, cyclesKey, homeKey, overviewKey, workItemDetailsKey, workItemKey, workItemsKey, yourWorkKey } from "../../api/queries";
import { useToast } from "../../components/toast";
import { count } from "../../time";
import { isDenied } from "../members/table-parts";

type Removable = "assignee" | "due_date" | "estimate" | "parent_id" | "cycle_id";

/** The new values of some fields. One that is there but undefined is removed, if the work item can be without it. */
export type Change = Partial<Pick<WorkItem, "title" | "status_id" | "priority" | "label_ids">> & { [Field in Removable]?: WorkItem[Field] | undefined };

function bodyOf(change: Change) {
  const { assignee, due_date: dueDate, estimate, parent_id: parentId, cycle_id: cycleId, ...rest } = change;
  return {
    ...rest,
    ...("assignee" in change && { assignee_id: assignee?.user_id ?? null }),
    ...("due_date" in change && { due_date: dueDate ?? null }),
    ...("estimate" in change && { estimate: estimate ?? null }),
    ...("parent_id" in change && { parent_id: parentId ?? null }),
    ...("cycle_id" in change && { cycle_id: cycleId ?? null }),
  };
}

/** The item as it was saved. The answer to a change does not count its comments and sub-tasks. */
const withCounts = (saved: SavedWorkItem, { comment_count, sub_task_count, done_sub_task_count }: WorkItem): WorkItem => ({
  ...saved,
  comment_count,
  sub_task_count,
  done_sub_task_count,
});

/** The item with the new values. Any decision about the assignee replaces the name of someone without an account. */
function changed(item: WorkItem, change: Change): WorkItem {
  const { assignee_text: text, ...others } = item;
  return { ...others, ...change, ...(text && !("assignee" in change) && { assignee_text: text }) };
}

/** Without a project, work items of several ones are changed together. */
type Place = { slug: string; project?: string | undefined };
type Pages<Item = WorkItem> = InfiniteData<{ items: Item[] }>;

/** The lists of one project, or of all. */
const listsOf = (queryClient: QueryClient, { slug, project }: Place) =>
  queryClient.getQueryCache().findAll({ queryKey: workItemsKey(slug, ...(project ? ([project] as const) : [])), predicate: ({ queryKey }) => queryKey[4] === "list" });

/**
 * Changes work items where lists and their own pages show them. They keep their place until the
 * list is loaded again, and it stays as old as it was: a move that it does not have yet is still
 * missing.
 */
function edit(queryClient: QueryClient, place: Place, change: (item: WorkItem) => WorkItem) {
  const { slug } = place;
  for (const { queryKey, state } of listsOf(queryClient, place)) {
    queryClient.setQueryData<Pages>(
      queryKey,
      (data) => data && { ...data, pages: data.pages.map((page) => ({ ...page, items: page.items.map(change) })) },
      { updatedAt: state.dataUpdatedAt },
    );
  }
  // The lists across projects say more about each work item, which stays until they are loaded again.
  const across = (item: YourWorkItem): YourWorkItem => {
    const next = change(item);
    return next === item ? item : { ...next, project: item.project, status: item.status, due: item.due };
  };
  for (const { queryKey, state } of queryClient.getQueryCache().findAll({ queryKey: yourWorkKey(slug, "list") })) {
    queryClient.setQueryData<Pages<YourWorkItem>>(
      queryKey,
      (data) => data && { ...data, pages: data.pages.map((page) => ({ ...page, items: page.items.map(across) })) },
      { updatedAt: state.dataUpdatedAt },
    );
  }
  for (const { queryKey, state } of queryClient.getQueryCache().findAll({ queryKey: workItemDetailsKey(slug) })) {
    queryClient.setQueryData<WorkItemDetails>(queryKey, (data) => data && { ...data, work_item: change(data.work_item) }, { updatedAt: state.dataUpdatedAt });
  }
}

/** Loads what other pages say about work items too: their number, how much of a project or a cycle is done, and what is archived. */
export const reload = (queryClient: QueryClient, slug: string) =>
  Promise.all([workItemsKey(slug), workItemKey(slug), overviewKey(slug), cyclesKey(slug), archiveKey(slug), yourWorkKey(slug), homeKey(slug), ["workspaces", "projects", slug], ["workspaces", "labels", slug]].map((queryKey) => loadAgain(queryClient, queryKey)));

/** Shows what the server has saved. A list that was being loaded meanwhile may have missed it. */
function show(queryClient: QueryClient, place: Place, saved: SavedWorkItem[]) {
  const byId = new Map(saved.map((item) => [item.id, item]));
  edit(queryClient, place, (item) => {
    const found = byId.get(item.id);
    return found ? withCounts(found, item) : item;
  });
  const lists = [place.project ? workItemsKey(place.slug, place.project, "list") : workItemsKey(place.slug), yourWorkKey(place.slug, "list")];
  for (const queryKey of lists) if (queryClient.isFetching({ queryKey }) > 0) void loadAgain(queryClient, queryKey);
  // Their pages also have a history of changes, and what a parent says about its sub-tasks.
  void loadAgain(queryClient, workItemKey(place.slug));
  void loadAgain(queryClient, cyclesKey(place.slug, ...(place.project ? ([place.project] as const) : [])));
}

/** What is stored now, if someone else changed it first. */
const conflicting = (error: Error) => (error instanceof ApiError && error.code === "version_conflict" ? error.current : undefined);

/** Whether the server refused because something on the page is gone or out of reach, such as a deleted label or cycle. */
export const isOutdated = (error: Error) => isDenied(error) || (error instanceof ApiError && ("label_ids" in error.fields || "cycle_id" in error.fields));

/** Whether two states of a work item are the same apart from the fields in `change`. */
function sameExcept(change: Change, a: WorkItem, b: WorkItem): boolean {
  const [one, other] = [a, b].map((item) => {
    const { title, status_id, priority, assignee, assignee_text, label_ids, due_date, estimate, parent_id, cycle_id } = changed(item, change);
    return JSON.stringify({ ...bodyOf({ title, status_id, priority, assignee, label_ids, due_date, estimate, parent_id, cycle_id }), assignee_text });
  });
  return one === other;
}

/** Changes one work item from its row. The new value shows at once, and goes away again if it is refused. */
export function useItemChange(place: Place, id: string) {
  const queryClient = useQueryClient();
  const toast = useToast();
  // The version that a change can build on although its row is older: the user made all changes up to it.
  const saved = useRef(0);
  // The last state that came from the server, without the changes that are still waiting.
  const known = useRef<WorkItem>(undefined);
  const mutationKey = ["work-item", id];
  const isLast = () => queryClient.isMutating({ mutationKey }) <= 1;
  const versionFor = (item: WorkItem) => Math.max(item.version, saved.current);
  return useMutation({
    mutationKey,
    scope: { id: `work-item-${id}` }, // one after the other
    mutationFn: async ({ item, change }: { item: WorkItem; change: Change }) => {
      const params = { path: { slug: place.slug, item: item.id } };
      const body = { version: versionFor(item), ...bodyOf(change) };
      return (await api.PATCH("/api/v1/workspaces/{slug}/work-items/{item}", { params, body })).data!;
    },
    onMutate: ({ item, change }) => {
      // A newer version means that the list was loaded again while others waited.
      if (!known.current || isLast() || item.version > known.current.version) known.current = item;
      edit(queryClient, place, (other) => (other.id === id ? changed(other, change) : other));
    },
    onSuccess: (answer, { item, change }) => {
      // Otherwise someone else came in between, and the changes that wait must not hide that from the server.
      const sent = versionFor(item);
      const now = withCounts(answer, item);
      if (answer.version <= sent + 1 && known.current && sameExcept(change, known.current, now)) saved.current = answer.version;
      known.current = now;
      // The answer does not know the changes that are still waiting for their turn.
      if (isLast()) show(queryClient, place, [answer]);
    },
    onError: (error, { item }) => {
      const current = conflicting(error) as SavedWorkItem | undefined;
      if (current) {
        known.current = withCounts(current, item);
        show(queryClient, place, [current]);
        toast({ failed: true, title: `${item.code} was changed by someone else`, description: "This is their version now. Change it again if you still want to." });
        return;
      }
      const before = known.current;
      // The changes that still wait bring their own answer. A newer row was loaded again meanwhile.
      if (before && isLast()) edit(queryClient, place, (other) => (other.id === id && other.version <= before.version ? before : other));
      toast({ failed: true, title: `Couldn't save ${item.code}`, description: (error instanceof ApiError && Object.values(error.fields)[0]) || error.message });
      if (isOutdated(error)) void reload(queryClient, place.slug);
    },
  });
}

type Named = Pick<WorkItem, "id" | "code">;

/** Says which of several work items stopped the others from changing. */
function explain(error: Error, items: Named[]): string {
  if (!(error instanceof ApiError)) return error.message;
  const current = conflicting(error) as SavedWorkItem[] | undefined;
  if (current) {
    const codes = current.map((item) => item.code).join(", ");
    return `Someone else changed ${codes} in the meantime. The list shows their version now.`;
  }
  const reasons = Object.entries(error.fields).map(([field, message]) => {
    const code = items[Number(/^(?:items|ids)\[(\d+)\]$/.exec(field)?.[1])]?.code;
    return code && !message.includes(code) ? `${code}: ${message}` : message;
  });
  return reasons.length > 0 ? `${reasons.join(". ")}.` : error.message;
}

/** Changes the same fields of several work items, all or none. */
export function useBulkChange(place: Place) {
  const queryClient = useQueryClient();
  const toast = useToast();
  return useMutation({
    mutationFn: async ({ items, change }: { items: WorkItem[]; change: Change }) => {
      const body = { items: items.map(({ id, version }) => ({ id, version })), ...bodyOf(change) };
      return (await api.PATCH("/api/v1/workspaces/{slug}/work-items", { params: { path: { slug: place.slug } }, body })).data!.items;
    },
    onSuccess: (items) => show(queryClient, place, items),
    onError: (error, { items }) => {
      show(queryClient, place, (conflicting(error) as SavedWorkItem[] | undefined) ?? []);
      toast({ failed: true, title: `Couldn't change ${count(items.length, "work item")}`, description: explain(error, items) });
      if (isOutdated(error)) void reload(queryClient, place.slug);
    },
  });
}

/** Brings archived work items back. `onRestored` runs as soon as they are, also if whoever asked for it disappears with the reload that follows. */
export function useRestore(slug: string, onRestored?: (items: Named[]) => void) {
  const queryClient = useQueryClient();
  const toast = useToast();
  return useMutation({
    mutationFn: (items: Named[]) => api.POST("/api/v1/workspaces/{slug}/work-items/restore", { params: { path: { slug } }, body: { ids: items.map(({ id }) => id) } }),
    onSuccess: (_, items) => onRestored?.(items),
    onError: (error, items) => toast({ failed: true, title: `Couldn't restore ${items.length === 1 ? items[0]!.code : count(items.length, "work item")}`, description: error.message }),
    onSettled: () => reload(queryClient, slug),
  });
}

/** Archives work items, and offers to bring them back. */
export function useArchive(slug: string) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const params = { path: { slug } };
  const restore = useRestore(slug);
  return useMutation({
    mutationFn: (items: Named[]) => api.POST("/api/v1/workspaces/{slug}/work-items/archive", { params, body: { ids: items.map(({ id }) => id) } }),
    onSuccess: async (_, items) => {
      toast({
        title: items.length === 1 ? "Work item archived" : `${items.length} work items archived`,
        description: items.length === 1 ? `${items[0]!.code} is no longer in the list.` : "They are no longer in the list.",
        action: { label: "Undo", run: () => restore.mutate(items) },
      });
      await reload(queryClient, slug);
    },
    onError: (error, items) => {
      toast({ failed: true, title: items.length === 1 ? `Couldn't archive ${items[0]!.code}` : `Couldn't archive ${items.length} work items`, description: explain(error, items) });
      if (isDenied(error)) void reload(queryClient, slug);
    },
  });
}
