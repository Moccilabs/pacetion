import { CubeIcon } from "@hugeicons/core-free-icons";
import { Icon } from "../../components/icon";

const tones = ["bg-tile-sky", "bg-tile-indigo", "bg-tile-green", "bg-tile-violet", "bg-tile-orange", "bg-tile-pink"];

/** Decoration next to the name. The color belongs to the ID, so it stays when the name changes. */
export function ProjectTile({ id }: { id: string }) {
  const tone = Array.from(id).reduce((sum, char) => sum + char.charCodeAt(0), 0) % tones.length;
  return (
    <span className={`flex size-8 shrink-0 items-center justify-center rounded-md text-on-brand ${tones[tone]}`}>
      <Icon icon={CubeIcon} />
    </span>
  );
}
