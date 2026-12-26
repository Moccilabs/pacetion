import { Delete02Icon, Download01Icon, File01Icon } from "@hugeicons/core-free-icons";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type ChangeEvent, type ClipboardEvent, type DragEvent, type ReactNode, type RefObject, useEffect, useEffectEvent, useState } from "react";
import { api, ApiError, type Attachment } from "../../api/client";
import { attachmentUrl } from "../../api/files";
import { loadAgain } from "../../api/load-again";
import { workItemKey } from "../../api/queries";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { Modal, ModalActions } from "../../components/modal";
import { fileSize } from "../../file-size";
import { hasFiles, type Upload, type useUploads } from "./uploads";

type Uploads = ReturnType<typeof useUploads>;

type RowProps = {
  name: ReactNode;
  /** The size, or how far the upload is. */
  about: ReactNode;
  failed?: boolean;
  /** Smaller and without an icon, for comments. */
  compact?: boolean;
  /** The controls at the right. */
  children?: ReactNode;
};

function FileRow({ name, about, failed = false, compact = false, children }: RowProps) {
  return (
    <li className={`flex items-center gap-3 border bg-background ${compact ? "min-h-12 rounded-md px-3 py-1" : "min-h-14 rounded-lg px-3.5 py-1.5"} ${failed ? "border-destructive" : "border-border"}`}>
      {!compact && <Icon icon={File01Icon} size={20} className="text-muted-foreground" />}
      <div className={`flex min-w-0 flex-1 flex-col leading-[normal] ${compact ? "gap-0.5" : "gap-1"}`}>
        <span className="truncate text-[13px] font-medium">{name}</span>
        {about}
      </div>
      <div className="flex shrink-0 items-center gap-1">{children}</div>
    </li>
  );
}

const aboutClass = "text-[12px] text-muted-foreground";

type AttachedProps = { slug: string; file: Attachment; compact?: boolean; readOnly: boolean };

/** A file that the server has, for saving it. */
export function AttachedFile({ slug, file, compact = false, readOnly }: AttachedProps) {
  const url = attachmentUrl(slug, file.id);
  const size = fileSize(file.size);
  return (
    <FileRow
      compact={compact}
      name={
        file.is_image ? (
          <a href={url} target="_blank" rel="noopener" title={file.name} className="rounded-[2px] hover:underline">
            {file.name}
          </a>
        ) : (
          <span title={file.name}>{file.name}</span>
        )
      }
      about={<span className={`truncate ${aboutClass}`}>{compact ? size : `${size} · ${file.uploaded_by?.name ?? "Someone"}`}</span>}
    >
      <a href={url} download={file.name} aria-label={`Download ${file.name}`} className={buttonClass({ variant: "ghost", size: compact ? "tiny" : "small" })}>
        Download
      </a>
      {file.can_delete && !readOnly && <DeleteFile slug={slug} file={file} className="-mr-1.5 text-muted-foreground hover:bg-accent" />}
    </FileRow>
  );
}

const iconButton = "flex size-7 shrink-0 items-center justify-center rounded-md";

function DeleteFile({ slug, file, className }: { slug: string; file: Attachment; className: string }) {
  const queryClient = useQueryClient();
  const [asking, setAsking] = useState(false);
  const remove = useMutation({
    mutationFn: async () => {
      try {
        await api.DELETE("/api/v1/workspaces/{slug}/attachments/{attachment}", { params: { path: { slug, attachment: file.id } } });
      } catch (error) {
        // Somebody else was faster.
        if (!(error instanceof ApiError && error.status === 404)) throw error;
      }
    },
    // The row goes, and this with it.
    onSuccess: () => loadAgain(queryClient, workItemKey(slug)),
  });
  return (
    <>
      <button type="button" aria-label={`Delete ${file.name}`} title="Delete" onClick={() => setAsking(true)} className={`${iconButton} ${className}`}>
        <Icon icon={Delete02Icon} size={14} />
      </button>
      {asking && (
        <Modal compact title="Delete this file?" description={`${file.name} is gone for everyone, and can't be restored.`} onClose={() => setAsking(false)}>
          {remove.error && <Alert title="Couldn't delete the file">{remove.error.message}</Alert>}
          <ModalActions>
            <Button variant="outline" onClick={() => setAsking(false)}>
              Cancel
            </Button>
            <Button variant="destructive" loading={remove.isPending || remove.isSuccess} onClick={() => remove.mutate()}>
              Delete
            </Button>
          </ModalActions>
        </Modal>
      )}
    </>
  );
}

/** The files of a comment: images to look at, and rows for all others. */
export function CommentFiles({ slug, files, readOnly }: { slug: string; files: Attachment[]; readOnly: boolean }) {
  if (files.length === 0) return null;
  return (
    <ul aria-label="Files" className="mt-1 flex flex-col gap-2.5">
      {files.map((file) => (
        <CommentFile key={file.id} slug={slug} file={file} readOnly={readOnly} />
      ))}
    </ul>
  );
}

function CommentFile({ slug, file, readOnly }: AttachedProps) {
  const [broken, setBroken] = useState(false);
  if (!file.is_image || broken) return <AttachedFile slug={slug} file={file} compact readOnly={readOnly} />;
  const url = attachmentUrl(slug, file.id);
  const control = "border border-border bg-background shadow-control hover:bg-accent";
  return (
    <li className="group relative h-[180px] w-80 max-w-full">
      <a href={url} target="_blank" rel="noopener" title={file.name} className="block size-full overflow-hidden rounded-md border border-border bg-muted">
        <img src={url} alt={file.name} loading="lazy" decoding="async" onError={() => setBroken(true)} className="size-full object-contain text-[13px] text-muted-foreground" />
      </a>
      {/* A touch cannot point at the image without opening it. */}
      <div className="absolute top-2 right-2 flex gap-1 opacity-0 transition-opacity duration-150 group-focus-within:opacity-100 group-hover:opacity-100 pointer-coarse:opacity-100">
        <a href={url} download={file.name} aria-label={`Download ${file.name}`} title="Download" className={`${iconButton} ${control}`}>
          <Icon icon={Download01Icon} size={14} />
        </a>
        {file.can_delete && !readOnly && <DeleteFile slug={slug} file={file} className={control} />}
      </div>
    </li>
  );
}

type UploadProps = {
  upload: Upload;
  compact?: boolean;
  disabled?: boolean;
  onRetry: () => void;
  onRemove: () => void;
};

/** A file on its way, or one that waits for its comment. */
export function UploadRow({ upload: { file, state, sent, problem, canRetry }, compact = false, disabled = false, onRetry, onRemove }: UploadProps) {
  const size = fileSize(file.size);
  const percent = file.size === 0 ? 0 : Math.floor((100 * sent) / file.size);
  const button = (label: string, onClick: () => void) => (
    <Button variant="ghost" size={compact ? "tiny" : "small"} aria-label={`${label}: ${file.name}`} disabled={disabled} onClick={onClick}>
      {label}
    </Button>
  );
  const isOnItsWay = state === "waiting" || state === "sending";
  return (
    <FileRow
      compact={compact}
      failed={state === "failed"}
      name={<span title={file.name}>{file.name}</span>}
      about={
        state === "failed" ? (
          <span role="alert" className="text-[12px] text-destructive">
            {problem}
          </span>
        ) : (
          <span className={aboutClass}>{state === "sending" ? `${percent}% of ${size}` : state === "waiting" ? `${size}, waiting` : size}</span>
        )
      }
    >
      {isOnItsWay && (
        // The native element cannot be styled the same way in all browsers.
        // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
        <span role="progressbar" aria-label={`Uploading ${file.name}`} aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100} className={`mr-2 h-1.5 overflow-hidden rounded-full bg-muted max-lg:w-14 ${compact ? "w-[120px]" : "w-40"}`}>
          <span className="block h-full rounded-full bg-chart-1 transition-[width] duration-300" style={{ width: `${percent}%` }} />
        </span>
      )}
      {isOnItsWay && button("Cancel", onRemove)}
      {state === "failed" && canRetry && button("Try again", onRetry)}
      {state === "failed" && !compact && button("Dismiss", onRemove)}
      {compact && !isOnItsWay && button("Remove", onRemove)}
    </FileRow>
  );
}

/** The field of the browser for choosing files, which a button opens. */
export function FileInput({ input, onChoose }: { input: RefObject<HTMLInputElement | null>; onChoose: (files: FileList) => void }) {
  const choose = (event: ChangeEvent<HTMLInputElement>) => {
    if (event.target.files) onChoose(event.target.files);
    // So that the same file can be chosen again.
    event.target.value = "";
  };
  return <input ref={input} type="file" multiple hidden aria-label="Files" onChange={choose} />;
}

/** Handlers for an element that takes files which somebody drops or pastes there. `over` is true while files are above it. */
export function useDrop({ addFrom }: Uploads, active: boolean) {
  const [over, setOver] = useState(false);
  if (!active) return { over: false, handlers: {} };
  return {
    over,
    handlers: {
      onDragOver: (event: DragEvent) => {
        if (!event.dataTransfer.types.includes("Files")) return;
        event.preventDefault();
        setOver(true);
      },
      onDragLeave: (event: DragEvent) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOver(false);
      },
      onDrop: (event: DragEvent) => {
        setOver(false);
        if (!event.dataTransfer.types.includes("Files")) return;
        event.preventDefault();
        addFrom(event.dataTransfer);
      },
      onPaste: (event: ClipboardEvent) => {
        if (event.defaultPrevented || !hasFiles(event.clipboardData)) return;
        event.preventDefault();
        addFrom(event.clipboardData);
      },
    },
  };
}

/** Takes what somebody pastes while no field has the focus. */
export function usePagePaste({ addFrom }: Uploads, active: boolean) {
  const paste = useEffectEvent((event: globalThis.ClipboardEvent) => {
    if (event.defaultPrevented || !hasFiles(event.clipboardData)) return;
    const target = event.target instanceof Element ? event.target : null;
    if (target?.closest("input, textarea, [contenteditable=true]") || document.querySelector("dialog[open]")) return;
    event.preventDefault();
    addFrom(event.clipboardData);
  });
  useEffect(() => {
    if (!active) return;
    const listen = (event: globalThis.ClipboardEvent) => paste(event);
    document.addEventListener("paste", listen);
    return () => document.removeEventListener("paste", listen);
  }, [active]);
}

/** Browsers open a file that somebody drops next to the right place, and leave the page for that. */
export function useNoStrayDrops() {
  useEffect(() => {
    const refuse = (event: globalThis.DragEvent) => {
      if (event.defaultPrevented || !event.dataTransfer?.types.includes("Files")) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = "none";
    };
    window.addEventListener("dragover", refuse);
    window.addEventListener("drop", refuse);
    return () => {
      window.removeEventListener("dragover", refuse);
      window.removeEventListener("drop", refuse);
    };
  }, []);
}
