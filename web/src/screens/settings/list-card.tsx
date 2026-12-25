import type { ReactNode } from "react";

type ListCardProps = {
  id?: string;
  title: string;
  description: string;
  action?: ReactNode;
  /** Rows with a line above each of them. */
  children: ReactNode;
};

/** A card that is a list. Its heading is smaller than that of a card with a form. */
export function ListCard({ id, title, description, action, children }: ListCardProps) {
  return (
    <section id={id} aria-label={title} className="scroll-mt-6 overflow-hidden rounded-lg border border-border bg-background">
      <div className="flex min-h-16 items-center justify-between gap-3 px-[18px] py-3.5">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h2 className="text-[14px] font-semibold">{title}</h2>
          <p className="text-[13px] text-muted-foreground">{description}</p>
        </div>
        {action}
      </div>
      {children}
    </section>
  );
}

/** An error or a hint in place of rows. */
export function ListMessage({ children }: { children: ReactNode }) {
  return <div className="border-t border-border px-[18px] py-3.5 text-[13px] text-muted-foreground">{children}</div>;
}
