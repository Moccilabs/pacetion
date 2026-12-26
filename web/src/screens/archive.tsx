import { Archive01Icon, Briefcase01Icon, CheckmarkCircle02Icon, File02Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useRef } from "react";
import type { ArchivedItem, User, Workspace } from "../api/client";
import { type ArchiveTab, archiveQuery } from "../api/queries";
import { AppShell } from "../components/app-shell";
import { Badge } from "../components/badge";
import { Button } from "../components/button";
import { Alert, EmptyState } from "../components/feedback";
import { Icon, type IconSvgElement } from "../components/icon";
import { Tabs } from "../components/tabs";
import { useToast } from "../components/toast";
import { daysLeft, monthAndDay } from "../time";
import { InviteButton } from "./members/invite-button";
import { LoadMore, useAccessCheck } from "./members/table-parts";
import { useRestorePage } from "./pages/changes";
import { untitled } from "./pages/tree";
import { useRestoreProject } from "./projects/archive";
import { ItemLink } from "./work-item/item-link";
import { useRestore } from "./work-items/changes";

type ArchiveProps = { user: User; workspace: Workspace; tab: ArchiveTab };

const tabs: { id: ArchiveTab; label: string; short?: string }[] = [
  { id: "all", label: "All" },
  { id: "projects", label: "Projects" },
  { id: "work-items", label: "Work items", short: "Items" },
  { id: "pages", label: "Pages" },
];

const kept = "Archived items are kept for 90 days, then deleted permanently.";

/** What was archived in the last 90 days, and the way back. */
export function ArchiveScreen({ user, workspace, tab }: ArchiveProps) {
  const { slug } = workspace;
  const navigate = useNavigate();
  const query = useInfiniteQuery(archiveQuery(slug, tab));
  useAccessCheck(query.error);
  const list = useRef<HTMLUListElement>(null);
  const first = query.data?.pages[0];
  const items = query.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <AppShell user={user} workspace={workspace} title="Archive" section="archive" actions={<InviteButton workspace={workspace} />}>
      <title>{`Archive · ${workspace.name} · Pacetion`}</title>
      <div className="hidden h-[60px] shrink-0 items-center gap-2.5 border-b border-border px-6 md:flex">
        <Icon icon={Archive01Icon} size={18} />
        <h1 className="text-[17px] font-semibold tracking-[-0.2px]">Archive</h1>
        {first && <Badge>{first.project_total + first.work_item_total + first.page_total}</Badge>}
      </div>
      <Tabs
        flush
        label="What to show"
        tabs={tabs}
        active={tab}
        onChange={(next) => void navigate({ to: "/$slug/archive", params: { slug }, search: next === "all" ? {} : { tab: next }, replace: true })}
      >
        {query.isError && !first ? (
          <div className="p-4 md:p-6">
            <Alert
              title="Couldn't load the archive"
              action={
                <Button variant="outline" size="small" icon={ReloadIcon} loading={query.isFetching} onClick={() => void query.refetch()}>
                  Try again
                </Button>
              }
            >
              {query.error.message}
            </Alert>
          </div>
        ) : items.length > 0 ? (
          <>
            <ul ref={list} tabIndex={-1} aria-label="Archived" className="flex flex-col outline-none">
              {items.map((item) => (
                <Row key={item.id} slug={slug} timezone={user.timezone} item={item} onRestored={() => list.current?.focus()} />
              ))}
            </ul>
            <div className="flex flex-col gap-4 px-4 py-5 md:px-6">
              <LoadMore query={query} />
              <p className="text-[13px] text-muted-foreground">{kept}</p>
            </div>
          </>
        ) : first ? (
          <div className="flex flex-1 items-center justify-center">
            <EmptyState icon={Archive01Icon} title={{ all: "Nothing is archived", projects: "No archived projects", "work-items": "No archived work items", pages: "No archived pages" }[tab]} description={kept} />
          </div>
        ) : (
          <p className="px-6 py-10 text-center text-[13px] text-muted-foreground">Loading…</p>
        )}
      </Tabs>
    </AppShell>
  );
}

const kinds: Record<ArchivedItem["type"], { kind: string; icon: IconSvgElement }> = {
  project: { kind: "Project", icon: Briefcase01Icon },
  work_item: { kind: "Work item", icon: CheckmarkCircle02Icon },
  page: { kind: "Page", icon: File02Icon },
};

type RowProps = { slug: string; timezone: string; item: ArchivedItem; onRestored: () => void };

function Row({ slug, timezone, item, onRestored }: RowProps) {
  const { kind, icon } = kinds[item.type];
  const name = item.type === "work_item" ? `${item.code} ${item.title}` : item.title || untitled;
  const toast = useToast();
  // The row can be gone before everything is loaded again, so none of this may wait for that.
  const restoreProject = useRestoreProject(slug, onRestored);
  const restoreItem = useRestore(slug, () => {
    toast({ title: "Work item restored", description: `${item.code} is back in the list.` });
    onRestored();
  });
  const restorePage = useRestorePage(slug, () => {
    toast({ title: "Page restored", description: `“${name}” and what was archived with it are back in the project.` });
    onRestored();
  });
  const restore = () => {
    if (item.type === "project") restoreProject.mutate({ id: item.id, name: item.title });
    else if (item.type === "page") restorePage.mutate(item.id);
    else restoreItem.mutate([item]);
  };
  return (
    <li className="flex min-h-16 items-center gap-3 border-b border-border px-4 py-2 md:min-h-14 md:px-6 md:py-1.5">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
        <Icon icon={icon} />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5 leading-[normal]">
        {item.type !== "work_item" ? (
          <p className="truncate text-[14px] font-medium">{name}</p>
        ) : (
          <ItemLink slug={slug} code={item.code} className="max-w-full self-start truncate rounded-[2px] text-[14px] font-medium hover:underline">
            {name}
          </ItemLink>
        )}
        <p className="text-[12px] text-muted-foreground">
          <span className="md:hidden">{kind} · </span>
          {item.archived_by ? `Archived by ${item.archived_by.name}` : "Archived"}
          {" · "}
          <time dateTime={item.archived_at} className="whitespace-nowrap">{monthAndDay(item.archived_at, timezone)}</time>
          {" · "}
          <span className="whitespace-nowrap">{daysLeft(item.deleted_at)}</span>
        </p>
      </div>
      <span className="shrink-0 rounded-full border border-border px-2 py-px text-[12px] font-medium max-md:hidden">{kind}</span>
      {item.can_restore ? (
        <Button variant="ghost" size="small" aria-label={`Restore ${name}`} loading={restoreProject.isPending || restoreItem.isPending || restorePage.isPending} onClick={restore} className="text-[14px]!">
          Restore
        </Button>
      ) : (
        <span aria-hidden className="w-[76px] shrink-0 max-md:hidden" />
      )}
    </li>
  );
}
