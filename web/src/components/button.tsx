import type { ComponentProps, ReactNode } from "react";
import { Icon, type IconSvgElement } from "./icon";

type Look = {
  variant?: "default" | "outline";
  size?: "default" | "large";
  icon?: IconSvgElement;
  children: ReactNode;
};

const base =
  "inline-flex shrink-0 items-center justify-center gap-2 rounded-md px-3 text-[14px] font-medium whitespace-nowrap transition-colors duration-150";
const variants = {
  default: "bg-primary text-primary-foreground enabled:hover:[background-image:linear-gradient(var(--hover-overlay),var(--hover-overlay))]",
  outline: "border border-border bg-background text-foreground shadow-control enabled:hover:bg-accent",
};
const sizes = { default: "h-9", large: "h-10" };

/** Classes for elements that look like a button but are links. */
export function buttonClass({ variant = "default", size = "default" }: Pick<Look, "variant" | "size">) {
  return `${base} ${variants[variant].replaceAll("enabled:", "")} ${sizes[size]}`;
}

export function Button(props: Look & { loading?: boolean } & Omit<ComponentProps<"button">, "children">) {
  const { variant = "default", size = "default", icon, loading = false, className, children, ...rest } = props;
  return (
    <button
      type="button"
      {...rest}
      disabled={rest.disabled || loading}
      aria-busy={loading || undefined}
      className={`${base} ${variants[variant]} ${sizes[size]} ${loading ? "opacity-80" : "disabled:opacity-50"} ${className ?? ""}`}
    >
      {loading ? <Spinner /> : icon && <Icon icon={icon} />}
      {loading ? "Please wait" : children}
    </button>
  );
}

export function Spinner({ size = 16 }: { size?: number }) {
  return (
    <svg viewBox="0 0 24 24" width={size} height={size} fill="none" stroke="currentColor" strokeWidth={3} strokeLinecap="round" className="animate-spin" aria-hidden>
      <path d="M12 3a9 9 0 1 0 9 9" />
    </svg>
  );
}
