import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type { User, Workspace } from "../../api/client";
import { AppShell } from "../../components/app-shell";
import { Icon, type IconSvgElement } from "../../components/icon";
import { Stepper } from "../../components/stepper";
import { InviteButton } from "../members/invite-button";

const steps = ["File", "Map columns", "Preview", "Import"];

type WizardProps = {
  user: User;
  workspace: Workspace;
  /** The name of the project that gets the work items, once it is known. */
  project?: string | undefined;
  /** From 1. */
  step: number;
  /** Next to the content on wide screens, and below it on others. */
  aside?: ReactNode;
  footer: ReactNode;
  children: ReactNode;
};

/** The frame of the four steps. The way on stays in view at the bottom. */
export function Wizard({ user, workspace, project, step, aside, footer, children }: WizardProps) {
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title="CSV"
      section="settings"
      parent={
        <Link to="/$slug/settings/import-export" params={{ slug: workspace.slug }} className="rounded-sm hover:text-foreground">
          Import
        </Link>
      }
      actions={<InviteButton workspace={workspace} />}
    >
      <title>{`Import a spreadsheet · ${workspace.name} · Pacetion`}</title>
      <div className="flex flex-wrap items-center justify-between gap-4 border-b border-border px-4 pt-6 pb-5 lg:px-10">
        <div className="flex min-w-0 flex-col gap-1">
          <h1 className="text-[22px] font-semibold tracking-[-0.5px]">Import a spreadsheet</h1>
          <p className="text-[13px] break-words text-muted-foreground">Turn each row into a work item in {project ?? "a project"}.</p>
        </div>
        <Stepper compact label="Steps of the import" steps={steps} current={step} className="hidden sm:flex" />
      </div>
      <div className="flex flex-1 flex-col gap-5 px-4 py-6 lg:px-10 xl:flex-row xl:gap-7">
        <div className="flex min-w-0 flex-col gap-5 xl:flex-1">{children}</div>
        {aside && <div className="flex w-full shrink-0 flex-col gap-4 xl:w-[290px]">{aside}</div>}
      </div>
      <div className="sticky bottom-0 z-10 flex min-h-16 shrink-0 items-center gap-2.5 border-t border-border bg-sidebar px-4 py-3 lg:px-10">{footer}</div>
    </AppShell>
  );
}

/** Between the two ends of the footer. */
export const FooterNote = ({ children }: { children?: ReactNode }) => (
  <p aria-live="polite" className="ml-auto min-w-0 text-right text-[12px] text-muted-foreground">
    {children}
  </p>
);

/** A frame for one part of a step. */
export const panel = "overflow-hidden rounded-lg border border-border bg-background";

export type Fact = { name: string; value: number; icon?: IconSvgElement };

/** Numbers about the import, in the card at the side. */
export function Facts({ title, facts }: { title: string; facts: Fact[] }) {
  return (
    <section aria-label={title} className={`${panel} p-4`}>
      <h2 className="text-[14px] font-semibold">{title}</h2>
      <dl>
        {facts.map(({ name, value, icon }) => (
          <div key={name} className={`flex items-center gap-2 text-[13px] ${icon ? "mt-5" : "mt-2.5"}`}>
            {icon && <Icon icon={icon} size={14} className="text-muted-foreground" />}
            <dt className="flex-1">{name}</dt>
            <dd className="font-semibold">{value.toLocaleString("en")}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

/** Something that somebody should know or decide before the import goes on. */
export function Warning({ title, icon, children }: { title: string; icon?: IconSvgElement; children: ReactNode }) {
  return (
    <section aria-label={title} className="flex flex-col gap-2 rounded-lg border border-warning-border bg-warning-muted p-4 text-[12px] leading-[17px]">
      <h2 className={`flex items-center gap-2 text-[13px] font-semibold ${icon ? "" : "text-warning"}`}>
        {icon && <Icon icon={icon} className="text-warning" />}
        {title}
      </h2>
      {children}
    </section>
  );
}
