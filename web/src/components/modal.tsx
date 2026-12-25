import { Cancel01Icon } from "@hugeicons/core-free-icons";
import { type ReactNode, useEffect, useId, useRef } from "react";
import { Icon } from "./icon";

type ModalProps = {
  title: string;
  description?: ReactNode;
  /** Asks for one decision: narrower, and closed with its own buttons. */
  compact?: boolean;
  /** Starts higher, for a long form. */
  tall?: boolean;
  /** For a form with a long text. */
  wide?: boolean;
  /** Called for Escape, the close button and nothing else: a click outside must not lose what was typed. */
  onClose: () => void;
  children: ReactNode;
};

/** A dialog over the page. It is open while it is rendered. */
export function Modal({ title, description, compact = false, tall = false, wide = false, onClose, children }: ModalProps) {
  const dialog = useRef<HTMLDialogElement>(null);
  const id = useId();
  useEffect(() => {
    const element = dialog.current!;
    element.showModal();
    // The browser would also choose a field that is only there to be copied.
    element.querySelector<HTMLElement>("input:not([readonly]), select, button")?.focus();
    return () => element.close();
  }, []);
  return (
    <dialog
      ref={dialog}
      aria-labelledby={`${id}-title`}
      aria-describedby={description ? `${id}-description` : undefined}
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
      className={`open:animate-modal mx-auto mb-4 max-w-[calc(100vw-32px)] overflow-y-auto border border-border bg-card text-foreground shadow-card backdrop:bg-overlay ${
        tall ? "mt-[4dvh] max-h-[calc(96dvh-16px)] sm:mt-[18dvh] sm:max-h-[calc(82dvh-16px)]" : "mt-[24.5dvh] max-h-[calc(75.5dvh-16px)]"
      } ${compact ? "w-[460px] rounded-lg p-6" : `${wide ? "w-[720px]" : "w-[520px]"} rounded-[16px] px-6 py-5`
      }`}
    >
      <div className="flex flex-col gap-5">
        <div className={`flex flex-col gap-1.5 ${compact ? "" : "pr-12"}`}>
          <h2 id={`${id}-title`} className="text-[18px] font-semibold tracking-[-0.2px]">
            {title}
          </h2>
          {description && (
            <p id={`${id}-description`} className="text-[14px] leading-[21px] text-muted-foreground">
              {description}
            </p>
          )}
        </div>
        {children}
      </div>
      {/* Last, so that something in the content gets the focus. */}
      {!compact && (
        <button
          type="button"
          aria-label="Close"
          onClick={onClose}
          className="absolute top-[18px] right-[15px] flex size-8 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
        >
          <Icon icon={Cancel01Icon} size={18} />
        </button>
      )}
    </dialog>
  );
}

export function ModalActions({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap justify-end gap-2 pt-1">{children}</div>;
}
