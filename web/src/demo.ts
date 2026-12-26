import { useQuery } from "@tanstack/react-query";
import type { Instance } from "./api/client";
import { instanceQuery } from "./api/queries";

/** Where somebody reads how to run Pacetion on their own server. */
export const installGuide = "https://github.com/Moccilabs/pacetion#install";

/** Whether this installation gives every visitor a workspace of their own for a day, instead of accounts. */
export const isDemo = (instance: Instance) => instance.features.includes("demo");

/**
 * The same for components. Whatever internal/demo/operations.go refuses has to ask this and hide
 * its controls. The router loads the answer before the pages of a workspace.
 */
export function useDemo(): boolean {
  const { data } = useQuery({ ...instanceQuery, staleTime: 60_000 });
  return data !== undefined && isDemo(data);
}

/** Nothing about a demo is left on the server once it was deleted, so the browser remembers that there was one. */
const storageKey = "pacetion-demo";

export function rememberDemo() {
  try {
    localStorage.setItem(storageKey, "opened");
  } catch {
    // Storage is turned off. The page then offers a demo without a word about the last one.
  }
}

export function forgetDemo() {
  try {
    localStorage.removeItem(storageKey);
  } catch {
    // Then there is nothing to forget.
  }
}

export function hadDemo(): boolean {
  try {
    return localStorage.getItem(storageKey) !== null;
  } catch {
    return false;
  }
}
