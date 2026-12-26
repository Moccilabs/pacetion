import { AlertCircleIcon, CheckmarkCircle02Icon } from "@hugeicons/core-free-icons";
import { createContext, type ReactNode, use, useEffect, useEffectEvent, useState } from "react";
import { Button } from "./button";
import { Icon } from "./icon";

type Toast = {
  title: string;
  description: string;
  failed?: boolean;
  action?: { label: string; run: () => void };
  /** Takes the place of the one before about the same thing, when many can follow each other quickly. */
  topic?: string;
};

const ShowToast = createContext<(toast: Toast) => void>(() => {});

/** Shows a short notice in the corner of the window. It stays there when another page opens. */
export const useToast = () => use(ShowToast);

/** Long enough to read the notice and reach its button. */
const visibleFor = 10_000;

let lastId = 0;

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<(Toast & { id: number })[]>([]);
  const [show] = useState(() => (toast: Toast) => setToasts((current) => [...current.filter(({ topic }) => !topic || topic !== toast.topic), { ...toast, id: ++lastId }]));
  return (
    <ShowToast value={show}>
      {children}
      {/* Always present, so that new notices are announced. Above the tab bar on a phone. */}
      <output className="pointer-events-none fixed inset-x-4 bottom-[100px] z-20 flex flex-col items-center gap-2 md:bottom-6 md:left-auto md:items-end">
        {toasts.map(({ id, ...toast }) => (
          <ToastCard key={id} {...toast} onClose={() => setToasts((current) => current.filter((other) => other.id !== id))} />
        ))}
      </output>
    </ShowToast>
  );
}

function ToastCard({ title, description, failed = false, action, onClose }: Toast & { onClose: () => void }) {
  // It does not leave while someone points at it or is about to press its button.
  const [pointed, setPointed] = useState(false);
  const [focused, setFocused] = useState(false);
  const held = pointed || focused;
  const close = useEffectEvent(onClose);
  useEffect(() => {
    if (held) return;
    const timer = setTimeout(close, visibleFor);
    return () => clearTimeout(timer);
  }, [held]);
  return (
    <div
      onPointerEnter={() => setPointed(true)}
      onPointerLeave={() => setPointed(false)}
      onFocus={() => setFocused(true)}
      onBlur={() => setFocused(false)}
      className="animate-toast pointer-events-auto flex w-full max-w-[380px] items-center gap-3 rounded-lg border border-border bg-card px-4 py-3.5 shadow-toast"
    >
      <Icon icon={failed ? AlertCircleIcon : CheckmarkCircle02Icon} size={18} className={failed ? "text-destructive" : "text-success"} />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <p className="text-[14px] font-semibold break-words">{title}</p>
        <p className="text-[13px] leading-normal text-muted-foreground">{description}</p>
      </div>
      {action && (
        <Button
          variant="outline"
          size="small"
          onClick={() => {
            onClose();
            action.run();
          }}
        >
          {action.label}
        </Button>
      )}
    </div>
  );
}
