import type { ReactNode } from "react";
import type { User } from "../api/client";
import { Brand } from "../components/brand";
import { Alert } from "../components/feedback";
import { useSignOut } from "../components/sign-out";
import { Stepper } from "../components/stepper";

const steps = ["Workspace", "Invite team", "Get started"];

/** The page around the three steps from an empty account to a workspace. */
export function OnboardingLayout(props: { user: User; step: 1 | 2 | 3; title: string; children: ReactNode }) {
  const signOut = useSignOut(props.user);
  return (
    <div className="bg-onboarding flex min-h-dvh flex-col items-center gap-7 pt-10 sm:pb-10">
      <title>{`${props.title} · Pacetion`}</title>
      <header className="flex w-full items-center gap-4 px-4 sm:px-12">
        <Brand />
        <div className="ml-auto flex min-w-0 items-center gap-2 text-[13px]">
          <span className="truncate text-muted-foreground">{props.user.email}</span>
          <button type="button" disabled={signOut.isPending} onClick={signOut.start} className="shrink-0 rounded-sm font-medium">
            Log out
          </button>
        </div>
      </header>
      <div className="pt-4">
        <Stepper label="Setting up your workspace" steps={steps} current={props.step} />
      </div>
      <main className="w-full overflow-hidden rounded-[16px] border border-border bg-card shadow-card sm:w-[520px]">
        {signOut.error && (
          <div className="px-4 pt-6 sm:px-8">
            <Alert title="Couldn't log out">{signOut.error.message}</Alert>
          </div>
        )}
        {props.children}
      </main>
      {signOut.question}
    </div>
  );
}

export function OnboardingBody({ children }: { children: ReactNode }) {
  return <div className="flex flex-col gap-5 px-4 py-6 sm:p-8">{children}</div>;
}

export function OnboardingHeading({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5">
      <h1 className="text-[24px] font-semibold tracking-[-0.5px] break-words">{title}</h1>
      <p className="text-[14px] leading-[21px] text-muted-foreground">{children}</p>
    </div>
  );
}

export function OnboardingFooter({ children }: { children: ReactNode }) {
  return <div className="flex items-center gap-2 border-t border-border bg-sidebar p-4 sm:px-8">{children}</div>;
}
