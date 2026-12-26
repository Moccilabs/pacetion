import { ArrowLeft01Icon, Calendar03Icon, InboxIcon, InboxUnreadIcon, LinkSquare02Icon, MoreHorizontalIcon, ReloadIcon, Tick02Icon } from "@hugeicons/core-free-icons";
import type { Block } from "@pacetion/editor-schema";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useEffect, useEffectEvent, useRef } from "react";
import type { Notification, User, WorkItemDetails } from "../../api/client";
import { notificationQuery, pageTextQuery, statusesQuery, useAllLabels, workItemDetailsQuery } from "../../api/queries";
import { Button, buttonClass, Spinner } from "../../components/button";
import { Alert, EmptyState } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { Menu, MenuItem } from "../../components/menu";
import { useToast } from "../../components/toast";
import { isDenied } from "../members/table-parts";
import { Activity } from "../work-item/activity";
import { ReadableText } from "../work-item/blocks";
import { StoredDescription } from "../work-item/description";
import { ItemLink } from "../work-item/item-link";
import { Assignee, LabelPills, PriorityIcon, StatusIcon } from "../work-items/fields";
import { dayOf, plainDate, priorities, shortDate, today } from "../work-items/view";
import { useInboxChange } from "./changes";
import { Snooze } from "./snooze";
import { subscriptionIcon, useSubscription } from "./subscription";
import { detail, type InboxSearch, lead, nameOfPage, pageLeft, subject, verb } from "./view";

type PaneProps = {
  user: User;
  slug: string;
  /** Of the notification. */
  id: string;
  /** The list, for where it does not fit next to this. */
  back: InboxSearch;
  onDone: (item: Notification) => void;
  onSnoozed: (item: Notification) => void;
  onClose: () => void;
};

/** One notification, with the work item that it is about. Opening it marks it as read. */
export function ItemPane({ user, slug, id, back, onDone, onSnoozed, onClose }: PaneProps) {
  const query = useQuery(notificationQuery(slug, id));
  const item = isDenied(query.error) ? undefined : query.data;
  const { mutate } = useInboxChange(slug);
  const read = useEffectEvent(() => {
    if (item && !item.read && !item.done && !item.snoozed_until) mutate({ item, change: { read: true } });
  });
  // Once, or a server that refuses it would be asked again and again. What is stored from an earlier
  // opening does not count: it may have been snoozed or marked as unread since then.
  const isRead = useRef(false);
  const isFresh = item !== undefined && query.isSuccess && query.isFetchedAfterMount;
  useEffect(() => {
    if (!isFresh || isRead.current) return;
    isRead.current = true;
    read();
  }, [isFresh]);

  const pane = useRef<HTMLElement>(null);
  useEffect(() => {
    // Without room for both, the list with the focus is gone.
    if (document.activeElement === null || document.activeElement === document.body || pane.current?.parentElement?.previousElementSibling?.checkVisibility?.() === false) pane.current?.focus();
  }, []);

  return (
    <section ref={pane} tabIndex={-1} aria-label="Notification" className="flex min-h-0 flex-1 flex-col outline-none">
      <div className="flex h-14 shrink-0 items-center gap-2 border-b border-border bg-background px-4 xl:h-[60px] xl:pl-6">
        <Link to="/$slug/inbox" params={{ slug }} search={back} className="flex h-8 items-center gap-1 rounded-md pr-2 text-[13px] font-medium xl:hidden">
          <Icon icon={ArrowLeft01Icon} size={14} />
          Inbox
        </Link>
        {item && (
          <>
            <About slug={slug} item={item} className="flex gap-2 max-xl:hidden" />
            <div className="ml-auto flex shrink-0 items-center gap-2">
              <Actions key={item.id} user={user} slug={slug} item={item} onDone={() => onDone(item)} onSnoozed={() => onSnoozed(item)} onClose={onClose} />
            </div>
          </>
        )}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto p-4 md:p-6 xl:p-8">
        <article className="mx-auto flex max-w-[760px] flex-col gap-5 empty:hidden xl:max-w-none xl:rounded-lg xl:border xl:border-border xl:bg-background xl:p-7 xl:shadow-control">
          {item ? (
            <>
              <About slug={slug} item={item} className="-mb-2 xl:hidden" />
              {item.cycle ? (
                <EndingCycle slug={slug} cycle={item.cycle} text={`${item.cycle.state === "open" ? `${lead(item, user.timezone)}. ` : ""}${detail(item, user.timezone)}`} />
              ) : item.page ? (
                <MentioningPage slug={slug} page={item.page} />
              ) : !item.work_item ? null : item.work_item.state === "open" ? (
                <WorkItem user={user} slug={slug} item={item} about={item.work_item} />
              ) : (
                <Gone user={user} slug={slug} item={item.work_item} />
              )}
            </>
          ) : isDenied(query.error) ? (
            <NotThere />
          ) : query.error ? (
            <LoadError title="Couldn't load the notification" error={query.error} retry={() => void query.refetch()} />
          ) : (
            <Loading />
          )}
        </article>
      </div>
    </section>
  );
}

/** "Mentioned you in WEB-41" */
function About({ slug, item, className }: { slug: string; item: Notification; className: string }) {
  const { code = "", state = undefined } = item.work_item ?? {};
  const mono = "font-mono text-[13px] font-medium text-foreground max-xl:font-sans max-xl:font-normal max-xl:text-muted-foreground";
  return (
    <p className={`min-w-0 text-[13px] text-muted-foreground ${className}`}>
      <span className="truncate">{subject(item)}</span>{" "}
      {code && state === "open" ? (
        <ItemLink slug={slug} code={code} className={`rounded-[2px] hover:underline ${mono}`}>
          {code}
        </ItemLink>
      ) : item.cycle ? (
        <span className="font-medium text-foreground max-xl:font-normal max-xl:text-muted-foreground">{item.cycle.name || "a cycle"}</span>
      ) : item.page?.state === "open" ? (
        <Link to="/$slug/pages/$page" params={{ slug, page: item.page.id }} className="rounded-[2px] font-medium text-foreground hover:underline max-xl:font-normal max-xl:text-muted-foreground">
          {nameOfPage(item.page)}
        </Link>
      ) : item.page ? (
        <span>a page</span>
      ) : (
        <span className={mono}>{code || "a work item"}</span>
      )}
    </p>
  );
}

const barButton = "flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent max-md:hidden";
/** A phone has no room for the icons. */
const wordsOnly = "max-md:[&>svg]:hidden";

type ActionsProps = { user: User; slug: string; item: Notification; onDone: () => void; onSnoozed: () => void; onClose: () => void };

function Actions({ user, slug, item, onDone, onSnoozed, onClose }: ActionsProps) {
  const change = useInboxChange(slug);
  const toast = useToast();
  const its = item.work_item?.state === "open" ? item.work_item : undefined;
  const page = item.page?.state === "open" ? item.page : undefined;
  const isOpen = its !== undefined || page !== undefined || item.cycle?.state === "open";
  const failed = (title: string) => (error: Error) => toast({ failed: true, title, description: error.message });
  return (
    <>
      {isOpen && !item.done && <Snooze user={user} slug={slug} item={item} className={wordsOnly} onSnoozed={onSnoozed} />}
      {item.done ? (
        <Button
          variant="outline"
          size="small"
          icon={InboxIcon}
          loading={change.isPending}
          className={wordsOnly}
          onClick={() => change.mutate({ item, change: { done: false } }, { onError: failed("Couldn't bring it back") })}
        >
          Move to inbox
        </Button>
      ) : (
        <Button size="small" icon={Tick02Icon} aria-keyshortcuts="E" className={wordsOnly} onClick={onDone}>
          Mark done
        </Button>
      )}
      {its && (
        <ItemLink slug={slug} code={its.code} className={barButton}>
          <span className="sr-only">Open {its.code}</span>
          <Icon icon={LinkSquare02Icon} />
        </ItemLink>
      )}
      {page && (
        <Link to="/$slug/pages/$page" params={{ slug, page: page.id }} className={barButton}>
          <span className="sr-only">Open the page</span>
          <Icon icon={LinkSquare02Icon} />
        </Link>
      )}
      {(its || !item.done) && (
        <Menu label="More actions" triggerClassName={barButton} trigger={<Icon icon={MoreHorizontalIcon} />}>
          {!item.done && (
            <MenuItem
              onClick={() => {
                change.mutate({ item, change: { read: false } }, { onError: failed("Couldn't mark it as unread") });
                onClose(); // or it would be read again
              }}
            >
              <Icon icon={InboxUnreadIcon} size={14} />
              Mark as unread
            </MenuItem>
          )}
          {its && <SubscriptionItem slug={slug} id={its.id} />}
        </Menu>
      )}
    </>
  );
}

function SubscriptionItem({ slug, id }: { slug: string; id: string }) {
  const subscription = useSubscription(slug, id);
  if (!subscription) return null;
  return (
    <MenuItem onClick={subscription.toggle}>
      <Icon icon={subscriptionIcon(subscription.following)} size={14} />
      {subscription.following ? "Unsubscribe" : "Subscribe"}
    </MenuItem>
  );
}

const Title = ({ children }: { children: ReactNode }) => <h2 className="text-[22px] font-semibold tracking-[-0.4px] break-words">{children}</h2>;

type NotifiedItem = NonNullable<Notification["work_item"]>;

function WorkItem({ user, slug, item, about: its }: { user: User; slug: string; item: Notification; about: NotifiedItem }) {
  const query = useQuery(workItemDetailsQuery(slug, its.id));
  const details = query.data;
  if (!details) {
    return (
      <>
        <Title>{its.title}</Title>
        {query.error ? <LoadError title="Couldn't load the work item" error={query.error} retry={() => void query.refetch()} /> : <Loading />}
      </>
    );
  }
  const { work_item: { id, title, comment_count: comments }, project, archived_at: archivedAt } = details;
  const about = item.comment && { id: item.comment.id, note: item.reason === "mention" ? verb(item) : "" };
  return (
    <>
      <div className="flex flex-col gap-3">
        <Title>{title}</Title>
        <Fields user={user} slug={slug} details={details} />
        <div className="text-muted-foreground empty:hidden">
          <StoredDescription slug={slug} id={id} />
        </div>
      </div>
      <hr className="border-border" />
      {(item.reason === "mention" || item.reason === "comment") && !item.comment && !item.in_description && <p className="text-[13px] text-muted-foreground">The comment that this is about has been deleted.</p>}
      <Activity
        place={{ slug, project: project.id }}
        id={id}
        timezone={user.timezone}
        readOnly={archivedAt !== undefined}
        thread={{ comments, about, replyTo: item.actor?.name.split(" ")[0] }}
      />
    </>
  );
}

/** The most important things about the work item, on as many lines as they need. */
function Fields({ user, slug, details: { work_item: item, project } }: { user: User; slug: string; details: WorkItemDetails }) {
  const status = useQuery(statusesQuery(slug, project.id)).data?.items.find(({ id }) => id === item.status_id);
  const labels = useAllLabels(slug).items;
  const its = item.label_ids.flatMap((id) => labels.find((label) => label.id === id) ?? []);
  const now = today(user.timezone);
  const late = item.due_date !== undefined && item.due_date < now && status?.category !== "done";
  const field = "flex min-w-0 items-center gap-1.5";
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-[13px] font-medium">
      {status && (
        <span className={field}>
          <StatusIcon status={status} />
          <span className="truncate">{status.name}</span>
        </span>
      )}
      {item.priority !== "none" && (
        <span className={field}>
          <PriorityIcon priority={item.priority} />
          {priorities[item.priority]}
        </span>
      )}
      {(item.assignee ?? item.assignee_text) && (
        <span className={field}>
          <Assignee person={item.assignee} text={item.assignee_text} size={22} />
          <span className="truncate">{item.assignee?.name ?? item.assignee_text}</span>
        </span>
      )}
      {item.due_date && (
        <span className={field}>
          <Icon icon={Calendar03Icon} size={14} className="text-muted-foreground" />
          <span className={late ? "text-destructive" : ""}>{shortDate(item.due_date, now)}</span>
        </span>
      )}
      {its.length > 0 && <LabelPills labels={its} />}
    </div>
  );
}

/** Says what became of a work item that is not in any list now. */
function Gone({ user, slug, item }: { user: User; slug: string; item: NotifiedItem }) {
  const isArchived = item.state === "archived";
  const at = useQuery({ ...workItemDetailsQuery(slug, item.id), enabled: isArchived }).data?.archived_at;
  const words = "text-[14px] leading-[22px] text-muted-foreground";
  return (
    <div className="flex flex-col gap-3">
      <Title>{item.title || "Deleted work item"}</Title>
      {isArchived ? (
        <p className={words}>
          This work item was archived{at && ` on ${plainDate(dayOf(at, user.timezone), today(user.timezone))}`}. Its creator, the project lead or an admin can restore it from the{" "}
          <Link to="/$slug/archive" params={{ slug }} search={{ tab: "work-items" }} className="rounded-[2px] text-info underline underline-offset-2">
            archive
          </Link>
          .
        </p>
      ) : (
        <p className={words}>This work item was deleted for good. Nobody can restore it.</p>
      )}
    </div>
  );
}

/** The page that somebody is mentioned in, for reading. */
function MentioningPage({ slug, page }: { slug: string; page: NonNullable<Notification["page"]> }) {
  const { id, state, project } = page;
  const text = useQuery({ ...pageTextQuery(slug, id), enabled: state === "open" });
  return (
    <div className="flex flex-col items-start gap-3">
      <Title>{nameOfPage(page)}</Title>
      {state === "open" ? (
        <>
          <p className="text-[13px] text-muted-foreground">Page in {project}</p>
          <Link to="/$slug/pages/$page" params={{ slug, page: id }} className={buttonClass({ variant: "outline", size: "small" })}>
            Open page
          </Link>
          {text.data ? (
            <div className="mt-2 flex w-full max-w-[680px] flex-col gap-2.5 text-[14px] leading-[22px] break-words">
              <ReadableText place={{ slug, owner: { type: "page", id } }} blocks={text.data.content as Block[]} />
            </div>
          ) : text.error ? (
            <LoadError title="Couldn't load the text" error={text.error} retry={() => void text.refetch()} />
          ) : (
            <Loading />
          )}
        </>
      ) : (
        <p className="text-[14px] leading-[22px] text-muted-foreground">{pageLeft[state]}</p>
      )}
    </div>
  );
}

/** A cycle that ends soon, and what the user still has to do in it. */
function EndingCycle({ slug, cycle: { name, state, project }, text }: { slug: string; cycle: NonNullable<Notification["cycle"]>; text: string }) {
  return (
    <div className="flex flex-col items-start gap-3">
      <Title>{name || "Deleted cycle"}</Title>
      <p className="text-[14px] leading-[22px] text-muted-foreground">{text}</p>
      {state !== "deleted" && (
        <Link to="/$slug/projects/$project/cycles" params={{ slug, project }} className={buttonClass({ variant: "outline", size: "small" })}>
          View cycles
        </Link>
      )}
    </div>
  );
}

const NotThere = () => (
  <div className="flex justify-center">
    <EmptyState icon={InboxIcon} title="This notification isn't there" description="You may not see its project any more, or the link is wrong." />
  </div>
);

const LoadError = ({ title, error, retry }: { title: string; error: Error; retry: () => void }) => (
  <Alert
    title={title}
    action={
      <Button variant="outline" size="small" icon={ReloadIcon} onClick={retry}>
        Try again
      </Button>
    }
  >
    {error.message}
  </Alert>
);

const Loading = () => (
  <output aria-label="Loading" className="flex py-6 text-muted-foreground">
    <Spinner size={20} />
  </output>
);

