import { createContext, type ReactNode, use, useEffect, useState } from "react";
import type { Project, User, Workspace } from "../../api/client";
import { Palette } from "./palette";

const PaletteContext = createContext<() => void>(() => {});

/** Opens the search. */
export const useOpenPalette = () => use(PaletteContext);

type Props = {
  user: User;
  workspace: Workspace;
  /** The one that the page is about. */
  project: Project | undefined;
  children: ReactNode;
};

/** Lets every page below open the search, and everyone with Ctrl+K or Cmd+K. */
export function PaletteProvider({ user, workspace, project, children }: Props) {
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
      {isOpen && <Palette user={user} workspace={workspace} project={project} onClose={() => setOpen(false)} />}
    </PaletteContext>
  );
}
