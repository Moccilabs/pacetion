import { SentIcon } from "@hugeicons/core-free-icons";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import type { Invite, User, Workspace } from "../api/client";
import { useSendsEmail } from "../api/queries";
import { Button, buttonClass } from "../components/button";
import { InviteLinks, InviteRows, passLinksOn, useInviteForm, useInviteLabel } from "../invite-form";
import { JoinLink } from "../join-link";
import { OnboardingBody, OnboardingFooter, OnboardingHeading, OnboardingLayout } from "./onboarding-layout";

type ScreenProps = { user: User; workspace: Workspace };

/** Step 2. There is no way back, because the workspace already exists. */
export function InviteTeamScreen({ user, workspace }: ScreenProps) {
  const navigate = useNavigate();
  const sendsEmail = useSendsEmail();
  const [created, setCreated] = useState<Invite[]>([]);
  const next = { to: "/$slug/onboarding/start", params: { slug: workspace.slug } } as const;
  const form = useInviteForm(workspace, (invites) => {
    if (sendsEmail) void navigate(next);
    else setCreated(invites);
  });
  const label = useInviteLabel(form);

  if (created.length > 0) {
    return (
      <OnboardingLayout user={user} step={2} title="Share the invite links">
        <OnboardingBody>
          <OnboardingHeading title="Share the invite links">{passLinksOn}</OnboardingHeading>
          <InviteLinks invites={created} />
        </OnboardingBody>
        <OnboardingFooter>
          <Link {...next} className={`ml-auto ${buttonClass({})}`}>
            Continue
          </Link>
        </OnboardingFooter>
      </OnboardingLayout>
    );
  }
  return (
    <OnboardingLayout user={user} step={2} title="Invite your team">
      <form noValidate onSubmit={form.submit}>
        <OnboardingBody>
          <OnboardingHeading title="Invite your team">
            Pacetion works best with your teammates. You can always invite more people later.
          </OnboardingHeading>
          <fieldset className="min-w-0">
            <legend className="mb-2.5 text-[13px] font-medium">Email addresses</legend>
            <InviteRows form={form} />
          </fieldset>
          <JoinLink workspace={workspace} />
        </OnboardingBody>
        <OnboardingFooter>
          <Link {...next} className={`ml-auto ${buttonClass({ variant: "outline" })}`}>
            Skip for now
          </Link>
          <Button type="submit" {...(sendsEmail && { icon: SentIcon })} disabled={form.filled === 0} loading={form.isPending}>
            {label}
          </Button>
        </OnboardingFooter>
      </form>
    </OnboardingLayout>
  );
}
