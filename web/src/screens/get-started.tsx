import { ArrowRight01Icon, AtIcon } from "@hugeicons/core-free-icons";
import { Link } from "@tanstack/react-router";
import type { User, Workspace } from "../api/client";
import { buttonClass } from "../components/button";
import { Icon } from "../components/icon";
import { OnboardingBody, OnboardingFooter, OnboardingHeading, OnboardingLayout } from "./onboarding-layout";

/** Step 3. Creating a project and importing a file join the list once they exist. */
export function GetStartedScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const params = { slug: workspace.slug };
  return (
    <OnboardingLayout user={user} step={3} title={`${workspace.name} is ready`}>
      <OnboardingBody>
        <OnboardingHeading title={`${workspace.name} is ready`}>Your workspace is set up. Pick what to do first.</OnboardingHeading>
        <Link
          to="/$slug/onboarding/invite"
          params={params}
          className="flex h-[65px] items-center gap-3 rounded-lg border border-border px-3.5 transition-colors duration-150 hover:bg-accent"
        >
          <span className="flex size-9 items-center justify-center rounded-md bg-muted">
            <Icon icon={AtIcon} size={18} />
          </span>
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="text-[14px] font-medium">Invite more people</span>
            <span className="text-[13px] text-muted-foreground">Add teammates by email or with a link.</span>
          </span>
          <Icon icon={ArrowRight01Icon} className="text-muted-foreground" />
        </Link>
      </OnboardingBody>
      <OnboardingFooter>
        <span className="text-[13px] text-muted-foreground">Step 3 of 3</span>
        <Link to="/$slug" params={params} className={`ml-auto min-w-0 ${buttonClass({})}`}>
          <span className="truncate">Go to {workspace.name}</span>
        </Link>
      </OnboardingFooter>
    </OnboardingLayout>
  );
}
