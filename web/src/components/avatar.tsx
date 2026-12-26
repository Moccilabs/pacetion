import { useState } from "react";
import { usePicture } from "./pictures";

const tones = [
  "bg-violet-muted text-violet",
  "bg-success-muted text-success",
  "bg-info-muted text-info",
  "bg-warning-muted text-warning",
  "bg-destructive-muted text-destructive",
];

const sizes = { 20: "size-5 text-[8px]", 22: "size-[22px] text-[9px]", 24: "size-6 text-[9px]", 26: "size-[26px] text-[10px]", 28: "size-7 text-[10px]", 30: "size-[30px] text-[11px]", 32: "size-8 text-[11px]", 34: "size-[34px] text-[12px]", 40: "size-10 text-[14px]", 64: "size-16 text-[22px]" };

/** Decoration next to a name: the picture of a person, or the first letters of the name. The color belongs to the ID, so it stays when the name changes. */
export function Avatar({ id, name, size = 34 }: { id: string; name: string; size?: keyof typeof sizes }) {
  const tone = Array.from(id).reduce((sum, char) => sum + char.charCodeAt(0), 0) % tones.length;
  const picture = usePicture(id);
  if (picture) return <Picture key={picture} url={picture} className={sizes[size]} fallback={initials(name)} />;
  return (
    <span aria-hidden className={`flex shrink-0 items-center justify-center rounded-full font-semibold ${sizes[size]} ${tones[tone]}`}>
      {initials(name)}
    </span>
  );
}

/** A round picture. The letters stand in for it if it cannot be loaded. */
export function Picture({ url, className, fallback }: { url: string; className: string; fallback: string }) {
  const [broken, setBroken] = useState(false);
  return (
    <span aria-hidden className={`flex shrink-0 items-center justify-center overflow-hidden rounded-full bg-muted font-semibold text-muted-foreground ${className}`}>
      {broken ? fallback : <img src={url} alt="" onError={() => setBroken(true)} className="size-full object-cover" />}
    </span>
  );
}

export function initials(name: string) {
  const words = name.trim().split(/\s+/);
  const letters = words.length > 1 ? [words[0], words.at(-1)] : [words[0]];
  return letters.map((word) => Array.from(word ?? "")[0]?.toUpperCase()).join("");
}
