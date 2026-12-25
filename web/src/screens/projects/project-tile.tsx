import { CubeIcon } from "@hugeicons/core-free-icons";
import { Icon } from "../../components/icon";

const tones = ["bg-tile-sky", "bg-tile-indigo", "bg-tile-green", "bg-tile-violet", "bg-tile-orange", "bg-tile-pink"];

/** Decoration next to the name. The color belongs to the ID, so it stays when the name changes. */
export function ProjectTile({ id, large = false }: { id: string; large?: boolean }) {
  const tone = Array.from(id).reduce((sum, char) => sum + char.charCodeAt(0), 0) % tones.length;
  return (
    <span className={`flex shrink-0 items-center justify-center text-on-brand ${large ? "size-12 rounded-lg" : "size-8 rounded-md"} ${tones[tone]}`}>
      <Icon icon={CubeIcon} size={large ? 24 : 16} />
    </span>
  );
}
