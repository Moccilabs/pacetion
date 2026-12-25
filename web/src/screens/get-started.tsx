import { ArrowRight01Icon, AtIcon, CubeIcon } from "@hugeicons/core-free-icons";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import type { User, Workspace } from "../api/client";
import { buttonClass } from "../components/button";
import { Icon, type IconSvgElement } from "../components/icon";
import { OnboardingBody, OnboardingFooter, OnboardingHeading, OnboardingLayout } from "./onboarding-layout";
import { NewProjectModal } from "./projects/new-project-modal";

const choice = "flex h-[65px] w-full items-center gap-3 rounded-lg border border-border px-3.5 text-left transition-colors duration-150 hover:bg-accent";

/** Step 3. Importing a file joins the list once it exists. */
export function GetStartedScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const params = { slug: workspace.slug };
  const [creating, setCreating] = useState(false);
  return (
    <OnboardingLayout user={user} step={3} title={`${workspace.name} is ready`}>
      <OnboardingBody>
        <OnboardingHeading title={`${workspace.name} is ready`}>Your workspace is set up. Pick what to do first.</OnboardingHeading>
        <button type="button" onClick={() => setCreating(true)} className={choice}>
          <Choice icon={CubeIcon} title="Create your first project" description="Projects hold work items." />
        </button>
        <Link to="/$slug/onboarding/invite" params={params} className={choice}>
          <Choice icon={AtIcon} title="Invite more people" description="Add teammates by email or with a link." />
        </Link>
      </OnboardingBody>
      <OnboardingFooter>
        <span className="text-[13px] text-muted-foreground">Step 3 of 3</span>
        <Link to="/$slug" params={params} className={`ml-auto min-w-0 ${buttonClass({})}`}>
          <span className="truncate">Go to {workspace.name}</span>
        </Link>
      </OnboardingFooter>
      {creating && <NewProjectModal user={user} workspace={workspace} onClose={() => setCreating(false)} />}
    </OnboardingLayout>
  );
}

function Choice({ icon, title, description }: { icon: IconSvgElement; title: string; description: string }) {
  return (
    <>
      <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted">
        <Icon icon={icon} size={18} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="text-[14px] font-medium">{title}</span>
        <span className="text-[13px] text-muted-foreground">{description}</span>
      </span>
      <Icon icon={ArrowRight01Icon} className="text-muted-foreground" />
    </>
  );
}
