import { useEffect, useState } from "react";
import { api, ApiError, type Attachment } from "../../api/client";
import { sendAttachment } from "../../api/files";
import { useMaxFileSize } from "../../api/queries";
import { fileSize } from "../../file-size";

/** A file on its way to the server. */
export type Upload = {
  id: number;
  file: File;
  state: "waiting" | "sending" | "failed" | "done";
  /** How many bytes the server has. */
  sent: number;
  /** Why it failed. */
  problem?: string;
  /** Whether sending it again may work. */
  canRetry?: boolean;
  /** What it has become. */
  attachment?: Attachment;
};

/** More would only take turns on the same connection. */
const atOnce = 3;

let lastId = 0;

type Options = {
  slug: string;
  item: string;
  /** Keeps the files for a comment, so nobody sees them yet. */
  draft?: boolean;
  /** Called for every file that the server has. */
  onDone?: () => Promise<unknown>;
};

/** Sends files for a work item, a few at once. They stop when the page goes away. */
export function useUploads({ slug, item, draft = false, onDone }: Options) {
  const limit = useMaxFileSize();
  const [uploads, setUploads] = useState<Upload[]>([]);
  const [arrived, setArrived] = useState("");
  // `waiting` has those that take the next free place, `sending` how to stop the others.
  const [line] = useState(() => ({ waiting: new Map<number, Upload>(), sending: new Map<number, () => void>() }));
  const change = (id: number, next: Partial<Upload>) => setUploads((now) => now.map((upload) => (upload.id === id ? { ...upload, ...next } : upload)));
  const forget = (id: number) => setUploads((now) => now.filter((upload) => upload.id !== id));

  const send = async ({ id, file }: Upload) => {
    const { done, stop } = sendAttachment(slug, item, file, draft, (sent) => change(id, { sent: Math.min(sent, file.size) }));
    line.sending.set(id, stop);
    change(id, { state: "sending" });
    let result: Partial<Upload>;
    try {
      const attachment = await done;
      result = { state: "done", attachment };
      setArrived(`${attachment.name} is uploaded.`);
    } catch (error) {
      result = { state: "failed", ...explain(error) };
    }
    line.sending.delete(id);
    change(id, result);
    fill();
    if (draft || !result.attachment) return;
    await onDone?.();
    forget(id); // the page has loaded it
  };
  const fill = () => {
    for (const [id, upload] of line.waiting) {
      if (line.sending.size >= atOnce) return;
      line.waiting.delete(id);
      void send(upload);
    }
  };
  useEffect(
    () => () => {
      for (const stop of line.sending.values()) stop();
      line.sending.clear();
      line.waiting.clear();
    },
    [line],
  );

  const add = (files: Iterable<File>, folders: ReadonlySet<File> = new Set()) => {
    const added = Array.from(files, (file): Upload => {
      const upload: Upload = { id: ++lastId, file, state: "waiting", sent: 0 };
      if (folders.has(file)) return { ...upload, state: "failed", problem: "Folders can't be attached. Choose the files in it." };
      return limit !== undefined && file.size > limit ? { ...upload, state: "failed", problem: tooLarge(limit) } : upload;
    });
    setUploads((now) => [...now, ...added]);
    for (const upload of added) if (upload.state === "waiting") line.waiting.set(upload.id, upload);
    fill();
  };
  return {
    uploads,
    limit,
    /** What happened last, for people who do not see the rows. */
    arrived,
    /** Whether some of them are on their way. */
    isSending: uploads.some(({ state }) => state === "waiting" || state === "sending"),
    hasFailed: uploads.some(({ state }) => state === "failed"),
    add,
    addFrom: (transfer: DataTransfer) => add(...filesIn(transfer)),
    retry: (upload: Upload) => {
      change(upload.id, { state: "waiting", sent: 0 });
      line.waiting.set(upload.id, upload);
      fill();
    },
    /** Cancels a file, or takes it out again. */
    remove: ({ id, attachment }: Upload) => {
      line.sending.get(id)?.();
      line.sending.delete(id);
      line.waiting.delete(id);
      forget(id);
      fill();
      // If that fails, the server deletes it after some days, because no comment has it.
      if (draft && attachment) api.DELETE("/api/v1/workspaces/{slug}/attachments/{attachment}", { params: { path: { slug, attachment: attachment.id } } }).catch(() => {});
    },
    /** Forgets those that a comment has now. */
    clear: () => setUploads([]),
  };
}

export const tooLarge = (limit: number) => `This file is larger than ${fileSize(limit)}`;

/** Refusals that stay the same however often somebody tries. */
const finalStatuses = new Set([401, 403, 404, 413, 422]);

export function explain(error: unknown): Pick<Upload, "problem" | "canRetry"> {
  if (!(error instanceof ApiError)) return { problem: "Something went wrong.", canRetry: true };
  // Something in front of Pacetion may allow less, and does not say so.
  const problem = error.status === 413 && error.code !== "file_too_large" ? "The server refuses files of this size." : error.message;
  return { problem, canRetry: !finalStatuses.has(error.status) };
}

/** The files in what somebody dropped or pasted, and which of them are folders, whose content the browser does not send. */
export function filesIn(transfer: DataTransfer): [File[], Set<File>] {
  const files: File[] = [];
  const folders = new Set<File>();
  for (const item of transfer.items) {
    const file = item.kind === "file" && item.getAsFile();
    if (!file) continue;
    files.push(file);
    if (item.webkitGetAsEntry?.()?.isDirectory) folders.add(file);
  }
  return [files, folders];
}

/** Whether something that is dragged or pasted has files, and no text that somebody would rather have. */
export const hasFiles = (transfer: DataTransfer | null): transfer is DataTransfer => transfer !== null && transfer.types.includes("Files") && !transfer.types.includes("text/plain");
