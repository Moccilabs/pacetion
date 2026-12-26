import { Activity01Icon, Briefcase01Icon, DashboardSquare01Icon, Notification01Icon, PencilEdit02Icon } from "@hugeicons/core-free-icons";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import type { User, Workspace } from "../../api/client";
import { type LatestFilter, yourWorkGroupsQuery } from "../../api/queries";
import { AppShell } from "../../components/app-shell";
import type { IconSvgElement } from "../../components/icon";
import { Tabs } from "../../components/tabs";
import { Entries, ShowSwitch } from "../home/activity";
import { PageHeading } from "../home/home";
import { Summary } from "../home/summary";
import { InviteButton } from "../members/invite-button";
import { useIsWide } from "../work-items/group";
import { WorkList } from "./list";
import { filtersOf, type ListSearch, type ListTab, parseWorkSearch, type Tab, tabs, type WorkSearch } from "./view";

const icons: Record<Tab, IconSvgElement> = { summary: DashboardSquare01Icon, assigned: Briefcase01Icon, created: PencilEdit02Icon, subscribed: Notification01Icon, activity: Activity01Icon };

/** The work items that the user has something to do with, in all projects. What it shows stands in the URL. */
export function YourWorkScreen({ user, workspace, search }: { user: User; workspace: Workspace; search: WorkSearch }) {
  const { slug } = workspace;
  const tab: Tab = search.tab ?? "assigned";
  const navigate = useNavigate();
  const show = (next: Record<string, unknown>) => void navigate({ to: "/$slug/your-work", params: { slug }, search: parseWorkSearch(next), replace: true });
  const counts: Partial<Record<Tab, number | undefined>> = { assigned: useOpen(slug, "assigned"), created: useOpen(slug, "created"), subscribed: useOpen(slug, "subscribed") };
  return (
    <AppShell user={user} workspace={workspace} title="Your work" section="your-work" actions={<InviteButton workspace={workspace} />}>
      <title>{`${tabs[tab]} · Your work · ${workspace.name} · Pacetion`}</title>
      <PageHeading>Your work</PageHeading>
      <Tabs
        label="Your work"
        tall
        flush
        tabs={Object.entries(tabs).map(([id, label]) => ({ id: id as Tab, label, icon: icons[id as Tab], phoneCount: counts[id as Tab] }))}
        active={tab}
        onChange={(next) => show({ tab: next })}
      >
        {search.tab === "summary" ? (
          <Summary user={user} workspace={workspace} search={search} onChange={(next) => show({ tab, ...next })} />
        ) : search.tab === "activity" ? (
          <Latest slug={slug} userId={user.id} show={search.show ?? "all"} onShow={(filter) => show({ tab, show: filter })} />
        ) : (
          <WorkList key={tab} user={user} workspace={workspace} list={tab as ListTab} search={search as ListSearch} onChange={(next) => show({ tab, ...next })} />
        )}
      </Tabs>
    </AppShell>
  );
}

/** How many work items a tab starts with. Only a phone shows it, so nobody else asks for it. */
const useOpen = (slug: string, list: ListTab) => useQuery({ ...yourWorkGroupsQuery(slug, filtersOf(list, {})), enabled: !useIsWide() }).data?.total;

function Latest({ slug, userId, show, onShow }: { slug: string; userId: string; show: LatestFilter; onShow: (show: LatestFilter) => void }) {
  return (
    <div className="@container flex w-full max-w-[868px] flex-col gap-1.5 p-4 md:p-6">
      <div className="flex">
        <ShowSwitch show={show} onShow={onShow} />
      </div>
      <Entries slug={slug} userId={userId} show={show} limit={30} complete />
    </div>
  );
}
