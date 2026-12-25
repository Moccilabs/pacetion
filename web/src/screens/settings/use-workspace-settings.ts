import { type QueryClient, useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouter } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { api, ApiError, type Workspace } from "../../api/client";
import { workspaceQuery } from "../../api/queries";
import { can } from "../../roles";
import { isDenied } from "../members/table-parts";

type Draft = Pick<Workspace, "name" | "slug" | "description" | "timezone" | "week_start">;

const draftOf = ({ name, slug, description, timezone, week_start }: Workspace): Draft => ({ name, slug, description, timezone, week_start });
const isSame = (a: Draft, b: Draft) => (Object.keys(a) as (keyof Draft)[]).every((field) => a[field] === b[field]);

export const codeOf = (error: unknown) => (error instanceof ApiError ? error.code : undefined);

/** Returns the workspace as it is now, also when it has got another URL. Null when the user has lost it. */
async function findLatest(queryClient: QueryClient, { id, slug }: Workspace): Promise<Workspace | null> {
  try {
    const found = await queryClient.fetchQuery(workspaceQuery(slug));
    if (found.id === id) return found;
  } catch (error) {
    if (!isDenied(error)) throw error;
  }
  for (let cursor: string | undefined = ""; cursor !== undefined; ) {
    const query = { limit: 100, ...(cursor && { cursor }) };
    // Each page needs the cursor of the one before.
    // oxlint-disable-next-line no-await-in-loop
    const page: { items: Workspace[]; next_cursor?: string } = (await api.GET("/api/v1/workspaces", { params: { query } })).data!;
    const found = page.items.find((workspace) => workspace.id === id);
    if (found) return found;
    cursor = page.next_cursor;
  }
  return null;
}

/**
 * The settings of a workspace while someone edits them. `saved` is the version that the
 * changes are based on. It never moves on its own while there are unsaved changes, because
 * the server uses it to notice when someone else has changed something (INV-5).
 */
export function useWorkspaceSettings(workspace: Workspace) {
  const queryClient = useQueryClient();
  const router = useRouter();
  const navigate = useNavigate();
  const [saved, setSaved] = useState(workspace);
  const [draft, setDraft] = useState(() => draftOf(workspace));
  const [conflict, setConflict] = useState(false);
  // A change that waits for the one before must build on its result.
  const latest = useRef(saved);

  const adopt = (next: Workspace) => {
    latest.current = next;
    setSaved(next);
  };
  if (workspace.version > saved.version && !conflict && isSame(draft, draftOf(saved))) {
    setSaved(workspace);
    setDraft(draftOf(workspace));
  }

  const newest = () => (latest.current.version > saved.version ? latest.current : saved);

  /**
   * After a 403 or 404. When someone else changed the URL, that is a conflict like any other.
   * Only someone who has lost access leaves the page, and with it what they typed.
   */
  const recheckAccess = async () => {
    let found: Workspace | null;
    try {
      found = await findLatest(queryClient, workspace);
    } catch {
      return; // Nobody knows yet. The page already shows what went wrong.
    }
    if (found && found.slug !== workspace.slug && can(found, "workspace.manage")) setConflict(true);
    else await router.invalidate();
  };

  /** Shows the workspace everywhere on the page, at its own address. */
  const show = async (next: Workspace) => {
    queryClient.setQueryData(workspaceQuery(next.slug).queryKey, next);
    if (next.slug === workspace.slug) await router.invalidate();
    else await navigate({ to: "/$slug/settings/general", params: { slug: next.slug }, replace: true });
  };

  const save = {
    // One after the other: two at once would be a conflict with oneself.
    scope: { id: `settings-${workspace.id}` },
    mutationFn: async (change: Partial<Draft>) => {
      const base = newest();
      const params = { path: { slug: base.slug } };
      return (await api.PATCH("/api/v1/workspaces/{slug}", { params, body: { ...change, version: base.version } })).data!;
    },
    onSuccess: async (next: Workspace, change: Partial<Draft>) => {
      adopt(next);
      // The server trims texts. What was typed since then stays.
      setDraft((current) => {
        const fields = (Object.keys(change) as (keyof Draft)[]).filter((field) => current[field].trim() === change[field]);
        return { ...current, ...Object.fromEntries(fields.map((field) => [field, next[field]])) };
      });
      await show(next);
    },
    onError: async (error: Error) => {
      if (codeOf(error) === "version_conflict") setConflict(true);
      else if (isDenied(error)) await recheckAccess();
    },
  };
  const profile = useMutation(save);
  const preferences = useMutation({
    ...save,
    onError: async (error, change) => {
      await save.onError(error);
      // Not a text that someone typed: show again what applies.
      if (codeOf(error) !== "version_conflict") {
        const before = draftOf(newest());
        setDraft((current) => ({ ...current, ...Object.fromEntries(Object.keys(change).map((field) => [field, before[field as keyof Draft]])) }));
      }
    },
  });

  const loadLatest = useMutation({
    mutationFn: () => findLatest(queryClient, saved),
    onSuccess: async (next) => {
      if (!next) return router.invalidate();
      adopt(next);
      setDraft(draftOf(next));
      setConflict(false);
      profile.reset();
      preferences.reset();
      await show(next);
    },
  });

  return {
    saved,
    draft,
    conflict,
    profile,
    preferences,
    loadLatest,
    recheckAccess,
    edit: (change: Partial<Draft>) => setDraft((current) => ({ ...current, ...change })),
    /** Changes a preference and saves it. */
    choose: (change: Partial<Draft>) => {
      setDraft((current) => ({ ...current, ...change }));
      preferences.mutate(change);
    },
  };
}
