import { type ComponentProps, createContext, type ReactNode, use, useId, useRef } from "react";

const MenuId = createContext("");

type MenuProps = { label: string; trigger: ReactNode; triggerClassName: string; disabled?: boolean; children: ReactNode };

/** A button that opens a list of actions. The browser closes it on Escape and on a click elsewhere. */
export function Menu({ label, trigger, triggerClassName, disabled, children }: MenuProps) {
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const place = (menu: HTMLElement) => {
    const { top, bottom, right } = button.current!.getBoundingClientRect();
    menu.style.right = `${Math.max(8, document.documentElement.clientWidth - right)}px`;
    const below = bottom < window.innerHeight * 0.7;
    menu.style.top = below ? `${bottom + 4}px` : "auto";
    menu.style.bottom = below ? "auto" : `${window.innerHeight - top + 4}px`;
  };
  return (
    <>
      <button ref={button} type="button" popoverTarget={id} aria-label={label} disabled={disabled} className={triggerClassName}>
        {trigger}
      </button>
      <div
        id={id}
        popover="auto"
        onBeforeToggle={(event) => event.newState === "open" && place(event.currentTarget)}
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
