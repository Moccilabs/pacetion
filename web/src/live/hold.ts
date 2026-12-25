import { useEffect } from "react";

let holding = 0;

/** Whether loading rows again now could take away what someone is using. */
export const isHeld = () => holding > 0;

/**
 * Keeps the page as it is while `active`: for something that stands inside a row or card and
 * would close if that moved, such as a menu with a text in it.
 */
export function useHold(active: boolean) {
  useEffect(() => {
    if (!active) return;
    holding++;
    return () => {
      holding--;
    };
  }, [active]);
}
