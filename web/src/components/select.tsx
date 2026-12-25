import { ArrowDown01Icon } from "@hugeicons/core-free-icons";
import type { ComponentProps } from "react";
import { Icon } from "./icon";

const sizes = { default: "h-9 text-[14px]", medium: "h-[34px] text-[13px]", small: "h-8 text-[13px]" };

type SelectProps = { size?: keyof typeof sizes } & Omit<ComponentProps<"select">, "size">;

/** The browser's own list of options. Without a label next to it, it needs an aria-label. */
export function Select({ size = "default", className, children, ...select }: SelectProps) {
  return (
    <div className={`control relative flex items-center ${sizes[size]} ${className ?? "w-full"}`} data-invalid={select["aria-invalid"]}>
      <select
        {...select}
        className={`h-full w-full appearance-none rounded-md bg-transparent pr-8 pl-3 outline-none disabled:opacity-50 ${select.value === "" && size === "default" ? "text-muted-foreground" : ""}`}
      >
        {children}
      </select>
      <Icon icon={ArrowDown01Icon} size={14} className="pointer-events-none absolute right-3 text-muted-foreground" />
    </div>
  );
}
