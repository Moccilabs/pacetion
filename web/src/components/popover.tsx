import { type KeyboardEvent, type ReactNode, useId, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { useHold } from "../live/hold";
import { place } from "./menu";

type PopoverProps = {
  /** Names the button, and what it opens. */
  label: string;
  trigger: ReactNode;
  triggerClassName: string;
  disabled?: boolean;
  /** Which edge of the button it lines up with. */
  align?: "left" | "right";
  /** In pixels. */
  width?: number;
  /** `close` returns to the button. */
  children: (close: () => void) => ReactNode;
};

/**
 * A button that opens a small form or a list of choices. The browser closes it on Escape and
 * on a click elsewhere. Unlike the items of a Menu, the content only exists while it is open,
 * so a list can have one in every row. The row stays where it is until then.
 */
export function Popover({ label, trigger, triggerClassName, disabled, align = "left", width = 240, children }: PopoverProps) {
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const close = () => document.getElementById(id)?.hidePopover();
  const [open, setOpen] = useState(false);
  useHold(open);
  return (
    <>
      <button ref={button} type="button" popoverTarget={id} aria-label={label} disabled={disabled} className={triggerClassName}>
        {trigger}
      </button>
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions */}
      <section
        id={id}
        popover="auto"
        aria-label={label}
        style={{ width }}
        onBeforeToggle={(event) => {
          if (event.newState !== "open") return;
          // Now, not with the next frame: otherwise it would appear empty.
          flushSync(() => setOpen(true));
          place(event.currentTarget, button.current!, align, width);
        }}
        onToggle={(event) => {
          if (event.newState === "open") event.currentTarget.querySelector<HTMLElement>("input, select, button")?.focus();
          else setOpen(false);
        }}
        onKeyDown={moveFocus}
        className="open:animate-menu inset-auto m-0 cursor-auto select-text max-h-[min(60dvh,420px)] max-w-[calc(100vw-16px)] overflow-y-auto rounded-lg border border-border bg-card p-1.5 text-left text-foreground shadow-menu"
      >
        {open && children(close)}
      </section>
    </>
  );
}

/** The arrow keys go through the choices, as in a menu. Fields that need them keep them, and so do buttons that move something. */
export function moveFocus(event: KeyboardEvent<HTMLElement>) {
  const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
  const target = event.target as HTMLElement;
  if (!step || target.matches("select, [type=date]")) return;
  const choices = [...event.currentTarget.querySelectorAll<HTMLElement>("input:not(:disabled), button:not(:disabled):not([data-moves])")];
  event.preventDefault();
  choices[(choices.indexOf(target) + step + choices.length) % choices.length]?.focus();
}
