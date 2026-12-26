import { useBlocker } from "@tanstack/react-router";
import { createContext, type ReactNode, use, useEffect, useId, useState } from "react";
import { Button } from "../../components/button";
import { Modal, ModalActions } from "../../components/modal";

/** What would be lost: a text, or only files that are being uploaded or wait for a comment. */
type Unsaved = "text" | "files";
type Report = (id: string, unsaved: Unsaved | undefined) => void;

const UnsavedContext = createContext<Report>(() => {});

/** Tells the guard above whether something that somebody typed or chose here is not saved yet. */
export function useUnsaved(unsaved: boolean, what: Unsaved = "text") {
  const report = use(UnsavedContext);
  const id = useId();
  useEffect(() => {
    if (!unsaved) return;
    report(id, what);
    return () => report(id, undefined);
  }, [report, id, unsaved, what]);
}

type GuardProps = {
  /** Whether the parameters of the URL may change like this, because everything that was typed stays on the page. */
  keeps?: (current: object, next: object) => boolean;
  children: ReactNode;
};

/** Asks before the page goes away with something that is not saved. */
export function UnsavedGuard({ keeps, children }: GuardProps) {
  const [unsaved] = useState(() => new Map<string, Unsaved>());
  const [report] = useState(() => (id: string, what: Unsaved | undefined) => void (what ? unsaved.set(id, what) : unsaved.delete(id)));
  const blocker = useBlocker({ shouldBlockFn: ({ current, next }) => unsaved.size > 0 && !(current.pathname === next.pathname && keeps?.(current.search, next.search)), enableBeforeUnload: () => unsaved.size > 0, withResolver: true });
  return (
    <UnsavedContext value={report}>
      {children}
      {blocker.status === "blocked" && (
        <Discard title="Leave this page?" lost={[...unsaved.values()].includes("text") ? "text" : "files"} confirm="Leave" onConfirm={blocker.proceed} onClose={blocker.reset} />
      )}
    </UnsavedContext>
  );
}

const losses: Record<Unsaved, string> = {
  text: "What you typed is not saved yet, and will be lost.",
  files: "Your files are not uploaded or sent yet, and will be lost.",
};

type DiscardProps = { title: string; lost?: Unsaved; confirm: string; onConfirm: () => void; onClose: () => void };

/** Asks whether what somebody typed or chose may go. */
export function Discard({ title, lost = "text", confirm, onConfirm, onClose }: DiscardProps) {
  return (
    <Modal compact title={title} description={losses[lost]} onClose={onClose}>
      <ModalActions>
        <Button variant="outline" onClick={onClose}>
          {lost === "files" ? "Stay" : "Keep editing"}
        </Button>
        <Button variant="destructive" onClick={onConfirm}>
          {confirm}
        </Button>
      </ModalActions>
    </Modal>
  );
}
