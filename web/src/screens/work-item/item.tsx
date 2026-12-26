import { Archive02Icon, ArrowDown01Icon, ArrowLeft01Icon, ArrowUp01Icon, GitBranchIcon, Link01Icon, MoreHorizontalIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useEffect, useRef, useState } from "react";
import type { Project, User, WorkItem, WorkItemDetails, Workspace } from "../../api/client";
import { neighborsQuery, statusesQuery, workItemDetailsQuery } from "../../api/queries";
import { AppShell } from "../../components/app-shell";
import { Button } from "../../components/button";
import { colorPill, ColorDot } from "../../components/color";
import { CopyLinkIcon } from "../../components/copy";
import { Icon } from "../../components/icon";
import { Menu, MenuItem } from "../../components/menu";
import { Modal } from "../../components/modal";
import { useToast } from "../../components/toast";
import { shortTimeAgo } from "../../time";
import { SubscribeButton } from "../inbox/subscription";
import { InviteButton } from "../members/invite-button";
import { useAccessCheck } from "../members/table-parts";
import { useArchive, useItemChange, useRestore } from "../work-items/changes";
import { useRemember } from "../search/recent";
import { filtersOf, priorities, viewOf } from "../work-items/view";
import { Activity } from "./activity";
import { Attachments } from "./attachments";
import { Description } from "./description";
import { ItemLink, useOrigin } from "./item-link";
import { ItemSearch } from "./item-search";
import { Properties } from "./properties";
import { PullRequests } from "./pull-requests";
import { SubTasks } from "./sub-tasks";
import { Title } from "./title";
import { UnsavedGuard } from "./unsaved";

type ScreenProps = { user: User; workspace: Workspace; project: Project; code: string };

/** The page of one work item. `code` is the one in the URL. */
export function WorkItemScreen({ user, workspace, project, code }: ScreenProps) {
  const { slug } = workspace;
  const { data: details, error } = useQuery(workItemDetailsQuery(slug, code));
  useAccessCheck(error);
  const origin = useOrigin();
  const [bar, setBar] = useState<HTMLElement | null>(null);
  useRemember(user.id, workspace.id, details?.work_item.id);
  // The route has loaded it.
  if (!details) return null;
  const item = details.work_item;
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title={item.code}
      section="projects"
      project={project}
      parent={
        <>
          <span className="max-w-60 truncate">{project.name}</span>
          <span>/</span>
          <span>Work items</span>
        </>
      }
      actions={<InviteButton workspace={workspace} />}
      banner={<div ref={setBar} className="shrink-0" />}
    >
      <title>{`${item.code} ${item.title} · Pacetion`}</title>
      <UnsavedGuard>
        {/* It stays while people go from one to the next, and so does the focus on its buttons. */}
        <TopBar slug={slug} project={project} details={details} origin={origin} />
        <Content key={item.id} user={user} slug={slug} details={details} bar={bar} />
      </UnsavedGuard>
    </AppShell>
  );
}

const barButton = "flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent";

type TopBarProps = { slug: string; project: Project; details: WorkItemDetails; origin: ReturnType<typeof useOrigin> };

function TopBar({ slug, project, details, origin }: TopBarProps) {
  const item = details.work_item;
  const { list, view } = origin;
  const back = "flex min-w-0 items-center gap-1.5 rounded-md text-[14px] text-muted-foreground hover:text-foreground";
  const arrow = (
    <span className={barButton}>
      <Icon icon={ArrowLeft01Icon} />
    </span>
  );
  return (
    <div className="sticky top-0 z-10 flex h-14 shrink-0 items-center gap-1.5 border-b border-border bg-background pr-4 pl-3">
      {view ? (
        <Link to="/$slug/projects/$project/views/$view" params={{ slug, project: project.identifier, view: view.id }} search={view.search} className={back}>
          {arrow}
          <span className="truncate">Views</span>
        </Link>
      ) : (
        <Link to="/$slug/projects/$project/work-items" params={{ slug, project: project.identifier }} search={list ?? {}} className={back}>
          {arrow}
          <span className="truncate">Work items</span>
        </Link>
      )}
      <span className="text-[14px] text-muted-foreground">/</span>
      <span className="shrink-0 font-mono text-[13px] font-medium">{item.code}</span>
      <div className="ml-auto flex shrink-0 items-center gap-1.5 max-md:gap-0.5">
        {(list || view) && !details.archived_at && <Pager slug={slug} id={item.id} origin={origin} />}
        <CopyLinkIcon text={`${window.location.origin}/${slug}/work-items/${item.code}`} icon={Link01Icon} />
        {!details.archived_at && <SubscribeButton key={item.id} slug={slug} item={item.id} />}
        {!details.archived_at && <ItemActions slug={slug} project={project.id} item={item} />}
      </div>
    </div>
  );
}

/** Leads to the work items before and after this one in the list that it was opened from. */
function Pager({ slug, id, origin }: { slug: string; id: string; origin: ReturnType<typeof useOrigin> }) {
  // The buttons of the one before stay for a moment, and keep the focus.
  const { data } = useQuery({ ...neighborsQuery(slug, id, orderOf(origin)), placeholderData: keepPreviousData });
  const step = (name: string, icon: ReactNode, code: string | undefined) =>
    code ? (
      <ItemLink slug={slug} code={code} {...origin} className={barButton}>
        <span className="sr-only">{`${name}: ${code}`}</span>
        {icon}
      </ItemLink>
    ) : (
      <span aria-hidden className={`${barButton} opacity-40 hover:bg-transparent!`}>
        {icon}
      </span>
    );
  return (
    <>
      {/* Someone may have changed it so that the filters of the list leave it out. */}
      {data?.position !== undefined && <span className="text-[13px] whitespace-nowrap text-muted-foreground">{`${data.position} of ${data.total}`}</span>}
      {step("Previous", <Icon icon={ArrowUp01Icon} />, data?.previous)}
      {step("Next", <Icon icon={ArrowDown01Icon} />, data?.next)}
      <span className="mx-1 h-5 w-px bg-border" />
    </>
  );
}

/** The filters and the order of the list, the board or the view, for the server. */
function orderOf({ list, view: opened }: ReturnType<typeof useOrigin>) {
  if (opened) {
    const { sheet } = opened;
    return { ...filtersOf(sheet), group_by: sheet.group, sort: sheet.sort, order: sheet.order };
  }
  const view = viewOf(list ?? {});
  return { ...filtersOf(view), ...(view.layout === "board" ? { group_by: "status" as const, sort: "manual" as const } : { group_by: view.group, sort: view.sort }) };
}

function ItemActions({ slug, project, item }: { slug: string; project: string; item: WorkItem }) {
  const archive = useArchive(slug);
  const save = useItemChange({ slug, project }, item.id);
  const [choosing, setChoosing] = useState(false);
  return (
    <>
      <Menu label={`Actions for ${item.code}`} triggerClassName={barButton} trigger={<Icon icon={MoreHorizontalIcon} />}>
        <MenuItem onClick={() => setChoosing(true)}>
          <Icon icon={GitBranchIcon} size={14} />
          {item.parent_id ? "Change parent" : "Set parent"}
        </MenuItem>
        {item.parent_id && (
          <MenuItem onClick={() => save.mutate({ item, change: { parent_id: undefined } })}>
            <Icon icon={GitBranchIcon} size={14} />
            Remove from parent
          </MenuItem>
        )}
        {item.can_archive && (
          <MenuItem onClick={() => archive.mutate([item])}>
            <Icon icon={Archive02Icon} size={14} />
            Archive
          </MenuItem>
        )}
      </Menu>
      {choosing && (
        <Modal title="Choose a parent" description={`${item.code} becomes a sub-task of it.`} onClose={() => setChoosing(false)}>
          <div className="min-h-56">
            <ItemSearch
              slug={slug}
              project={project}
              without={new Set([item.id, item.parent_id ?? ""])}
              onPick={(parent) => {
                setChoosing(false);
                save.mutate({ item, change: { parent_id: parent.id } });
              }}
            />
          </div>
        </Modal>
      )}
    </>
  );
}

type ContentProps = { user: User; slug: string; details: WorkItemDetails; bar: HTMLElement | null };

function Content({ user, slug, details, bar }: ContentProps) {
  const { work_item: item, project, parent, archived_at: archivedAt } = details;
  const place = { slug, project: project.id };
  const statuses = useQuery(statusesQuery(slug, project.id)).data?.items ?? [];
  const save = useItemChange(place, item.id);
  const top = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const scroller = top.current?.closest("main");
    if (scroller) scroller.scrollTop = 0;
  }, []);

  const readOnly = archivedAt !== undefined;
  const status = statuses.find(({ id }) => id === item.status_id);
  return (
    <div ref={top} className="flex flex-1 flex-col xl:flex-row">
      <div className="min-w-0 flex-1 px-4 pt-7 pb-10 md:px-12">
        <div className="mx-auto flex max-w-[900px] flex-col gap-8">
          {readOnly && <Archived slug={slug} item={item} />}
          <div className="flex flex-col gap-3.5">
            {parent && (
              <ItemLink slug={slug} code={parent.code} className="flex max-w-full min-w-0 items-center gap-1.5 self-start rounded-[2px] text-[13px] text-muted-foreground hover:text-foreground">
                <Icon icon={GitBranchIcon} size={14} />
                <span className="truncate">
                  Sub-task of <span className="font-mono text-[12px]">{parent.code}</span> {parent.title}
                </span>
              </ItemLink>
            )}
            <div className="flex flex-wrap items-center gap-2 text-[12px] leading-[normal]">
              {status && (
                <span className={`flex max-w-full items-center gap-1.5 rounded-full px-2 py-0.5 font-medium ${colorPill(status.color)}`}>
                  <ColorDot color={status.color} size="small" />
                  <span className="truncate">{status.name}</span>
                </span>
              )}
              {item.priority !== "none" && <span className="rounded-full border border-border px-2 py-px font-medium">{`${priorities[item.priority]} priority`}</span>}
              <span className="text-muted-foreground">Updated {shortTimeAgo(item.updated_at)}</span>
            </div>
            <Title place={place} item={item} readOnly={readOnly} />
            <Description user={user} slug={slug} id={item.id} project={project.id} readOnly={readOnly} bar={bar} />
          </div>
          <SubTasks place={place} item={item} statuses={statuses} readOnly={readOnly} />
          <Attachments slug={slug} id={item.id} readOnly={readOnly} />
          <PullRequests slug={slug} id={item.id} />
          <Activity place={place} id={item.id} timezone={user.timezone} readOnly={readOnly} />
        </div>
      </div>
      <aside aria-label="Properties" className="flex shrink-0 flex-col gap-0.5 border-border bg-sidebar px-4 py-5 max-xl:border-t xl:w-80 xl:border-l">
        <Properties user={user} place={place} item={item} statuses={statuses} readOnly={readOnly} onSet={(change) => save.mutate({ item, change })} />
      </aside>
    </div>
  );
}

function Archived({ slug, item }: { slug: string; item: WorkItem }) {
  const restore = useRestore(slug);
  const toast = useToast();
  return (
    <section aria-label="Archived" className="flex flex-wrap items-center gap-3 rounded-lg border border-border bg-muted p-3.5">
      <Icon icon={Archive02Icon} size={18} className="text-muted-foreground" />
      <div className="flex min-w-0 flex-1 basis-60 flex-col gap-1">
        <p className="text-[13px] font-semibold">This work item is archived</p>
        <p className="text-[13px] leading-normal text-muted-foreground">
          {item.can_archive ? "It is in no list, and nobody can change it until it is restored." : "It is in no list, and nobody can change it. Its creator, the project lead or an admin can restore it."}
        </p>
      </div>
      {item.can_archive && (
        <Button
          variant="outline"
          size="small"
          loading={restore.isPending}
          onClick={() => restore.mutate([item], { onSuccess: () => toast({ title: "Work item restored", description: `${item.code} is back in the list.` }) })}
        >
          Restore
        </Button>
      )}
    </section>
  );
}
