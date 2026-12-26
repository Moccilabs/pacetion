import { createExtension } from "@blocknote/core";
import { Cancel01Icon } from "@hugeicons/core-free-icons";
import type { Block } from "@pacetion/editor-schema";
import { type EditorState, Plugin } from "prosemirror-state";
import { Decoration, DecorationSet } from "prosemirror-view";
import { useEffect, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { sendAttachment, sendPageFile } from "../api/files";
import { useMaxFileSize } from "../api/queries";
import { Button } from "../components/button";
import { Icon } from "../components/icon";
import type { TextPlace } from "./embeds";
import type { Editor } from "./toolbar";
import { useUnsaved } from "../screens/work-item/unsaved";
import { explain, tooLarge } from "../screens/work-item/uploads";

/** Where an image goes: next to the block with this ID. The text may change while the file is on its way. */
type Spot = { block: string; side: "before" | "after" };

type Upload = {
  id: number;
  file: File;
  spot: Spot;
  /** Stands in the text for as long as the image does not. */
  dom: HTMLElement;
  state: "waiting" | "sending" | "failed";
  sent: number;
  problem?: string | undefined;
  canRetry?: boolean | undefined;
};

/** What browsers show, and the server takes. */
const kinds = new Set(["image/png", "image/jpeg", "image/gif", "image/webp"]);
export const imageTypes = [...kinds].join(",");

let lastId = 0;

/** The images that are on their way into a text. They are sent one after the other, and stand there in their order. */
export class ImageUploads {
  editor: Editor | undefined;
  /** Whether the text can be changed now. */
  #canEdit = false;
  #limit: number | undefined;
  /** What happened last, for people who do not see it. */
  said = "";
  readonly #place: TextPlace;
  #all: readonly Upload[] = [];
  #stop: { id: number; stop: () => void } | undefined;
  readonly #listeners = new Set<() => void>();

  constructor(place: TextPlace) {
    this.#place = place;
  }

  /** Shows them in the text of this browser only. */
  readonly extension = createExtension({
    key: "imageUploads",
    prosemirrorPlugins: [
      new Plugin({
        props: {
          decorations: (state) =>
            DecorationSet.create(
              state.doc,
              this.#all.map(({ id, spot, dom }) => Decoration.widget(positionOf(state, spot), dom, { key: `upload-${id}`, side: spot.side === "before" ? -1 : 1, stopEvent: () => true, ignoreSelection: true })),
            ),
        },
      }),
    ],
  });

  readonly subscribe = (listener: () => void) => {
    this.#listeners.add(listener);
    return () => void this.#listeners.delete(listener);
  };
  readonly all = () => this.#all;

  /** What the page knows and may do now. */
  allow(canEdit: boolean, limit: number | undefined): void {
    this.#canEdit = canEdit;
    this.#limit = limit;
  }
  add(files: Iterable<File>, spot: Spot, folders: ReadonlySet<File> = new Set()): void {
    const added = Array.from(files, (file): Upload => {
      const dom = document.createElement("div");
      dom.contentEditable = "false";
      const upload: Upload = { id: ++lastId, file, spot, dom, state: "waiting", sent: 0 };
      const problem = this.#problemOf(file, folders.has(file));
      return problem ? { ...upload, state: "failed", problem } : upload;
    });
    this.#set([...this.#all, ...added]);
    this.#next();
  }
  retry(id: number): void {
    this.#change(id, { state: "waiting", sent: 0, problem: undefined });
    this.#next();
    this.editor?.focus();
  }
  /** Cancels an image, or takes away what is left of one that failed. The button goes, so the text gets the focus back. */
  remove(id: number): void {
    if (this.#stop?.id === id) {
      this.#stop.stop();
      this.#stop = undefined;
    }
    this.#set(this.#all.filter((upload) => upload.id !== id));
    this.#next();
    this.editor?.focus();
  }
  /** For when the page goes away. */
  stop(): void {
    this.#stop?.stop();
    this.#stop = undefined;
    this.#all = [];
  }

  #problemOf(file: File, isFolder: boolean): string | undefined {
    if (isFolder || (file.type && !kinds.has(file.type))) return "This file is no image. Choose a PNG, JPEG, GIF or WebP image.";
    return this.#limit !== undefined && file.size > this.#limit ? `${tooLarge(this.#limit)}.` : undefined;
  }

  #next(): void {
    const upload = this.#all.find(({ state }) => state === "waiting");
    if (upload && !this.#stop) void this.#send(upload);
  }
  async #send({ id, file }: Upload): Promise<void> {
    const { slug, owner } = this.#place;
    const progress = (sent: number) => this.#change(id, { sent: Math.min(sent, file.size) });
    // The images of a work item are attachments like its other files.
    const { done, stop } = owner.type === "page" ? sendPageFile(slug, owner.id, file, progress) : sendAttachment(slug, owner.id, file, false, progress);
    this.#stop = { id, stop };
    this.#change(id, { state: "sending" });
    try {
      this.#insert(id, await done);
    } catch (error) {
      this.#change(id, { state: "failed", ...explain(error) });
    }
    this.#stop = undefined;
    this.#next();
  }
  #insert(id: number, { id: file, name }: { id: string; name: string }): void {
    const { editor } = this;
    const upload = this.#all.find((one) => one.id === id);
    if (!editor || !upload) return;
    if (!this.#canEdit) return this.#change(id, { state: "failed", problem: "The text can’t be changed now.", canRetry: true });
    const { block, side } = upload.spot;
    const isThere = editor.getBlock(block) !== undefined;
    this.said = `${name} is in the text.`;
    this.#set(this.#all.filter((one) => one !== upload));
    const [image] = editor.insertBlocks([{ type: "image", props: { file, name } }], isThere ? block : editor.document.at(-1)!.id, isThere ? side : "after");
    // The next ones go below this one.
    this.#set(this.#all.map((one) => (one.spot.block === block && side === "after" ? { ...one, spot: { block: image!.id, side } } : one)));
  }

  #change(id: number, next: Partial<Upload>): void {
    this.#set(this.#all.map((upload) => (upload.id === id ? { ...upload, ...next } : upload)));
  }
  #set(next: readonly Upload[]): void {
    this.#all = next;
    // The editor looks for the places again.
    const view = this.editor?.prosemirrorView;
    if (view) view.dispatch(view.state.tr.setMeta("addToHistory", false));
    this.#listeners.forEach((listener) => listener());
  }
}

/** Where the block of a spot begins or ends, and the end of the text when it is gone. */
function positionOf({ doc }: EditorState, { block, side }: Spot): number {
  let found: number | undefined;
  doc.descendants((node, pos) => {
    if (found === undefined && node.attrs.id === block) found = side === "before" ? pos : pos + node.nodeSize;
    return found === undefined && !node.isTextblock;
  });
  return found ?? doc.content.size - 1;
}

/** Where an image goes that somebody puts at this block: an empty line stays below it, to go on writing. */
export function spotAt({ id, type, content, children }: { id: string; type: string; content?: unknown; children: unknown[] }): Spot {
  const isEmpty = type === "paragraph" && (content as Block["content"] as unknown[]).length === 0 && children.length === 0;
  return { block: id, side: isEmpty ? "before" : "after" };
}

/** Shows how far the images are. */
export function UploadingImages({ uploads, canEdit }: { uploads: ImageUploads; canEdit: boolean }) {
  const all = useSyncExternalStore(uploads.subscribe, uploads.all);
  const limit = useMaxFileSize();
  useEffect(() => uploads.allow(canEdit, limit), [uploads, limit, canEdit]);
  useUnsaved(
    all.some(({ state }) => state !== "failed"),
    "files",
  );
  return (
    <>
      <output className="sr-only">{uploads.said}</output>
      {all.map((upload) => createPortal(<Placeholder upload={upload} onRetry={() => uploads.retry(upload.id)} onRemove={() => uploads.remove(upload.id)} />, upload.dom, upload.id))}
    </>
  );
}

function Placeholder({ upload: { file, state, sent, problem, canRetry }, onRetry, onRemove }: { upload: Upload; onRetry: () => void; onRemove: () => void }) {
  const percent = file.size === 0 ? 0 : Math.floor((100 * sent) / file.size);
  return (
    <div className="group relative my-2.5 flex min-h-[180px] flex-col items-center justify-center gap-2.5 rounded-xl border border-border bg-muted px-4 py-3 text-center text-[13px] leading-5">
      <p className="max-w-full truncate font-medium text-foreground">{file.name}</p>
      {state === "failed" ? (
        <>
          <p role="alert" className="text-destructive">
            {problem}
          </p>
          <div className="flex gap-2">
            {canRetry && (
              <Button variant="outline" size="tiny" onClick={onRetry}>
                Try again
              </Button>
            )}
            <Button variant="outline" size="tiny" onClick={onRemove}>
              Remove
            </Button>
          </div>
        </>
      ) : (
        <>
          {/* The native element cannot be styled the same way in all browsers. */}
          {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role */}
          <span role="progressbar" aria-label={`Uploading ${file.name}`} aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100} className="h-1.5 w-[220px] max-w-full overflow-hidden rounded-full bg-border">
            <span className="block h-full rounded-full bg-primary transition-[width] duration-300" style={{ width: `${percent}%` }} />
          </span>
          <p className="text-[12px] text-muted-foreground">{state === "sending" ? `Uploading, ${percent}%` : "Waiting"}</p>
          <button
            type="button"
            aria-label={`Cancel ${file.name}`}
            title="Cancel"
            onClick={onRemove}
            className="absolute top-2 right-2 flex size-7 items-center justify-center rounded-md text-muted-foreground opacity-0 group-hover:opacity-100 hover:bg-accent focus-visible:opacity-100 pointer-coarse:opacity-100"
          >
            <Icon icon={Cancel01Icon} size={14} />
          </button>
        </>
      )}
    </div>
  );
}
