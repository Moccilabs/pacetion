import { ReloadIcon } from "@hugeicons/core-free-icons";
import { type Block, schemaVersion } from "@pacetion/editor-schema";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { lazy, type RefObject, Suspense, useEffect, useEffectEvent, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { User } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { descriptionQuery, workItemKey } from "../../api/queries";
import { stateOf, useSaying, useWarning } from "../../collab/use-saving";
import { useSharedText } from "../../collab/use-shared-text";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { StatusBar } from "../../components/status-bar";
import type { TextPlace } from "../../editor/embeds";
import type { Point } from "../../editor/shared-editor";
import { ReadableText } from "./blocks";
import { Discard, useUnsaved } from "./unsaved";

const usePlace = (slug: string, id: string) => useMemo((): TextPlace => ({ slug, owner: { type: "work_item", id } }), [slug, id]);

const Reading = ({ place, blocks }: { place: TextPlace; blocks: Block[] }) => (
  <div className="flex flex-col gap-2.5 text-[14px] leading-[22px] break-words">
    <ReadableText place={place} blocks={blocks} />
  </div>
);

/** The description as the server has it for reading. */
export function StoredDescription({ slug, id }: { slug: string; id: string }) {
  const place = usePlace(slug, id);
  const query = useQuery(descriptionQuery(slug, id));
  if (query.data) return query.data.content.length > 0 && <Reading place={place} blocks={query.data.content as Block[]} />;
  if (!query.error) return <Skeleton />;
  return (
    <Alert
      title="Couldn't load the description"
      action={
        <Button variant="outline" size="small" icon={ReloadIcon} loading={query.isFetching} onClick={() => void query.refetch()}>
          Try again
        </Button>
      }
    >
      {query.error.message}
    </Alert>
  );
}

const loadEditor = () => import("./shared-description");
/** The editor is large. When the server has another one by now, the description can still be read. */
const SharedDescription = lazy(() => loadEditor().catch(() => ({ default: Reading })));

type Props = {
  user: User;
  slug: string;
  id: string;
  /** The ID of its project, whose people can be mentioned. */
  project: string;
  /** Whether nobody can change it, because the work item is archived. */
  readOnly: boolean;
  /** Where the page says what is in the way of writing. */
  bar: HTMLElement | null;
};

/**
 * The description of a work item, which everyone in the project can write at the same time. The copy
 * for reading is there at once, and the text itself comes when somebody sees the place.
 */
export function Description({ user, slug, id, project, readOnly, bar }: Props) {
  const place = usePlace(slug, id);
  const router = useRouter();
  const queryClient = useQueryClient();
  const stored = useQuery(descriptionQuery(slug, id)).data;
  const frame = useRef<HTMLDivElement>(null);
  const isSeen = useSeen(frame);
  const [isOpen, setOpen] = useState(false);
  const { text, snapshot, discard } = useSharedText(slug, isOpen ? place.owner : undefined, user);
  const [pressed, setPressed] = useState<Point>();
  const [asking, setAsking] = useState(false);
  const [hasWritten, setHasWritten] = useState(false);
  const { status, isLoaded, isSaved, isKept } = snapshot;
  if (isSeen && !readOnly && !isOpen) setOpen(true);
  // What somebody typed before it was archived stays until they know that it is not saved.
  if (readOnly && isOpen && isSaved) setOpen(false);
  if (!isSaved && !hasWritten) setHasWritten(true);

  // The connection takes about as long as the editor.
  useEffect(() => {
    if (isOpen) loadEditor().catch(() => {});
  }, [isOpen]);
  // Who may see what has changed, so the route decides what there is to see now.
  const checkAccess = useEffectEvent(() => void router.invalidate());
  useEffect(() => {
    if (status === "ended") checkAccess();
  }, [status]);

  useSaying(isSaved, () => {
    void loadAgain(queryClient, descriptionQuery(slug, id).queryKey);
    void loadAgain(queryClient, workItemKey(slug));
  });
  useUnsaved(!isSaved && !isKept && status !== "online");
  useWarning(!isSaved && !isKept);

  const isNewer = (stored?.schema_version ?? 0) > schemaVersion;
  const blocks = (stored?.content ?? []) as Block[];
  const isReachable = status === "online" || status === "offline";
  const isWaiting = !readOnly && !isNewer && stored?.content.length === 0 && (status === "connecting" || isReachable);
  const reading = isWaiting ? <p className="text-[14px] leading-[22px] text-muted-foreground">Add a description…</p> : <StoredDescription slug={slug} id={id} />;
  return (
    <div ref={frame} className="relative">
      {text && isLoaded && !isNewer ? (
        <Suspense fallback={reading}>
          <SharedDescription key={text.document.guid} place={place} project={project} blocks={blocks} shared={text} canEdit={!readOnly && snapshot.canWrite && isReachable} pressed={pressed} />
        </Suspense>
      ) : (
        // Whoever wants to write already gets the cursor there as soon as that works.
        <div onPointerUp={({ clientX, clientY }) => window.getSelection()?.isCollapsed !== false && setPressed({ left: clientX, top: clientY })} className={isWaiting ? "cursor-text" : ""}>
          {reading}
        </div>
      )}
      {hasWritten && isOpen && <span className="pointer-events-none absolute top-full right-0 flex h-8 items-center bg-background pl-2 text-[12px] text-muted-foreground">{stateOf(snapshot)}</span>}
      {bar && createPortal(isOpen && <StatusBar what="description" snapshot={snapshot} isArchived={false} onRetry={() => text?.retry()} onDiscard={() => setAsking(true)} />, bar)}
      {asking && (
        <Discard
          title="Discard your changes?"
          confirm="Discard"
          onConfirm={() => {
            setAsking(false);
            void discard();
          }}
          onClose={() => setAsking(false)}
        />
      )}
    </div>
  );
}

/** Whether the element has been in view, or almost. */
function useSeen(element: RefObject<HTMLElement | null>): boolean {
  const [isSeen, setSeen] = useState(false);
  useEffect(() => {
    if (isSeen) return;
    const observer = new IntersectionObserver((entries) => entries.some(({ isIntersecting }) => isIntersecting) && setSeen(true), { rootMargin: "200px" });
    observer.observe(element.current!);
    return () => observer.disconnect();
  }, [element, isSeen]);
  return isSeen;
}

const Skeleton = () => (
  <div aria-hidden className="flex flex-col gap-3 py-1.5">
    {["w-full", "w-11/12", "w-2/3"].map((width) => (
      <span key={width} className={`h-2.5 rounded-full bg-muted motion-safe:animate-pulse ${width}`} />
    ))}
  </div>
);
