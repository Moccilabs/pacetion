import { useMutation } from "@tanstack/react-query";
import { useState } from "react";
import { codeOf } from "./use-workspace-settings";

/**
 * One thing while someone edits it. `saved` is the version that the changes are based on.
 * It never moves on its own, because the server uses it to notice when someone else has
 * changed something (INV-5).
 */
export function useEdited<T, D extends object>(initial: T, draftOf: (value: T) => D) {
  const [saved, setSaved] = useState(initial);
  const [draft, setDraft] = useState(() => draftOf(initial));
  return {
    saved,
    draft,
    isDirty: JSON.stringify(draftOf(saved)) !== JSON.stringify(draft),
    edit: (change: Partial<D>) => setDraft((current) => ({ ...current, ...change })),
    /** Continues with another version, and drops what was typed, except since `sent`. */
    adopt: (next: T, sent?: D) => {
      setSaved(next);
      setDraft((current) => {
        const fresh = draftOf(next);
        if (!sent) return fresh;
        const typed = (Object.keys(fresh) as (keyof D)[]).filter((field) => current[field] !== sent[field]);
        return { ...fresh, ...Object.fromEntries(typed.map((field) => [field, current[field]])) };
      });
    },
  };
}

/** Gets the newer version after a conflict. `find` returns undefined when the thing is gone. */
export function useLatest<T>(error: Error | null, find: () => Promise<T | undefined>, onFound: (next: T | undefined) => void) {
  const load = useMutation({ mutationFn: async () => (await find()) ?? null, onSuccess: (next) => onFound(next ?? undefined) });
  return { conflict: codeOf(error) === "version_conflict", load };
}
