import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { api, ApiError, type WorkItem } from "../../api/client";
import { firstLoadsLanded, loadAgain } from "../../api/load-again";
import { workItemsKey } from "../../api/queries";
import { useToast } from "../../components/toast";
import { reload } from "./changes";

/** Where a card goes: right after or before another one of the column, or to the end. */
export type Spot = { status_id: string; after?: string; before?: string };

/** A card that has moved on the page, but perhaps not yet in the data that was loaded. */
export type Move = {
  id: number;
  item: WorkItem;
  to: Spot;
  /** When the server had saved it. Data that was loaded later has it already. */
  savedAt?: number;
};

const isIn = (move: Move, loadedAt: number) => move.savedAt !== undefined && loadedAt >= move.savedAt;

/** Returns the cards of one column with the moves that are missing in what was loaded. */
export function arrange(items: WorkItem[], statusId: string, moves: Move[], loadedAt: number): WorkItem[] {
  let cards = items;
  for (const move of moves) {
    if (isIn(move, loadedAt)) continue;
    const { item, to } = move;
    const stored = cards.find(({ id }) => id === item.id) ?? item;
    cards = cards.filter(({ id }) => id !== item.id);
    if (to.status_id !== statusId) continue;
    const next = cards.findIndex(({ id }) => id === (to.after ?? to.before));
    const at = next < 0 ? cards.length : to.after ? next + 1 : next;
    cards = cards.toSpliced(at, 0, { ...stored, status_id: statusId });
  }
  return cards;
}

/** Returns how many cards a column has, with the moves that are missing in the number that was loaded. */
export function countWith(count: number, statusId: string, moves: Move[], loadedAt: number): number {
  return moves.reduce((sum, move) => {
    if (isIn(move, loadedAt)) return sum;
    return sum + Number(move.to.status_id === statusId) - Number(move.item.status_id === statusId);
  }, count);
}

/**
 * When the data that a query shows was loaded. After a filter has changed, that is for a moment
 * still the data from before, which is as old as it was then.
 */
export function useLoadedAt({ dataUpdatedAt, isPlaceholderData }: { dataUpdatedAt: number; isPlaceholderData: boolean }): number {
  const [last, setLast] = useState(dataUpdatedAt);
  if (!isPlaceholderData && dataUpdatedAt > 0 && dataUpdatedAt !== last) setLast(dataUpdatedAt);
  return isPlaceholderData ? last : dataUpdatedAt;
}

/**
 * Moves cards. They stay where they were put while the server saves that, and go back if it
 * refuses. `onBack` is called right before they do.
 */
export function useMoves({ slug, project }: { slug: string; project: string }, onBack: (item: WorkItem) => void) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [moves, setMoves] = useState<Move[]>([]);
  const lastId = useRef(0);
  // The version that a card got with its last move, as long as an older one is on the page.
  const saved = useRef(new Map<string, number>());
  const queryKey = workItemsKey(slug, project);
  /** When what is on the page was loaded, the oldest part first. */
  const loadedAt = () =>
    queryClient
      .getQueryCache()
      .findAll({ queryKey, type: "active" })
      .map(({ state }) => state.dataUpdatedAt)
      .toSorted((a, b) => a - b);

  const save = useMutation({
    mutationKey: ["move", project],
    scope: { id: `move-${project}` }, // one after the other, because each can refer to the one before
    mutationFn: async ({ item, to }: Move) => {
      const params = { path: { slug, item: item.id } };
      const body = { version: Math.max(item.version, saved.current.get(item.id) ?? 0), ...to };
      return (await api.POST("/api/v1/workspaces/{slug}/work-items/{item}/move", { params, body })).data!;
    },
    onSuccess: async (answer, { id }) => {
      saved.current.set(answer.id, answer.version);
      // Their answers may be from before the move, so it is still missing in them.
      await firstLoadsLanded(queryClient, queryKey);
      const savedAt = Math.max(Date.now(), (loadedAt().at(-1) ?? 0) + 1);
      setMoves((current) => current.map((move) => (move.id === id ? { ...move, savedAt } : move)));
      // This also stops what is just being loaded again, which may be from before the move.
      await loadAgain(queryClient, queryKey);
    },
    onError: async (error, { id, item }) => {
      onBack(item);
      setMoves((current) => current.filter((move) => move.id !== id));
      const refused = error instanceof ApiError && error.status >= 400 && error.status < 500;
      const movedByOther = refused && error.code === "version_conflict";
      toast({
        failed: true,
        title: `Couldn't move ${item.code}`,
        description: movedByOther ? "Someone else moved it first. The board shows where it is now." : (refused && Object.values(error.fields)[0]) || error.message,
      });
      // Something on the page is no longer as it was.
      if (refused) await reload(queryClient, slug);
    },
  });

  const move = (item: WorkItem, to: Spot) => {
    const next: Move = { id: ++lastId.current, item, to };
    const oldest = loadedAt()[0] ?? 0;
    setMoves((current) => [...current.filter((other) => !isIn(other, oldest)), next]);
    save.mutate(next);
  };
  return { moves, move };
}
