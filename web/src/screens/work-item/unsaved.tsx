import { useBlocker } from "@tanstack/react-router";
import { createContext, type ReactNode, use, useEffect, useId, useState } from "react";
import { Button } from "../../components/button";
import { Modal, ModalActions } from "../../components/modal";

type Report = (id: string, unsaved: boolean) => void;

const UnsavedContext = createContext<Report>(() => {});

/** Tells the guard above whether something that somebody typed here is not saved yet. */
export function useUnsaved(unsaved: boolean) {
  const report = use(UnsavedContext);
  const id = useId();
  useEffect(() => {
    if (!unsaved) return;
    report(id, true);
    return () => report(id, false);
  }, [report, id, unsaved]);
}

/** Asks before the page goes away with text that is not saved. */
export function UnsavedGuard({ children }: { children: ReactNode }) {
  const [unsaved] = useState(() => new Set<string>());
  const [report] = useState<Report>(() => (id: string, is: boolean) => void (is ? unsaved.add(id) : unsaved.delete(id)));
  const blocker = useBlocker({ shouldBlockFn: () => unsaved.size > 0, enableBeforeUnload: () => unsaved.size > 0, withResolver: true });
  return (
    <UnsavedContext value={report}>
      {children}
      {blocker.status === "blocked" && (
        <Discard title="Leave this page?" confirm="Leave" onConfirm={blocker.proceed} onClose={blocker.reset} />
      )}
    </UnsavedContext>
  );
}

/** Asks whether what somebody typed may go. */
export function Discard({ title, confirm, onConfirm, onClose }: { title: string; confirm: string; onConfirm: () => void; onClose: () => void }) {
  return (
    <Modal compact title={title} description="What you typed is not saved yet, and will be lost." onClose={onClose}>
      <ModalActions>
        <Button variant="outline" onClick={onClose}>
          Keep editing
        </Button>
        <Button variant="destructive" onClick={onConfirm}>
          {confirm}
        </Button>
      </ModalActions>
    </Modal>
  );
}
