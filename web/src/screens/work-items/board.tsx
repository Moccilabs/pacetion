import { Add01Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type ReactNode, useCallback, useEffect, useEffectEvent, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { Label, Status, WorkItem, WorkItemGroup } from "../../api/client";
import { workItemsQuery } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Icon } from "../../components/icon";
import { useHold } from "../../live/hold";
import { Card, type CardActions, CardGhost, isDone } from "./card";
import { type Dragged, type Target, useDrag } from "./drag";
import { StatusIcon } from "./fields";
import { useNear } from "./group";
import { arrange, countWith, type Move, type Spot, useLoadedAt, useMoves } from "./moves";
import { filtersOf, type ListSearch, type View } from "./view";

const pageSize = 30;

type BoardProps = {
  place: { slug: string; project: string };
  view: View;
  /** The same for the pages of its work items. */
  list: ListSearch;
  /** The columns, from left to right. */
  statuses: Status[];
  /** How many cards each column has on the server, and when that was loaded. Columns without any are missing. */
  groups: WorkItemGroup[] | undefined;
  countedAt: number;
  labels: Label[];
  today: string;
  onAdd: ((statusId: string) => void) | undefined;
};

/** A card that the arrow keys move. It is nowhere else until it is put down. */
type Carried = { item: WorkItem; target: Target };

const isSame = (a: Target, b: Target) => a.statusId === b.statusId && a.index === b.index;

/** The work items of a project as cards, with a column for every status. */
export function Board({ place, view, list, statuses, groups, countedAt, labels, today, onAdd }: BoardProps) {
  const board = useRef<HTMLDivElement>(null);
  const help = useId();
  const navigate = useNavigate();
  const [carried, setCarried] = useState<Carried>();
  const [announcement, setAnnouncement] = useState("");
  // The card whose handle gets the focus next.
  const focused = useRef<string>(undefined);
  const handleOf = (id: string) => board.current?.querySelector<HTMLElement>(`[data-handle="${CSS.escape(id)}"]`);
  const { moves, move } = useMoves(place, ({ id, code }) => {
    // Who has turned to something else stays there.
    if (document.activeElement === handleOf(id)) focused.current = id;
    setAnnouncement(`${code} is back in its place.`);
  });
  // The cards that each column shows, for working out who is next to a place.
  const shown = useRef(new Map<string, WorkItem[]>());
  const onShow = useCallback((statusId: string, items: WorkItem[]) => void shown.current.set(statusId, items), []);

  const labelsById = useMemo(() => new Map(labels.map((label) => [label.id, label])), [labels]);
  const columns = statuses.filter(({ id, category }) => (view.status.length === 0 || view.status.includes(id)) && (view.completed || category !== "done"));
  const countOf = (statusId: string) => countWith(groups?.find(({ key }) => key === statusId)?.count ?? 0, statusId, moves, countedAt);

  const others = (item: WorkItem, statusId: string) => (shown.current.get(statusId) ?? []).filter(({ id }) => id !== item.id);
  const placeOf = (item: WorkItem): Target => ({ statusId: item.status_id, index: (shown.current.get(item.status_id) ?? []).findIndex(({ id }) => id === item.id) });
  const describe = (item: WorkItem, { statusId, index }: Target) => {
    const name = statuses.find(({ id }) => id === statusId)?.name;
    // Without other cards, the column may be hidden or on its way. Then nobody knows the place.
    if (others(item, statusId).length === 0) return name;
    return `${name}, place ${index + 1} of ${countOf(statusId) + (item.status_id === statusId ? 0 : 1)}`;
  };

  const put = (item: WorkItem, target: Target) => {
    if (isSame(target, placeOf(item))) return;
    const cards = others(item, target.statusId);
    const [before, after] = [cards[target.index - 1], cards[target.index]];
    const spot: Spot = { status_id: target.statusId, ...(before ? { after: before.id } : after && { before: after.id }) };
    setAnnouncement(`Moved ${item.code} to ${describe(item, target)}.`);
    move(item, spot);
  };
  const { dragged, ghost, press } = useDrag(board, put);
  useHold(dragged !== undefined || carried !== undefined);

  // A card that gets into another column is a new element there, so it has to get the focus again.
  useLayoutEffect(() => {
    if (!focused.current) return;
    const handle = handleOf(focused.current);
    focused.current = undefined;
    handle?.focus();
    handle?.closest("li")?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  });

  const putBack = () => {
    if (!carried) return;
    setAnnouncement(`${carried.item.code} is back in its place.`);
    setCarried(undefined);
  };
  // Who turns to something else does not leave a card in the air.
  const isCarrying = carried !== undefined;
  const onPress = useEffectEvent(putBack);
  useEffect(() => {
    if (!isCarrying) return;
    const listener = () => onPress();
    window.addEventListener("pointerdown", listener, { capture: true });
    return () => window.removeEventListener("pointerdown", listener, { capture: true });
  }, [isCarrying]);
  const handlers: CardActions = {
    press,
    open: ({ code }) => void navigate({ to: "/$slug/work-items/$item", params: { slug: place.slug, item: code }, state: { list } }),
    toggle: (item) => {
      focused.current = item.id;
      if (carried?.item.id === item.id) {
        setCarried(undefined);
        if (isSame(carried.target, placeOf(carried.item))) setAnnouncement(`${item.code} stays in its place.`);
        else put(carried.item, carried.target);
        return;
      }
      const target = placeOf(item);
      setCarried({ item, target });
      setAnnouncement(`Picked up ${item.code}. ${describe(item, target)}. Move it with the arrow keys, put it down with Space, or press Escape to leave it where it was.`);
    },
    key: (key, item) => {
      if (!carried) return false;
      if (key === "Escape" || key === "Tab") {
        focused.current = item.id;
        putBack();
        return key === "Escape";
      }
      const { statusId, index } = carried.target;
      const at = columns.findIndex(({ id }) => id === statusId);
      let target: Target | undefined;
      if (key === "ArrowUp") target = { statusId, index: Math.max(0, index - 1) };
      else if (key === "ArrowDown") target = { statusId, index: Math.min(others(item, statusId).length, index + 1) };
      else if (key === "ArrowLeft" || key === "ArrowRight") {
        const next = columns[at + (key === "ArrowLeft" ? -1 : 1)]?.id ?? statusId;
        target = { statusId: next, index: Math.min(others(item, next).length, index) };
      }
      if (!target) return false;
      focused.current = item.id;
      setCarried({ item: carried.item, target });
      setAnnouncement(`${item.code}: ${describe(carried.item, target)}.`);
      return true;
    },
    moveTo: (item, statusId) => {
      focused.current = item.id;
      put(item, { statusId, index: 0 });
    },
    step: (item, by) => {
      focused.current = item.id;
      const { statusId, index } = placeOf(item);
      put(item, { statusId, index: index + by });
    },
  };
  // The cards get the same functions all the time, which call the latest ones.
  const latest = useRef(handlers);
  useLayoutEffect(() => {
    latest.current = handlers;
  });
  const [actions] = useState<CardActions>(() => ({
    press: (...args) => latest.current.press(...args),
    open: (...args) => latest.current.open(...args),
    toggle: (...args) => latest.current.toggle(...args),
    key: (...args) => latest.current.key(...args),
    moveTo: (...args) => latest.current.moveTo(...args),
    step: (...args) => latest.current.step(...args),
  }));

  return (
    // Next to each other every column scrolls by itself. On a phone they stand one below the other.
    <div
      ref={board}
      className={`flex flex-1 flex-col gap-4 bg-sidebar p-4 md:min-h-[360px] md:flex-row md:overflow-x-auto md:p-6 ${dragged ? "cursor-grabbing" : ""}`}
    >
      <p id={help} hidden>
        Press Enter to open it. Press Space to pick it up and move it with the arrow keys.
      </p>
      <output aria-live="assertive" className="sr-only">
        {announcement}
      </output>
      {columns.map((status) => (
        <Column
          key={status.id}
          place={place}
          view={view}
          status={status}
          count={groups && countOf(status.id)}
          moves={moves}
          carried={carried}
          dragged={dragged}
          onShow={onShow}
          onAdd={onAdd}
        >
          {(item, position) => (
            <Card
              key={item.id}
              place={place}
              list={list}
              item={item}
              statuses={statuses}
              labels={labelsById}
              today={today}
              carried={carried?.item.id === item.id}
              hidden={dragged?.item.id === item.id}
              {...position}
              help={help}
              actions={actions}
            />
          )}
        </Column>
      ))}
      {dragged &&
        createPortal(
          <div ref={ghost} className="pointer-events-none fixed z-30" style={{ left: dragged.left, top: dragged.top }}>
            <CardGhost item={dragged.item} done={isDone(dragged.item, statuses)} labels={labelsById} today={today} width={dragged.width} height={dragged.height} />
          </div>,
          document.body,
        )}
    </div>
  );
}

type ColumnProps = {
  place: { slug: string; project: string };
  view: View;
  status: Status;
  count: number | undefined;
  moves: Move[];
  carried: Carried | undefined;
  dragged: Dragged | undefined;
  onShow: (statusId: string, items: WorkItem[]) => void;
  onAdd: ((statusId: string) => void) | undefined;
  children: (item: WorkItem, position: { first: boolean; last: boolean }) => ReactNode;
};

const none: WorkItem[] = [];

/** One status. It loads more cards when its end comes into view. */
function Column({ place, view, status, count, moves, carried, dragged, onShow, onAdd, children }: ColumnProps) {
  const { id, name } = status;
  const query = useInfiniteQuery({
    ...workItemsQuery(place.slug, place.project, { ...filtersOf(view), group_by: "status", group: id, sort: "manual", limit: pageSize }),
    placeholderData: keepPreviousData,
  });
  const { data, isError, isFetching, fetchNextPage } = query;
  const loadedAt = useLoadedAt(query);
  const items = useMemo(() => {
    const loaded = data?.pages.flatMap((page) => page.items) ?? none;
    return arrange(loaded, id, moves, loadedAt);
  }, [data, loadedAt, id, moves]);
  // Before the handlers of the board can ask for them.
  useLayoutEffect(() => {
    onShow(id, items);
    return () => onShow(id, none);
  }, [id, items, onShow]);

  const end = useRef<HTMLDivElement>(null);
  const next = isError ? undefined : data?.pages.at(-1)?.next_cursor;
  const atEnd = useNear(end, next !== undefined);
  useEffect(() => {
    if (atEnd && next !== undefined && !isFetching) void fetchNextPage();
  }, [atEnd, next, isFetching, fetchNextPage]);

  // What the keyboard carries is shown in its new place, what the pointer drags leaves a gap there.
  const cards = carried ? items.filter((item) => item.id !== carried.item.id) : items;
  const rows = carried?.target.statusId === id ? cards.toSpliced(carried.target.index, 0, carried.item) : cards;
  const elements = rows.map((item, n) => children(item, { first: n === 0, last: n === rows.length - 1 }));
  if (dragged?.target.statusId === id) {
    const own = rows.findIndex((item) => item.id === dragged.item.id);
    const { index } = dragged.target;
    const gap = <li key="gap" aria-hidden data-gap className="shrink-0 rounded-xl border border-dashed border-ring/50 bg-muted" style={{ height: dragged.height }} />;
    elements.splice(own >= 0 && index > own ? index + 1 : index, 0, gap);
  }

  return (
    <section data-column={id} aria-label={name} className="flex min-h-0 flex-col gap-2.5 md:min-w-[240px] md:flex-1">
      <div className="flex h-9 shrink-0 items-center gap-2 px-1">
        <StatusIcon status={status} />
        <h2 className="truncate text-[14px] font-semibold">{name}</h2>
        <span className="flex-1 text-[13px] text-muted-foreground">{count}</span>
        {onAdd && (
          <button
            type="button"
            aria-label={`New work item: ${name}`}
            onClick={() => onAdd(id)}
            className="-mr-1.5 flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
          >
            <Icon icon={Add01Icon} />
          </button>
        )}
      </div>
      {/* The space around the cards leaves room for their shadow and outline. */}
      <div data-scrolls className="-m-1 flex min-h-0 flex-col gap-2.5 p-1 md:overflow-y-auto">
        <ol aria-label={name} className="flex flex-col gap-2.5 empty:hidden">
          {elements}
        </ol>
        {!data && !isError && <CardSkeletons count={Math.min(count ?? 2, 4)} />}
        {isError && (
          <Alert
            title="Couldn't load work items"
            action={
              <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void (data ? fetchNextPage() : query.refetch())}>
                Try again
              </Button>
            }
          >
            {query.error.message}
          </Alert>
        )}
        {next !== undefined && (
          <div ref={end} className="flex justify-center">
            {/* Scrolling does the same. */}
            <Button variant="ghost" size="small" loading={query.isFetchingNextPage} onClick={() => void fetchNextPage()}>
              Show more
            </Button>
          </div>
        )}
        {onAdd && (
          <button
            type="button"
            onClick={() => onAdd(id)}
            className="flex h-9 shrink-0 items-center justify-center gap-1.5 rounded-lg border border-border text-[13px] text-muted-foreground hover:bg-accent"
          >
            <Icon icon={Add01Icon} size={14} />
            Add item
          </button>
        )}
      </div>
    </section>
  );
}

function CardSkeletons({ count }: { count: number }) {
  const bar = "h-2.5 rounded-full bg-muted motion-safe:animate-pulse";
  return Array.from({ length: count }, (_, n) => (
    <div key={n} aria-hidden className="flex flex-col gap-4 rounded-xl border border-border bg-card p-3.5 shadow-control">
      <span className={`${bar} w-20`} />
      <span className={bar} style={{ width: `${[82, 65, 74, 58][n % 4]}%` }} />
      <span className={`${bar} w-16`} />
    </div>
  ));
}
