import { useCallback, useEffect, useEffectEvent, useState, useSyncExternalStore } from "react";
import type { User } from "../api/client";
import type { TextOwner } from "../api/queries";
import type { SharedText, Snapshot } from "./shared-text";

type OpenText = typeof import("./open").openText;

const nothing: Snapshot = { status: "connecting", isLoaded: false, canWrite: false, isSaved: true, isKept: true };

/**
 * Opens the text of a page or a work item for as long as the component is there and has an owner for it.
 * The code for that comes later than the page around it. `discard` throws away what the server does not have, and starts again.
 */
export function useSharedText(slug: string, owner: TextOwner | undefined, user: User) {
  const [text, setText] = useState<SharedText>();
  const [isMissing, setMissing] = useState(false);
  const [round, setRound] = useState(0);
  // A new name of the user is no reason to start again.
  const open = useEffectEvent((openText: OpenText) => openText(slug, owner!, user));
  const { type, id } = owner ?? {};
  useEffect(() => {
    if (!id) return;
    let opened: SharedText | undefined;
    let isGone = false;
    import("./open").then(
      ({ openText }) => {
        if (isGone) return;
        opened = open(openText);
        setText(opened);
      },
      // The server has another version of the web app by now, or no connection.
      () => !isGone && setMissing(true),
    );
    return () => {
      isGone = true;
      opened?.release();
      setText(undefined);
    };
    // After `discard` it starts again.
    // oxlint-disable-next-line react/exhaustive-effect-dependencies, react-hooks/exhaustive-deps
  }, [slug, type, id, user.id, round]);

  const subscribe = useCallback((listener: () => void) => text?.subscribe(listener) ?? (() => {}), [text]);
  const snapshot = useSyncExternalStore(subscribe, () => text?.snapshot ?? nothing);
  const discard = async () => {
    await text?.discard();
    setRound((n) => n + 1);
  };
  return { text, snapshot: isMissing ? { ...snapshot, status: "outdated" as const } : snapshot, discard };
}

type Someone = { id: string; name: string };

/** Everyone else who has the text open. */
export function useOthers(text: SharedText | undefined, me: string): Someone[] {
  const subscribe = useCallback(
    (listener: () => void) => {
      text?.awareness.on("change", listener);
      return () => text?.awareness.off("change", listener);
    },
    [text],
  );
  // As one string, because a cursor that moves is no news here.
  const others = useSyncExternalStore(subscribe, () => {
    const found = new Map<string, string>();
    for (const { user } of (text?.awareness.getStates().values() ?? []) as Iterable<{ user?: Partial<Someone> }>) {
      if (user?.id && user.name && user.id !== me) found.set(user.id, user.name);
    }
    return JSON.stringify([...found].toSorted(([one], [other]) => (one < other ? -1 : 1)));
  });
  return (JSON.parse(others) as [string, string][]).map(([id, name]) => ({ id, name }));
}
