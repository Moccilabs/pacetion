import { type KeyboardEvent, type ReactNode, useId } from "react";

type TabsProps<Id extends string> = {
  label: string;
  /** `short` is what a phone shows instead of the label. */
  tabs: { id: Id; label: string; short?: string; count?: number | undefined }[];
  active: Id;
  onChange: (id: Id) => void;
  /** Without space around the content, for rows that go from one side to the other. */
  flush?: boolean;
  /** Lined up with the header of a page about a project, instead of one with a large title. */
  inPage?: boolean;
  /** The content of the active tab. */
  children: ReactNode;
};

export function Tabs<Id extends string>({ label, tabs, active, onChange, flush = false, inPage = false, children }: TabsProps<Id>) {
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
        className={`flex shrink-0 overflow-x-auto border-b border-border px-4 ${flush ? "gap-5 md:px-6" : inPage ? "gap-6 pt-1 md:px-6" : "gap-6 pt-3 lg:px-10"}`}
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
              aria-label={tab.short && tab.label}
              aria-controls={`${prefix}-panel`}
              tabIndex={selected ? 0 : -1}
              onClick={() => onChange(tab.id)}
              className={`flex h-[43px] shrink-0 items-center gap-2 border-b-2 ${flush ? "px-1" : "px-0.5"} text-[14px] font-medium transition-colors duration-150 focus-visible:outline-offset-[-2px] ${
                selected ? "border-foreground" : "border-transparent text-muted-foreground hover:text-foreground"
              }`}
            >
              {tab.short ? (
                <>
                  <span className="md:hidden">{tab.short}</span>
                  <span className="max-md:hidden">{tab.label}</span>
                </>
              ) : (
                tab.label
              )}
              {tab.count !== undefined && (
                <span className="flex h-[18px] items-center rounded-full bg-muted px-1.5 text-[11px] text-muted-foreground">{tab.count}</span>
              )}
            </button>
          );
        })}
      </div>
      <div id={`${prefix}-panel`} role="tabpanel" aria-labelledby={`${prefix}-${active}`} className={flush ? "flex flex-1 flex-col" : inPage ? "flex flex-1 flex-col gap-7 px-4 py-6 md:px-6" : "flex flex-col gap-6 px-4 pt-6 pb-10 lg:px-10"}>
        {children}
      </div>
    </>
  );
}
