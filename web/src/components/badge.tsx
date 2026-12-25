import type { ReactNode } from "react";

const tones = {
  neutral: "bg-muted text-foreground",
  warning: "bg-warning-muted text-warning",
  info: "bg-info-muted text-info",
  success: "bg-success-muted text-success",
  destructive: "bg-destructive-muted text-destructive",
};

export function Badge({ tone = "neutral", dot = false, children }: { tone?: keyof typeof tones; dot?: boolean; children: ReactNode }) {
  return (
    <span className={`inline-flex shrink-0 items-center gap-1.5 rounded-full px-2 py-0.5 text-[12px] font-medium ${tones[tone]}`}>
      {dot && <span className="size-1.5 rounded-full bg-current" />}
      {children}
    </span>
  );
}
