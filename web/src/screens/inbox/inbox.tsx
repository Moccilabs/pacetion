import { AtIcon, Calendar03Icon, CalendarSyncIcon, Comment01Icon, GithubIcon, InboxCheckIcon, RefreshIcon, ReloadIcon, Tick02Icon, UserIcon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { type KeyboardEvent, useEffect, useEffectEvent, useLayoutEffect, useRef } from "react";
import type { Notification, User, Workspace } from "../../api/client";
import { inboxCountsQuery, inboxQuery, type InboxTab, notificationQuery } from "../../api/queries";
import { AppShell } from "../../components/app-shell";
import { Avatar } from "../../components/avatar";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon, type IconSvgElement } from "../../components/icon";
import { Tabs } from "../../components/tabs";
import { tinyTimeAgo } from "../../time";
import { InviteButton } from "../members/invite-button";
import { LoadMore, useAccessCheck } from "../members/table-parts";
import { UnsavedGuard } from "../work-item/unsaved";
import { isTyping } from "../work-items/new-work-item";
import { useFinish, useReadAll } from "./changes";
import { ItemPane } from "./item";
import { byDay, detail, inboxSearch, type InboxSearch, lead, nameOfPage, tabs, verb } from "./view";

type Props = {
  user: User;
  workspace: Workspace;
  tab: InboxTab;
  /** The ID of the notification that is shown next to the list, or instead of it where there is no room for both. */
  open: string | undefined;
};

const rowId = (id: string) => `notification-${id}`;
const row = (id: string | undefined) => (id === undefined ? null : document.getElementById(rowId(id)));

/** What others did that concerns the user: a list, and the work item that one of them is about. */
export function InboxScreen({ user, workspace, tab, open }: Props) {
  const { slug } = workspace;
  const navigate = useNavigate();
  const query = useInfiniteQuery(inboxQuery(slug, tab));
  useAccessCheck(query.error);
  const counts = useQuery(inboxCountsQuery(slug)).data;
  const opened = useQuery({ ...notificationQuery(slug, open ?? ""), enabled: open !== undefined }).data;
  const items = withOpened(query.data?.pages.flatMap((page) => page.items) ?? [], tab, opened);
  const finish = useFinish(slug);
  const readAll = useReadAll(slug);

  const title = useRef<HTMLHeadingElement>(null);
  const neighborOf = (id: string) => {
    const at = items.findIndex((item) => item.id === id);
    return at === -1 ? undefined : (items[at + 1] ?? items[at - 1])?.id;
  };
  // Where to go on in the list once nothing is open any more: there, or next to it if it is gone.
  const returnTo = useRef<(string | undefined)[]>(undefined);
  const leaving = useRef<string>(undefined);
  const neighbor = open && neighborOf(open);
  useLayoutEffect(() => {
    if (open === undefined || leaving.current === open) return;
    returnTo.current = [open, neighbor ?? returnTo.current?.[1]];
  }, [open, neighbor]);
  useLayoutEffect(() => {
    if (open !== undefined || !returnTo.current) return;
    const [there, near] = returnTo.current;
    (row(there) ?? row(near) ?? title.current)?.focus();
    returnTo.current = undefined;
    leaving.current = undefined;
  }, [open]);

  const close = () => void navigate({ to: "/$slug/inbox", params: { slug }, search: inboxSearch(tab), replace: true });
  /** Goes on with the one after a notification that leaves the list. */
  const leave = (item: Notification) => {
    const next = neighborOf(item.id);
    if (item.id === open) {
      returnTo.current = [next];
      leaving.current = open;
      close();
    } else (row(next) ?? title.current)?.focus();
  };
  const markDone = (item: Notification) => {
    finish(item);
    leave(item);
  };

  const onKeyDown = useEffectEvent((event: globalThis.KeyboardEvent) => {
    if (event.key.toLowerCase() !== "e" || event.ctrlKey || event.metaKey || event.altKey || event.repeat || event.defaultPrevented) return;
    if (isTyping(event.target) || document.querySelector("dialog[open]")) return;
    const focused = items.find(({ id }) => id === document.activeElement?.id.replace(rowId(""), ""));
    const item = focused ?? (opened?.id === open ? opened : undefined);
    if (item && !item.done) markDone(item);
  });
  useEffect(() => {
    const listen = (event: globalThis.KeyboardEvent) => onKeyDown(event);
    document.addEventListener("keydown", listen);
    return () => document.removeEventListener("keydown", listen);
  }, []);

  return (
    <AppShell user={user} workspace={workspace} title="Inbox" section="inbox" actions={<InviteButton workspace={workspace} />}>
      <title>{`Inbox · ${workspace.name} · Pacetion`}</title>
      <UnsavedGuard keeps={(current: InboxSearch, next: InboxSearch) => current.notification === next.notification}>
        <div className="flex min-h-0 flex-1">
          <section aria-label="Notifications" className={`flex min-w-0 flex-col border-border max-xl:flex-1 xl:w-[420px] xl:shrink-0 xl:border-r ${open === undefined ? "" : "max-xl:hidden"}`}>
            <div className="flex h-[60px] shrink-0 items-center gap-2 pr-3 pl-5">
              <h1 ref={title} tabIndex={-1} className="text-[17px] font-semibold tracking-[-0.2px] outline-none">
                Inbox
              </h1>
              {counts !== undefined && counts.unread > 0 && (
                <>
                  <span className="rounded-full bg-info-muted px-2 py-0.5 text-[12px] font-medium text-info">{`${counts.unread} new`}</span>
                  <button
                    type="button"
                    aria-label="Mark all as read"
                    title="Mark all as read"
                    onClick={() => {
                      if (counts.newest_at) readAll.mutate(counts.newest_at);
                      title.current?.focus(); // the button is gone
                    }}
                    className="ml-auto flex size-8 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
                  >
                    <Icon icon={Tick02Icon} />
                  </button>
                </>
              )}
            </div>
            <Tabs
              slim
              label="Which notifications to show"
              tabs={(Object.keys(tabs) as InboxTab[]).map((id) => ({ id, label: tabs[id], count: counts?.[id] }))}
              active={tab}
              onChange={(next) => void navigate({ to: "/$slug/inbox", params: { slug }, search: inboxSearch(next, open), replace: true })}
            >
              {query.isError && !query.data ? (
                <div className="p-4">
                  <Alert
                    title="Couldn't load your inbox"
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
                  <List slug={slug} tab={tab} items={items} open={open} timezone={user.timezone} />
                  {query.hasNextPage && (
                    <div className="flex justify-center p-5">
                      <LoadMore query={query} />
                    </div>
                  )}
                </>
              ) : query.data ? (
                <Empty tab={tab} />
              ) : (
                <p className="px-5 py-10 text-center text-[13px] text-muted-foreground">Loading…</p>
              )}
            </Tabs>
          </section>
          <div className={`min-w-0 flex-1 flex-col xl:bg-sidebar ${open === undefined ? "hidden xl:flex" : "flex"}`}>
            {open !== undefined && <ItemPane key={open} user={user} slug={slug} id={open} back={inboxSearch(tab)} onDone={markDone} onSnoozed={leave} onClose={close} />}
          </div>
        </div>
      </UnsavedGuard>
    </AppShell>
  );
}

/** Opening something marks it as read. It stays among the unread ones as long as it is open, so that the list does not move under the user. */
function withOpened(items: Notification[], tab: InboxTab, opened: Notification | undefined): Notification[] {
  if (tab !== "unread" || !opened?.read || opened.done || opened.snoozed_until || items.some(({ id }) => id === opened.id)) return items;
  const at = items.findIndex((item) => Date.parse(item.at) < Date.parse(opened.at));
  return items.toSpliced(at === -1 ? items.length : at, 0, opened);
}

const empty: Record<InboxTab, { title: string; description: string }> = {
  all: { title: "You're all caught up", description: "New mentions, assignments and updates will show up here." },
  mentions: { title: "No mentions", description: "When somebody mentions you in a comment, a description or a page, it shows up here." },
  assigned: { title: "Nothing new is assigned to you", description: "When somebody assigns you a work item, it shows up here." },
  unread: { title: "You're all caught up", description: "New mentions, assignments and updates will show up here." },
};

const Empty = ({ tab }: { tab: InboxTab }) => (
  <div className="flex flex-col items-center gap-3.5 px-6 py-8 text-center max-md:m-auto">
    <span className="flex size-[50px] items-center justify-center rounded-full bg-success-muted text-success">
      <Icon icon={InboxCheckIcon} size={24} />
    </span>
    <div className="flex flex-col items-center gap-1.5">
      <h2 className="text-[16px] font-semibold">{empty[tab].title}</h2>
      <p className="max-w-[290px] text-[13px] leading-normal text-muted-foreground">{empty[tab].description}</p>
    </div>
  </div>
);

type ListProps = { slug: string; tab: InboxTab; items: Notification[]; open: string | undefined; timezone: string };

function List({ slug, tab, items, open, timezone }: ListProps) {
  const list = useRef<HTMLDivElement>(null);
  const move = (event: KeyboardEvent) => {
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (!step || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
    const rows = [...list.current!.querySelectorAll<HTMLElement>("a")];
    const at = rows.indexOf(document.activeElement as HTMLElement);
    if (at === -1) return;
    event.preventDefault(); // or the list would scroll too
    rows[Math.max(0, Math.min(rows.length - 1, at + step))]!.focus();
  };
  return (
    // The arrow keys belong to the rows, which are links.
    // oxlint-disable-next-line jsx-a11y/no-static-element-interactions
    <div ref={list} onKeyDown={move}>
      {byDay(items, timezone).map((day) => (
        <section key={day.name} aria-label={day.name}>
          <h2 className="flex h-[30px] items-center border-b border-border bg-sidebar px-5 text-[12px] font-semibold text-muted-foreground">{day.name}</h2>
          <ul>
            {day.items.map((item) => (
              <li key={item.id}>
                <Row slug={slug} tab={tab} item={item} timezone={timezone} replace={open !== undefined} />
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}

function Row({ slug, tab, item, timezone, replace }: { slug: string; tab: InboxTab; item: Notification; timezone: string; replace: boolean }) {
  const first = lead(item, timezone);
  const code = item.work_item?.code;
  const title = item.cycle ? item.cycle.name || "Deleted cycle" : item.page ? nameOfPage(item.page) : item.work_item?.state === "deleted" ? "Deleted work item" : item.work_item?.title;
  return (
    <Link
      id={rowId(item.id)}
      to="/$slug/inbox"
      params={{ slug }}
      search={inboxSearch(tab, item.id)}
      replace={replace}
      aria-keyshortcuts="E"
      className="flex gap-3 border-b border-border pt-3.5 pr-4 pb-[13px] pl-2.5 leading-4 hover:bg-accent focus-visible:outline-offset-[-2px] aria-[current=page]:bg-muted"
    >
      <span className="flex h-[34px] w-1.5 shrink-0 items-center">{!item.read && <span className="size-1.5 rounded-full bg-info" />}</span>
      <span className="relative size-[34px] shrink-0">
        {item.reason === "due_date" || item.reason === "cycle" ? (
          <span className="m-px flex size-8 items-center justify-center rounded-full bg-warning-muted text-warning">
            <Icon icon={chips[item.reason][0]} />
          </span>
        ) : (
          <>
            <span className="m-px flex w-8 rounded-full outline-2 outline-background">
              {item.integration === "github" ? (
                <span className="flex size-8 items-center justify-center rounded-full bg-muted">
                  <Icon icon={GithubIcon} />
                </span>
              ) : (
                <Avatar id={item.actor?.user_id ?? ""} name={first} size={32} />
              )}
            </span>
            <Chip item={item} />
          </>
        )}
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-1">
        <span className="flex items-baseline gap-1.5 text-[13px]">
          <span className="truncate font-semibold">{first}</span>
          <span className="flex-1 whitespace-nowrap text-muted-foreground">{verb(item)}</span>
          {!item.read && <span className="sr-only">Unread</span>}
          <time dateTime={item.at} className={`text-[12px] ${item.read ? "text-muted-foreground" : "font-medium text-info"}`}>
            {tinyTimeAgo(item.at)}
          </time>
        </span>
        <span className="flex items-baseline gap-1.5 text-[13px]">
          {code && <span className="shrink-0 font-mono text-[12px] text-muted-foreground">{code}</span>}
          <span className="truncate font-medium">{title}</span>
        </span>
        <span className="truncate text-[13px] text-muted-foreground">{detail(item, timezone)}</span>
      </span>
    </Link>
  );
}

const chips: Record<Notification["reason"], [IconSvgElement, string]> = {
  mention: [AtIcon, "bg-info"],
  comment: [Comment01Icon, "bg-violet"],
  assignment: [UserIcon, "bg-success"],
  status: [RefreshIcon, "bg-warning"],
  due_date: [Calendar03Icon, "bg-warning"],
  cycle: [CalendarSyncIcon, "bg-warning"],
};

function Chip({ item: { reason, status } }: { item: Notification }) {
  const [icon, color] = status?.completed ? ([Tick02Icon, "bg-success"] as const) : chips[reason];
  return (
    <span aria-hidden className={`absolute top-[19px] left-[19px] flex size-4 items-center justify-center rounded-full text-background outline-2 outline-background ${color}`}>
      <Icon icon={icon} size={10} />
    </span>
  );
}
