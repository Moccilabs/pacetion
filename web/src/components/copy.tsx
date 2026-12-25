import { Copy01Icon, Tick02Icon } from "@hugeicons/core-free-icons";
import { type ComponentProps, useEffect, useState } from "react";
import { Button } from "./button";

/** Browsers offer the clipboard only on https and localhost, so plain http uses the old way. */
async function copyText(text: string) {
  if (navigator.clipboard) return navigator.clipboard.writeText(text);
  const area = document.createElement("textarea");
  area.value = text;
  area.style.position = "fixed";
  // Nothing outside an open dialog can be selected.
  (document.querySelector("dialog[open]") ?? document.body).append(area);
  area.select();
  const copied = document.execCommand("copy");
  area.remove();
  if (!copied) throw new Error("the browser refused to copy");
}

type CopyButtonProps = {
  text: string;
  /** Completes "Copy link for …" when a page has more than one. */
  subject?: string;
  plain?: boolean;
} & Pick<ComponentProps<typeof Button>, "size">;

export function CopyLinkButton({ text, subject, plain = false, size }: CopyButtonProps) {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");
  useEffect(() => {
    if (state === "idle") return;
    const timer = setTimeout(() => setState("idle"), 2_000);
    return () => clearTimeout(timer);
  }, [state]);
  const label = { idle: "Copy link", copied: "Copied", failed: "Couldn't copy" }[state];
  return (
    <Button
      variant="outline"
      {...(size && { size })}
      {...(!plain && { icon: state === "copied" ? Tick02Icon : Copy01Icon })}
      aria-label={subject && `${label} for ${subject}`}
      onClick={() => copyText(text).then(() => setState("copied"), () => setState("failed"))}
    >
      <span aria-live="polite">{label}</span>
    </Button>
  );
}

/** A link that people pass on. It can also be selected and copied by hand. */
export function LinkField({ label, url, subject }: { label: string; url: string; subject?: string }) {
  return (
    <div className="flex w-full items-center gap-2">
      <div className="control flex h-9 min-w-0 flex-1 items-center overflow-hidden">
        <input
          readOnly
          aria-label={label}
          value={url}
          onClick={(event) => event.currentTarget.select()}
          className="h-full min-w-0 flex-1 bg-transparent px-3 font-mono text-[13px] text-ellipsis outline-none"
        />
      </div>
      <CopyLinkButton text={url} {...(subject && { subject })} />
    </div>
  );
}
