import { type KeyboardEvent, type ReactNode, useId } from "react";

type TabsProps<Id extends string> = {
  label: string;
  tabs: { id: Id; label: string; count?: number | undefined }[];
  active: Id;
  onChange: (id: Id) => void;
  /** The content of the active tab. */
  children: ReactNode;
};

export function Tabs<Id extends string>({ label, tabs, active, onChange, children }: TabsProps<Id>) {
  const prefix = useId();
  const move = (event: KeyboardEvent<HTMLDivElement>) => {
    const step = { ArrowRight: 1, ArrowLeft: -1 }[event.key];
    if (!step) return;
    const next = tabs[(tabs.findIndex((tab) => tab.id === active) + step + tabs.length) % tabs.length]!;
    onChange(next.id);
    document.getElementById(`${prefix}-${next.id}`)?.focus();
  };
  return (
    <>
      <div
        role="tablist"
        tabIndex={-1}
        aria-label={label}
        onKeyDown={move}
        className="flex shrink-0 gap-6 overflow-x-auto border-b border-border px-4 pt-3 lg:px-10"
      >
        {tabs.map((tab) => {
          const selected = tab.id === active;
          return (
            <button
              key={tab.id}
              id={`${prefix}-${tab.id}`}
              type="button"
              role="tab"
              aria-selected={selected}
              aria-controls={`${prefix}-panel`}
              tabIndex={selected ? 0 : -1}
              onClick={() => onChange(tab.id)}
              className={`flex h-[43px] shrink-0 items-center gap-2 border-b-2 px-0.5 text-[14px] font-medium transition-colors duration-150 focus-visible:outline-offset-[-2px] ${
                selected ? "border-foreground" : "border-transparent text-muted-foreground hover:text-foreground"
              }`}
            >
              {tab.label}
              {tab.count !== undefined && (
                <span className="flex h-[18px] items-center rounded-full bg-muted px-1.5 text-[11px] text-muted-foreground">{tab.count}</span>
              )}
            </button>
          );
        })}
      </div>
      <div id={`${prefix}-panel`} role="tabpanel" aria-labelledby={`${prefix}-${active}`} className="flex flex-col gap-6 px-4 pt-6 pb-10 lg:px-10">
        {children}
      </div>
    </>
  );
}
