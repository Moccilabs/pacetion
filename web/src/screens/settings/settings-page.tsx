import { UserAdd01Icon } from "@hugeicons/core-free-icons";
import { useNavigate } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import type { User, Workspace } from "../../api/client";
import { AppShell } from "../../components/app-shell";
import { Button } from "../../components/button";
import { can } from "../../roles";
import { InviteModal } from "../members/invite-modal";

type PageProps = {
  user: User;
  workspace: Workspace;
  title: string;
  description: string;
  /** Next to the content on wide screens, and below it on others. */
  aside?: ReactNode;
  children: ReactNode;
};

/** The frame of the settings pages. The members page has its own, because of its tabs. */
export function SettingsPage({ user, workspace, title, description, aside, children }: PageProps) {
  const navigate = useNavigate();
  const [inviting, setInviting] = useState(false);
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title={title}
      section="settings"
      actions={
        can(workspace, "member.manage") && (
          <Button icon={UserAdd01Icon} onClick={() => setInviting(true)}>
            Invite
          </Button>
        )
      }
    >
      <title>{`${title} · ${workspace.name} · Pacetion`}</title>
      <div className="flex flex-col gap-1 border-b border-border px-4 pt-7 pb-5 lg:px-10">
        <h1 className="text-[24px] font-semibold tracking-[-0.5px]">{title}</h1>
        <p className="text-[14px] text-muted-foreground">{description}</p>
      </div>
      <div className="flex flex-col gap-6 px-4 pt-6 pb-10 lg:px-10 xl:flex-row xl:gap-10">
        <div className="flex min-w-0 flex-1 flex-col gap-6">{children}</div>
        <div className={`w-full shrink-0 xl:block xl:w-[272px] ${aside ? "" : "hidden"}`}>{aside}</div>
      </div>
      {inviting && (
        <InviteModal
          workspace={workspace}
          onClose={() => setInviting(false)}
          onSent={() => {
            setInviting(false);
            void navigate({ to: "/$slug/settings/members", params: { slug: workspace.slug }, search: { tab: "invites" } });
          }}
        />
      )}
    </AppShell>
  );
}

type CardProps = {
  id?: string;
  title: string;
  description?: string;
  tone?: "default" | "danger";
  /** A line between the heading and the content. */
  divided?: boolean;
  /** At the right end of the heading. */
  action?: ReactNode;
  children: ReactNode;
};

export function Card({ id, title, description, tone = "default", divided = false, action, children }: CardProps) {
  return (
    <section
      id={id}
      aria-label={title}
      className={`scroll-mt-6 overflow-hidden rounded-lg border bg-background ${tone === "danger" ? "border-danger-border" : "border-border"}`}
    >
      <div className={`flex flex-wrap items-center justify-between gap-3 ${divided ? "border-b border-border px-5 py-4" : "px-4 pt-5 pb-1 sm:px-6"}`}>
        <div className="flex min-w-0 flex-col gap-1">
          <h2 className={`font-semibold ${divided ? "text-[15px]" : "text-[16px]"} ${tone === "danger" ? "text-destructive" : ""}`}>{title}</h2>
          {description && <p className="text-[13px] text-muted-foreground">{description}</p>}
        </div>
        {action}
      </div>
      {children}
    </section>
  );
}

/** One setting with its control at the right. */
export function SettingRow({ title, description, children }: { title: string; description: string; children: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-3 border-b border-border py-4 sm:gap-x-6 last:border-b-0">
      <div className="flex min-w-0 flex-1 basis-20 flex-col gap-[3px]">
        <h3 className="text-[14px] font-medium">{title}</h3>
        <p className="text-[13px] break-words text-muted-foreground">{description}</p>
      </div>
      {children}
    </div>
  );
}

export function CardFooter({ children }: { children: ReactNode }) {
  return <div className="flex items-center justify-between gap-3 border-t border-border bg-sidebar px-4 py-3 text-[13px] sm:px-6">{children}</div>;
}
