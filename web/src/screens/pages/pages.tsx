import { NoteEditIcon, ReloadIcon } from "@hugeicons/core-free-icons";
import { Link, Navigate } from "@tanstack/react-router";
import type { Project, User, Workspace } from "../../api/client";
import { AppShell } from "../../components/app-shell";
import { Button, Spinner } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { count } from "../../time";
import { InviteButton } from "../members/invite-button";
import { useAccessCheck } from "../members/table-parts";
import { ArchivedBar } from "../../components/status-bar";
import { type Place, useNewPage } from "./changes";
import { PagesPanel, PageTree, usePages } from "./panel";
import { treeOf } from "./tree";

type Props = {
  user: User;
  workspace: Workspace;
  /** Missing when it is archived. */
  project: Project | undefined;
  /** The same project, as its pages know it. */
  about: Place["project"];
};

/**
 * The pages of a project. Where there is room for the list next to a page, the first one opens. On
 * a phone or a small tablet the list is a page of its own.
 */
export function PagesScreen({ user, workspace, project, about }: Props) {
  const place: Place = { slug: workspace.slug, project: about };
  const { query, pages, isComplete, canCreate, archived } = usePages(place);
  useAccessCheck(query.error);
  const newPage = useNewPage(place);
  const isWide = window.matchMedia("(min-width: 64rem)").matches;
  const first = treeOf(pages)[0];
  if (first && isWide && isComplete) return <Navigate to="/$slug/pages/$page" params={{ slug: workspace.slug, page: first.page.id }} replace />;
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title="Pages"
      section="projects"
      {...(project && { project })}
      parent={<span className="max-w-60 truncate">{about.name}</span>}
      actions={<InviteButton workspace={workspace} />}
      banner={!project && <ArchivedBar />}
    >
      <title>{`Pages · ${about.name} · Pacetion`}</title>
      <h1 className="sr-only">Pages</h1>
      <div className="flex min-h-0 flex-1">
        <PagesPanel place={place} />
        {query.isError && !query.data ? (
          <div className="flex-1 p-4 md:p-6">
            <Alert
              title="Couldn't load the pages"
              action={
                <Button variant="outline" size="small" icon={ReloadIcon} loading={query.isFetching} onClick={() => void query.refetch()}>
                  Try again
                </Button>
              }
            >
              {query.error.message}
            </Alert>
          </div>
        ) : !query.data ? (
          <output aria-label="Loading" className="flex flex-1 items-center justify-center text-muted-foreground">
            <Spinner size={24} />
          </output>
        ) : pages.length > 0 ? (
          <div className="relative flex min-w-0 flex-1 flex-col px-4 py-4">
            {canCreate && (
              <Button loading={newPage.isPending} aria-label="New page" onClick={() => newPage.mutate(undefined)} className="absolute top-4 right-4">
                New
              </Button>
            )}
            <PageTree place={place} size="screen" />
          </div>
        ) : (
          <div className="flex min-w-0 flex-1 flex-col items-center justify-center gap-3 px-6 py-8 text-center">
            <span className="flex size-11 items-center justify-center rounded-[10px] bg-muted text-info">
              <Icon icon={NoteEditIcon} size={22} />
            </span>
            <h2 className="text-[16px] font-semibold">{canCreate ? "Write the first page" : "No pages yet"}</h2>
            <p className="max-w-[360px] text-[13px] leading-5 text-muted-foreground">
              {canCreate ? "Keep notes, decisions and guidelines next to the work. Everyone in this project can write on the same page at once." : "Nobody wrote a page in this project."}
            </p>
            {canCreate && (
              <Button loading={newPage.isPending} onClick={() => newPage.mutate(undefined)} className="text-[13px]!">
                New page
              </Button>
            )}
            {archived > 0 && (
              <Link to="/$slug/archive" params={{ slug: workspace.slug }} search={{ tab: "pages" }} className="rounded-sm text-[13px] text-info underline underline-offset-2">
                {count(archived, "page")} in the trash
              </Link>
            )}
          </div>
        )}
      </div>
    </AppShell>
  );
}
