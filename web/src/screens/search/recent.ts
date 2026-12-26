import { useEffect } from "react";

/** What one person opened in one workspace, kept in this browser. Only IDs: the names come from the server, which knows what the person may still see. */
const storageKey = (userId: string, workspaceId: string) => `pacetion-recent-${userId}-${workspaceId}`;
const kept = 10;
const isId = (value: unknown): value is string => typeof value === "string";

/** The IDs of the work items that were opened last, the latest first. */
export function recentItems(userId: string, workspaceId: string): string[] {
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(storageKey(userId, workspaceId)) ?? "[]");
    return Array.isArray(stored) ? stored.filter(isId).slice(0, kept) : [];
  } catch {
    return []; // storage is turned off, or something else wrote into it
  }
}

/** Remembers that the page of a work item was opened. */
export function useRemember(userId: string, workspaceId: string, itemId: string | undefined) {
  useEffect(() => {
    if (!itemId) return;
    const ids = [itemId, ...recentItems(userId, workspaceId).filter((id) => id !== itemId)].slice(0, kept);
    try {
      localStorage.setItem(storageKey(userId, workspaceId), JSON.stringify(ids));
    } catch {
      // Storage is turned off or full. Then there are no recent items.
    }
  }, [userId, workspaceId, itemId]);
}
