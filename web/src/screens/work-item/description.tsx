import { type Block, schemaVersion } from "@pacetion/editor-schema";
import { plainText } from "@pacetion/editor-schema/convert";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { PencilEdit02Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { lazy, type ReactNode, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { api, ApiError, type StoredDocument } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { descriptionQuery, workItemKey } from "../../api/queries";
import { Button, Spinner } from "../../components/button";
import { useCopy } from "../../components/copy";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { knownNames, type TextPlace } from "../../editor/embeds";
import { ReadableText } from "./blocks";
import { Discard, useUnsaved } from "./unsaved";

/** The editor is large, and most people only read. */
const RichTextEditor = lazy(() => import("./editor"));

type Props = { slug: string; id: string; readOnly: boolean };

const usePlace = (slug: string, id: string) => useMemo((): TextPlace => ({ slug, owner: { type: "work_item", id } }), [slug, id]);

const blocksOf = (document: StoredDocument) => document.content as Block[];

/** The formatted text of a work item. It becomes an editor when somebody clicks on it. */
export function Description({ slug, id, readOnly }: Props) {
  const place = usePlace(slug, id);
  const query = useQuery(descriptionQuery(slug, id));
  // What the editor started with. Whatever is loaded later does not replace it.
  const [edited, setEdited] = useState<StoredDocument>();
  const button = useRef<HTMLButtonElement>(null);
  const returning = useRef(false);
  useEffect(() => {
    if (edited || !returning.current) return;
    returning.current = false;
    button.current?.focus();
  }, [edited]);

  const stored = query.data;
  if (!stored) {
    if (!query.error) return <Skeleton />;
    return (
      <Alert
        title="Couldn't load the description"
        action={
          <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void query.refetch()}>
            Try again
          </Button>
        }
      >
        {query.error.message}
      </Alert>
    );
  }
  if (edited) {
    return (
      <Editing
        key={edited.version}
        slug={slug}
        id={id}
        start={edited}
        stored={stored}
        onReload={setEdited}
        onClose={() => {
          returning.current = true;
          setEdited(undefined);
        }}
      />
    );
  }

  const isNewer = stored.schema_version > schemaVersion;
  const blocks = blocksOf(stored);
  const canEdit = !readOnly && !isNewer;
  const edit = () => setEdited(stored);
  if (blocks.length === 0) {
    return canEdit ? (
      <button ref={button} type="button" onClick={edit} className="-mx-2 -my-1 rounded-md px-2 py-1 text-left text-[14px] leading-[22px] text-muted-foreground hover:bg-accent">
        Add a description…
      </button>
    ) : null;
  }
  return (
    <div className="group relative">
      {/* Those who do not point at the text have the button. */}
      {/* oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions */}
      <div
        onClick={(event) => {
          // Links open, and text can be selected.
          const isUsed = (event.target as Element).closest("a") !== null || window.getSelection()?.isCollapsed === false;
          if (canEdit && !isUsed) edit();
        }}
        className={`flex flex-col gap-2.5 text-[14px] leading-[22px] break-words ${canEdit ? "cursor-text" : ""}`}
      >
        <ReadableText place={place} blocks={blocks} />
      </div>
      {canEdit && (
        <button
          ref={button}
          type="button"
          aria-label="Edit description"
          title="Edit description"
          onClick={edit}
          className="absolute -top-1 right-0 flex size-7 items-center justify-center rounded-md border border-border bg-background text-muted-foreground opacity-0 shadow-control group-hover:opacity-100 hover:bg-accent focus-visible:opacity-100"
        >
          <Icon icon={PencilEdit02Icon} size={14} />
        </button>
      )}
      {isNewer && !readOnly && (
        <Warning title="This page is older than the description" actions={<ReloadButton />}>
          Pacetion was updated since you opened it. Reload the page to edit the description.
        </Warning>
      )}
    </div>
  );
}

type EditingProps = Omit<Props, "readOnly"> & {
  start: StoredDocument;
  /** What the server has now. */
  stored: StoredDocument;
  /** Starts again with another version. */
  onReload: (latest: StoredDocument) => void;
  onClose: () => void;
};

function Editing({ slug, id, start, stored, onReload, onClose }: EditingProps) {
  const queryClient = useQueryClient();
  const place = usePlace(slug, id);
  const read = useRef<() => Block[]>(undefined);
  const [unsaved, setUnsaved] = useState(false);
  const [asking, setAsking] = useState(false);
  // From the moment of the click: the state of the mutation follows a little later.
  const [saving, setSaving] = useState(false);
  const { state: copied, copy } = useCopy();
  useUnsaved(unsaved);

  const save = useMutation({
    mutationFn: async (blocks: Block[]) => {
      const params = { path: { slug, owner_type: "work_item" as const, owner_id: id } };
      const body = { version: start.version, schema_version: schemaVersion, content: blocks };
      return (await api.PUT("/api/v1/workspaces/{slug}/documents/{owner_type}/{owner_id}", { params, body })).data!;
    },
    onSuccess: (saved) => {
      queryClient.setQueryData(descriptionQuery(slug, id).queryKey, saved);
      onClose();
      void loadAgain(queryClient, workItemKey(slug));
    },
    onError: (error) => {
      setSaving(false);
      if (!(error instanceof ApiError) || error.code !== "version_conflict") return;
      // Also for reading it, and for the next one who edits it here.
      const current = error.current as StoredDocument;
      queryClient.setQueryData(descriptionQuery(slug, id).queryKey, (known) => (known && known.version > current.version ? known : current));
    },
  });
  const { error } = save;
  const code = error instanceof ApiError ? error.code : undefined;
  // What somebody else saved comes with a signal, or with the answer that refuses this one.
  const latest = stored.version > start.version && !saving ? stored : undefined;
  const isOutdated = code === "editor_outdated";

  const submit = () => {
    if (saving || latest || isOutdated || !read.current) return;
    if (!unsaved) return onClose();
    setSaving(true);
    save.mutate(read.current());
  };
  const cancel = () => (unsaved ? setAsking(true) : onClose());
  const copyButton = (
    <Button variant="outline" size="small" onClick={() => read.current && copy(plainText(read.current(), knownNames(queryClient, place)))}>
      <span aria-live="polite">{{ idle: "Copy my text", copied: "Copied", failed: "Couldn't copy" }[copied]}</span>
    </Button>
  );
  const notice = latest ? (
    <Warning
      title={`${latest.updated_by?.name ?? "Someone"} changed this description while you were editing`}
      actions={
        <>
          <Button size="small" onClick={() => onReload(latest)}>
            Load latest
          </Button>
          {copyButton}
        </>
      }
    >
      Your text is not saved yet. Copy it if you need it, then load the latest version.
    </Warning>
  ) : isOutdated ? (
    <Warning
      title="This page is out of date"
      actions={
        <>
          <ReloadButton />
          {copyButton}
        </>
      }
    >
      Pacetion was updated since you opened it. Your text is not saved yet. Copy it, then reload the page.
    </Warning>
  ) : (
    error && <Alert title="Couldn't save the description">{(error instanceof ApiError && Object.values(error.fields)[0]) || error.message}</Alert>
  );
  return (
    <>
      <Suspense
        fallback={
          <div aria-busy className="flex flex-col gap-2.5 text-[14px] leading-[22px] break-words opacity-60">
            <ReadableText place={place} blocks={blocksOf(start)} />
            <Spinner />
          </div>
        }
      >
        <RichTextEditor
          label="Description"
          place={place}
          initial={blocksOf(start)}
          onReady={(next) => {
            read.current = next;
          }}
          onEdit={() => setUnsaved(true)}
          onSave={submit}
          saving={saving}
          notice={notice && <div className="px-2 pb-2">{notice}</div>}
        >
          <Button variant="ghost" size="small" disabled={saving} onClick={cancel}>
            Cancel
          </Button>
          <Button size="small" loading={saving} disabled={latest !== undefined || isOutdated} onClick={submit}>
            Save
          </Button>
        </RichTextEditor>
      </Suspense>
      {asking && <Discard title="Discard your changes?" confirm="Discard" onConfirm={onClose} onClose={() => setAsking(false)} />}
    </>
  );
}

const ReloadButton = () => (
  <Button size="small" onClick={() => window.location.reload()}>
    Reload page
  </Button>
);

/** Says next to the text why it cannot be saved. */
function Warning({ title, actions, children }: { title: string; actions: ReactNode; children: ReactNode }) {
  return (
    <div role="alert" className="mt-2.5 flex flex-col gap-2.5 rounded-lg border border-warning-border bg-warning-muted p-3.5">
      <p className="text-[13px] font-semibold break-words text-warning">{title}</p>
      <p className="text-[13px] leading-normal text-muted-foreground">{children}</p>
      <div className="flex flex-wrap gap-2">{actions}</div>
    </div>
  );
}

const Skeleton = () => (
  <div aria-hidden className="flex flex-col gap-3 py-1.5">
    {["w-full", "w-11/12", "w-2/3"].map((width) => (
      <span key={width} className={`h-2.5 rounded-full bg-muted motion-safe:animate-pulse ${width}`} />
    ))}
  </div>
);
