import type { IconSvgElement } from "@hugeicons/react";
import { HugeiconsIcon } from "@hugeicons/react";

export type { IconSvgElement };

/** strokeWidth is in screen pixels, as in the design. Icons are decoration: the control next to them has the name. */
export function Icon(props: { icon: IconSvgElement; size?: number; strokeWidth?: number; className?: string }) {
  const { icon, size = 16, strokeWidth = 1.5, className } = props;
  return (
    <HugeiconsIcon
      icon={icon}
      size={size}
      strokeWidth={(strokeWidth * 24) / size}
      className={`shrink-0 ${className ?? ""}`}
      aria-hidden
    />
  );
}
