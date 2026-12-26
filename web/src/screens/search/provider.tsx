import { createContext, type ReactNode, use, useEffect, useState } from "react";
import type { User, Workspace } from "../../api/client";
import { Palette } from "./palette";

const PaletteContext = createContext<() => void>(() => {});

/** Opens the search. */
export const useOpenPalette = () => use(PaletteContext);

/** Lets every page below open the search, and everyone with Ctrl+K or Cmd+K. */
export function PaletteProvider({ user, workspace, children }: { user: User; workspace: Workspace; children: ReactNode }) {
  const [isOpen, setOpen] = useState(false);
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key.toLowerCase() !== "k" || !(event.ctrlKey || event.metaKey) || event.shiftKey || event.altKey || event.defaultPrevented) return;
      event.preventDefault(); // browsers have a search of their own on this key
      // Another dialog first wants its answer.
      if (event.repeat || document.querySelector("dialog[open]:not([data-palette])")) return;
      setOpen((before) => !before);
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, []);
  return (
    <PaletteContext value={() => setOpen(true)}>
      {children}
      {isOpen && <Palette user={user} workspace={workspace} onClose={() => setOpen(false)} />}
    </PaletteContext>
  );
}
