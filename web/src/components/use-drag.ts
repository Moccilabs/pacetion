import { type PointerEvent, useState } from "react";

type Dragged = { from: number; to: number; startY: number; offset: number; height: number };

/** Lets people drag a row of a list to another place. All rows are equally high. */
export function useDrag(length: number, onMove: (from: number, to: number) => void) {
  const [dragged, setDragged] = useState<Dragged>();
  return {
    handleOf: (from: number) => ({
      onPointerDown: (event: PointerEvent<HTMLElement>) => {
        if (event.button !== 0) return;
        event.preventDefault();
        event.currentTarget.setPointerCapture(event.pointerId);
        setDragged({ from, to: from, startY: event.clientY, offset: 0, height: event.currentTarget.closest("li")!.offsetHeight });
      },
      onPointerMove: (event: PointerEvent<HTMLElement>) => {
        if (!dragged) return;
        const offset = event.clientY - dragged.startY;
        const to = Math.min(length - 1, Math.max(0, dragged.from + Math.round(offset / dragged.height)));
        setDragged({ ...dragged, offset, to });
      },
      onPointerUp: () => {
        if (!dragged) return;
        setDragged(undefined);
        onMove(dragged.from, dragged.to);
      },
      onPointerCancel: () => setDragged(undefined),
    }),
    /** The row follows the pointer, and the others make room for it. */
    styleOf: (n: number) => {
      if (!dragged) return undefined;
      const { from, to, offset, height } = dragged;
      if (n === from) return { translate: `0 ${offset}px`, position: "relative" as const, zIndex: 1, boxShadow: "var(--shadow-menu)" };
      const room = n > from && n <= to ? -height : n < from && n >= to ? height : 0;
      return { translate: `0 ${room}px`, transition: "translate 150ms" };
    },
  };
}
