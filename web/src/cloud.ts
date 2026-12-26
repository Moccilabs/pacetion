import { useQuery } from "@tanstack/react-query";
import type { Instance } from "./api/client";
import { instanceQuery } from "./api/queries";

/** Whether this is the cloud, where Clerk proves who somebody is and nobody has a password or an installation. */
export const isCloud = (instance: Instance) => instance.clerk !== undefined;

/**
 * The same for components. Whatever internal/identity/clerk/operations.go refuses has to ask this
 * and hide its controls.
 */
export function useCloud(): boolean {
  const { data } = useQuery({ ...instanceQuery, staleTime: 60_000 });
  return data !== undefined && isCloud(data);
}

/**
 * Set when somebody signs out after their session here has ended by itself. The server then cannot say
 * whose session at Clerk to end, so the entrance does it before it lets anybody in. It is for the whole
 * browser and stays until then, because the next person may come in another tab. The variable is for
 * browsers without storage.
 */
const signOutKey = "pacetion-sign-out-at-clerk";
let signOutPending = false;

export function askToSignOutAtClerk() {
  signOutPending = true;
  try {
    localStorage.setItem(signOutKey, "yes");
  } catch {
    // Then it works until the page is closed.
  }
}

export function mustSignOutAtClerk(): boolean {
  try {
    return signOutPending || localStorage.getItem(signOutKey) !== null;
  } catch {
    return signOutPending;
  }
}

/** Nobody is signed in at Clerk any more. */
export function signedOutAtClerk() {
  signOutPending = false;
  try {
    localStorage.removeItem(signOutKey);
  } catch {
    // Then there is nothing to forget.
  }
}

/** Takes the place of the address of a member who has deleted their account. Their work stays, with their name. */
export const closedAccount = "Account closed";

type Destination = {
  /** The page to open after signing in. */
  next?: string | undefined;
  /** The invite that somebody has seen and wants to sign up for, and the address that it is for. */
  invite?: { token: string; email: string | undefined };
};

/**
 * Kept in this tab instead of the address, because Clerk's code sees the address of the page and
 * may leave it for another site, and `next` can be an invite.
 */
const storageKey = "pacetion-after-sign-in";

export function rememberDestination(remembered: Destination) {
  try {
    sessionStorage.setItem(storageKey, JSON.stringify(remembered));
  } catch {
    // Storage is turned off. The dashboard then opens after signing in.
  }
}

export function destination(): Destination {
  try {
    return JSON.parse(sessionStorage.getItem(storageKey) ?? "{}") as Destination;
  } catch {
    return {};
  }
}

export function forgetDestination() {
  try {
    sessionStorage.removeItem(storageKey);
  } catch {
    // Then there is nothing to forget.
  }
}
