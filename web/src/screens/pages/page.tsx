import { NoteEditIcon, ReloadIcon } from "@hugeicons/core-free-icons";
import { type Block, schemaVersion } from "@pacetion/editor-schema";
import { plainText } from "@pacetion/editor-schema/convert";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { lazy, Suspense, useEffect, useEffectEvent, useMemo, useRef, useState } from "react";
import { api, type Page, type Project, type User, type Workspace } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { docsKey, pageQuery, pageTextQuery } from "../../api/queries";
import type { Snapshot } from "../../collab/shared-text";
import { useOthers, useSharedText } from "../../collab/use-shared-text";
import { AppShell } from "../../components/app-shell";
import { Avatar } from "../../components/avatar";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import type { TextPlace } from "../../editor/embeds";
import { shortTimeAgo } from "../../time";
import { InviteButton } from "../members/invite-button";
import { useAccessCheck } from "../members/table-parts";
import { ReadableText } from "../work-item/blocks";
import { Discard, UnsavedGuard, useUnsaved } from "../work-item/unsaved";
import { StatusBar } from "./bars";
import { PageBar } from "./page-bar";
import { PagesPanel } from "./panel";
import { Title, useTitle } from "./title";
import { untitled } from "./tree";

/** The text without its editor, for as long as that is on its way, or when it cannot come. */
const Reading = ({ place, blocks }: { place: TextPlace; blocks: Block[] }) => (
  <div className="flex flex-col gap-4 text-[15px] leading-[26px] break-words">
    <ReadableText place={place} blocks={blocks} />
  </div>
);

/** The editor is large. When the server has another one by now, the page can still be read. */
const PageText = lazy(() => import("./text").catch(() => ({ default: Reading })));

type Props = {
  user: User;
  workspace: Workspace;
  /** Missing when it is archived. */
  project: Project | undefined;
  id: string;
};

/** A page: a title and a text that everyone in the project can write at the same time. */
export function PageScreen(props: Props) {
  const query = useQuery(pageQuery(props.workspace.slug, props.id));
  useAccessCheck(query.error);
  // The route has loaded it.
  if (!query.data) return null;
  return (
    <UnsavedGuard>
      <OpenPage {...props} page={query.data} />
    </UnsavedGuard>
  );
}

/** How long the line below the title waits before it follows what somebody types here. */
const quiet = 20_000;

function OpenPage({ user, workspace, project, page }: Props & { page: Page }) {
  const { slug } = workspace;
  const place = { slug, project: page.project };
  const textPlace = useMemo((): TextPlace => ({ slug, owner: { type: "page", id: page.id } }), [slug, page.id]);
  const router = useRouter();
  const queryClient = useQueryClient();
  const { text, snapshot, discard } = useSharedText(slug, page.id, user);
  const others = useOthers(text, user.id);
  const stored = useQuery(pageTextQuery(slug, page.id));
  const [asking, setAsking] = useState(false);
  const focusText = useRef<() => void>(undefined);
  const { status, isLoaded, isSaved, isKept } = snapshot;
  const isArchived = page.project.archived_at !== undefined;
  const canEdit = page.can_edit && !isArchived;
  const isReachable = status === "online" || status === "connecting";
  const title = useTitle(slug, page, canEdit && status === "online");
  const canWrite = canEdit && isLoaded && snapshot.canWrite && (status === "online" || status === "offline");

  // Who may see what has changed, so the route decides what there is to see now.
  const checkAccess = useEffectEvent(() => void router.invalidate());
  const hasOtherProject = isArchived !== (project === undefined);
  useEffect(() => {
    if (status === "ended" || hasOtherProject) checkAccess();
  }, [status, hasOtherProject]);

  // For the list of those that were opened last. Nothing here waits for it.
  useEffect(() => {
    api.POST("/api/v1/workspaces/{slug}/pages/{page}/visit", { params: { path: { slug, page: page.id } } }).then(
      () => loadAgain(queryClient, docsKey(slug)),
      () => {},
    );
  }, [queryClient, slug, page.id]);

  useSaying(isSaved, () => {
    void loadAgain(queryClient, pageQuery(slug, page.id).queryKey);
    void loadAgain(queryClient, pageTextQuery(slug, page.id).queryKey);
  });
  useUnsaved((!isSaved && !isKept && status !== "online") || title.hasFailed);
  useWarning(!title.isSaved || (!isSaved && !isKept));

  const isNewer = (stored.data?.schema_version ?? 0) > schemaVersion;
  const blocks = (stored.data?.content ?? []) as Block[];
  const shared = isLoaded ? text : undefined;
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title="Pages"
      section="projects"
      {...(project && { project })}
      parent={<span className="max-w-60 truncate">{page.project.name}</span>}
      actions={<InviteButton workspace={workspace} />}
      banner={<StatusBar snapshot={snapshot} isArchived={isArchived} onRetry={() => text?.retry()} onDiscard={() => setAsking(true)} />}
    >
      <title>{`${title.value || untitled} · ${page.project.name} · Pacetion`}</title>
      <div className="flex min-h-0 flex-1">
        <PagesPanel place={place} current={page.id} />
        <div className="flex min-w-0 flex-1 flex-col">
          <PageBar
            place={place}
            id={page.id}
            title={title.value}
            canEdit={canEdit}
            state={canEdit ? stateOf(snapshot, title) : undefined}
            others={status === "online" ? others : []}
          />
          <div className="min-h-0 flex-1 overflow-y-auto px-4 md:px-6">
            <article className="mx-auto flex w-full max-w-[680px] flex-col pt-10 pb-40">
              <span className="mb-4 flex size-11 shrink-0 items-center justify-center rounded-[10px] bg-info-muted text-info">
                <Icon icon={NoteEditIcon} size={22} />
              </span>
              <Title title={title} canEdit={canEdit && isReachable} onLeave={() => focusText.current?.()} />
              <About page={page} blocks={blocks} />
              {stored.data || shared ? (
                isNewer ? (
                  <Reading place={textPlace} blocks={blocks} />
                ) : (
                  <Suspense fallback={<Reading place={textPlace} blocks={blocks} />}>
                    <PageText
                      place={textPlace}
                      project={page.project.id}
                      blocks={blocks}
                      shared={shared}
                      canEdit={canWrite}
                      onReady={(focus) => {
                        focusText.current = focus;
                      }}
                    />
                  </Suspense>
                )
              ) : stored.error ? (
                <Alert
                  title="Couldn't load the text"
                  action={
                    <Button variant="outline" size="small" icon={ReloadIcon} loading={stored.isFetching} onClick={() => void stored.refetch()}>
                      Try again
                    </Button>
                  }
                >
                  {stored.error.message}
                </Alert>
              ) : null}
            </article>
          </div>
        </div>
      </div>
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
    </AppShell>
  );
}

/** "Saved" is only said when the server has everything that was typed here. */
function stateOf({ status, isSaved, isKept }: Snapshot, title: ReturnType<typeof useTitle>): string {
  if (isSaved && title.isSaved) return "Saved";
  if (title.hasFailed || title.conflict || status === "too_large") return "Not saved";
  if (status === "online" || status === "connecting") return "Saving…";
  return isKept && title.isSaved ? "Saved in this browser" : "Not saved";
}

/** Words that somebody reads in a minute. */
const speed = 200;

function About({ page, blocks }: { page: Page; blocks: Block[] }) {
  const words = plainText(blocks).split(/\s+/).filter(Boolean).length;
  const isNew = words === 0 && page.title === "";
  const person = isNew ? page.created_by : page.edited_by;
  const parts = [
    person?.name,
    isNew ? `Created ${shortTimeAgo(page.created_at)}` : `Edited ${shortTimeAgo(page.edited_at)}`,
    words > 0 && `${Math.max(1, Math.round(words / speed))} min read`,
  ].filter(Boolean);
  return (
    <p className="mt-[15px] mb-4 flex min-h-[22px] items-center gap-2 text-[13px] text-muted-foreground">
      {person && <Avatar id={person.user_id} name={person.name} size={22} />}
      <span className="min-w-0 break-words">{parts.join(" · ")}</span>
    </p>
  );
}

/** Calls the function when something was saved, but not again and again while somebody types. */
function useSaying(isSaved: boolean, onSaved: () => void) {
  const saved = useEffectEvent(onSaved);
  const [wasUnsaved, setWasUnsaved] = useState(false);
  if (!isSaved && !wasUnsaved) setWasUnsaved(true);
  const last = useRef(0);
  useEffect(() => {
    if (!wasUnsaved || !isSaved) return;
    const timer = setTimeout(
      () => {
        last.current = Date.now();
        setWasUnsaved(false);
        saved();
      },
      Math.max(0, last.current + quiet - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [isSaved, wasUnsaved]);
}

/** Lets the browser ask before it closes the tab. */
function useWarning(active: boolean) {
  useEffect(() => {
    if (!active) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [active]);
}
