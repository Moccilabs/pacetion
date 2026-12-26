import { Archive01Icon, ArrowRight01Icon, File02Icon, FileAddIcon, Folder01Icon, NoteEditIcon, ReloadIcon, StarIcon } from "@hugeicons/core-free-icons";
import { Link } from "@tanstack/react-router";
import { type DragEvent, type KeyboardEvent, type RefObject, useEffect, useId, useRef, useState } from "react";
import type { ListedPage } from "../../api/client";
import { useAllProjectPages } from "../../api/queries";
import { Button, Spinner } from "../../components/button";
import { Icon } from "../../components/icon";
import { SearchField } from "../../components/search-field";
import { type Place, useMovePage, useNewPage } from "./changes";
import { PageMenu } from "./menu";
import { below, type Branch, type Direction, find, matching, pathOf, spotAt, step, treeOf, untitled, type Where } from "./tree";

export function usePages({ slug, project }: Place) {
  const { query, items, isComplete } = useAllProjectPages(slug, project.id);
  const first = query.data?.pages[0];
  return { query, pages: items, isComplete, canCreate: first?.can_create === true, archived: first?.archived ?? 0 };
}

/** The pages of the project next to the one that is open, where that leaves enough room for the text. */
export function PagesPanel({ place, current }: { place: Place; current?: string }) {
  const { query, pages, canCreate } = usePages(place);
  return (
    <nav aria-label="Pages" className="hidden w-[250px] shrink-0 flex-col overflow-y-auto border-r border-border bg-sidebar px-3 py-4 lg:flex">
      <div className="flex h-8 shrink-0 items-center justify-between pr-0 pl-1">
        <p className="text-[15px] font-semibold">Pages</p>
        {canCreate && <NewPageButton place={place} />}
      </div>
      {query.isError && !query.data && (
        <div className="mt-2.5 flex flex-col items-start gap-2 px-1 text-[13px]">
          <p role="alert">Couldn't load the pages.</p>
          <Button variant="outline" size="tiny" icon={ReloadIcon} onClick={() => void query.refetch()}>
            Try again
          </Button>
        </div>
      )}
      {query.isSuccess && pages.length === 0 && <p className="mt-2.5 px-1 text-[13px] text-muted-foreground">No pages in this project yet.</p>}
      {query.isSuccess && <PageTree place={place} current={current} size="panel" />}
    </nav>
  );
}

function NewPageButton({ place }: { place: Place }) {
  const newPage = useNewPage(place);
  return (
    <button
      type="button"
      aria-label="New page"
      title="New page"
      disabled={newPage.isPending}
      onClick={() => newPage.mutate(undefined)}
      className="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-accent disabled:opacity-50"
    >
      {newPage.isPending ? <Spinner /> : <Icon icon={FileAddIcon} />}
    </button>
  );
}

const Heading = ({ children }: { children: string }) => (
  <h2 className="flex h-7 shrink-0 items-end px-2 text-[11px] font-semibold tracking-[0.5px] text-muted-foreground uppercase">{children}</h2>
);

/** The sizes of a row: next to a page, and on a phone. */
const sizes = {
  panel: { row: "h-[30px]", indent: 18, search: "h-[33px] text-[13px]" },
  screen: { row: "h-11", indent: 20, search: "h-9 text-[14px]" },
};

type TreeProps = { place: Place; current?: string | undefined; size: keyof typeof sizes };

/** Everything that the list of pages has below its heading: search, favorites, all pages in their places, and the way to the archive. */
export function PageTree({ place, current, size }: TreeProps) {
  const { pages, canCreate, archived } = usePages(place);
  const [typed, setTyped] = useState("");
  const search = typed.trim();
  const field = useRef<HTMLDivElement>(null);
  const branches = treeOf(pages);
  const favorites = pages.filter(({ favorite }) => favorite).toSorted((a, b) => (a.title || untitled).localeCompare(b.title || untitled));
  const folders = useFolders(place.project.id, pages, current);
  const all = useRef<HTMLElement>(null);
  const { announced, ...moves } = useMoves(place, branches, folders, all);
  const its = { place, pages, current, canEdit: canCreate, size, moves };
  if (pages.length === 0 && archived === 0) return null;
  const found = search ? matching(pages, search) : [];
  return (
    <>
      {pages.length > 0 && (
        <div ref={field} className={size === "panel" ? "mt-[9px]" : canCreate ? "pr-[72px]" : ""}>
          <SearchField label="Search pages" placeholder="Search pages…" search={{ typed, setTyped }} maxLength={255} className={sizes[size].search} />
        </div>
      )}
      <output className="sr-only">{search ? (found.length === 0 ? "No pages found" : `${found.length} ${found.length === 1 ? "page" : "pages"} found`) : announced}</output>
      {search ? (
        found.length > 0 ? (
          <ul aria-label="Pages found" className="mt-3.5 flex flex-col gap-0.5">
            {found.map((page) => (
              <li key={page.id}>
                <Row {...its} page={page} path={pathOf(pages, page.id)} />
              </li>
            ))}
          </ul>
        ) : (
          <div className="mt-5 flex flex-col items-start gap-2.5 px-2 py-1 text-[13px]">
            <p className="text-muted-foreground">No page has this in its title.</p>
            <Button
              variant="outline"
              size="tiny"
              onClick={() => {
                setTyped("");
                field.current?.querySelector("input")?.focus();
              }}
            >
              Clear search
            </Button>
          </div>
        )
      ) : (
        <>
          {favorites.length > 0 && (
            <section aria-label="Favorites" className="mt-3.5">
              <Heading>Favorites</Heading>
              <ul className="mt-0.5 flex flex-col gap-0.5">
                {favorites.map((page) => (
                  <li key={page.id}>
                    <Row {...its} page={page} isStarred />
                  </li>
                ))}
              </ul>
            </section>
          )}
          {pages.length > 0 && (
            <section ref={all} aria-label="All pages" className={favorites.length > 0 ? "mt-3" : "mt-3.5"}>
              <Heading>All pages</Heading>
              <div className="mt-0.5">
                <Branches {...its} branches={branches} level={0} folders={folders} />
              </div>
            </section>
          )}
        </>
      )}
      <div className="mt-auto pt-2.5">
        <Link
          to="/$slug/archive"
          params={{ slug: place.slug }}
          search={{ tab: "pages" }}
          className={`flex items-center gap-2 rounded-md px-2 text-[13px] text-muted-foreground transition-colors duration-150 hover:bg-accent focus-visible:outline-offset-[-2px] ${sizes[size].row}`}
        >
          <Icon icon={Archive01Icon} size={15} />
          <span className="flex-1">Trash</span>
          {archived > 0 && (
            <span className="text-[11px]">
              {archived}
              <span className="sr-only"> archived</span>
            </span>
          )}
        </Link>
      </div>
    </>
  );
}

type Folders = { closed: ReadonlySet<string>; open: (id: string) => void; toggle: (id: string) => void };

/** Which pages hide what is below them. This browser remembers it. Nothing hides the page that somebody goes to. */
function useFolders(project: string, pages: ListedPage[], current: string | undefined): Folders {
  const key = `pacetion.closed-pages.${project}`;
  const [closed, setClosed] = useState<ReadonlySet<string>>(() => {
    try {
      return new Set(JSON.parse(localStorage.getItem(key) ?? "[]") as string[]);
    } catch {
      return new Set();
    }
  });
  const change = (next: ReadonlySet<string>) => {
    setClosed(next);
    try {
      localStorage.setItem(key, JSON.stringify([...next]));
    } catch {
      // A browser without room for it forgets it.
    }
  };
  const above = current ? pathOf(pages, current).map(({ id }) => id) : [];
  // Once for each page, and again when it has moved: people can still close what is around it.
  const way = `${current} ${above.join(" ")}`;
  const [shown, setShown] = useState("");
  if (way !== shown) {
    setShown(way);
    if (above.some((id) => closed.has(id))) setClosed(without(closed, above));
  }
  return {
    closed,
    open: (id) => closed.has(id) && change(without(closed, [id])),
    toggle: (id) => change(closed.has(id) ? without(closed, [id]) : new Set([...closed, id])),
  };
}

const without = (set: ReadonlySet<string>, ids: string[]) => new Set([...set].filter((id) => !ids.includes(id)));

type Moves = {
  isDragged: (id: string) => boolean;
  /** Where the page would go on this row, while something is over it. */
  over: (id: string) => Where | undefined;
  /** What a row needs to be moved. */
  rowOf: (page: ListedPage) => object;
  keysOf: (page: ListedPage) => object;
};

const directions: Record<string, Direction> = { ArrowUp: "up", ArrowDown: "down", ArrowRight: "in", ArrowLeft: "out" };

/** Moves pages by dragging a row onto another one or between two, and with the Alt key and the arrows. */
function useMoves(place: Place, branches: Branch[], folders: Folders, tree: RefObject<HTMLElement | null>): Moves & { announced: string } {
  const move = useMovePage(place);
  const [dragged, setDragged] = useState<string>();
  const [target, setTarget] = useState<{ id: string; where: Where }>();
  const [announced, setAnnounced] = useState("");
  // A row that goes below another page is a new element, which does not have the focus. The same page also has one in the list next to a page, which a phone hides.
  const held = useRef<string>(undefined);
  useEffect(() => {
    const id = held.current;
    if (!id || move.isPending) return;
    held.current = undefined;
    if (document.activeElement === document.body) tree.current?.querySelector<HTMLElement>(`[data-tree-page="${id}"]`)?.focus();
  });
  const start = (page: ListedPage, to: (now: Branch[]) => ReturnType<typeof step>) => {
    const parent = to(branches)?.parent;
    if (parent) folders.open(parent);
    move.mutate({ page, to }, { onSuccess: (said) => setAnnounced(said ?? "It cannot go any further there.") });
  };
  const end = () => {
    setDragged(undefined);
    setTarget(undefined);
  };
  const placeOn = (event: DragEvent<HTMLElement>, id: string): Where | undefined => {
    if (!dragged) return undefined;
    const { top, height } = event.currentTarget.getBoundingClientRect();
    const at = (event.clientY - top) / height;
    // Below the row of an open folder is above the first page inside it.
    const isOpen = !folders.closed.has(id) && below(branches, id).length > 0;
    const where = at < 0.28 ? "before" : at <= 0.72 ? "inside" : isOpen ? "first" : "after";
    return spotAt(branches, dragged, id, where) && where;
  };
  return {
    announced,
    isDragged: (id) => id === dragged,
    over: (id) => (target?.id === id ? target.where : undefined),
    rowOf: (page) => ({
      draggable: true,
      onDragStart: (event: DragEvent<HTMLElement>) => {
        event.dataTransfer.effectAllowed = "move";
        // Of its own kind, so that the text of a page does not take it for words.
        event.dataTransfer.setData("application/x-pacetion-page", page.id);
        setDragged(page.id);
      },
      onDragEnd: end,
      onDragOver: (event: DragEvent<HTMLElement>) => {
        const where = placeOn(event, page.id);
        if (!where) return setTarget(undefined);
        event.preventDefault(); // it can be let go here
        event.dataTransfer.dropEffect = "move";
        if (target?.id !== page.id || target.where !== where) setTarget({ id: page.id, where });
      },
      onDragLeave: () => setTarget(undefined),
      onDrop: (event: DragEvent<HTMLElement>) => {
        const where = placeOn(event, page.id);
        const moved = dragged && find(branches, dragged)?.page;
        end();
        if (!where || !moved) return;
        event.preventDefault();
        start(moved, (now) => spotAt(now, moved.id, page.id, where));
      },
    }),
    keysOf: (page) => ({
      "aria-keyshortcuts": "Alt+ArrowUp Alt+ArrowDown Alt+ArrowLeft Alt+ArrowRight",
      onKeyDown: (event: KeyboardEvent) => {
        const direction = event.altKey && !event.ctrlKey && !event.metaKey && directions[event.key];
        if (!direction) return;
        event.preventDefault(); // Alt and an arrow go back in the history
        held.current = page.id;
        start(page, (now) => step(now, page.id, direction));
      },
    }),
  };
}

type Its = { place: Place; pages: ListedPage[]; current: string | undefined; canEdit: boolean; size: keyof typeof sizes; moves: Moves };

/** The pages below one page, each with those below it. */
function Branches({ branches, level, folders, ...its }: Its & { branches: Branch[]; level: number; folders: Folders }) {
  return (
    <ul className="flex flex-col gap-0.5">
      {branches.map(({ page, children }) => {
        const isOpen = children.length > 0 && !folders.closed.has(page.id);
        return (
          <li key={page.id} className="flex flex-col gap-0.5">
            <Row {...its} page={page} inTree={{ level, isOpen, ...(children.length > 0 && { onToggle: () => folders.toggle(page.id) }) }} />
            {isOpen && <Branches {...its} branches={children} level={level + 1} folders={folders} />}
          </li>
        );
      })}
    </ul>
  );
}

type RowProps = Its & {
  page: ListedPage;
  /** For a page in its place. `onToggle` is there when it has pages below it. */
  inTree?: { level: number; isOpen: boolean; onToggle?: () => void };
  /** Says where a page is that stands outside of its place. */
  path?: ListedPage[];
  /** For the list of favorites. */
  isStarred?: boolean;
};

function Row({ page, inTree, path = [], isStarred = false, place, pages, current, canEdit, size, moves }: RowProps) {
  const { id, title } = page;
  const isCurrent = id === current;
  const name = title || untitled;
  const isFolder = inTree?.onToggle !== undefined;
  const { row, indent } = sizes[size];
  const canMove = inTree !== undefined && canEdit;
  const over = inTree && moves.over(id);
  const from = (inTree?.level ?? 0) * indent;
  const help = useId();
  return (
    <div
      {...(canMove && moves.rowOf(page))}
      style={{ paddingLeft: from }}
      className={`group relative flex shrink-0 items-center rounded-md text-[13px] transition-colors duration-150 hover:bg-accent has-[:popover-open]:bg-accent ${path.length > 0 ? "min-h-11" : row} ${isCurrent ? "bg-muted font-medium" : ""} ${moves.isDragged(id) ? "opacity-50" : ""} ${over === "inside" ? "bg-info-muted! outline-2 -outline-offset-2 outline-info" : ""}`}
    >
      {over && over !== "inside" && <span aria-hidden style={{ left: from + 8 + (over === "first" ? indent : 0) }} className={`absolute right-1 h-0.5 rounded-full bg-info ${over === "before" ? "-top-[2px]" : "-bottom-[2px]"}`} />}
      {isFolder && (
        <button
          type="button"
          aria-expanded={inTree.isOpen}
          aria-label={`Pages inside ${name}`}
          onClick={inTree.onToggle}
          className={`flex w-6 shrink-0 items-center justify-center self-stretch rounded-md text-muted-foreground focus-visible:outline-offset-[-2px] ${size === "screen" ? "w-8" : ""}`}
        >
          <Icon icon={ArrowRight01Icon} size={12} className={`transition-transform duration-150 ${inTree.isOpen ? "rotate-90" : ""}`} />
        </button>
      )}
      <Link
        to="/$slug/pages/$page"
        params={{ slug: place.slug, page: id }}
        draggable={false}
        {...(inTree && { "data-tree-page": id })}
        {...(canMove && { ...moves.keysOf(page), "aria-describedby": help })}
        className={`flex min-w-0 flex-1 items-center gap-2 self-stretch rounded-md pr-1 focus-visible:outline-offset-[-2px] ${isFolder ? "" : "pl-2"}`}
      >
        <Icon
          icon={isStarred ? StarIcon : isFolder ? Folder01Icon : isCurrent ? NoteEditIcon : File02Icon}
          size={15}
          className={isStarred ? "text-warning" : isCurrent ? "text-info" : "text-muted-foreground"}
        />
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate">{name}</span>
          {path.length > 0 && <span className="truncate text-[11px] font-normal text-muted-foreground">{path.map((one) => one.title || untitled).join(" / ")}</span>}
        </span>
      </Link>
      {canMove && (
        <span id={help} hidden>
          Alt with the up or down arrow moves this page past its neighbors, with the right arrow into the page above it, and with the left arrow out again.
        </span>
      )}
      <PageMenu
        place={place}
        pages={pages}
        page={page}
        canEdit={canEdit}
        current={current}
        triggerClassName={`mr-0.5 flex shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-muted ${size === "screen" ? "size-9" : "size-6 opacity-0 group-hover:opacity-100 focus-visible:opacity-100 group-has-[:popover-open]:opacity-100 pointer-coarse:opacity-100"}`}
      />
    </div>
  );
}
