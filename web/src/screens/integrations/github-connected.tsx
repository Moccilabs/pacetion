import { ReloadIcon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { api, type Delivery, type GitHub, type Project, type Repository, type Status, type StatusChanges as Changes } from "../../api/client";
import { deliveriesQuery, integrationsKey, statusChangesQuery, statusesQuery, useAllProjects, useRepositories } from "../../api/queries";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Select } from "../../components/select";
import { useToast } from "../../components/toast";
import { count, shortTimeAgo } from "../../time";
import { ListCard, ListMessage } from "../settings/list-card";

const row = "flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-border px-[18px]";

/** The version that a change builds on: the one that the page shows, unless an own change just made another. */
function useVersion(shown: number) {
  const latest = useRef(shown);
  return { get: () => Math.max(shown, latest.current), set: (saved: { version: number }) => void (latest.current = saved.version) };
}

/** The choice of nothing. An empty value would look like a hint instead. */
const none = "none";
const orNull = (value: string | undefined) => (value && value !== none ? value : null);

/** Loads everything about the connection again, also what a change was refused for. */
function useReload(slug: string) {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: integrationsKey(slug) });
}

export function Repositories({ slug, github }: { slug: string; github: GitHub }) {
  const reload = useReload(slug);
  const isLoading = github.state === "connected" && !github.is_loaded;
  const { items, error, isComplete } = useRepositories(slug, !isLoading);
  const { items: projects } = useAllProjects(slug);
  return (
    <ListCard title="Repositories" description="Pull requests of a repository can name the work items of its project.">
      {error && (
        <div className="border-t border-border p-[18px]">
          <Alert
            title="Couldn't load the repositories"
            action={
              <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void reload()}>
                Try again
              </Button>
            }
          >
            {error.message}
          </Alert>
        </div>
      )}
      <ul aria-label="Repositories" aria-busy={!isComplete && !error}>
        {items.map((repository) => (
          <RepositoryRow key={repository.id} slug={slug} repository={repository} projects={projects} />
        ))}
      </ul>
      {(isLoading || isComplete) && items.length === 0 && (
        <ListMessage>{isLoading ? "Loading the repositories from GitHub…" : "GitHub shares no repository with Pacetion."}</ListMessage>
      )}
      <div className={`${row} justify-between bg-sidebar py-3 text-[13px]`}>
        <p className="min-w-0 flex-1 basis-60 text-muted-foreground">To share more repositories, change the app's installation on GitHub.</p>
        {github.installation_url && (
          <a href={github.installation_url} target="_blank" rel="noreferrer" className={buttonClass({ size: "small" })}>
            Open GitHub
          </a>
        )}
      </div>
    </ListCard>
  );
}

function RepositoryRow({ slug, repository, projects }: { slug: string; repository: Repository; projects: Pick<Project, "id" | "name">[] }) {
  const reload = useReload(slug);
  const toast = useToast();
  const { id, full_name: name } = repository;
  const version = useVersion(repository.version);
  const change = useMutation({
    // One after the other: the next one builds on the version of the one before.
    scope: { id: `repository-${id}` },
    mutationFn: async (project: string) =>
      (await api.PATCH("/api/v1/workspaces/{slug}/integrations/github/repositories/{repository}", { params: { path: { slug, repository: id } }, body: { project_id: orNull(project), version: version.get() } })).data!,
    onSuccess: version.set,
    onSettled: reload,
    onError: (error) => toast({ failed: true, title: `Couldn't change ${name}`, description: error.message }),
  });
  const chosen = change.isPending ? change.variables : (repository.project_id ?? none);
  const known = chosen === none || projects.some((project) => project.id === chosen);
  return (
    <li className={`${row} min-h-[58px] py-2.5`}>
      <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5">
        <p className="text-[13px] leading-[18px] font-medium break-words">{name}</p>
        <p className={`text-[12px] leading-4 break-words ${repository.shared ? "text-muted-foreground" : "text-destructive"}`}>
          {repository.shared ? `${repository.default_branch} · ${count(repository.linked_item_count, "linked work item")}` : "No longer shared with Pacetion"}
        </p>
      </div>
      <Select aria-label={`Project of ${name}`} className="w-full sm:w-[181px]" value={chosen} aria-busy={change.isPending} onChange={(event) => change.mutate(event.target.value)}>
        <option value={none}>No project</option>
        {!known && <option value={chosen}>Archived project</option>}
        {projects.map((project) => (
          <option key={project.id} value={project.id}>
            {project.name}
          </option>
        ))}
      </Select>
    </li>
  );
}

const moments = [
  ["opened_status_id", "Pull request opened"],
  ["merged_status_id", "Merged into the main branch"],
  ["closed_status_id", "Closed without merging"],
] as const;
type Moment = (typeof moments)[number][0];

export function StatusChanges({ slug }: { slug: string }) {
  const { data, error } = useQuery(statusChangesQuery(slug));
  const { items: projects } = useAllProjects(slug);
  const [picked, setPicked] = useState("");
  // Those that are archived meanwhile are not in the list of projects.
  const all = (data ?? []).flatMap((changes) => {
    const project = projects.find(({ id }) => id === changes.project_id);
    return project ? [{ project, changes }] : [];
  });
  const shown = all.find(({ project }) => project.id === picked) ?? all[0];
  return (
    <ListCard
      title="Status changes"
      description="For work items that a pull request completes with Fixes, Closes or Resolves."
      action={
        shown &&
        all.length > 1 && (
          <Select size="small" aria-label="Project" className="w-[140px] shrink-0" value={shown.project.id} onChange={(event) => setPicked(event.target.value)}>
            {all.map(({ project }) => (
              <option key={project.id} value={project.id}>
                {project.name}
              </option>
            ))}
          </Select>
        )
      }
    >
      {error && !data && <ListMessage>{error.message}</ListMessage>}
      {data?.length === 0 && <ListMessage>First, give a repository its project.</ListMessage>}
      {shown && <ProjectChanges key={shown.project.id} slug={slug} name={shown.project.name} changes={shown.changes} />}
    </ListCard>
  );
}

function ProjectChanges({ slug, name, changes }: { slug: string; name: string; changes: Changes }) {
  const reload = useReload(slug);
  const toast = useToast();
  const { data: statuses } = useQuery(statusesQuery(slug, changes.project_id));
  const version = useVersion(changes.version);
  const save = useMutation({
    scope: { id: `status-changes-${changes.project_id}` },
    // Only what was changed: the others may be defaults, and stay so.
    mutationFn: async ({ field, status }: { field: Moment; status: string }) => {
      const body = { [field]: orNull(status), version: version.get() };
      return (await api.PATCH("/api/v1/workspaces/{slug}/integrations/github/status-changes/{project}", { params: { path: { slug, project: changes.project_id } }, body })).data!;
    },
    onSuccess: version.set,
    onSettled: reload,
    onError: (error) => toast({ failed: true, title: `Couldn't change ${name}`, description: error.message }),
  });
  const chosen = { ...changes, ...(save.isPending && { [save.variables.field]: save.variables.status }) };
  const items: Status[] = statuses?.items ?? [];
  return moments.map(([field, title]) => (
    <div key={field} className="flex min-h-14 items-center gap-4 border-t border-border px-[18px] py-[9px]">
      <p className="min-w-0 flex-1 text-[13px] leading-[18px]">{title}</p>
      <Select aria-label={title} className="w-[152px] shrink-0 sm:w-[181px]" value={chosen[field] ?? none} disabled={!statuses} onChange={(event) => save.mutate({ field, status: event.target.value })}>
        {field !== "merged_status_id" && <option value={none}>No change</option>}
        {items
          .filter(({ category }) => field !== "merged_status_id" || category === "done")
          .map((status) => (
            <option key={status.id} value={status.id}>
              {status.name}
            </option>
          ))}
      </Select>
    </div>
  ));
}

export function Deliveries({ slug }: { slug: string }) {
  const { data, error, hasNextPage, isFetchingNextPage, fetchNextPage } = useInfiniteQuery(deliveriesQuery(slug));
  const items = data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <ListCard title="Webhook deliveries" description="Kept for 30 days.">
      {error && !data && <ListMessage>{error.message}</ListMessage>}
      {data && items.length === 0 && <ListMessage>GitHub has sent nothing yet.</ListMessage>}
      <ul aria-label="Webhook deliveries" className="@container">
        {items.map((delivery) => (
          <DeliveryRow key={delivery.id} slug={slug} delivery={delivery} />
        ))}
      </ul>
      {hasNextPage && (
        <div className="border-t border-border px-[18px] py-3">
          <Button variant="outline" size="small" loading={isFetchingNextPage} onClick={() => void fetchNextPage()}>
            Show more
          </Button>
        </div>
      )}
    </ListCard>
  );
}

/** What became of a webhook. */
function resultOf({ state, outcome, codes }: Delivery): string {
  if (state === "waiting") return "Waiting";
  if (state === "failed") return "Failed";
  const named = codes.join(", ");
  switch (outcome) {
    case "completed":
      return `${named} completed`;
    case "moved":
      return `${named} moved`;
    case "linked":
      return `${named} linked`;
    case "none":
      return "No work item named";
    case "no_project":
      return "Repository without a project";
    case "outdated":
      return "Older than what is known";
    case "repositories":
      return "Repositories loaded";
    default:
      return "Processed"; // from a newer version
  }
}

function DeliveryRow({ slug, delivery }: { slug: string; delivery: Delivery }) {
  const reload = useReload(slug);
  const toast = useToast();
  const again = useMutation({
    mutationFn: () => api.POST("/api/v1/workspaces/{slug}/integrations/github/deliveries/{delivery}/process", { params: { path: { slug, delivery: delivery.id } } }),
    onSettled: reload,
    onError: (error) => toast({ failed: true, title: "Couldn't process it again", description: error.message }),
  });
  const about = delivery.repository && `${delivery.repository}${delivery.number ? ` #${delivery.number}` : ""}`;
  return (
    <li className="grid min-h-12 grid-cols-[74px_minmax(0,1fr)] items-center gap-x-4 gap-y-0.5 border-t border-border px-[18px] py-2 text-[13px] leading-[18px] @2xl:grid-cols-[74px_164px_144px_minmax(0,1fr)_auto] @2xl:py-[7px]">
      <time dateTime={delivery.received_at} title={new Date(delivery.received_at).toLocaleString("en-GB", { dateStyle: "medium", timeStyle: "medium" })} className="text-muted-foreground">
        {shortTimeAgo(delivery.received_at)}
      </time>
      <span className="text-[12px] break-words">{delivery.event}</span>
      <span className="break-words @max-2xl:col-start-2 @max-2xl:empty:hidden">{about}</span>
      <span className={`break-words @max-2xl:col-start-2 ${delivery.state === "failed" ? "text-destructive" : ""}`}>{resultOf(delivery)}</span>
      {delivery.state === "failed" && (
        <Button
          variant="outline"
          size="small"
          loading={again.isPending}
          aria-label={`Process ${about || delivery.event} again`}
          className="justify-self-start @max-2xl:col-start-2 @max-2xl:mt-1.5"
          onClick={() => again.mutate()}
        >
          Process again
        </Button>
      )}
    </li>
  );
}
