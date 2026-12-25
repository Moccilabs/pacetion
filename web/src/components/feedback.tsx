import { AlertCircleIcon } from "@hugeicons/core-free-icons";
import type { ReactNode } from "react";
import { Spinner } from "./button";
import { Icon, type IconSvgElement } from "./icon";

export function Alert({ title, action, children }: { title: string; action?: ReactNode; children?: ReactNode }) {
  return (
    <div role="alert" className="flex w-full gap-3 rounded-lg border border-destructive-border bg-destructive-muted p-4">
      <Icon icon={AlertCircleIcon} size={18} className="text-destructive" />
      <div className="flex min-w-0 flex-col gap-1">
        <p className="text-[14px] font-semibold text-destructive">{title}</p>
        {children && <p className="text-[13px] leading-normal opacity-80">{children}</p>}
        {action && <div className="mt-2">{action}</div>}
      </div>
    </div>
  );
}

/** Asks for a decision about something that happened elsewhere. It stays in view while the page scrolls. */
export function Notice({ title, action, children }: { title: string; action: ReactNode; children: ReactNode }) {
  return (
    <div role="alert" className="sticky top-4 z-10 rounded-lg bg-background shadow-menu">
      <div className="flex flex-wrap items-center gap-3 rounded-lg border border-warning-border bg-warning-muted p-4">
        <Icon icon={AlertCircleIcon} size={18} className="self-start text-warning" />
        <div className="flex min-w-0 flex-1 basis-60 flex-col gap-1">
          <p className="text-[14px] font-semibold">{title}</p>
          <p className="text-[13px] leading-normal break-words text-muted-foreground">{children}</p>
        </div>
        {action}
      </div>
    </div>
  );
}

export function EmptyState(props: { icon: IconSvgElement; title: string; description: string; children?: ReactNode }) {
  return (
    <div className="flex w-full max-w-[380px] flex-col items-center gap-3.5 px-6 py-8 text-center">
      <span className="flex size-[50px] items-center justify-center rounded-full bg-muted text-muted-foreground">
        <Icon icon={props.icon} size={24} />
      </span>
      <div className="flex flex-col items-center gap-1.5">
        <h1 className="text-[16px] font-semibold break-words">{props.title}</h1>
        <p className="max-w-[280px] text-[13px] leading-normal text-muted-foreground">{props.description}</p>
      </div>
      {props.children}
    </div>
  );
}

export function PageLoading() {
  return (
    <output aria-label="Loading" className="flex min-h-dvh items-center justify-center text-muted-foreground">
      <Spinner size={24} />
    </output>
  );
}
