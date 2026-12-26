import { Add01Icon, AlertSquareIcon, ArrowDown01Icon, Calendar03Icon, CheckListIcon, LeftToRightListBulletIcon, LockIcon, ReloadIcon, UserIcon, UserMultipleIcon } from "@hugeicons/core-free-icons";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useRouter } from "@tanstack/react-router";
import { type ReactNode, useCallback, useEffect, useEffectEvent, useMemo, useRef, useState } from "react";
import type { MissingFilter, Project, SavedView, User, WorkItem, Workspace } from "../../api/client";
import { statusesQuery, useAllCycles, useAllLabels, useAllViews, viewQuery, workItemGroupsQuery, workItemsKey } from "../../api/queries";
import { AppShell } from "../../components/app-shell";
import { Button } from "../../components/button";
import { copyText } from "../../components/copy";
import { Alert, EmptyState } from "../../components/feedback";
import { Icon, type IconSvgElement } from "../../components/icon";
import { Menu, MenuItem } from "../../components/menu";
import { useToast } from "../../components/toast";
import { modifierKey } from "../../device";
import { canShareViews } from "../../roles";
import { count } from "../../time";
import { InviteButton } from "../members/invite-button";
import { useAccessCheck } from "../members/table-parts";
import type { ViewOrigin } from "../work-item/item-link";
import type { OnChange } from "../work-items/filters";
import { headingOf } from "../work-items/list";
import { isTyping, useNewWorkItem } from "../work-items/new-work-item";
import { filtersOf, today } from "../work-items/view";
import { type Sources, textOf } from "./cells";
import { explain, newerView, useViewChange } from "./changes";
import { DeleteViewModal, MakePersonalModal, RenameViewModal, SaveViewModal } from "./modals";
import { type BuiltIn, builtIn, changedSheet, columns, isBuiltIn, isSame, parseViewSearch, searchOfSheet, settingsOf, type Sheet, sheetOf, type ViewSearch } from "./settings";
import { Table } from "./table";
import { Toolbar, without } from "./toolbar";
import { toTsv } from "./tsv";

type ScreenProps = {
  user: User;
  workspace: Workspace;
  project: Project;
  /** The ID of a saved view, or the name of a built-in one. */
  view: string;
  search: ViewSearch;
};

/** The work items of a project as a table, with the filters and the columns of a view. */
export function ViewsScreen(props: ScreenProps) {
  const { user, workspace, project, view: id } = props;
  const query = useQuery({ ...viewQuery(workspace.slug, project.id, id), enabled: !isBuiltIn(id) });
  // Its author can take it back, or delete it.
  useAccessCheck(query.error);
  const name = isBuiltIn(id) ? builtIn[id].name : query.data?.name;
  return (
    <AppShell
      user={user}
      workspace={workspace}
      title="Views"
      section="projects"
      project={project}
      parent={<span className="max-w-60 truncate">{project.name}</span>}
      actions={<InviteButton workspace={workspace} />}
    >
      <title>{`${name ?? "Views"} · ${project.name} · Pacetion`}</title>
      <h1 className="sr-only">Views</h1>
      {isBuiltIn(id) ? <View {...props} stored={builtIn[id].sheet} /> : query.data && <View {...props} saved={query.data} stored={sheetOf(query.data.settings)} />}
    </AppShell>
  );
}

type Open = "save" | "rename" | "personal" | "delete";

type ViewProps = ScreenProps & {
  /** Missing for a built-in view. */
  saved?: SavedView;
  stored: Sheet;
};

function View({ user, workspace, project, view: id, search, saved, stored }: ViewProps) {
  const { slug } = workspace;
  const navigate = useNavigate();
  const router = useRouter();
  const toast = useToast();
  // A dialog is about one view. It goes away when the browser goes back to another one.
  const [opened, setOpened] = useState<{ view: string; dialog: Open }>();
  const open = opened?.view === id ? opened.dialog : undefined;
  const setOpen = (dialog: Open | undefined) => setOpened(dialog && { view: id, dialog });
  const close = () => setOpen(undefined);
  const place = useMemo(() => ({ slug, project: project.id }), [slug, project.id]);
  const change = useViewChange(place, saved?.id ?? "");
  const to = "/$slug/projects/$project/views/$view" as const;
  const paramsOf = (view: string) => ({ slug, project: project.identifier, view });

  const version = saved?.version ?? 0;
  const inUrl = changedSheet(search);
  const changed = inUrl && !isSame(inUrl, stored) ? inUrl : undefined;
  const sheet = changed ?? stored;
  // What the user has changed is about a version that somebody replaced meanwhile (INV-5).
  const isOutdated = changed !== undefined && saved !== undefined && search.from! < version;

  /** Puts what is not saved into the URL, where it survives a reload. Nothing is there for a view as it is stored. */
  const setSearch = (next: (search: ViewSearch) => ViewSearch) =>
    void navigate({ to, params: paramsOf(id), search: (now: Record<string, unknown>) => next(parseViewSearch(now)), replace: true });
  const setSheet: OnChange<Sheet> = (update) =>
    setSearch((now) => {
      const current = changedSheet(now) ?? stored;
      const next = { ...current, ...(typeof update === "function" ? update(current) : update) };
      return isSame(next, stored) ? {} : searchOfSheet(next, now.from ?? version);
    });
  const reset = () => setSearch(() => ({}));
  /** Whether this view is still the open one, for answers that come after the user went elsewhere. */
  const isHere = () => router.latestLocation.pathname.endsWith(`/views/${id}`);

  const save = () => {
    if (!saved?.can_edit) return setOpen("save");
    change.mutate(
      { version: search.from!, settings: settingsOf(sheet) },
      {
        onSuccess: (view) => {
          toast({ title: "View saved", description: view.name, topic: "view" });
          if (!isHere()) return;
          // What was changed since then is not saved yet.
          setSearch((now) => {
            const current = changedSheet(now);
            return !current || isSame(current, sheet) ? {} : searchOfSheet(current, view.version);
          });
        },
        onError: (error) => {
          if (!newerView(error)) toast({ failed: true, title: "Couldn't save the view", description: explain(error), topic: "view" });
        },
      },
    );
  };
  /** Changes besides the settings do not make what the user has not saved outdated. */
  const follow = (view: SavedView, before: number) => {
    if (isHere()) setSearch((now) => (now.from === before ? { ...now, from: view.version } : now));
  };
  const share = () =>
    change.mutate(
      { version, visibility: saved?.visibility === "shared" ? "personal" : "shared" },
      {
        onSuccess: (view) => {
          follow(view, version);
          const description = view.visibility === "shared" ? `Everyone who can see ${project.name} can open it now.` : "Only you can open it now.";
          toast({ title: view.visibility === "shared" ? "View shared" : "View is personal", description, topic: "view" });
        },
        onError: (error) => {
          const description = newerView(error) ? "Someone else changed it in the meantime. Try again if you still want to." : explain(error);
          toast({ failed: true, title: "Couldn't change the view", description, topic: "view" });
        },
      },
    );
  const copyLink = () =>
    void copyText(`${window.location.origin}/${slug}/projects/${project.identifier}/views/${id}`).then(
      () => toast({ title: "Link copied", description: "It opens the view as it is saved.", topic: "copy" }),
      () => toast({ failed: true, title: "Couldn't copy the link", description: "The browser refused.", topic: "copy" }),
    );
  const isForeign = saved?.author !== undefined && saved.author.user_id !== user.id;
  const modal = { slug, project, onClose: close };

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex shrink-0 flex-wrap items-center border-b border-border">
        <ViewTabs place={place} current={id} saved={saved} linkTo={(view) => ({ to, params: paramsOf(view) })} onNew={() => setOpen("save")}>
          {saved?.can_edit && (
            <Menu
              label={`Actions for ${saved.name}`}
              align="left"
              width={220}
              trigger={<Icon icon={ArrowDown01Icon} size={14} />}
              triggerClassName="-ml-1.5 flex h-full items-center rounded-md pr-2 pl-1 text-muted-foreground hover:text-foreground focus-visible:outline-offset-[-2px]"
            >
              <MenuItem onClick={() => setOpen("rename")}>Rename…</MenuItem>
              {saved.visibility === "personal"
                ? canShareViews(project) && <MenuItem onClick={share}>Share with the project</MenuItem>
                : saved.can_make_personal && <MenuItem onClick={isForeign ? () => setOpen("personal") : share}>Make personal</MenuItem>}
              <MenuItem onClick={copyLink}>Copy link</MenuItem>
              <MenuItem onClick={() => setOpen("delete")}>Delete view</MenuItem>
            </Menu>
          )}
        </ViewTabs>
        {changed && (
          <div className="flex items-center gap-1.5 px-4 max-md:h-11 max-md:w-full max-md:border-t max-md:border-border md:h-[52px]">
            <span className="mr-auto text-[12px] whitespace-nowrap text-warning">Unsaved changes</span>
            <Button variant="ghost" size="tiny" onClick={reset} className="px-2 text-muted-foreground">
              Reset
            </Button>
            {/* The notice below has the same button. */}
            {!(isOutdated && !saved.can_edit) && (
              <Button variant="outline" size="tiny" loading={change.isPending} onClick={save} className="h-[30px]!">
                {saved && !saved.can_edit ? "Save as new view" : "Save view"}
              </Button>
            )}
          </div>
        )}
      </div>
      {isOutdated && (
        <div role="alert" className="flex min-h-11 shrink-0 flex-wrap items-center gap-2 border-b border-border bg-warning-muted px-4 py-1.5 text-[13px]">
          <p className="min-w-0 flex-1 basis-60 break-words max-lg:basis-full">
            {saved.updated_by?.user_id === user.id ? "You changed this view in another window." : `${saved.updated_by?.name ?? "Someone"} changed this view while you were working on it.`} Your changes are still here.
          </p>
          <Button variant="outline" size="small" onClick={reset}>
            Load latest
          </Button>
          <Button variant="outline" size="small" onClick={() => setOpen("save")}>
            Save as new view
          </Button>
        </div>
      )}
      <Sheets key={id} user={user} place={place} view={id} search={search} sheet={sheet} onChange={setSheet} />
      {open === "save" && (
        <SaveViewModal
          {...modal}
          sheet={sheet}
          onSaved={(view) => {
            if (!isHere()) return;
            close();
            void navigate({ to, params: paramsOf(view.id), search: {} });
          }}
        />
      )}
      {saved && open === "rename" && (
        <RenameViewModal
          {...modal}
          view={saved}
          onChanged={(view, before) => {
            if (!isHere()) return;
            follow(view, before);
            close();
          }}
        />
      )}
      {saved?.author && open === "personal" && (
        <MakePersonalModal
          {...modal}
          view={saved}
          author={saved.author.name}
          onChanged={(view) => {
            toast({ title: "View is personal", description: `Only ${view.author?.name ?? "its author"} can open it now.`, topic: "view" });
            if (!isHere()) return;
            close();
            void navigate({ to, params: paramsOf("all-work"), search: {}, replace: true });
          }}
        />
      )}
      {saved && open === "delete" && (
        <DeleteViewModal
          {...modal}
          view={saved}
          onDeleted={() => {
            toast({ title: "View deleted", description: saved.name, topic: "view" });
            if (!isHere()) return;
            close();
            void navigate({ to, params: paramsOf("all-work"), search: {}, replace: true });
          }}
        />
      )}
    </div>
  );
}

const icons: Record<BuiltIn, IconSvgElement> = { "all-work": LeftToRightListBulletIcon, "my-open": UserIcon, "high-priority": AlertSquareIcon, "due-this-week": Calendar03Icon };

type ViewTabsProps = {
  place: Sources["place"];
  current: string;
  /** The current one, which can be newer than in the list. */
  saved: SavedView | undefined;
  linkTo: (view: string) => { to: "/$slug/projects/$project/views/$view"; params: { slug: string; project: string; view: string } };
  onNew: () => void;
  /** Stands in the current tab. */
  children: ReactNode;
};

function ViewTabs({ place, current, saved, linkTo, onNew, children }: ViewTabsProps) {
  const views = useAllViews(place.slug, place.project);
  const nav = useRef<HTMLElement>(null);
  const known = saved === undefined || views.items.some(({ id }) => id === saved.id);
  useEffect(() => {
    if (known) nav.current?.querySelector(`[data-view="${current}"]`)?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [current, known]);
  const items = views.items.map((view) => (view.id === saved?.id ? saved : view));
  const tabs = [
    ...Object.entries(builtIn).map(([id, { name }]) => ({ id, name, icon: icons[id as BuiltIn], note: "" })),
    ...(known ? items : [...items, saved]).map(({ id, name, visibility }) => ({ id, name, icon: visibility === "shared" ? UserMultipleIcon : LockIcon, note: visibility === "shared" ? "(shared)" : "(personal)" })),
  ];
  return (
    <nav ref={nav} aria-label="Views" className="relative flex h-[52px] min-w-0 flex-1 basis-60 items-center gap-1 overflow-x-auto px-4 max-md:basis-full">
      {tabs.map(({ id, name, icon, note }) => (
        <span key={id} data-view={id} data-menu-anchor className={`flex h-8 shrink-0 items-center rounded-md ${id === current ? "bg-muted" : "text-muted-foreground"}`}>
          <Link
            {...linkTo(id)}
            search={{}}
            // Also with changes that are not saved. Then it leads back to what is.
            activeOptions={{ includeSearch: false }}
            className="flex h-full max-w-56 items-center gap-[7px] rounded-md px-2.5 text-[13px] font-medium hover:text-foreground focus-visible:outline-offset-[-2px]"
          >
            <Icon icon={icon} size={14} />
            <span className="truncate">
              {name} {note && <span className="sr-only">{note}</span>}
            </span>
          </Link>
          {id === current && children}
        </span>
      ))}
      <button type="button" onClick={onNew} className="flex h-8 shrink-0 items-center gap-[7px] rounded-md px-2.5 text-[13px] text-muted-foreground hover:text-foreground focus-visible:outline-offset-[-2px]">
        <Icon icon={Add01Icon} size={14} />
        New view
      </button>
      {views.error && <span className="shrink-0 text-[12px] text-destructive">Couldn't load the saved views</span>}
    </nav>
  );
}

const nothing: ReadonlySet<string> = new Set();

type SheetsProps = {
  user: User;
  place: Sources["place"];
  view: string;
  search: ViewSearch;
  sheet: Sheet;
  onChange: OnChange<Sheet>;
};

/** The filters, the table and what it adds up to. */
function Sheets({ user, place, view, search, sheet, onChange }: SheetsProps) {
  const { slug, project } = place;
  const queryClient = useQueryClient();
  const openNew = useNewWorkItem();
  const statuses = useQuery(statusesQuery(slug, project));
  const labels = useAllLabels(slug);
  const cycles = useAllCycles(slug, project);
  const filters = filtersOf(sheet);
  const groupBy = sheet.group === "none" ? "status" : sheet.group;
  const groups = useQuery({
    ...workItemGroupsQuery(slug, project, { ...filters, group_by: groupBy }),
    // While a filter changes, the old groups stay. Those of another field would have other keys.
    placeholderData: (previous, query) => ((query?.queryKey.at(-1) as { group_by?: string } | undefined)?.group_by === groupBy ? previous : undefined),
  });
  useAccessCheck(groups.error ?? statuses.error ?? labels.error ?? cycles.error);
  const error = (!groups.data && groups.error) || (!statuses.data && statuses.error);

  const now = today(user.timezone);
  const statusList = statuses.data?.items;
  const labelsById = useById(labels.pages);
  const cyclesById = useById(cycles.pages);
  const sources = useMemo<Sources>(
    () => ({ place: { slug, project }, statuses: statusList ?? [], labels: labelsById, cycles: cyclesById, timezone: user.timezone, today: now }),
    [slug, project, statusList, labelsById, cyclesById, user.timezone, now],
  );

  const missing = groups.data?.missing ?? [];
  const total = groups.data?.groups.reduce((sum, group) => sum + group.count, 0);
  const points = groups.data?.groups.reduce((sum, group) => sum + group.estimate, 0) ?? 0;
  const shownGroups =
    sheet.group === "none"
      ? [{ key: "", icon: null, name: "", count: total ?? 8 }]
      : (groups.data?.groups.map(({ key, name, count: size }) => ({ key, count: size, ...headingOf(sheet.group as Exclude<Sheet["group"], "none">, key, name, statusList ?? [], cycles.items) })) ?? []);

  // The rows that the table shows, in its order. Only they can be selected.
  const [shown, setShown] = useState<Readonly<Record<string, WorkItem[]>>>({});
  const show = useCallback((key: string, items: WorkItem[]) => setShown((current) => ({ ...current, [key]: items })), []);
  const inGroups = shownGroups.flatMap(({ key }) => shown[key] ?? []);
  const rows = [...new Map(inGroups.map((item) => [item.id, item])).values()];
  // A changed row stays where it was, until the group that it belongs to now is loaded and has it too.
  const twice = rows.length < inGroups.length;
  useEffect(() => {
    if (twice) void queryClient.invalidateQueries({ queryKey: workItemsKey(slug, project) });
  }, [twice, queryClient, slug, project]);
  // Other filters begin without a selection: nobody knows any more what is in it.
  const about = JSON.stringify(filters);
  const [selection, setSelection] = useState({ about, ids: nothing });
  const selected = selection.about === about ? selection.ids : nothing;
  const select = useCallback(
    (ids: string[], isSelected: boolean) =>
      setSelection((current) => {
        const before = current.about === about ? [...current.ids] : [];
        return { about, ids: new Set(isSelected ? [...before, ...ids] : before.filter((id) => !ids.includes(id))) };
      }),
    [about],
  );
  const chosen = rows.filter(({ id }) => selected.has(id));
  useCopyRows(chosen, sheet, sources);

  const origin = useOriginOf(view, search, sheet);

  return (
    <>
      <Toolbar user={user} slug={slug} project={project} statuses={statusList ?? []} sheet={sheet} missing={missing} onChange={onChange} />
      <div data-scrolls="always" className="relative flex min-h-0 flex-1 flex-col overflow-auto">
        {error ? (
          <div className="p-4">
            <Alert
              title="Couldn't load work items"
              action={
                <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void Promise.all([groups, statuses].map((query) => query.refetch()))}>
                  Try again
                </Button>
              }
            >
              {error.message}
            </Alert>
          </div>
        ) : (
          <Table sheet={sheet} sources={sources} origin={origin} groups={total === 0 ? [] : shownGroups} selected={selected} onSelect={select} onShow={show} rows={rows} onChange={onChange} />
        )}
        {!error && total === 0 && (
          <div className="sticky left-0 flex flex-col items-center px-4 pt-[74px] pb-10 text-center">
            {groups.data?.total === 0 && missing.length === 0 ? (
              <EmptyState icon={CheckListIcon} title="No work items yet" description="Work items track everything your team is doing.">
                <Button icon={Add01Icon} onClick={() => openNew?.()}>
                  New work item
                </Button>
              </EmptyState>
            ) : missing.length > 0 ? (
              <MissingNotice missing={missing} onChange={onChange} />
            ) : (
              <>
                <p className="mb-3 text-[13px] text-muted-foreground">No work item matches these filters.</p>
                <Button variant="outline" size="small" onClick={() => onChange({ status: [], priority: [], assignee: [], label: [], cycle: [], due: [], scope: "", title: "", completed: true })}>
                  Clear filters
                </Button>
              </>
            )}
          </div>
        )}
      </div>
      <footer className="flex h-10 shrink-0 items-center gap-4 border-t border-border bg-sidebar px-4 text-[12px] whitespace-nowrap text-muted-foreground">
        <span aria-live="polite">
          {total !== undefined && count(total, "item")}
          {chosen.length > 0 && ` · ${chosen.length} selected`}
        </span>
        {total !== undefined && total > 0 && <span className="font-medium text-foreground">{`Σ Est. ${points} ${points === 1 ? "pt" : "pts"}`}</span>}
        {total !== 0 && <span className="ml-auto truncate max-lg:hidden">{`Double-click a cell to edit · ${modifierKey === "⌘" ? "⌘C" : "Ctrl+C"} to copy rows`}</span>}
      </footer>
    </>
  );
}

const useById = <T extends { id: string }>(pages: { items: T[] }[] | undefined): ReadonlyMap<string, T> =>
  useMemo(() => new Map(pages?.flatMap((page) => page.items.map((item) => [item.id, item] as const))), [pages]);

/** Says why nothing is there, instead of showing more than the view was made for. */
function MissingNotice({ missing, onChange }: { missing: MissingFilter[]; onChange: OnChange<Sheet> }) {
  const order: MissingFilter["filter"][] = ["status", "label", "cycle", "scope", "assignee"];
  const { filter, value } = missing.toSorted((a, b) => order.indexOf(a.filter) - order.indexOf(b.filter))[0]!;
  const why = filter === "assignee" ? "It is about a person who is not available" : `Its ${filter === "scope" ? "cycle" : filter} was deleted`;
  return (
    <>
      <h2 className="text-[16px] font-semibold">{filter === "assignee" ? "A filter of this view finds nobody" : "A filter of this view no longer exists"}</h2>
      <p className="mt-1.5 mb-2 text-[13px] leading-normal text-muted-foreground">{`${why}, so nothing matches it. Remove the filter to see the other work items.`}</p>
      <Button variant="outline" onClick={() => onChange(filter === "scope" ? { scope: "" } : without(filter, value))}>
        Remove the filter
      </Button>
    </>
  );
}

/** What the page of a work item has to know to lead back, and to the ones before and after it. The same view is the same object. */
function useOriginOf(id: string, search: ViewSearch, sheet: Sheet): ViewOrigin {
  const origin = JSON.stringify({ id, search, shown: searchOfSheet(sheet, 0) });
  return useMemo(() => JSON.parse(origin) as ViewOrigin, [origin]);
}

/** Copies the selected rows with a heading, for a spreadsheet. */
function useCopyRows(rows: WorkItem[], sheet: Sheet, sources: Sources) {
  const toast = useToast();
  const copy = useEffectEvent((event: globalThis.KeyboardEvent) => {
    if (event.key.toLowerCase() !== "c" || !(event.ctrlKey || event.metaKey) || event.altKey || event.shiftKey || rows.length === 0) return;
    // A text that somebody has selected comes first.
    if (isTyping(event.target) || document.querySelector("dialog[open]") || window.getSelection()?.isCollapsed === false) return;
    event.preventDefault();
    const header = ["ID", "Title", ...sheet.columns.map((name) => columns[name].name)];
    const text = toTsv([header, ...rows.map((item) => [item.code, item.title, ...sheet.columns.map((name) => textOf(item, name, sources))])]);
    copyText(text).then(
      () => toast({ title: `${count(rows.length, "row")} copied`, description: "Paste them into a spreadsheet.", topic: "copy" }),
      () => toast({ failed: true, title: `Couldn't copy ${count(rows.length, "row")}`, description: "The browser refused access to the clipboard. Allow it for this site, and try again.", topic: "copy" }),
    );
  });
  useEffect(() => {
    const listen = (event: globalThis.KeyboardEvent) => copy(event);
    document.addEventListener("keydown", listen);
    return () => document.removeEventListener("keydown", listen);
  }, []);
}
