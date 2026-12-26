import { type ComponentProps, createContext, type ReactNode, use, useId, useRef, useState } from "react";
import { useHold } from "../live/hold";

const MenuId = createContext("");

/** Puts something that a button opens next to it: below, or above near the lower end of the window. */
export function place(panel: HTMLElement, button: HTMLElement, align: "left" | "right" = "right", width = 0) {
  const { top, bottom, left, right } = button.getBoundingClientRect();
  const space = document.documentElement.clientWidth;
  if (align === "right") panel.style.right = `${Math.max(8, Math.min(space - right, space - width - 8))}px`;
  else panel.style.left = `${Math.max(8, Math.min(left, space - width - 8))}px`;
  const below = bottom < window.innerHeight * (width ? 0.55 : 0.7);
  panel.style.top = below ? `${bottom + 4}px` : "auto";
  panel.style.bottom = below ? "auto" : `${window.innerHeight - top + 4}px`;
}

type MenuProps = {
  label: string;
  trigger: ReactNode;
  triggerClassName: string;
  disabled?: boolean;
  /** Which edge of the button it lines up with, or of the element with `data-menu-anchor` that the button is in. */
  align?: "left" | "right";
  /** In pixels. Without it, it is as wide as its longest action. */
  width?: number;
  children: ReactNode;
};

/** A button that opens a list of actions. The browser closes it on Escape and on a click elsewhere. */
export function Menu({ label, trigger, triggerClassName, disabled, align = "right", width, children }: MenuProps) {
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  useHold(open);
  return (
    <>
      <button ref={button} type="button" popoverTarget={id} aria-label={label} disabled={disabled} className={triggerClassName}>
        {trigger}
      </button>
      <div
        id={id}
        popover="auto"
        style={{ width }}
        onBeforeToggle={(event) => event.newState === "open" && place(event.currentTarget, button.current!.closest<HTMLElement>("[data-menu-anchor]") ?? button.current!, align, width)}
        onToggle={(event) => setOpen(event.newState === "open")}
        className="open:animate-menu inset-auto m-0 min-w-40 rounded-md border border-border bg-card p-1 text-foreground shadow-menu"
      >
        <MenuId value={id}>{children}</MenuId>
      </div>
    </>
  );
}

export function MenuItem({ destructive = false, ...item }: { destructive?: boolean } & ComponentProps<"button">) {
  return (
    <button
      type="button"
      popoverTarget={use(MenuId)}
      popoverTargetAction="hide"
      {...item}
      className={`flex h-8 w-full items-center gap-2 rounded-sm px-2 text-[13px] focus-visible:outline-offset-[-2px] ${
        destructive ? "text-destructive hover:bg-destructive-muted" : "hover:bg-accent"
      }`}
    />
  );
}
