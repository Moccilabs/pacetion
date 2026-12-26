import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { api, ApiError, type Page } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { pageQuery, pagesKey } from "../../api/queries";
import { Button } from "../../components/button";
import { Notice } from "../../components/feedback";
import { useToast } from "../../components/toast";
import { useAccessCheck } from "../members/table-parts";
import { untitled } from "./panel";

/** Milliseconds without a key after which the title is saved, and after which it is tried again. */
const pause = 800;
const tryAgainAfter = 5000;

type Draft = {
  title: string;
  /** The version that somebody started to change. */
  version: number;
  /** The server has it. It only differs in the spaces at the end, which somebody may still need. */
  isSent?: boolean;
};

/** Saves the title a moment after the last key. `canSave` is false while the server cannot be reached. */
export function useTitle(slug: string, page: Page, canSave: boolean) {
  const queryClient = useQueryClient();
  const showToast = useToast();
  const [draft, setDraft] = useState<Draft>();
  const [conflict, setConflict] = useState<Page>();
  const last = useRef<Promise<Page>>(undefined);

  const send = async ({ title, version }: Draft): Promise<Page> => {
    last.current = api
      .PATCH("/api/v1/workspaces/{slug}/pages/{page}", { params: { path: { slug, page: page.id } }, body: { title: title.trim(), version } })
      .then(({ data }) => data!);
    const saved = await last.current;
    queryClient.setQueryData(pageQuery(slug, page.id).queryKey, saved);
    void loadAgain(queryClient, [...pagesKey(slug), "list"]);
    return saved;
  };
  const save = useMutation({
    mutationFn: send,
    onSuccess: ({ title, version }, sent) =>
      setDraft((now) => {
        if (!now || now.title === title) return undefined;
        // Somebody may have typed on in the meantime.
        return { title: now.title, version, ...(now.title === sent.title && { isSent: true }) };
      }),
    onError: (error) => {
      if (error instanceof ApiError && error.code === "version_conflict") setConflict(error.current as Page);
    },
  });
  const { error, isPending, mutate } = save;
  useAccessCheck(error);
  const isRefused = error instanceof ApiError && error.status >= 400 && error.status < 500;
  const isUnsaved = draft !== undefined && !draft.isSent;
  const isReady = isUnsaved && canSave && !isPending && !isRefused;

  useEffect(() => {
    if (!isReady) return;
    const timer = setTimeout(() => mutate(draft), error ? tryAgainAfter : pause);
    return () => clearTimeout(timer);
  }, [draft, isReady, error, mutate]);

  /** Does not wait any longer, because somebody goes on with something else. */
  const flush = () => {
    if (isReady) mutate(draft);
    else if (draft?.isSent) setDraft(undefined);
  };
  const leave = useEffectEvent(async () => {
    if (!isUnsaved || isRefused) return;
    const before = isPending ? await last.current!.catch(() => undefined) : undefined;
    if (before?.title === draft.title.trim()) return;
    await send({ title: draft.title, version: before?.version ?? draft.version }).catch(({ message }: Error) =>
      showToast({ title: "Couldn't save the title", description: message, failed: true }),
    );
  });
  useEffect(() => () => void leave(), []);

  const change = (title: string) => {
    if (isRefused && !conflict) save.reset();
    setDraft((now) => ({ title, version: now?.version ?? page.version }));
  };
  return {
    value: draft?.title ?? page.title,
    change,
    flush,
    isSaved: !isUnsaved,
    /** Whether the last try did not work. */
    hasFailed: isUnsaved && error !== null && !conflict,
    refusal: isRefused && !conflict ? (Object.values(error.fields)[0] ?? error.message) : undefined,
    conflict,
    /** Keeps the own title, or takes the one that somebody else wrote. */
    resolve: (choice: "mine" | "theirs") => {
      queryClient.setQueryData(pageQuery(slug, page.id).queryKey, conflict!);
      setConflict(undefined);
      save.reset();
      setDraft((now) => (choice === "mine" && now ? { title: now.title, version: conflict!.version } : undefined));
    },
  };
}

type Props = {
  title: ReturnType<typeof useTitle>;
  canEdit: boolean;
  /** Goes on with the text. */
  onLeave: () => void;
};

export function Title({ title, canEdit, onLeave }: Props) {
  const field = useRef<HTMLTextAreaElement>(null);
  // A page without a title was just made, or waits for one.
  const start = useEffectEvent(() => {
    if (canEdit && title.value === "") field.current!.focus();
  });
  useEffect(() => start(), []);
  return (
    <>
      <h1 className="sr-only">{title.value || untitled}</h1>
      <textarea
        ref={field}
        aria-label="Title"
        aria-invalid={title.refusal !== undefined}
        rows={1}
        maxLength={255}
        placeholder={untitled}
        value={title.value}
        readOnly={!canEdit}
        // One line that can wrap: a title has no line breaks.
        onChange={(event) => title.change(event.target.value.replace(/[\p{Cc}]+/gu, " "))}
        onBlur={title.flush}
        onKeyDown={(event) => {
          if (event.key !== "Enter" || event.nativeEvent.isComposing) return;
          event.preventDefault();
          onLeave();
        }}
        className="field-sizing-content w-full resize-none bg-transparent text-[20px] leading-7 font-bold tracking-[-0.4px] break-words outline-none placeholder:text-muted-foreground md:text-[36px] md:leading-11 md:tracking-[-0.9px]"
      />
      <p role="alert" className="text-[13px] text-destructive empty:hidden">
        {title.refusal}
      </p>
      {title.conflict && (
        <Notice
          title={`${title.conflict.edited_by?.name ?? "Someone"} changed the title while you were typing`}
          action={
            <div className="flex gap-2">
              <Button variant="outline" size="small" onClick={() => title.resolve("theirs")}>
                Use theirs
              </Button>
              <Button size="small" onClick={() => title.resolve("mine")}>
                Keep mine
              </Button>
            </div>
          }
        >
          It is “{title.conflict.title || untitled}” now. Yours is not saved yet.
        </Notice>
      )}
    </>
  );
}
