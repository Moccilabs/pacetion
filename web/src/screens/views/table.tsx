import { ArrowDown01Icon, ArrowDown02Icon, ArrowRight01Icon, ArrowUp02Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { type FocusEvent, type KeyboardEvent, memo, type MouseEvent, type ReactNode, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { flushSync } from "react-dom";
import type { WorkItem, WorkItemGroup } from "../../api/client";
import { workItemsQuery } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Checkbox } from "../../components/field";
import { Icon } from "../../components/icon";
import { ItemLink, type ViewOrigin } from "../work-item/item-link";
import { type Change, useItemChange } from "../work-items/changes";
import type { OnChange } from "../work-items/filters";
import { useNear } from "../work-items/group";
import { filtersOf } from "../work-items/view";
import { CellEditor, CellValue, type EditableColumn, isEditable, type Sources } from "./cells";
import { type ColumnName, columns, type Direction, type Sheet, type Sort, usualOrder } from "./settings";

const pageSize = 50;
const rowHeight = 36;

/** One cell. A row has the name of its group in it, because one that was changed can be in two groups for a moment. */
type Position = { row: string; column: string };
type Editing = Position & { typed: string };

type TableProps = {
  sheet: Sheet;
  sources: Sources;
  origin: ViewOrigin;
  /** All groups, each with its icon. Without a grouping they only say how many rows there are. */
  groups: (Pick<WorkItemGroup, "key" | "count"> & { icon: ReactNode; name: string })[];
  selected: ReadonlySet<string>;
  onSelect: (ids: string[], isSelected: boolean) => void;
  /** Reports the rows of a group. Only they can be selected. */
  onShow: (group: string, items: WorkItem[]) => void;
  /** All rows that there are now. */
  rows: WorkItem[];
  onChange: OnChange<Sheet>;
};

/**
 * The work items as a table that is one stop for the Tab key. The arrow keys go from cell to cell,
 * Enter, a double click and typing change one, and Space selects its row.
 */
export function Table({ sheet, sources, origin, groups, selected, onSelect, onShow, rows, onChange }: TableProps) {
  const table = useRef<HTMLTableElement>(null);
  // The cell that the Tab key leads to, and how far down it is.
  const [active, setActive] = useState<Position & { index: number }>({ row: "head", column: "id", index: 0 });
  const [editing, setEditing] = useState<Editing>();
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set());
  const hasFocus = useRef(false);
  // Where people came from on their way up or down.
  const column = useRef("");

  // The row of the active cell can go away, with the focus: it goes to the one that takes its place.
  // Any render can be the one, and the cell that it finds is there afterwards.
  // oxlint-disable-next-line react-hooks/exhaustive-deps
  useLayoutEffect(() => {
    let stop = table.current!.querySelector<HTMLElement>('[tabindex="0"]');
    if (!stop) {
      const all = rowsOf(table.current!);
      const index = Math.min(active.index, all.length - 1);
      const cell = cellIn(all[index]!, active.column);
      setActive({ ...positionOf(cell), index });
      stop = targetOf(cell);
    }
    if (hasFocus.current && document.activeElement === document.body) stop.focus();
  });

  const close = useCallback(() => {
    const cell = table.current?.querySelector<HTMLElement>("[data-editing]");
    // Someone who has clicked elsewhere stays there.
    const returns = document.activeElement === document.body || cell?.contains(document.activeElement);
    flushSync(() => setEditing(undefined));
    if (returns) cell?.focus();
  }, []);
  const toggle = useCallback((key: string) => setCollapsed((current) => new Set(current.has(key) ? [...current].filter((other) => other !== key) : [...current, key])), []);

  const onFocus = (event: FocusEvent<HTMLElement>) => {
    hasFocus.current = true;
    const cell = event.target.closest<HTMLElement>("[data-column]");
    if (!cell) return;
    const next = positionOf(cell);
    if (next.row !== active.row || next.column !== active.column) setActive({ ...next, index: rowsOf(table.current!).indexOf(rowOf(cell)) });
  };

  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    const target = event.target as HTMLElement;
    const cell = target.closest<HTMLElement>("[data-column]");
    if (!cell || event.defaultPrevented || event.nativeEvent.isComposing || target.closest("[popover], [data-editor]")) return;
    const row = rowOf(cell);
    const control = event.ctrlKey || event.metaKey;
    if (event.altKey) return;

    const cells = cellsOf(row);
    const all = rowsOf(table.current!);
    const index = all.indexOf(row);
    const page = Math.max(1, Math.floor((table.current!.parentElement!.clientHeight - rowHeight) / rowHeight) - 1);
    const across = (n: number) => cells[Math.max(0, Math.min(n, cells.length - 1))]!;
    // A row that is one cell, such as the head of a group, does not forget the column.
    const down = (n: number) => cellIn(all[Math.max(0, Math.min(n, all.length - 1))]!, cells.length > 1 ? cell.dataset.column! : column.current);
    const next = {
      ArrowRight: () => across(control ? cells.length : cells.indexOf(cell) + 1),
      ArrowLeft: () => across(control ? 0 : cells.indexOf(cell) - 1),
      Home: () => (control ? cellsOf(all[0]!)[0]! : across(0)),
      End: () => (control ? cellsOf(all.at(-1)!).at(-1)! : across(cells.length)),
      ArrowDown: () => down(control ? all.length : index + 1),
      ArrowUp: () => down(control ? 0 : index - 1),
      PageDown: () => down(index + page),
      PageUp: () => down(index - page),
    }[event.key];
    if (next) {
      event.preventDefault();
      if (cells.length > 1) column.current = cell.dataset.column!;
      const to = next();
      if (event.key === "ArrowRight" || event.key === "ArrowLeft" || event.key === "Home" || event.key === "End") column.current = to.dataset.column!;
      targetOf(to).focus();
      return;
    }

    // Links, buttons and boxes know these keys themselves.
    const isControl = target !== cell;
    if (control || (isControl && (event.key === "Enter" || event.key === " "))) return;
    const id = row.dataset.item;
    if (event.key === " ") {
      event.preventDefault();
      if (id) onSelect([id], !selected.has(id));
      return;
    }
    const starts = event.key === "Enter" || event.key === "F2";
    if (!id || !isEditable(cell.dataset.column!) || !(starts || begins(cell.dataset.column, event.key))) return;
    event.preventDefault();
    setEditing({ ...positionOf(cell), typed: starts ? "" : event.key });
  };

  const onDoubleClick = (event: MouseEvent<HTMLElement>) => {
    const target = event.target as HTMLElement;
    const cell = target.closest<HTMLElement>("[data-column]");
    if (!cell || target.closest("[popover], [data-editor], a, button, label") || !rowOf(cell).dataset.item || !isEditable(cell.dataset.column!)) return;
    setEditing({ ...positionOf(cell), typed: "" });
  };

  const tabIndex = (row: string, name: string) => (active.row === row && active.column === name ? 0 : -1);
  const width = sheet.columns.reduce((sum, name) => sum + columns[name].width, 40 + 76);
  const allSelected = rows.length > 0 && rows.every(({ id }) => selected.has(id));
  const grouping = sheet.group;
  const sort = (by: Sort) => onChange((current) => ({ sort: by, order: current.sort !== by ? usualOrder(by) : current.order === "asc" ? "desc" : "asc" }));
  const heading = (name: string, label: string, by?: Sort) => (
    <th
      key={name}
      scope="col"
      data-column={name}
      tabIndex={by ? undefined : tabIndex("head", name)}
      aria-sort={by === undefined ? undefined : by === sheet.sort ? sortNames[sheet.order] : "none"}
      className={headClass}
      style={{ width: columnWidth(name) }}
    >
      {by ? (
        <button type="button" data-focus tabIndex={tabIndex("head", name)} onClick={() => sort(by)} className="flex h-full w-full items-center gap-1 px-2.5 focus-visible:outline-offset-[-2px]">
          <span className="truncate">{label}</span>
          {by === sheet.sort && <Icon icon={sheet.order === "asc" ? ArrowUp02Icon : ArrowDown02Icon} size={12} strokeWidth={2} className="text-foreground" />}
        </button>
      ) : (
        <span className="px-2.5">{label}</span>
      )}
    </th>
  );

  return (
    // The keys are for the cells in it.
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
    <table
      ref={table}
      // It is the pattern for a table in which people edit.
      // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-to-interactive-role
      role="grid"
      aria-label="Work items"
      aria-multiselectable
      style={{ minWidth: `calc(var(--title) + ${width}px)` }}
      onFocus={onFocus}
      onBlur={() => {
        hasFocus.current = false;
      }}
      onKeyDown={onKeyDown}
      onDoubleClick={onDoubleClick}
      className="w-full table-fixed border-separate border-spacing-0 text-left text-[13px] [--title:160px] md:[--title:220px]"
    >
      <thead>
        <tr data-row="head" className="h-[34px]">
          <th scope="col" data-column="select" className={`${headClass} px-3`} style={{ width: 40 }}>
            <Checkbox
              label="Select all"
              hideLabel
              data-focus
              tabIndex={tabIndex("head", "select")}
              checked={allSelected}
              onChange={() => onSelect(rows.map(({ id }) => id), !allSelected)}
            />
          </th>
          {heading("id", "ID", "number")}
          {heading("title", "Title", "title")}
          {sheet.columns.map((name) => heading(name, headingOf(name), columns[name].sort))}
        </tr>
      </thead>
      {groups.map(({ key, icon, name, count }) => {
        return (
          <tbody key={`${grouping} ${key}`}>
            <Rows
              group={grouping === "none" ? undefined : { key, icon, name }}
              count={count}
              isOpen={grouping === "none" || !collapsed.has(key)}
              onToggle={toggle}
              sheet={sheet}
              sources={sources}
              origin={origin}
              selected={selected}
              onSelect={onSelect}
              onShow={onShow}
              active={active}
              editing={editing}
              onClose={close}
            />
          </tbody>
        );
      })}
    </table>
  );
}

const headClass = "sticky top-0 z-[1] h-[34px] border-r border-b border-border bg-sidebar p-0 text-[12px] font-medium text-muted-foreground last:border-r-0 focus:outline-2 focus:-outline-offset-2 focus:outline-info";
const sortNames: Record<Direction, "ascending" | "descending"> = { asc: "ascending", desc: "descending" };
const headingOf = (name: ColumnName) => columns[name].heading ?? columns[name].name;
const columnWidth = (name: string) => (name === "id" ? 76 : name === "title" ? undefined : columns[name as ColumnName].width);

const rowsOf = (table: HTMLElement) => [...table.querySelectorAll<HTMLElement>("[data-row]")];
const cellsOf = (row: HTMLElement) => [...row.querySelectorAll<HTMLElement>("[data-column]")];
const rowOf = (cell: HTMLElement) => cell.closest<HTMLElement>("[data-row]")!;
const cellIn = (row: HTMLElement, column: string) => cellsOf(row).find((cell) => cell.dataset.column === column) ?? cellsOf(row)[0]!;
const positionOf = (cell: HTMLElement): Position => ({ row: rowOf(cell).dataset.row!, column: cell.dataset.column! });
/** What gets the focus: the link, button or box in the cell, or else the cell. */
const targetOf = (cell: HTMLElement) => cell.querySelector<HTMLElement>("[data-focus]") ?? cell;

/** Whether a key is the beginning of a value. */
const begins = (column: string | undefined, key: string) => (column === "estimate" ? /^\d$/.test(key) : [...key].length === 1);

type RowsProps = Pick<TableProps, "sheet" | "sources" | "origin" | "selected" | "onSelect" | "onShow"> & {
  /** Missing without a grouping. */
  group: { key: string; icon: ReactNode; name: string } | undefined;
  isOpen: boolean;
  onToggle: (key: string) => void;
  /** On the server, also if fewer rows are loaded. */
  count: number;
  active: Position;
  editing: Editing | undefined;
  onClose: () => void;
};

const none: WorkItem[] = [];

/** The rows of one group, or all of them. They are loaded page by page as they come into view. */
function Rows({ group, count, isOpen, onToggle, sheet, sources, origin, selected, onSelect, onShow, active, editing, onClose }: RowsProps) {
  const { slug, project } = sources.place;
  const start = useRef<HTMLTableRowElement>(null);
  const end = useRef<HTMLTableRowElement>(null);
  const [seen, setSeen] = useState(!group);
  const near = useNear(start, !seen);
  if (near && !seen) setSeen(true);
  const query = useInfiniteQuery({
    ...workItemsQuery(slug, project, {
      ...filtersOf(sheet),
      ...(group && sheet.group !== "none" && { group_by: sheet.group, group: group.key }),
      sort: sheet.sort,
      order: sheet.order,
      limit: pageSize,
    }),
    enabled: isOpen && seen,
    placeholderData: keepPreviousData,
  });
  const { data, isError, isFetching, fetchNextPage } = query;
  const items = useMemo(() => (isOpen ? (data?.pages.flatMap((page) => page.items) ?? none) : none), [isOpen, data]);

  // Not `hasNextPage`: it stays the same from page to page, and a fast answer comes before anybody sees `isFetching`.
  const next = isError ? undefined : data?.pages.at(-1)?.next_cursor;
  const hasMore = items.length > 0 && next !== undefined;
  const atEnd = useNear(end, hasMore);
  useEffect(() => {
    if (atEnd && next !== undefined && !isFetching) void fetchNextPage();
  }, [atEnd, next, isFetching, fetchNextPage]);

  const key = group?.key ?? "";
  useEffect(() => {
    onShow(key, items);
    return () => onShow(key, none);
  }, [key, items, onShow]);

  const colSpan = sheet.columns.length + 3;
  return (
    <>
      {group && (
        <tr ref={start} data-row={`group ${key}`}>
          <th scope="rowgroup" colSpan={colSpan} data-column="group" className="h-9 border-b border-border bg-sidebar px-3 font-normal">
            <button
              type="button"
              data-focus
              tabIndex={active.row === `group ${key}` ? 0 : -1}
              aria-expanded={isOpen}
              onClick={() => onToggle(key)}
              className="sticky left-3 flex max-w-80 items-center gap-2 rounded-sm font-medium"
            >
              <Icon icon={isOpen ? ArrowDown01Icon : ArrowRight01Icon} size={14} className="text-muted-foreground" />
              {group.icon}
              <span className="truncate">{group.name}</span>
              <span className="font-normal text-muted-foreground">{count}</span>
            </button>
          </th>
        </tr>
      )}
      {items.map((item) => {
        const row = `${key} ${item.id}`;
        return (
          <Row
            key={item.id}
            row={row}
            item={item}
            shown={sheet.columns}
            sources={sources}
            origin={origin}
            isSelected={selected.has(item.id)}
            onSelect={onSelect}
            active={active.row === row ? active.column : undefined}
            editing={editing?.row === row ? editing : undefined}
            onClose={onClose}
          />
        );
      })}
      {isOpen && !data && !isError && (
        <>
          <SkeletonRows count={Math.min(count, 8)} columns={colSpan} />
          {/* As high as the page that is coming, so that the groups below are not loaded for nothing. */}
          {count > 8 && (
            <tr>
              <td colSpan={colSpan} style={{ height: (Math.min(count, pageSize) - 8) * rowHeight }} className="align-top text-transparent">
                Loading…
              </td>
            </tr>
          )}
        </>
      )}
      {isOpen && isError && (
        <tr>
          <td colSpan={colSpan} className="border-b border-border p-4">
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
          </td>
        </tr>
      )}
      {hasMore && (
        <tr ref={end} data-row={`more ${key}`}>
          <td colSpan={colSpan} data-column="more" className="h-9 border-b border-border px-3">
            {/* Scrolling does the same. */}
            <button
              type="button"
              data-focus
              tabIndex={active.row === `more ${key}` ? 0 : -1}
              aria-disabled={query.isFetchingNextPage}
              onClick={() => !query.isFetchingNextPage && void fetchNextPage()}
              className="sticky left-3 rounded-sm text-[12px] font-medium text-muted-foreground hover:text-foreground"
            >
              {query.isFetchingNextPage ? "Loading…" : "Show more"}
            </button>
          </td>
        </tr>
      )}
    </>
  );
}

const cellClass =
  "relative h-9 truncate border-r border-b border-border px-2.5 py-0 last:border-r-0 scroll-mt-9 focus:outline-2 focus:-outline-offset-2 focus:outline-info data-editing:outline-2 data-editing:-outline-offset-2 data-editing:outline-info";

/** The widest priority goes almost to the edge. */
const lookOf: Partial<Record<ColumnName, string>> = { estimate: "text-right font-mono text-[12px]", priority: "pr-0.5!" };

type RowProps = {
  row: string;
  item: WorkItem;
  shown: Sheet["columns"];
  sources: Sources;
  origin: ViewOrigin;
  isSelected: boolean;
  onSelect: TableProps["onSelect"];
  /** The column of the cell that the Tab key leads to, if it is in this row. */
  active: string | undefined;
  editing: Editing | undefined;
  onClose: () => void;
};

const Row = memo(function Row({ row, item, shown, sources, origin, isSelected, onSelect, active, editing, onClose }: RowProps) {
  const { mutate } = useItemChange(sources.place, item.id);
  const { code } = item;
  const set = (opened: WorkItem, change: Change) => mutate({ item: opened, change });
  const tabIndex = (column: string) => (column === active ? 0 : -1);
  /** With `focus`, something in the cell gets it instead of the cell. */
  const cell = (column: string, className: string, children: ReactNode, focus = false) => (
    // A cell of a grid can be read-only.
    // oxlint-disable-next-line jsx-a11y/role-supports-aria-props
    <td
      key={column}
      data-column={column}
      data-editing={editing?.column === column || undefined}
      tabIndex={focus ? undefined : tabIndex(column)}
      aria-readonly={(!isEditable(column) && column !== "select") || undefined}
      className={`${cellClass} ${className}`}
    >
      {children}
      {editing?.column === column && (
        <CellEditor item={item} column={column as EditableColumn} typed={editing.typed} sources={sources} onSet={set} onClose={onClose} />
      )}
    </td>
  );
  return (
    <tr data-row={row} data-item={item.id} aria-selected={isSelected} className={isSelected ? "bg-info-muted" : ""}>
      {cell(
        "select",
        "px-3! text-clip!",
        <Checkbox label={`Select ${code}`} hideLabel data-focus tabIndex={tabIndex("select")} checked={isSelected} onChange={() => onSelect([item.id], !isSelected)} />,
        true,
      )}
      {cell(
        "id",
        "font-mono text-[12px] text-muted-foreground",
        <ItemLink slug={sources.place.slug} code={code} view={origin} data-focus tabIndex={tabIndex("id")} className="rounded-[2px] hover:text-foreground hover:underline focus-visible:outline-offset-0">
          {code}
        </ItemLink>,
        true,
      )}
      {cell("title", "font-medium", item.title)}
      {shown.map((column) => cell(column, lookOf[column] ?? "", <CellValue item={item} column={column} sources={sources} />))}
    </tr>
  );
});

/** Grey bars in place of rows that are on their way. */
function SkeletonRows({ count, columns: span }: { count: number; columns: number }) {
  return Array.from({ length: Math.max(count, 1) }, (_, n) => (
    <tr key={n}>
      <td aria-hidden colSpan={span} className="h-9 border-b border-border px-3">
        <span className="flex items-center gap-6">
          <span className="h-2.5 w-14 shrink-0 rounded-full bg-muted motion-safe:animate-pulse" />
          <span className="h-2.5 rounded-full bg-muted motion-safe:animate-pulse" style={{ width: `${[42, 31, 54, 37, 26][n % 5]}%` }} />
        </span>
      </td>
    </tr>
  ));
}
