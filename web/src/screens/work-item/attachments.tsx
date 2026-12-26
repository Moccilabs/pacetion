import { Attachment01Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { useQueryClient } from "@tanstack/react-query";
import { useRef } from "react";
import { loadAgain } from "../../api/load-again";
import { useAttachments, workItemKey } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { useDemo } from "../../demo";
import { fileSize } from "../../file-size";
import { AttachedFile, FileInput, UploadRow, useDrop, useNoStrayDrops, usePagePaste } from "./files";
import { useUnsaved } from "./unsaved";
import { useUploads } from "./uploads";

/** The files of a work item, and the place to add more. */
export function Attachments({ slug, id, readOnly }: { slug: string; id: string; readOnly: boolean }) {
  const queryClient = useQueryClient();
  const canAdd = !useDemo() && !readOnly;
  const { items, error, isComplete } = useAttachments(slug, id);
  const uploads = useUploads({ slug, item: id, onDone: () => loadAgain(queryClient, workItemKey(slug, id)) });
  useUnsaved(uploads.isSending, "files");
  const { over, handlers } = useDrop(uploads, canAdd);
  usePagePaste(uploads, canAdd);
  useNoStrayDrops();
  const input = useRef<HTMLInputElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  // Those that the list below has already.
  const known = new Set(items.map((file) => file.id));
  const pending = uploads.uploads.filter(({ attachment }) => !attachment || !known.has(attachment.id));

  if (!canAdd && isComplete && items.length === 0 && pending.length === 0) return null;
  return (
    <section aria-labelledby="attachments" className="flex flex-col gap-3" {...handlers}>
      <div className="flex items-center gap-2.5">
        <h2 id="attachments" className="text-[15px] leading-[normal] font-semibold">
          Attachments
        </h2>
        {items.length > 0 && <span className="text-[13px] text-muted-foreground">{items.length}</span>}
      </div>
      {error && (
        <Alert
          title="Couldn't load the attachments"
          action={
            <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void queryClient.refetchQueries({ queryKey: [...workItemKey(slug, id), "attachments"] })}>
              Try again
            </Button>
          }
        >
          {error.message}
        </Alert>
      )}
      <div className="flex flex-col gap-2">
        <ul aria-label="Attachments" aria-busy={!isComplete && !error} className="flex flex-col gap-2 empty:hidden">
          {items.map((file) => (
            <AttachedFile key={file.id} slug={slug} file={file} readOnly={readOnly} />
          ))}
          {pending.map((upload) => (
            <UploadRow
              key={upload.id}
              upload={upload}
              onRetry={() => uploads.retry(upload)}
              onRemove={() => {
                uploads.remove(upload);
                button.current?.focus(); // its own button is gone
              }}
            />
          ))}
        </ul>
        <output className="sr-only">{uploads.arrived}</output>
        {canAdd && (
          <>
            <FileInput input={input} onChoose={uploads.add} />
            <button
              ref={button}
              type="button"
              onClick={() => input.current?.click()}
              className={`flex min-h-16 items-center justify-center gap-2 rounded-lg border px-3 text-[13px] text-muted-foreground transition-colors duration-150 ${over ? "border-ring bg-accent" : "border-border bg-sidebar hover:bg-accent"}`}
            >
              <Icon icon={Attachment01Icon} size={14} />
              <span className="text-balance">
                Drop files here or choose them.
                {uploads.limit !== undefined && ` Up to ${fileSize(uploads.limit)} each.`}
              </span>
            </button>
          </>
        )}
      </div>
    </section>
  );
}
