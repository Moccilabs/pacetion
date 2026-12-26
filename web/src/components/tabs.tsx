import { type KeyboardEvent, type ReactNode, useEffect, useId, useRef } from "react";
import { Icon, type IconSvgElement } from "./icon";

type TabsProps<Id extends string> = {
  label: string;
  /** `short` is what a phone shows instead of the label, and `phoneCount` what it shows behind it. */
  tabs: { id: Id; label: string; short?: string; count?: number | undefined; icon?: IconSvgElement; phoneCount?: number | undefined }[];
  active: Id;
  onChange: (id: Id) => void;
  /** Without space around the content, for rows that go from one side to the other. */
  flush?: boolean;
  /** For a narrow part of the page: small, and only the content scrolls. */
  slim?: boolean;
  /** Lined up with the header of a page about a project, instead of one with a large title. */
  inPage?: boolean;
  /** With more space above and between them, for the main tabs of a page. */
  tall?: boolean;
  /** The content of the active tab. */
  children: ReactNode;
};

export function Tabs<Id extends string>({ label, tabs, active, onChange, flush = false, slim = false, inPage = false, tall = false, children }: TabsProps<Id>) {
  const prefix = useId();
  const list = useRef<HTMLDivElement>(null);
  // On a phone, not all tabs have room. The active one is always in sight.
  useEffect(() => {
    const tab = document.getElementById(`${prefix}-${active}`);
    if (list.current && tab) list.current.scrollLeft = tab.offsetLeft - (list.current.clientWidth - tab.offsetWidth) / 2;
  }, [prefix, active]);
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
        ref={list}
        role="tablist"
        tabIndex={-1}
        aria-label={label}
        onKeyDown={move}
        className={`relative flex shrink-0 overflow-x-auto border-b border-border ${slim ? "gap-5 px-5" : tall ? "gap-5 px-4 md:h-14 md:items-end md:gap-7 md:px-6" : flush ? "gap-5 px-4 md:px-6" : inPage ? "gap-6 px-4 pt-1 md:px-6" : "gap-6 px-4 pt-3 lg:px-10"}`}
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
              className={`flex shrink-0 items-center border-b-2 ${slim ? "h-10 gap-1.5 text-[13px]" : `h-[43px] gap-2 text-[14px] ${flush ? "px-1" : "px-0.5"}`} font-medium transition-colors duration-150 focus-visible:outline-offset-[-2px] ${
                selected ? "border-foreground" : "border-transparent text-muted-foreground hover:text-foreground"
              }`}
            >
              {tab.icon && <Icon icon={tab.icon} />}
              {tab.short ? (
                <>
                  <span className="md:hidden">{tab.short}</span>
                  <span className="max-md:hidden">{tab.label}</span>
                </>
              ) : (
                tab.label
              )}
              {tab.phoneCount !== undefined && <span className="-ml-1 md:hidden">· {tab.phoneCount}</span>}
              {tab.count !== undefined && (
                <span className={slim ? "text-[12px] font-normal text-muted-foreground" : "flex h-[18px] items-center rounded-full bg-muted px-1.5 text-[11px] text-muted-foreground"}>{tab.count}</span>
              )}
            </button>
          );
        })}
      </div>
      <div id={`${prefix}-panel`} role="tabpanel" aria-labelledby={`${prefix}-${active}`} className={slim ? "flex min-h-0 flex-1 flex-col overflow-y-auto" : flush ? "flex flex-1 flex-col" : inPage ? "flex flex-1 flex-col gap-7 px-4 py-6 md:px-6" : "flex flex-col gap-6 px-4 pt-6 pb-10 lg:px-10"}>
        {children}
      </div>
    </>
  );
}
