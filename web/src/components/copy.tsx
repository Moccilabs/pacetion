import { Copy01Icon, Tick02Icon } from "@hugeicons/core-free-icons";
import { type ComponentProps, useEffect, useState } from "react";
import { Button } from "./button";
import { TextField } from "./field";
import { Icon, type IconSvgElement } from "./icon";

/** Browsers offer the clipboard only on https and localhost, so plain http uses the old way. */
export async function copyText(text: string) {
  if (navigator.clipboard) return navigator.clipboard.writeText(text);
  const focused = document.activeElement;
  const area = document.createElement("textarea");
  area.value = text;
  area.style.position = "fixed";
  // Nothing outside an open dialog can be selected.
  (document.querySelector("dialog[open]") ?? document.body).append(area);
  area.select();
  const copied = document.execCommand("copy");
  area.remove();
  if (focused instanceof HTMLElement) focused.focus();
  if (!copied) throw new Error("the browser refused to copy");
}

/** Copies when it is asked to, and says for a moment how that went. */
export function useCopy() {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");
  useEffect(() => {
    if (state === "idle") return;
    const timer = setTimeout(() => setState("idle"), 2_000);
    return () => clearTimeout(timer);
  }, [state]);
  return { state, copy: (text: string) => void copyText(text).then(() => setState("copied"), () => setState("failed")) };
}

type CopyButtonProps = {
  text: string;
  /** Completes "Copy link for …" when a page has more than one. */
  subject?: string;
  plain?: boolean;
} & Pick<ComponentProps<typeof Button>, "size">;

export function CopyLinkButton({ text, subject, plain = false, size }: CopyButtonProps) {
  const { state, copy } = useCopy();
  const label = { idle: "Copy link", copied: "Copied", failed: "Couldn't copy" }[state];
  return (
    <Button
      variant="outline"
      {...(size && { size })}
      {...(!plain && { icon: state === "copied" ? Tick02Icon : Copy01Icon })}
      aria-label={subject && `${label} for ${subject}`}
      onClick={() => copy(text)}
    >
      <span aria-live="polite">{label}</span>
    </Button>
  );
}

/** The same as an icon, for a bar with little room. */
export function CopyLinkIcon({ text, icon }: { text: string; icon: IconSvgElement }) {
  const { state, copy } = useCopy();
  return (
    <>
      <button
        type="button"
        aria-label="Copy link"
        title="Copy link"
        onClick={() => copy(text)}
        className="flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
      >
        <Icon icon={state === "copied" ? Tick02Icon : icon} />
      </button>
      <span aria-live="polite" className="sr-only">
        {{ idle: "", copied: "Link copied", failed: "Couldn't copy the link" }[state]}
      </span>
    </>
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

/** Something that people take to another program, with its name above it. */
export function CopyField({ label, value }: { label: string; value: string }) {
  const { state, copy } = useCopy();
  const text = { idle: "Copy", copied: "Copied", failed: "Couldn't copy" }[state];
  return (
    <div className="flex items-end gap-2">
      <TextField readOnly label={label} value={value} onClick={(event) => event.currentTarget.select()} />
      <Button variant="outline" aria-label={`${text} ${label}`} className="text-[13px]" onClick={() => copy(value)}>
        <span aria-live="polite">{text}</span>
      </Button>
    </div>
  );
}
