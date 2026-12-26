import { DragDropVerticalIcon, PreferenceHorizontalIcon } from "@hugeicons/core-free-icons";
import { type KeyboardEvent, useState } from "react";
import { flushSync } from "react-dom";
import { Checkbox } from "../../components/field";
import { Icon } from "../../components/icon";
import { Popover } from "../../components/popover";
import { useDrag } from "../../components/use-drag";
import type { OnChange } from "../work-items/filters";
import { type ColumnName, columns, type Sheet } from "./settings";

type ColumnsProps = { shown: ColumnName[]; onChange: OnChange<Sheet> };

/** Chooses the columns, and their order by dragging or with the arrow keys. */
export const ColumnsMenu = ({ className, ...props }: ColumnsProps & { className: string }) => (
  <Popover
    label="Columns"
    align="right"
    width={248}
    triggerClassName={className}
    trigger={
      <>
        <Icon icon={PreferenceHorizontalIcon} size={14} className="text-muted-foreground" />
        Columns
      </>
    }
  >
    {() => <Columns {...props} />}
  </Popover>
);

const rowClass = "flex h-8 items-center gap-2 rounded-sm bg-card px-1.5 hover:bg-accent";

function Columns({ shown, onChange }: ColumnsProps) {
  // Nothing jumps while this is open, although the columns that are not shown have no order.
  const [order, setOrder] = useState(() => [...shown, ...(Object.keys(columns) as ColumnName[]).filter((name) => !shown.includes(name))]);
  const [moved, setMoved] = useState("");
  const move = (from: number, to: number) => {
    const name = order[from];
    if (!name || to < 0 || to >= order.length || from === to) return;
    const next = order.toSpliced(from, 1).toSpliced(to, 0, name);
    setOrder(next);
    setMoved(`${columns[name].name} is number ${to + 1} of ${next.length}.`);
    onChange((current) => ({ columns: next.filter((other) => current.columns.includes(other)) }));
  };
  const drag = useDrag(order.length, move);
  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>, n: number) => {
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (!step) return;
    event.preventDefault();
    event.stopPropagation();
    const button = event.currentTarget;
    flushSync(() => move(n, n + step));
    // The browser takes the focus away from a row that is put elsewhere.
    button.focus();
  };
  return (
    <>
      <div className={`${rowClass} hover:bg-transparent!`}>
        <Checkbox label={<span className="text-[13px]">Title</span>} checked disabled readOnly className="flex-1 [&_input]:opacity-100!" />
        <span className="text-[12px] text-muted-foreground">Always shown</span>
      </div>
      <ul aria-label="Columns">
        {order.map((name, n) => (
          <li key={name} style={drag.styleOf(n)} className={rowClass}>
            <Checkbox
              className="flex-1"
              label={columns[name].name}
              checked={shown.includes(name)}
              onChange={() => onChange((current) => ({ columns: order.filter((other) => current.columns.includes(other) !== (other === name)) }))}
            />
            <button
              type="button"
              data-moves
              aria-label={`Move ${columns[name].name}`}
              title="Drag, or press the arrow up or down"
              onKeyDown={(event) => onKeyDown(event, n)}
              className="-mr-1 flex size-6 shrink-0 cursor-grab touch-none items-center justify-center rounded-sm text-muted-foreground"
              {...drag.handleOf(n)}
            >
              <Icon icon={DragDropVerticalIcon} size={12} />
            </button>
          </li>
        ))}
      </ul>
      <p aria-live="polite" className="sr-only">
        {moved}
      </p>
    </>
  );
}
