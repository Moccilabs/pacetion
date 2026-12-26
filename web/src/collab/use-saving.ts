import { useEffect, useEffectEvent, useRef, useState } from "react";
import type { Snapshot } from "./shared-text";

/** How long what a screen says about a text waits before it follows what somebody types here. */
const quiet = 20_000;

/** What else somebody changes together with the text. */
type Other = { isSaved: boolean; hasFailed: boolean; conflict?: unknown };

/** "Saved" is only said when the server has everything that was typed here. */
export function stateOf({ status, isSaved, isKept }: Snapshot, other: Other = { isSaved: true, hasFailed: false }): string {
  if (isSaved && other.isSaved) return "Saved";
  if (other.hasFailed || other.conflict || status === "too_large") return "Not saved";
  if (status === "online" || status === "connecting") return "Saving…";
  return isKept && other.isSaved ? "Saved in this browser" : "Not saved";
}

/** Calls the function when something was saved, but not again and again while somebody types. */
export function useSaying(isSaved: boolean, onSaved: () => void) {
  const saved = useEffectEvent(onSaved);
  const [wasUnsaved, setWasUnsaved] = useState(false);
  if (!isSaved && !wasUnsaved) setWasUnsaved(true);
  const last = useRef(0);
  useEffect(() => {
    if (!wasUnsaved || !isSaved) return;
    const timer = setTimeout(
      () => {
        last.current = Date.now();
        setWasUnsaved(false);
        saved();
      },
      Math.max(0, last.current + quiet - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [isSaved, wasUnsaved]);
}

/** Lets the browser ask before it closes the tab. */
export function useWarning(active: boolean) {
  useEffect(() => {
    if (!active) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [active]);
}
