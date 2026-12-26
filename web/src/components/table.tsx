import type { ComponentProps, ReactNode } from "react";

export type Column = {
  /** Unique; also the heading, unless `heading` replaces it. */
  name: string;
  heading?: ReactNode;
  /** In pixels, with the space to the next column. One column has none and takes the rest. */
  width?: number;
  align?: "center";
  /** For columns that only some widths have room for. */
  className?: string;
};

type TableProps = {
  label: string;
  columns: Column[];
  /** Below this width the table scrolls sideways inside its frame. */
  minWidth: number;
  /** Without a frame of its own, for a table inside a card. */
  plain?: boolean;
  /** Lower and with less space, for a table with its own frame inside a card. */
  compact?: boolean;
  /** From one side of the page to the other, without a frame. In a narrow place the heading is for screen readers only. */
  flush?: boolean;
  /** With a quieter heading, and children that are `<tbody>` elements themselves. */
  grouped?: boolean;
  children: ReactNode;
};

export function Table({ label, columns, minWidth, plain = false, compact = false, flush = false, grouped = false, children }: TableProps) {
  return (
    <div className={`relative w-full overflow-x-auto ${plain ? "[--inset:16px] sm:[--inset:24px]" : flush ? "border-b border-border [--inset:16px]" : `border border-border bg-background ${compact ? "rounded-md [--inset:12px]" : "rounded-lg [--inset:16px]"}`}`}>
      <table aria-label={label} className="w-full table-fixed border-collapse text-left text-[13px]" style={{ minWidth }}>
        <thead>
          <tr className={`${grouped ? "h-[38px]" : compact ? "h-9 bg-sidebar" : "h-10 bg-sidebar"} ${flush ? "@max-[560px]:h-0" : ""} ${plain ? "border-t border-border" : ""}`}>
            {columns.map((column) => (
              <th
                key={column.name}
                scope="col"
                style={{ width: column.width }}
                className={`text-[12px] font-medium text-muted-foreground first:pl-(--inset) last:pr-(--inset) ${column.align ? "text-center" : ""} ${column.className ?? ""}`}
              >
                {column.heading ?? (flush ? <span className="@max-[560px]:sr-only">{column.name}</span> : column.name)}
              </th>
            ))}
          </tr>
        </thead>
        {grouped ? children : <tbody>{children}</tbody>}
      </table>
    </div>
  );
}

export function Row({ selected = false, className, ...row }: { selected?: boolean } & ComponentProps<"tr">) {
  return <tr {...row} className={`border-t border-border ${selected ? "bg-muted" : ""} ${className ?? "h-[60px]"}`} />;
}

export function Cell({ className, ...cell }: ComponentProps<"td">) {
  return <td {...cell} className={`first:pl-(--inset) last:pr-(--inset) ${className ?? ""}`} />;
}
