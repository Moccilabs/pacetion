import { AlertCircleIcon } from "@hugeicons/core-free-icons";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { Workspace } from "../api/client";
import { buttonClass } from "../components/button";
import { Icon } from "../components/icon";
import { count } from "../time";
import { lastDay, licenseQuery } from "./queries";

/** Reminds the admins of the installation from 30 days before the end of the license. */
export function LicenseNotice({ workspace }: { workspace: Workspace }) {
  const { data: license } = useQuery({ ...licenseQuery, staleTime: 3_600_000 });
  if (!license?.ends_soon) return null;
  return (
    <aside aria-label="License" className="flex min-h-10 shrink-0 items-start gap-3 border-b border-border bg-warning-muted px-4 py-2.5 text-[13px] leading-[18px] md:items-center md:py-1">
      <Icon icon={AlertCircleIcon} className="mt-px text-warning md:mt-0" />
      <p className="min-w-0 flex-1">
        Your license ends on {lastDay(license.valid_until!)}, in {count(license.days_left, "day")}. After that, the settings of paid features are locked.
      </p>
      <Link to="/$slug/settings/$page" params={{ slug: workspace.slug, page: "license" }} className={buttonClass({ variant: "outline", size: "tiny" })}>
        Go to License
      </Link>
    </aside>
  );
}
