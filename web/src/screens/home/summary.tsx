import { CheckListIcon, ReloadIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import type { User, Workspace } from "../../api/client";
import { homeQuery, type LatestFilter, projectsQuery } from "../../api/queries";
import { Button, buttonClass } from "../../components/button";
import { Alert, EmptyState } from "../../components/feedback";
import { can } from "../../roles";
import { InviteModal } from "../members/invite-modal";
import { useAccessCheck } from "../members/table-parts";
import { NewProjectModal } from "../projects/new-project-modal";
import { today } from "../work-items/view";
import { RecentActivity } from "./activity";
import { Numbers } from "./numbers";
import { type HomeSearch, PeriodSelect, usualPeriod } from "./period";
import { Profile } from "./profile";
import { Team } from "./team";
import { Workload } from "./workload";

type SummaryProps = {
  user: User;
  workspace: Workspace;
  search: HomeSearch;
  onChange: (search: HomeSearch) => void;
  /** Stands above the numbers, next to the profile. */
  heading?: ReactNode;
};

/** What the user has to do, how the team is doing, and what happened last. */
export function Summary({ user, workspace, search, onChange, heading }: SummaryProps) {
  const { slug } = workspace;
  const within = search.within ?? usualPeriod;
  const query = useQuery({ ...homeQuery(slug, within), placeholderData: keepPreviousData });
  const home = query.data;
  useAccessCheck(query.error);
  const [show, setShow] = useState<LatestFilter>("all");
  const isNew = home?.empty;
  // The sidebar shows them too, so this loads nothing more.
  const projects = useInfiniteQuery(projectsQuery(slug)).data?.pages[0]?.total;
  // Without projects there is no team, and nothing can have happened.
  const isAlone = isNew && !projects;
  return (
    <div className="flex flex-1 flex-col xl:flex-row">
      <div className="flex min-w-0 flex-1 flex-col">
        {!isNew && heading}
        <div className="@container flex flex-1 flex-col gap-6 p-4 md:p-6">
          {!home && query.error ? (
            <Alert
              title="Couldn't load your numbers"
              action={
                <Button variant="outline" size="small" icon={ReloadIcon} loading={query.isFetching} onClick={() => void query.refetch()}>
                  Try again
                </Button>
              }
            >
              {query.error.message}
            </Alert>
          ) : isNew ? (
            <div className={`flex items-center justify-center ${isAlone ? "flex-1" : ""}`}>
              <FirstSteps user={user} workspace={workspace} />
            </div>
          ) : (
            <>
              <section aria-labelledby="overview" className="flex flex-col gap-3.5">
                <div className="flex items-center gap-3">
                  <h2 id="overview" className="flex-1 text-[16px] font-semibold">
                    Overview
                  </h2>
                  <PeriodSelect value={within} onChange={(period) => onChange({ ...search, within: period })} />
                </div>
                <Numbers slug={slug} within={within} home={home} />
              </section>
              <Workload slug={slug} workload={home?.workload} today={today(user.timezone)} />
            </>
          )}
          {!isAlone && (
            <>
              <Team slug={slug} within={within} chosen={search.team} onChoose={(team) => onChange({ ...(search.within && { within: search.within }), ...(team && { team }) })} />
              <RecentActivity slug={slug} userId={user.id} show={show} onShow={setShow} />
            </>
          )}
        </div>
      </div>
      {!isAlone && <Profile slug={slug} user={user} home={home} />}
    </div>
  );
}

/** For somebody who has nothing here yet: what they can do about it. */
function FirstSteps({ user, workspace }: { user: User; workspace: Workspace }) {
  const query = useInfiniteQuery(projectsQuery(workspace.slug));
  useAccessCheck(query.error);
  const projects = query.data?.pages[0]?.total;
  const [open, setOpen] = useState<"project" | "invite">();
  const mayCreate = can(workspace, "project.create");
  const mayInvite = can(workspace, "member.manage");
  const without = mayCreate ? "Create your first project so everyone starts in the same place." : "Projects show up here once someone shares one with you.";
  const next = projects === 0 ? without : "Your workspace is ready. What you create, get or follow in any project shows up here.";
  return (
    <EmptyState icon={CheckListIcon} title={`Welcome to ${workspace.name}`} description={projects === undefined ? "Your workspace is ready." : next}>
      {projects === undefined && query.error && (
        <>
          <Alert title="Couldn't load the projects">{query.error.message}</Alert>
          <Button variant="outline" size="small" loading={query.isFetching} onClick={() => void query.refetch()}>
            Try again
          </Button>
        </>
      )}
      <div className="flex flex-wrap justify-center gap-2">
        {projects === 0 && mayCreate && (
          <Button size="small" onClick={() => setOpen("project")}>
            Create your first project
          </Button>
        )}
        {projects !== undefined && projects > 0 && (
          <Link to="/$slug/projects" params={{ slug: workspace.slug }} className={buttonClass({ size: "small" })}>
            Go to projects
          </Link>
        )}
        {mayInvite && (
          <Button size="small" variant="outline" onClick={() => setOpen("invite")}>
            Invite members
          </Button>
        )}
      </div>
      {open === "project" && <NewProjectModal user={user} workspace={workspace} onClose={() => setOpen(undefined)} />}
      {open === "invite" && <InviteModal workspace={workspace} onClose={() => setOpen(undefined)} onSent={() => setOpen(undefined)} />}
    </EmptyState>
  );
}
