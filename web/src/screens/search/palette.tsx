import { Add01Icon, Archive01Icon, BookOpen01Icon, CubeIcon, File02Icon, Folder01Icon, Home01Icon, CommandIcon, InboxIcon, RefreshIcon, Search01Icon, Settings01Icon, Tag01Icon, UserCircleIcon, UserMultipleIcon, ViewIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, linkOptions, type LinkProps } from "@tanstack/react-router";
import { type KeyboardEvent, type ReactNode, useEffect, useId, useRef, useState } from "react";
import type { FoundWorkItem, Project, User, Workspace, WorkItemRef } from "../../api/client";
import { projectsQuery, searchQuery, workItemRefsQuery } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon, type IconSvgElement } from "../../components/icon";
import { Keycap } from "../../components/keycap";
import { useSearch } from "../../components/search-field";
import { modifierKey } from "../../device";
import { can } from "../../roles";
import { refStatus, StatusIcon } from "../work-items/fields";
import { useNewWorkItem } from "../work-items/new-work-item";
import { recentItems } from "./recent";
import { Excerpt, hasWords, Marked, oneLine } from "./words";

/** The server refuses longer ones. */
const maxSearch = 1000;
const maxProjectSearch = 80;
const shownRecent = 5;
const shownActions = 5;

type Target = Pick<LinkProps, "to" | "params">;
type Option = {
  key: string;
  icon: ReactNode;
  title: ReactNode;
  /** Goes on after the title in gray. */
  meta?: ReactNode;
  /** The same for the active one, which has more to say. */
  activeMeta?: ReactNode;
  /** The meta has the hit, so a long title gives way to it. */
  metaFirst?: boolean;
  shortcut?: string;
} & ({ target: Target } | { run: () => void });
type Group = { name: string; options: Option[] };

type Props = { user: User; workspace: Workspace; project: Project | undefined; onClose: () => void };

/** The search over the page. It is open while it is rendered. */
export function Palette({ user, workspace, project, onClose }: Props) {
  const { slug } = workspace;
  const id = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const { typed, setTyped, search: settled } = useSearch("", 150);
  const [chosen, setChosen] = useState<string>();
  // Someone pressed Enter before the answer to what they typed was there.
  const waiting = useRef<"here" | "new tab">(undefined);

  const wanted = oneLine(typed);
  // The empty field does not wait for anything.
  const search = wanted && oneLine(settled);
  // A single letter is in nearly everything. A digit can be a code.
  const asks = search.length > 1 || /^[1-9]$/.test(search);
  const found = useQuery({ ...searchQuery(slug, search), enabled: asks, placeholderData: keepPreviousData });
  const [recentIds] = useState(() => recentItems(user.id, workspace.id));
  const recent = useQuery({ ...workItemRefsQuery(slug, recentIds), enabled: recentIds.length > 0 });
  const { actions, isPending: findsProjects } = useActions(workspace, project, search, onClose);

  const failed = asks && found.isError;
  const hits = asks && !failed ? (found.data?.items ?? []) : [];
  const opened = (recent.data ?? []).filter(({ code, title }) => search === "" || (search.length === 1 && hasWords(`${code} ${title}`, search) && !hits.some((hit) => hit.code === code)));
  const isFresh = wanted === search && !(asks && (found.isPending || found.isPlaceholderData));
  const nothing = search !== "" && !failed && isFresh && hits.length === 0 && opened.length === 0;
  const matching = actions.filter(({ words }) => hasWords(words, search)).slice(0, shownActions);

  const groups: Group[] = [];
  if (hits.length > 0) groups.push({ name: found.data?.has_more ? `Work items · ${hits.length}+` : "Work items", options: hits.map((hit) => hitOption(slug, hit)) });
  if (opened.length > 0) groups.push({ name: "Recently opened", options: opened.slice(0, shownRecent).map((item) => refOption(slug, item)) });
  // Some actions are always at hand, as long as there is something else to choose from.
  // After an error there is nothing to choose: Enter tries again.
  const offered = failed ? [] : search === "" ? actions.filter(({ always }) => always) : matching.length > 0 ? matching : nothing ? [] : actions.filter(({ usual }) => usual);
  if (offered.length > 0) groups.push({ name: "Actions", options: offered.map(({ option }) => option) });

  const options = groups.flatMap((group) => group.options);
  const active = options.find(({ key }) => key === chosen) ?? options[0];
  // Projects come after everything else, so what is above them does not wait for them.
  const isReady = isFresh && (failed || !findsProjects || hits.length > 0 || opened.length > 0);
  const domId = (option: Option) => `${id}-${options.indexOf(option)}`;

  useEffect(() => {
    const element = dialog.current!;
    element.showModal();
    input.current!.focus();
    return () => element.close();
  }, []);

  const choose = (option: Option | undefined, place: "here" | "new tab") => {
    const row = option && document.getElementById(domId(option));
    if (!row) return;
    if (place === "new tab" && row instanceof HTMLAnchorElement) window.open(row.href, "_blank", "noopener");
    else row.click();
  };
  useEffect(() => {
    const place = waiting.current;
    if (!place || !isReady) return;
    waiting.current = undefined;
    if (!failed) choose(active, place);
  });

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.nativeEvent.isComposing) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (!active) return;
      const next = options.indexOf(active) + (event.key === "ArrowDown" ? 1 : -1) + options.length;
      const option = options[next % options.length]!;
      setChosen(option.key);
      document.getElementById(domId(option))?.scrollIntoView({ block: "nearest" });
    } else if (event.key === "Enter") {
      event.preventDefault();
      const place = event.ctrlKey || event.metaKey ? "new tab" : "here";
      if (!isReady) waiting.current = place;
      else if (failed) void found.refetch();
      else choose(active, place);
    }
  };
  const type = (text: string) => {
    setTyped(text);
    setChosen(undefined);
    waiting.current = undefined;
  };
  const clear = () => {
    type("");
    input.current!.focus();
  };

  return (
    // A click on the dialog itself is a click on its backdrop; Escape closes it natively.
    // oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-noninteractive-element-interactions
    <dialog
      ref={dialog}
      data-palette
      aria-label="Search"
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) onClose();
      }}
      className="open:animate-modal mx-auto mt-[min(150px,18dvh)] mb-4 max-h-[calc(82dvh-16px)] w-[640px] max-w-[calc(100vw-32px)] flex-col overflow-hidden rounded-[14px] border border-border bg-card p-0 text-foreground shadow-palette backdrop:bg-palette-overlay backdrop:backdrop-blur-[1.5px] open:flex"
    >
      <div className="flex h-14 shrink-0 items-center gap-3 border-b border-border px-[18px]">
        <Icon icon={Search01Icon} size={18} className="text-muted-foreground" />
        <input
          ref={input}
          type="text"
          role="combobox"
          aria-label="Search work items or type a code"
          aria-expanded={options.length > 0}
          aria-controls={`${id}-list`}
          aria-autocomplete="list"
          aria-activedescendant={active && domId(active)}
          placeholder="Search work items or type a code"
          autoComplete="off"
          spellCheck={false}
          enterKeyHint="go"
          maxLength={maxSearch}
          value={typed}
          onChange={(event) => type(event.target.value)}
          onKeyDown={onKeyDown}
          className="h-full min-w-0 flex-1 bg-transparent text-[16px] text-ellipsis outline-none placeholder:text-muted-foreground"
        />
        <button type="button" aria-label="Close" onClick={onClose} className="flex rounded-[4px]">
          <Keycap>Esc</Keycap>
        </button>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-2.5 pt-1.5 pb-2.5 empty:hidden">
        <output className="sr-only">
          {search && isFresh && !failed && (nothing ? "No work items found" : asks && `${hits.length}${found.data?.has_more ? " or more" : ""} work ${hits.length === 1 && !found.data?.has_more ? "item" : "items"} found`)}
        </output>
        {failed && (
          <div className="px-1 py-2">
            <Alert
              title="Couldn't search"
              action={
                <Button variant="outline" size="small" loading={found.isFetching} onClick={() => void found.refetch()}>
                  Try again
                </Button>
              }
            >
              {found.error.message}
            </Alert>
          </div>
        )}
        {nothing && (
          <div className="flex flex-col items-center gap-2 px-4 pt-10 pb-9 text-center">
            <p className="text-[14px] font-semibold">No work items found</p>
            <p className="text-[13px] text-muted-foreground">{search.length === 1 ? "Type at least two characters, or a code." : "Check the spelling, or use fewer words."}</p>
            <Button variant="outline" size="small" onClick={clear}>
              Clear search
            </Button>
          </div>
        )}
        {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a select cannot have links */}
        <div role="listbox" id={`${id}-list`} aria-label="Results" className="flex flex-col">
          {groups.map(({ name, options: rows }, n) => (
            // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a list box has groups, and no fieldset
            <div key={rows[0]!.key.split(":")[0]} role="group" aria-labelledby={`${id}-group-${n}`} className="flex flex-col">
              <p id={`${id}-group-${n}`} className="flex h-[30px] shrink-0 items-end px-2.5 text-[11px] font-semibold tracking-[0.5px] text-muted-foreground uppercase">
                {name}
              </p>
              {rows.map((option) => (
                <Row key={option.key} id={domId(option)} option={option} isActive={option === active} onPoint={() => setChosen(option.key)} onClose={onClose} />
              ))}
            </div>
          ))}
        </div>
      </div>
      <div className="flex h-[42px] shrink-0 items-center gap-4 overflow-hidden border-t border-border bg-sidebar px-4 text-[12px] whitespace-nowrap text-muted-foreground">
        <Hint keys="↑↓">Navigate</Hint>
        <Hint keys="↵">Open</Hint>
        <Hint keys={modifierKey === "⌘" ? "⌘↵" : "Ctrl ↵"}>Open in new tab</Hint>
        <span className="ml-auto flex items-center gap-1.5 max-sm:hidden">
          <Icon icon={CommandIcon} size={12} />
          Pacetion search
        </span>
      </div>
    </dialog>
  );
}

type RowProps = { id: string; option: Option; isActive: boolean; onPoint: () => void; onClose: () => void };

function Row({ id, option, isActive, onPoint, onClose }: RowProps) {
  const meta = (isActive && option.activeMeta) || option.meta;
  const look = {
    id,
    role: "option",
    "aria-selected": isActive,
    tabIndex: -1,
    onMouseMove: isActive ? undefined : onPoint,
    // The focus stays in the field.
    onMouseDown: (event: { preventDefault: () => void }) => event.preventDefault(),
    className: `flex h-10 w-full shrink-0 items-center gap-2.5 rounded-md px-2.5 text-left text-[14px] ${isActive ? "bg-muted" : ""}`,
    children: (
      <>
        <span className="flex size-[18px] shrink-0 items-center justify-center">{option.icon}</span>
        <span className={`min-w-0 truncate ${isActive ? "font-medium" : ""}`}>{option.title}</span>
        <span className={`flex-1 truncate text-[13px] text-muted-foreground ${option.metaFirst ? "min-w-[55%]" : "min-w-[25%]"}`}>{meta}</span>
        {isActive ? <Keycap>↵</Keycap> : option.shortcut && <Keycap>{option.shortcut}</Keycap>}
      </>
    ),
  } as const;
  if (!("target" in option)) {
    return <button type="button" {...look} onClick={option.run} />;
  }
  return (
    <Link
      {...option.target}
      {...look}
      onClick={(event) => {
        // Otherwise it opens somewhere else, and the search stays.
        if (!(event.ctrlKey || event.metaKey || event.shiftKey || event.altKey)) onClose();
      }}
    />
  );
}

function Hint({ keys, children }: { keys: string; children: string }) {
  return (
    <span className="flex items-center gap-1.5">
      <Keycap>{keys}</Keycap>
      {children}
    </span>
  );
}

const itemOption = (slug: string, item: WorkItemRef, group: string, title: ReactNode, more?: ReactNode): Option => ({
  key: `${group}:${item.id}`,
  icon: <StatusIcon status={refStatus(item)} />,
  title,
  meta: more ?? (
    <>
      {item.code}
      <span className="sr-only"> · {item.status_name}</span>
    </>
  ),
  activeMeta: more ? undefined : `${item.code} · ${item.status_name}`,
  metaFirst: Boolean(more),
  target: linkOptions({ to: "/$slug/work-items/$item", params: { slug, item: item.code } }),
});
const refOption = (slug: string, item: WorkItemRef) => itemOption(slug, item, "recent", item.title);
const hitOption = (slug: string, item: FoundWorkItem) =>
  itemOption(
    slug,
    item,
    "hit",
    <Marked text={item.title} matches={item.title_matches} />,
    item.excerpt && <Excerpt before={`${item.code} · ${item.found_in === "comment" ? "Comment" : "Description"}: “`} {...item.excerpt} />,
  );

type Action = {
  /** What people may type for it. */
  words: string;
  /** Whether it is there before someone types. */
  always?: boolean;
  /** Whether it stands below the results of any search. */
  usual?: boolean;
  option: Option;
};

/** What the person may do. While `isPending`, projects can be missing that the search is about. */
function useActions(workspace: Workspace, current: Project | undefined, search: string, onClose: () => void): { actions: Action[]; isPending: boolean } {
  const { slug } = workspace;
  const create = useNewWorkItem();
  const first = useInfiniteQuery(projectsQuery(slug));
  // The server only has to look when there are more projects. It looks for a part of the name.
  const wanted = search.replace(/^(go )?(to )?/i, "").slice(0, maxProjectSearch);
  const others = useInfiniteQuery({ ...projectsQuery(slug, { search: wanted }), enabled: wanted !== "" && first.hasNextPage });
  const projects = new Map([first, others].flatMap(({ data }) => data?.pages.flatMap((page) => page.items) ?? []).map((project) => [project.id, project]));
  const go = (name: string, icon: IconSvgElement, target: Target, more: Partial<Action> = {}): Action => {
    const title = `Go to ${name}`;
    return { words: title, ...more, option: { key: `action:${more.words ?? title}`, icon: <Icon icon={icon} className="text-muted-foreground" />, title, target } };
  };
  const actions: Action[] = [];
  if (create) {
    const run = () => {
      onClose();
      create();
    };
    const option = { key: "action:create", icon: <Icon icon={Add01Icon} className="text-muted-foreground" />, title: "Create work item", shortcut: "C", run };
    actions.push({ words: "Create new work item", always: true, usual: true, option });
  }
  if (current) {
    const cycles = linkOptions({ to: "/$slug/projects/$project/cycles", params: { slug, project: current.identifier } });
    const views = linkOptions({ to: "/$slug/projects/$project/views", params: { slug, project: current.identifier } });
    const pages = linkOptions({ to: "/$slug/projects/$project/pages", params: { slug, project: current.identifier } });
    actions.push(go("Cycles", RefreshIcon, cycles, { always: true, usual: true }), go("Views", ViewIcon, views, { always: true, usual: true }), go("Pages", File02Icon, pages, { always: true, usual: true }));
  }
  actions.push(
    go("Home", Home01Icon, linkOptions({ to: "/$slug", params: { slug } }), { always: true }),
    go("Projects", Folder01Icon, linkOptions({ to: "/$slug/projects", params: { slug } }), { always: true, usual: true }),
    go("Your work", UserCircleIcon, linkOptions({ to: "/$slug/your-work", params: { slug } })),
    go("Inbox", InboxIcon, linkOptions({ to: "/$slug/inbox", params: { slug } })),
    go("Archive", Archive01Icon, linkOptions({ to: "/$slug/archive", params: { slug } })),
    go("Docs", BookOpen01Icon, linkOptions({ to: "/$slug/docs", params: { slug } })),
    go("Settings", Settings01Icon, linkOptions({ to: can(workspace, "workspace.manage") ? "/$slug/settings/general" : "/$slug/settings/profile", params: { slug } }), { always: true }),
  );
  if (can(workspace, "member.view")) {
    actions.push(
      go("Members", UserMultipleIcon, linkOptions({ to: "/$slug/settings/members", params: { slug } })),
      go("Labels", Tag01Icon, linkOptions({ to: "/$slug/settings/labels", params: { slug } })),
    );
  }
  for (const { identifier, name } of projects.values()) {
    actions.push(go(name, CubeIcon, linkOptions({ to: "/$slug/projects/$project", params: { slug, project: identifier } }), { words: `Go to ${name} ${identifier}` }));
  }
  return { actions, isPending: first.isLoading || others.isLoading };
}
