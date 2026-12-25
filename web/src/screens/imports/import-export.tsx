import { FileAddIcon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { ListedImport, User, Workspace } from "../../api/client";
import { importsQuery } from "../../api/queries";
import { Badge } from "../../components/badge";
import { buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { count } from "../../time";
import { LoadMore, useAccessCheck } from "../members/table-parts";
import { Card, SettingsPage } from "../settings/settings-page";
import { today } from "../work-items/view";

export function ImportExportScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const { slug } = workspace;
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="Import & export"
      description="Bring work in from other tools."
      aside={<p className="rounded-lg border border-border p-4 text-[13px] leading-5 text-muted-foreground">Large imports run in the background. You can leave the page meanwhile.</p>}
    >
      <Card title="Import" description="Map fields before anything is created — nothing is overwritten." divided>
        <div className="grid gap-3 p-5 sm:grid-cols-2">
          <div className="flex flex-col items-start gap-3 rounded-lg border border-border p-3.5">
            <div className="flex items-center gap-2.5">
              <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-tile-gray text-on-brand">
                <Icon icon={FileAddIcon} />
              </span>
              <div className="flex flex-col gap-0.5">
                <h3 className="text-[14px] font-semibold">CSV</h3>
                <p className="text-[12px] text-muted-foreground">Any spreadsheet export</p>
              </div>
            </div>
            <Link to="/$slug/settings/import-export/csv" params={{ slug }} className={`${buttonClass({ variant: "outline" })} h-8!`}>
              Start import
            </Link>
          </div>
        </div>
      </Card>
      <History user={user} workspace={workspace} />
    </SettingsPage>
  );
}

const states: Record<ListedImport["state"], { name: string; tone: "success" | "destructive" | "neutral" }> = {
  running: { name: "Running", tone: "neutral" },
  completed: { name: "Completed", tone: "success" },
  failed: { name: "Failed", tone: "destructive" },
};

function History({ user, workspace }: { user: User; workspace: Workspace }) {
  const query = useInfiniteQuery(importsQuery(workspace.slug));
  useAccessCheck(query.error);
  const imports = query.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <Card title="History" divided>
      <div className="flex flex-col gap-4 p-5">
        {query.error && <Alert title="Couldn't load the history">{query.error.message}</Alert>}
        {imports.length === 0 && !query.error && <p className="text-[13px] text-muted-foreground">{query.data ? "Nothing was imported yet." : "Loading…"}</p>}
        {imports.length > 0 && (
          <ul className="flex flex-col gap-4">
            {imports.map((item) => (
              <HistoryRow key={item.id} slug={workspace.slug} item={item} timezone={user.timezone} />
            ))}
          </ul>
        )}
        <LoadMore query={query} />
      </div>
    </Card>
  );
}

function HistoryRow({ slug, item, timezone }: { slug: string; item: ListedImport; timezone: string }) {
  const { name, tone } = states[item.state];
  const { created_count: created, left_out_count: left, project, started_by: starter } = item;
  const numbers = `${count(created, "work item")}${left > 0 ? `, ${left.toLocaleString("en")} left out` : ""}`;
  return (
    <li className="flex min-h-11 items-center gap-3 border-b border-border pb-3">
      <div className="flex min-w-0 flex-1 flex-col gap-x-3 gap-y-0.5 lg:flex-row lg:items-center">
        <Link
          to="/$slug/settings/import-export/$import"
          params={{ slug, import: item.id }}
          title={item.file_name}
          className="truncate rounded-sm text-[14px] font-medium hover:underline lg:w-[150px] lg:shrink-0"
        >
          {item.file_name || "CSV"}
        </Link>
        <span className="min-w-0 text-[13px] lg:flex-1 break-words text-muted-foreground">{[project.name, numbers, starter?.name].filter(Boolean).join(" · ")}</span>
      </div>
      <time dateTime={item.started_at} title={new Date(item.started_at).toLocaleString("en-GB")} className="shrink-0 text-[13px] text-muted-foreground max-sm:hidden sm:w-[70px]">
        {monthAndDay(item.started_at, timezone)}
      </time>
      <span className="flex shrink-0 justify-end sm:w-[92px]">
        <Badge tone={tone} dot>
          {name}
        </Badge>
      </span>
    </li>
  );
}

/** "Dec 12", or "Dec 12, 2025" in another year, where the user is. */
function monthAndDay(at: string, timezone: string): string {
  const day = today(timezone, new Date(at));
  const sameYear = day.slice(0, 4) === today(timezone).slice(0, 4);
  return new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", ...(!sameYear && { year: "numeric" }), timeZone: "UTC" }).format(new Date(`${day}T00:00:00Z`));
}
