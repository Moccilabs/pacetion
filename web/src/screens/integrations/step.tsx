import type { ReactNode } from "react";

/** A box next to the content of the page. */
export const panel = "flex flex-col gap-2 rounded-lg border border-border bg-card p-4 text-[13px] leading-[18px]";

/** One part of connecting a service. */
export function Step({ title, description, children }: { title: string; description: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="overflow-hidden rounded-lg border border-border bg-card">
      <div className="flex min-h-16 flex-col justify-center gap-0.5 border-b border-border px-[18px] py-3">
        <h2 className="text-[14px] font-semibold">{title}</h2>
        <p className="text-[13px] text-muted-foreground">{description}</p>
      </div>
      {children}
    </section>
  );
}
