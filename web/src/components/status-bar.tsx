import { Archive01Icon, WifiOff02Icon } from "@hugeicons/core-free-icons";
import type { ReactNode } from "react";
import type { Snapshot } from "../collab/shared-text";
import { Button } from "./button";
import { Icon, type IconSvgElement } from "./icon";

type BarProps = {
  icon?: IconSvgElement;
  action?: { label: string; run: () => void } | undefined;
  children: ReactNode;
};

/** Says across the whole window why writing is different now. */
function Bar({ icon = WifiOff02Icon, action, children }: BarProps) {
  return (
    <div className="flex min-h-11 shrink-0 items-center gap-3 border-b border-border bg-warning-muted px-4 py-1.5 text-[13px]">
      <Icon icon={icon} size={18} className="text-warning" />
      <p className="flex-1 leading-[18px]">{children}</p>
      {action && (
        <Button variant="outline" size="tiny" className="px-3" onClick={action.run}>
          {action.label}
        </Button>
      )}
    </div>
  );
}

export const ArchivedBar = ({ action }: Pick<BarProps, "action">) => (
  <Bar icon={Archive01Icon} action={action}>
    This project is archived. You can read its pages, but not change them.
  </Bar>
);

type Props = {
  /** What has the text. */
  what: "page" | "description";
  snapshot: Snapshot;
  isArchived: boolean;
  onRetry: () => void;
  /** Asks whether the changes that the server refuses may go. */
  onDiscard: () => void;
};

/** What is in the way of writing, if anything. It is always there, so that a change is announced. */
export const StatusBar = (props: Props) => <output className="block shrink-0">{barFor(props)}</output>;

function barFor({ what, snapshot: { status, isLoaded, canWrite, isSaved, isKept }, isArchived, onRetry, onDiscard }: Props) {
  const retry = { label: "Try now", run: onRetry };
  const discard = isSaved ? undefined : { label: "Discard my changes", run: onDiscard };
  if (isArchived) return <ArchivedBar action={discard} />;
  switch (status) {
    case "offline":
      return (
        <Bar action={retry}>
          {!isLoaded || !canWrite
            ? `You are offline. You can still read this ${what}.`
            : isKept
              ? "You are offline. Keep writing: your changes are kept in this browser and sent when you are back."
              : "You are offline. This browser cannot keep your changes, so leave this tab open until you are back."}
        </Bar>
      );
    case "paused":
      return (
        <Bar action={retry}>
          {what === "page"
            ? "Editing is paused while Pacetion reconnects. You can still read this page."
            : "Editing the description is paused while Pacetion reconnects. You can still read it, and change everything else."}
        </Bar>
      );
    case "outdated":
      return <Bar action={{ label: "Reload", run: () => window.location.reload() }}>Pacetion was updated. Reload to keep editing this {what}.</Bar>;
    case "newer":
      return <Bar>A newer version of Pacetion wrote this {what}, so this one can only show it.</Bar>;
    case "unreadable":
      return <Bar>This {what} can’t be opened for editing without changing it, so it can only be read. Whoever runs the server finds the reason in the log of the collab service.</Bar>;
    case "missing":
      return <Bar>This installation has no collab service yet, so {what}s can only be read. Whoever runs the server can add it with the current compose.yaml.</Bar>;
    case "too_large":
      return <Bar action={{ label: "Discard my changes", run: onDiscard }}>This {what} is too large for your last change, so nothing more is saved. Copy what you need, then discard it.</Bar>;
    case "online":
      if (!canWrite && discard) return <Bar action={discard}>You can no longer change this {what}. Your last changes are not saved.</Bar>;
      return null;
    default:
      return null;
  }
}
