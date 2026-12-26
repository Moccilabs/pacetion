/** A key as it is on the keyboard. For the eye only: the control next to it says what it does. */
export function Keycap({ children }: { children: string }) {
  return (
    <kbd aria-hidden className="flex h-[21px] shrink-0 items-center rounded-[4px] border border-b-2 border-border bg-background px-1.5 font-sans text-[11px] font-medium text-muted-foreground">
      {children}
    </kbd>
  );
}
