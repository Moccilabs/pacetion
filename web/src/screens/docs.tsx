import { BookOpen01Icon, File02Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { ListedDoc, RecentDoc, User, Workspace } from "../api/client";
import { docsQuery } from "../api/queries";
import { AppShell } from "../components/app-shell";
import { Avatar } from "../components/avatar";
import { Badge } from "../components/badge";
import { Button, buttonClass } from "../components/button";
import { Alert } from "../components/feedback";
import { Icon } from "../components/icon";
import { monthAndDay } from "../time";
import { InviteButton } from "./members/invite-button";
import { LoadMore, useAccessCheck } from "./members/table-parts";
import { untitled } from "./pages/tree";

type DocsProps = { user: User; workspace: Workspace };

/** The pages of all projects that the user sees. Those that they opened last come first. */
export function DocsScreen({ user, workspace }: DocsProps) {
  const { slug } = workspace;
  const query = useInfiniteQuery(docsQuery(slug));
  useAccessCheck(query.error);
  const first = query.data?.pages[0];
  const docs = query.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <AppShell user={user} workspace={workspace} title="Docs" section="docs" actions={<InviteButton workspace={workspace} />}>
      <title>{`Docs · ${workspace.name} · Pacetion`}</title>
      <div className="hidden h-[60px] shrink-0 items-center gap-2.5 border-b border-border px-6 md:flex">
        <Icon icon={BookOpen01Icon} size={18} />
        <h1 className="text-[17px] font-semibold tracking-[-0.2px]">Docs</h1>
        {first !== undefined && first.total > 0 && <Badge>{first.total}</Badge>}
      </div>
      {query.isError && !first ? (
        <div className="p-4 md:p-6">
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
      ) : !first ? (
        <p className="px-6 py-10 text-center text-[13px] text-muted-foreground">Loading…</p>
      ) : docs.length === 0 ? (
        <NoDocs slug={slug} />
      ) : (
        <>
          {first.recent.length > 0 && <Recent slug={slug} timezone={user.timezone} docs={first.recent} />}
          <section aria-labelledby="all-docs" className={first.recent.length > 0 ? "" : "pt-5"}>
            <h2 id="all-docs" className="px-4 pb-2.5 text-[13px] leading-4 font-semibold md:px-6">
              All docs
            </h2>
            <table className="w-full table-fixed text-left">
              <thead className="bg-muted text-[12px] text-muted-foreground">
                <tr className="h-9 *:p-0 *:font-medium">
                  <th className="pl-4! md:pl-6!">Title</th>
                  <th className="w-33 pl-3! max-md:hidden">Project</th>
                  <th className="w-43 pl-3! max-lg:hidden">Owner</th>
                  <th className="w-24 pl-3! md:w-[100px]">Updated</th>
                </tr>
              </thead>
              <tbody>
                {docs.map((doc) => (
                  <Row key={doc.id} slug={slug} timezone={user.timezone} doc={doc} />
                ))}
              </tbody>
            </table>
          </section>
          <div className="flex flex-col px-4 py-5 empty:hidden md:px-6">
            <LoadMore query={query} />
          </div>
        </>
      )}
    </AppShell>
  );
}

/** As many as fit into one line: two on a phone, else three. */
function Recent({ slug, timezone, docs }: { slug: string; timezone: string; docs: RecentDoc[] }) {
  return (
    <section aria-labelledby="recent-docs" className="flex flex-col gap-4 px-4 pt-5 pb-7 md:px-6 md:pb-6">
      <h2 id="recent-docs" className="text-[13px] leading-4 font-semibold">
        Recently viewed
      </h2>
      <ul className="grid grid-cols-2 gap-3 md:grid-cols-3">
        {docs.slice(0, 3).map(({ id, title, project, opened_at: at }) => (
          <li key={id} className="min-w-0 nth-3:max-md:hidden">
            <Link to="/$slug/pages/$page" params={{ slug, page: id }} className="flex flex-col gap-2 rounded-lg border border-border p-3 hover:bg-accent">
              <span className="flex h-18 items-center justify-center rounded-md bg-muted text-muted-foreground">
                <Icon icon={File02Icon} size={24} />
              </span>
              <span className="truncate text-[14px] leading-[18px] font-semibold">{title || untitled}</span>
              <span className="truncate text-[12px] text-muted-foreground">
                {project.name} · <time dateTime={at}>{monthAndDay(at, timezone)}</time>
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </section>
  );
}

function Row({ slug, timezone, doc: { id, title, project, author, edited_at: at } }: { slug: string; timezone: string; doc: ListedDoc }) {
  return (
    <tr className="relative h-12 border-b border-border hover:bg-accent *:p-0">
      <td className="pl-4! md:pl-6!">
        {/* The link covers the row. */}
        <Link to="/$slug/pages/$page" params={{ slug, page: id }} className="flex min-w-0 items-center gap-2.5 text-[14px] font-medium after:absolute after:inset-0">
          <Icon icon={File02Icon} className="text-muted-foreground" />
          <span className="truncate">{title || untitled}</span>
        </Link>
      </td>
      <td className="pl-3! max-md:hidden">
        <span title={project.name} className="block w-fit max-w-full truncate rounded-full border border-border px-2 py-px text-[12px] font-medium">
          {project.name}
        </span>
      </td>
      <td className="pl-3! max-lg:hidden">
        {author && (
          <span className="flex min-w-0 items-center gap-2 text-[13px]">
            <Avatar id={author.user_id} name={author.name} size={22} />
            <span className="truncate">{author.name}</span>
          </span>
        )}
      </td>
      <td className="pl-3! text-[13px] text-muted-foreground">
        <time dateTime={at}>{monthAndDay(at, timezone)}</time>
      </td>
    </tr>
  );
}

const NoDocs = ({ slug }: { slug: string }) => (
  <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 py-8 text-center">
    <span className="flex size-11 items-center justify-center rounded-[10px] bg-muted">
      <Icon icon={BookOpen01Icon} size={22} />
    </span>
    <h2 className="text-[16px] font-semibold">No pages yet</h2>
    <p className="max-w-[360px] text-[13px] leading-5 text-muted-foreground">Every page of the projects that you can see is listed here. Write one in the Pages of a project.</p>
    <Link to="/$slug/projects" params={{ slug }} className={buttonClass({ variant: "outline", size: "small" })}>
      Go to projects
    </Link>
  </div>
);
