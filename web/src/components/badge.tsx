import type { ReactNode } from "react";

const tones = {
  neutral: "bg-muted text-foreground",
  warning: "bg-warning-muted text-warning",
};

export function Badge({ tone = "neutral", children }: { tone?: keyof typeof tones; children: ReactNode }) {
  return <span className={`shrink-0 rounded-full px-2 py-0.5 text-[12px] font-medium ${tones[tone]}`}>{children}</span>;
}
