import { HexagonIcon } from "@hugeicons/core-free-icons";
import { Icon } from "./icon";

export function BrandMark({ size, radius = 8 }: { size: number; radius?: number }) {
  return (
    <span className="bg-brand flex shrink-0 items-center justify-center text-on-brand" style={{ width: size, height: size, borderRadius: radius }}>
      <Icon icon={HexagonIcon} size={size / 2} />
    </span>
  );
}

/** compact is the smaller version on error pages. */
export function Brand({ compact = false }: { compact?: boolean }) {
  return (
    <span className={`flex items-center gap-2.5 font-semibold ${compact ? "text-[16px]" : "text-[17px]"}`}>
      <BrandMark size={compact ? 30 : 32} />
      Pacetion
    </span>
  );
}
