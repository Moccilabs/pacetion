const tones = [
  "bg-violet-muted text-violet",
  "bg-success-muted text-success",
  "bg-info-muted text-info",
  "bg-warning-muted text-warning",
  "bg-destructive-muted text-destructive",
];

const sizes = { 22: "size-[22px] text-[9px]", 24: "size-6 text-[9px]", 28: "size-7 text-[10px]", 30: "size-[30px] text-[11px]", 32: "size-8 text-[11px]", 34: "size-[34px] text-[12px]", 40: "size-10 text-[14px]" };

/** Decoration next to a name. The color belongs to the ID, so it stays when the name changes. */
export function Avatar({ id, name, size = 34 }: { id: string; name: string; size?: keyof typeof sizes }) {
  const tone = Array.from(id).reduce((sum, char) => sum + char.charCodeAt(0), 0) % tones.length;
  return (
    <span aria-hidden className={`flex shrink-0 items-center justify-center rounded-full font-semibold ${sizes[size]} ${tones[tone]}`}>
      {initials(name)}
    </span>
  );
}

export function initials(name: string) {
  const words = name.trim().split(/\s+/);
  const letters = words.length > 1 ? [words[0], words.at(-1)] : [words[0]];
  return letters.map((word) => Array.from(word ?? "")[0]?.toUpperCase()).join("");
}
