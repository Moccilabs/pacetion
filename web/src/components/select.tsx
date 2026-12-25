import { ArrowDown01Icon } from "@hugeicons/core-free-icons";
import type { ComponentProps, ReactNode } from "react";
import { Icon } from "./icon";

const sizes = { default: "h-9 text-[14px]", medium: "h-[34px] text-[13px]", small: "h-8 text-[13px]", tiny: "h-[30px] text-[12px]" };

type SelectProps = {
  size?: keyof typeof sizes;
  /** Stands before the chosen option. */
  icon?: ReactNode;
} & Omit<ComponentProps<"select">, "size">;

/** The browser's own list of options. Without a label next to it, it needs an aria-label. */
export function Select({ size = "default", icon, className, children, ...select }: SelectProps) {
  return (
    <div className={`control relative flex items-center ${sizes[size]} ${className ?? "w-full"}`} data-invalid={select["aria-invalid"]}>
      {icon && <span className="pointer-events-none absolute left-2.5">{icon}</span>}
      <select
        {...select}
        className={`h-full w-full appearance-none rounded-md bg-transparent pr-8 ${icon ? "pl-8" : "pl-3"} text-ellipsis outline-none disabled:opacity-50 ${select.value === "" && size === "default" ? "text-muted-foreground" : ""}`}
      >
        {children}
      </select>
      <Icon icon={ArrowDown01Icon} size={14} className="pointer-events-none absolute right-3 text-muted-foreground" />
    </div>
  );
}
