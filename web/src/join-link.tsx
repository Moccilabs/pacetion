import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Workspace } from "./api/client";
import { joinLinkQuery } from "./api/queries";
import { LinkField } from "./components/copy";
import { timeLeft } from "./time";

/** The link that lets anyone join, below a form that invites single people. */
export function JoinLink({ workspace }: { workspace: Workspace }) {
  const queryClient = useQueryClient();
  const query = joinLinkQuery(workspace.slug);
  const { data: link, error: loadError } = useQuery(query);
  const reset = useMutation({
    // An answer that is still on its way may contain the old link.
    onMutate: () => queryClient.cancelQueries(query),
    mutationFn: async () => (await api.POST("/api/v1/workspaces/{slug}/join-link/reset", { params: { path: { slug: workspace.slug } } })).data!,
    onSuccess: (fresh) => queryClient.setQueryData(query.queryKey, fresh),
  });
  const error = reset.error ?? loadError;
  return (
    <>
      <div className="flex items-center gap-3 text-[11px] font-medium tracking-[0.6px] text-muted-foreground uppercase">
        <span className="h-px flex-1 bg-border" />
        Or share a link
        <span className="h-px flex-1 bg-border" />
      </div>
      {error && (
        <p role="alert" className="text-[13px] text-destructive">
          {error.message}
        </p>
      )}
      {!loadError && (
        <>
          <LinkField label="Join link" url={link?.url ?? ""} />
          <p className="text-[12px] text-muted-foreground">
            Anyone with this link can join as a Member. Expires {link ? timeLeft(link.expires_at) : "in 7 days"}. Resetting ends the old link.{" "}
            <button type="button" disabled={!link || reset.isPending} onClick={() => reset.mutate()} className="rounded-sm font-medium text-foreground disabled:opacity-50">
              Reset link
            </button>
          </p>
        </>
      )}
    </>
  );
}
