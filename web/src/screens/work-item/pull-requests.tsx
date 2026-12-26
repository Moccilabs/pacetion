import { ReloadIcon } from "@hugeicons/core-free-icons";
import { useQueryClient } from "@tanstack/react-query";
import type { PullRequest } from "../../api/client";
import { usePullRequests, workItemKey } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { shortTimeAgo } from "../../time";

const states: Record<PullRequest["state"], [name: string, dot: string, text: string]> = {
  open: ["Open", "bg-success", "text-success"],
  merged: ["Merged", "bg-chart-5", "text-chart-5"],
  closed: ["Closed", "bg-destructive", "text-destructive"],
};

/** What GitHub says about the work item. Without anything, there is nothing to see: they are not made here. */
export function PullRequests({ slug, id }: { slug: string; id: string }) {
  const queryClient = useQueryClient();
  const { items, error, isComplete } = usePullRequests(slug, id);
  if (!error && items.length === 0) return null;
  return (
    <section aria-labelledby="pull-requests" className="flex flex-col gap-3">
      <div className="flex items-center gap-2.5">
        <h2 id="pull-requests" className="text-[15px] leading-[normal] font-semibold">
          Pull requests
        </h2>
        {items.length > 0 && <span className="text-[13px] text-muted-foreground">{items.length}</span>}
      </div>
      {error && (
        <Alert
          title="Couldn't load the pull requests"
          action={
            <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void queryClient.refetchQueries({ queryKey: [...workItemKey(slug, id), "pull-requests"] })}>
              Try again
            </Button>
          }
        >
          {error.message}
        </Alert>
      )}
      {items.length > 0 && (
        <ul aria-label="Pull requests" aria-busy={!isComplete && !error} className="divide-y divide-border overflow-hidden rounded-lg border border-border">
          {items.map((item) => (
            <Row key={item.id} item={item} />
          ))}
        </ul>
      )}
    </section>
  );
}

function Row({ item }: { item: PullRequest }) {
  const [name, dot, text] = states[item.state];
  return (
    <li className="flex min-h-14 items-center gap-2.5 py-2 pr-[18px] pl-[17px]">
      <span aria-hidden className={`size-2 shrink-0 rounded-full ${dot}`} />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <p className="text-[13px] leading-[18px] break-words">
          <span className="mr-2.5 text-[12px] text-muted-foreground">#{item.number}</span>
          <a href={item.url} target="_blank" rel="noreferrer" className="rounded-[2px] font-medium hover:underline">
            {item.title}
          </a>
        </p>
        <p className="text-[12px] leading-4 break-words text-muted-foreground">
          {[item.repository, item.author].filter(Boolean).join(" · ")} · <time dateTime={item.updated_at}>{shortTimeAgo(item.updated_at)}</time>
        </p>
      </div>
      <span className={`shrink-0 text-[12px] font-medium ${text}`}>{name}</span>
    </li>
  );
}
