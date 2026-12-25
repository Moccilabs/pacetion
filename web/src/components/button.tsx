import type { ComponentProps, ReactNode } from "react";
import { Icon, type IconSvgElement } from "./icon";

type Look = {
  variant?: keyof typeof variants;
  size?: keyof typeof sizes;
  icon?: IconSvgElement;
  children: ReactNode;
};

const base =
  "inline-flex shrink-0 items-center justify-center gap-2 rounded-md px-3 font-medium whitespace-nowrap transition-colors duration-150";
const variants = {
  default: "bg-primary text-primary-foreground enabled:hover:[background-image:linear-gradient(var(--hover-overlay),var(--hover-overlay))]",
  outline: "border border-border bg-background text-foreground shadow-control enabled:hover:bg-accent",
  destructive: "bg-destructive text-on-destructive enabled:hover:[background-image:linear-gradient(var(--hover-overlay),var(--hover-overlay))]",
  destructiveOutline: "border border-border bg-background text-destructive shadow-control enabled:hover:bg-destructive-muted",
  ghost: "text-foreground enabled:hover:bg-accent",
  destructiveGhost: "text-destructive enabled:hover:bg-destructive-muted",
};
const sizes = { tiny: "h-7 text-[13px]", small: "h-8 text-[13px]", default: "h-9 text-[14px]", large: "h-10 text-[14px]" };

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
