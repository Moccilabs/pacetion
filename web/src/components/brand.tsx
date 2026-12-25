import { HexagonIcon } from "@hugeicons/core-free-icons";
import { useState } from "react";
import type { Workspace } from "../api/client";
import { logoUrl } from "../api/files";
import { Icon } from "./icon";

export function BrandMark({ size, radius = 8 }: { size: number; radius?: number }) {
  return (
    <span className="bg-brand flex shrink-0 items-center justify-center text-on-brand" style={{ width: size, height: size, borderRadius: radius }}>
      <Icon icon={HexagonIcon} size={size / 2} />
    </span>
  );
}

/** The logo of a workspace, and ours for those without one. */
export function WorkspaceLogo({ workspace: { slug, logo_id: logo }, size, radius = 8 }: { workspace: Workspace; size: number; radius?: number }) {
  const [broken, setBroken] = useState<string>();
  if (!logo || logo === broken) return <BrandMark size={size} radius={radius} />;
  return <img src={logoUrl(slug, logo)} alt="" width={size} height={size} onError={() => setBroken(logo)} style={{ borderRadius: radius }} className="shrink-0 bg-muted object-cover" />;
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
