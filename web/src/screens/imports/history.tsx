import { type UseInfiniteQueryResult, useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type { Export, ListedImport, User, Workspace } from "../../api/client";
import { exportsQuery, importsQuery } from "../../api/queries";
import { Badge } from "../../components/badge";
import { Alert } from "../../components/feedback";
import { can } from "../../roles";
import { count } from "../../time";
import { LoadMore, useAccessCheck } from "../members/table-parts";
import { Card } from "../settings/settings-page";
import { today } from "../work-items/view";

type Entry = { at: string; row: ReactNode };

/** Imports, and for owners also exports, the latest first. */
export function History({ user, workspace }: { user: User; workspace: Workspace }) {
  const { slug } = workspace;
  const { timezone } = user;
  const exporting = can(workspace, "workspace.export");
  const imports = useInfiniteQuery(importsQuery(slug));
  const exports = useInfiniteQuery({ ...exportsQuery(slug), enabled: exporting });
  const error = imports.error ?? exports.error;
  useAccessCheck(error);
  const lists = [
    listOf(imports, (item) => ({ at: item.started_at, row: <ImportRow key={item.id} slug={slug} item={item} timezone={timezone} /> })),
    ...(exporting ? [listOf(exports, (item) => ({ at: item.created_at, row: <ExportRow key={item.id} slug={slug} item={item} timezone={timezone} /> }))] : []),
  ];
  // What is older than the last entry of a list with more pages waits until these are loaded.
  const [shortest] = lists.filter(({ end }) => end).toSorted((a, b) => later(a.end!, b.end!));
  const entries = lists
    .flatMap((list) => list.entries)
    .filter(({ at }) => !shortest || Date.parse(at) >= Date.parse(shortest.end!))
    .toSorted((a, b) => later(a.at, b.at));
  const isLoading = lists.some(({ query }) => query.isPending);
  return (
    <Card title="History" divided>
      <div className="flex flex-col gap-4 p-5">
        {error && <Alert title="Couldn't load the history">{error.message}</Alert>}
        {isLoading && !error && <p className="text-[13px] text-muted-foreground">Loading…</p>}
        {!isLoading && !error && entries.length === 0 && <p className="text-[13px] text-muted-foreground">{exporting ? "Nothing was imported or exported yet." : "Nothing was imported yet."}</p>}
        {!isLoading && entries.length > 0 && <ul className="flex flex-col gap-4">{entries.map(({ row }) => row)}</ul>}
        {!isLoading && shortest && <LoadMore query={shortest.query} />}
      </div>
    </Card>
  );
}

/** For sorting the latest first. */
const later = (a: string, b: string) => Date.parse(b) - Date.parse(a);

/** The loaded entries of a list. `end` is the time of the last one, if there are more. */
function listOf<T>(query: UseInfiniteQueryResult<{ pages: { items: T[] }[] }>, entryOf: (item: T) => Entry) {
  const entries = query.data?.pages.flatMap((page) => page.items.map(entryOf)) ?? [];
  return { query, entries, end: query.hasNextPage ? entries.at(-1)?.at : undefined };
}

const importStates: Record<ListedImport["state"], { name: string; tone: "success" | "destructive" | "neutral" }> = {
  running: { name: "Running", tone: "neutral" },
  completed: { name: "Completed", tone: "success" },
  failed: { name: "Failed", tone: "destructive" },
};

function ImportRow({ slug, item, timezone }: { slug: string; item: ListedImport; timezone: string }) {
  const { name, tone } = importStates[item.state];
  const { created_count: created, left_out_count: left, project, started_by: starter } = item;
  const numbers = `${count(created, "work item")}${left > 0 ? `, ${left.toLocaleString("en")} left out` : ""}`;
  return (
    <HistoryRow
      title={
        <Link to="/$slug/settings/import-export/$import" params={{ slug, import: item.id }} title={item.file_name} className="rounded-sm hover:underline">
          {item.file_name || "CSV"}
        </Link>
      }
      details={[project.name, numbers, starter?.name]}
      at={item.started_at}
      timezone={timezone}
    >
      <Badge tone={tone} dot>
        {name}
      </Badge>
    </HistoryRow>
  );
}

const failures: Record<NonNullable<Export["failure"]>, string> = {
  disk_full: "The server has no space left. Ask whoever runs it to free some, then export again",
  internal: "Something went wrong on the server. Try again",
};

function ExportRow({ slug, item, timezone }: { slug: string; item: Export; timezone: string }) {
  const { state, project_count: projects, work_item_count: items, requested_by: person } = item;
  const what = {
    running: ["Preparing the file"],
    completed: [count(projects, "project"), count(items, "work item"), fileSize(item.size)],
    expired: [count(projects, "project"), count(items, "work item"), "The file was deleted"],
    failed: [failures[item.failure ?? "internal"]],
  }[state];
  return (
    <HistoryRow title="Workspace export" details={[...what, person?.name]} at={item.created_at} timezone={timezone}>
      {state === "completed" && (
        <a
          href={`/api/v1/workspaces/${encodeURIComponent(slug)}/exports/${item.id}/file`}
          download
          aria-label={`Download the export of ${monthAndDay(item.created_at, timezone)}`}
          className="rounded-sm text-[13px] font-medium text-info hover:underline"
        >
          Download
        </a>
      )}
      {state === "running" && <Badge dot>Running</Badge>}
      {state === "failed" && (
        <Badge tone="destructive" dot>
          Failed
        </Badge>
      )}
      {state === "expired" && <Badge dot>Expired</Badge>}
    </HistoryRow>
  );
}

type RowProps = { title: ReactNode; details: (string | undefined)[]; at: string; timezone: string; children: ReactNode };

function HistoryRow({ title, details, at, timezone, children }: RowProps) {
  return (
    <li className="flex min-h-11 items-center gap-3 border-b border-border pb-3">
      <div className="flex min-w-0 flex-1 flex-col gap-x-3 gap-y-0.5 lg:flex-row lg:items-center">
        <span className="truncate text-[14px] font-medium lg:w-[150px] lg:shrink-0">{title}</span>
        <span className="min-w-0 text-[13px] lg:flex-1 break-words text-muted-foreground">{details.filter(Boolean).join(" · ")}</span>
      </div>
      <time dateTime={at} title={new Date(at).toLocaleString("en-GB")} className="shrink-0 text-[13px] text-muted-foreground max-sm:hidden sm:w-[70px]">
        {monthAndDay(at, timezone)}
      </time>
      <span className="flex shrink-0 justify-end sm:w-[92px]">{children}</span>
    </li>
  );
}

/** "Dec 12", or "Dec 12, 2025" in another year, where the user is. */
function monthAndDay(at: string, timezone: string): string {
  const day = today(timezone, new Date(at));
  const sameYear = day.slice(0, 4) === today(timezone).slice(0, 4);
  return new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", ...(!sameYear && { year: "numeric" }), timeZone: "UTC" }).format(new Date(`${day}T00:00:00Z`));
}

/** "350 KB", "1.2 MB". */
function fileSize(bytes: number): string {
  const units = ["KB", "MB", "GB", "TB"];
  let size = Math.max(bytes, 1000) / 1000;
  let unit = 0;
  while (size >= 999.5 && unit < units.length - 1) {
    size /= 1000;
    unit++;
  }
  return `${size.toLocaleString("en", { maximumFractionDigits: size < 10 && unit > 0 ? 1 : 0 })} ${units[unit]}`;
}
