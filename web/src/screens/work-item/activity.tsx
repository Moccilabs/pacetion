import { MoreHorizontalIcon, ReloadIcon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useEffectEvent, useState } from "react";
import { api, type Activity as Entry, ApiError, type Comment } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { type ActivityFilter, activityQuery, workItemKey, workItemsKey } from "../../api/queries";
import { Avatar } from "../../components/avatar";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { Menu, MenuItem } from "../../components/menu";
import { Modal, ModalActions } from "../../components/modal";
import { useToast } from "../../components/toast";
import { shortTimeAgo, timeAgo } from "../../time";
import { dayOf, plainDate, today } from "../work-items/view";
import { CommentForm } from "./comment-form";
import { entriesOf, HistoryLine } from "./history";
import { type Draft, emptyDraft, partsOf, toBody, toDraft } from "./mentions";
import { useUnsaved } from "./unsaved";

type Place = { slug: string; project: string };
type Props = { place: Place; id: string; timezone: string; readOnly: boolean };

/** A comment that its author is changing. It stays while the list below is loaded again or filtered. */
type Edited = {
  /** As it was when the edit began, or as the server had it when it refused the edit. */
  comment: Comment;
  draft: Draft;
  /** Set after the server refused it, because the comment had changed. */
  refused?: boolean;
};

const filters: Record<ActivityFilter, string> = { all: "All", comments: "Comments", history: "History" };

/** Loads what a comment changes: the activity itself, and the numbers in lists. */
function useCommentsChanged({ slug, project }: Place) {
  const queryClient = useQueryClient();
  return () => Promise.all([loadAgain(queryClient, workItemKey(slug)), loadAgain(queryClient, workItemsKey(slug, project))]);
}

/** Comments and history of a work item, the oldest first. */
export function Activity({ place, id, timezone, readOnly }: Props) {
  const [show, setShow] = useState<ActivityFilter>("all");
  const query = useInfiniteQuery(activityQuery(place.slug, id, show));
  const [draft, setDraft] = useState(emptyDraft);
  const [edited, setEdited] = useState<Edited>();
  const changed = useCommentsChanged(place);
  useUnsaved(draft.text.trim() !== "" || (edited !== undefined && toBody(edited.draft) !== edited.comment.body));

  const send = useMutation({
    mutationFn: async () => (await api.POST("/api/v1/workspaces/{slug}/work-items/{item}/comments", { params: { path: { slug: place.slug, item: id } }, body: { body: toBody(draft) } })).data!,
    onSuccess: async () => {
      setDraft(emptyDraft);
      if (show === "history") setShow("all"); // where it can be seen
      await changed();
    },
  });
  const hasDraft = draft.text.trim() !== "";
  const sendDraft = () => {
    if (!send.isPending && !readOnly && hasDraft) send.mutate();
  };
  const entries = query.data?.pages.flatMap((page) => page.items).toReversed();

  // A comment that is not there may also be among the earlier ones, or not be loaded yet.
  const isLoaded = query.isSuccess && !query.isFetching && show !== "history";
  const isGone =
    isLoaded &&
    edited !== undefined &&
    !entries!.some((entry) => entry.id === edited.comment.id) &&
    (!query.hasNextPage || Date.parse(entries![0]!.at) < Date.parse(edited.comment.created_at));
  // Nobody can reach its text any more, so the page must not ask about it.
  const [gone, setGone] = useState<Comment>();
  if (isGone) {
    setGone(edited.comment);
    setEdited(undefined);
  }
  const toast = useToast();
  const tell = useEffectEvent(() => toast({ failed: true, title: "The comment is gone", description: "It was deleted while you were editing it." }));
  useEffect(() => {
    if (gone) tell();
  }, [gone]);

  return (
    <section aria-labelledby="activity" className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-3">
        <h2 id="activity" className="text-[15px] font-semibold">
          Activity
        </h2>
        <fieldset className="flex gap-0.5 rounded-md bg-muted p-[3px]">
          <legend className="sr-only">Show</legend>
          {(Object.keys(filters) as ActivityFilter[]).map((name) => (
            <button
              key={name}
              type="button"
              aria-pressed={show === name}
              onClick={() => setShow(name)}
              className={`rounded-sm px-2.5 py-1 text-[13px] leading-4 font-medium ${show === name ? "bg-background shadow-control" : "text-muted-foreground hover:text-foreground"}`}
            >
              {filters[name]}
            </button>
          ))}
        </fieldset>
      </div>
      {query.hasNextPage && (
        <Button variant="outline" size="small" loading={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()} className="self-start">
          Show earlier
        </Button>
      )}
      {query.error && (
        <Alert
          title="Couldn't load the activity"
          action={
            <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void query.refetch()}>
              Try again
            </Button>
          }
        >
          {query.error.message}
        </Alert>
      )}
      <ol aria-label="Activity" aria-busy={query.isLoading} className="flex flex-col gap-4 empty:hidden">
        {entries?.map((entry) => (
          <ActivityEntry
            key={entry.id}
            entry={entry}
            place={place}
            timezone={timezone}
            edited={edited?.comment.id === entry.id ? edited : undefined}
            canEdit={!edited && !readOnly}
            readOnly={readOnly}
            onEdit={setEdited}
            onReplace={(old, next) => setEdited((now) => (now === old ? next : now))}
          />
        ))}
      </ol>
      {entries?.length === 0 && <p className="text-[13px] text-muted-foreground">{show === "comments" ? "No comments yet." : "Nothing has happened yet."}</p>}
      {(!readOnly || hasDraft) && (
        <div className="flex flex-col gap-3.5 rounded-lg border border-border p-3.5 focus-within:border-ring">
          {readOnly && <Archived />}
          <CommentForm place={place} label="Comment" draft={draft} onChange={setDraft} onSend={sendDraft} pending={send.isPending} error={send.error}>
            <Button type="submit" size="small" loading={send.isPending} disabled={!hasDraft || readOnly}>
              Comment
            </Button>
          </CommentForm>
        </div>
      )}
    </section>
  );
}

const Archived = () => (
  <output className="text-[13px] leading-normal text-muted-foreground">
    This work item was archived, so your comment can't be sent. Copy the text if you still need it.
  </output>
);

type EntryProps = {
  entry: Entry;
  place: Place;
  timezone: string;
  edited: Edited | undefined;
  /** Whether an edit may begin: there is only one at a time. */
  canEdit: boolean;
  readOnly: boolean;
  onEdit: (edited: Edited | undefined) => void;
  /** Does nothing if somebody edits something else by now. */
  onReplace: (old: Edited, next: Edited | undefined) => void;
};

function ActivityEntry({ entry, place, timezone, ...editing }: EntryProps) {
  const actor = entry.actor?.name ?? "Someone";
  if (entry.comment) {
    return (
      <li className="flex gap-3">
        <Avatar id={entry.actor?.user_id ?? ""} name={actor} size={30} />
        <CommentBubble place={place} author={actor} comment={entry.comment} {...editing} />
      </li>
    );
  }
  const lines = entriesOf(entry, place.slug);
  if (lines.length === 0) return null;
  const time = <When at={entry.at}>{eventTime(entry.at, timezone)}</When>;
  return (
    <li className="flex flex-col gap-4">
      {lines.map(({ icon, text }, n) => (
        // An event does not change, and has no more than one line for a field.
        <HistoryLine key={n} icon={icon} actor={actor} time={time}>
          {text}
        </HistoryLine>
      ))}
    </li>
  );
}

/** "2h ago" for the last day, and the date of everything before. */
function eventTime(at: string, timezone: string): string {
  return Date.now() - Date.parse(at) < 86_400_000 ? shortTimeAgo(at) : plainDate(dayOf(at, timezone), today(timezone));
}

const When = ({ at, children }: { at: string; children: string }) => (
  <time dateTime={at} title={new Date(at).toLocaleString("en-GB", { dateStyle: "medium", timeStyle: "short" })}>
    {children}
  </time>
);

type BubbleProps = Omit<EntryProps, "entry" | "timezone"> & { author: string; comment: Comment };

function CommentBubble({ place, author, comment, edited, canEdit, readOnly, onEdit, onReplace }: BubbleProps) {
  const changed = useCommentsChanged(place);
  const [deleting, setDeleting] = useState(false);
  const params = { path: { slug: place.slug, comment: comment.id } };
  const save = useMutation({
    // With the version that the author has seen, not with one that came later.
    mutationFn: async ({ draft, comment: { version } }: Edited) => (await api.PATCH("/api/v1/workspaces/{slug}/comments/{comment}", { params, body: { version, body: toBody(draft) } })).data!,
    onSuccess: async (_, saved) => {
      await changed();
      onReplace(saved, undefined);
    },
    onError: (error, sent) => {
      if (!(error instanceof ApiError)) return;
      if (error.code === "version_conflict") onReplace(sent, { ...sent, comment: error.current as Comment, refused: true });
      // Shows what is there now. That ends the edit if the comment is gone.
      if (error.status === 404 || error.status === 409) void changed();
    },
  });
  const isConflict = save.error instanceof ApiError && save.error.code === "version_conflict";
  const remove = useMutation({
    mutationFn: () => api.DELETE("/api/v1/workspaces/{slug}/comments/{comment}", { params }),
    onSuccess: async () => {
      setDeleting(false);
      await changed();
    },
  });
  const cancel = () => {
    save.reset();
    onEdit(undefined);
  };
  const saveDraft = () => {
    if (!edited || readOnly || save.isPending || !edited.draft.text.trim()) return;
    if (toBody(edited.draft) === edited.comment.body) cancel();
    else save.mutate(edited);
  };
  return (
    <article aria-label={`Comment by ${author}`} className="flex min-w-0 flex-1 flex-col gap-1.5 rounded-lg border border-border px-3.5 py-3">
      <div className="flex h-4 items-center gap-2">
        <span className="truncate text-[13px] font-semibold">{author}</span>
        <span className="min-w-0 flex-1 truncate text-[12px] text-muted-foreground">
          <When at={comment.created_at}>{timeAgo(comment.created_at)}</When>
          {comment.edited_at && " · edited"}
        </span>
        {comment.can_edit && !edited && (
          <Menu
            label={`Actions for the comment by ${author}`}
            triggerClassName="-mr-1.5 flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
            trigger={<Icon icon={MoreHorizontalIcon} />}
          >
            {canEdit && <MenuItem onClick={() => onEdit({ comment, draft: toDraft(comment.body, comment.mentions) })}>Edit</MenuItem>}
            <MenuItem destructive onClick={() => setDeleting(true)}>
              Delete
            </MenuItem>
          </Menu>
        )}
      </div>
      {edited && readOnly && <Archived />}
      {edited?.refused && (
        <div role="alert" className="flex flex-col gap-2 rounded-md border border-warning-border bg-warning-muted p-3">
          <p className="text-[13px] font-semibold text-warning">This comment has changed while you were editing it</p>
          <CommentText comment={edited.comment} />
          <p className="text-[13px] leading-normal text-muted-foreground">Save again to replace this with your text below.</p>
        </div>
      )}
      {edited ? (
        <CommentForm
          place={place}
          label="Edit comment"
          draft={edited.draft}
          onChange={(draft) => onEdit({ ...edited, draft })}
          onSend={saveDraft}
          // The Escape key throws nothing away.
          onCancel={() => toBody(edited.draft) === edited.comment.body && cancel()}
          pending={save.isPending}
          error={isConflict ? null : save.error}
          focused
        >
          <Button variant="ghost" size="small" onClick={cancel}>
            Cancel
          </Button>
          <Button type="submit" size="small" loading={save.isPending} disabled={!edited.draft.text.trim() || readOnly}>
            Save
          </Button>
        </CommentForm>
      ) : (
        <CommentText comment={comment} />
      )}
      {deleting && (
        <Modal compact title="Delete this comment?" description="Its text is gone for everyone. The history keeps that there was one." onClose={() => setDeleting(false)}>
          {remove.error && <Alert title="Couldn't delete the comment">{remove.error.message}</Alert>}
          <ModalActions>
            <Button variant="outline" onClick={() => setDeleting(false)}>
              Cancel
            </Button>
            <Button variant="destructive" loading={remove.isPending} onClick={() => remove.mutate()}>
              Delete
            </Button>
          </ModalActions>
        </Modal>
      )}
    </article>
  );
}

/** Plain text, in which only people and addresses stand out. */
function CommentText({ comment }: { comment: Comment }) {
  return (
    <p className="text-[14px] leading-[22px] break-words whitespace-pre-wrap">
      {partsOf(comment.body, comment.mentions).map((part, n) => {
        if (part.type === "text") return part.text;
        if (part.type === "person") {
          return (
            <span key={n} className="rounded-[4px] bg-info-muted px-1 py-px font-medium text-info">
              @{part.name}
            </span>
          );
        }
        return (
          <a key={n} href={part.href} target="_blank" rel="noopener noreferrer nofollow" className="rounded-[2px] text-info underline underline-offset-2">
            {part.href}
          </a>
        );
      })}
    </p>
  );
}
