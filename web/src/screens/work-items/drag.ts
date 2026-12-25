import { type PointerEvent, type RefObject, useEffect, useEffectEvent, useRef, useState } from "react";
import type { WorkItem } from "../../api/client";

/** A place in a column: how many cards come before it, without the one that is moving. */
export type Target = { statusId: string; index: number };

/** A card that hangs on the pointer, with its size and the corner where it was picked up. */
export type Dragged = { item: WorkItem; target: Target; left: number; top: number; width: number; height: number };

type Point = { x: number; y: number };

/** A mouse has to move this far before a press becomes a drag. */
const slop = 4;
/** A finger has to rest this long, because moving it at once scrolls. */
const pressFor = 250;
const fingerSlop = 10;
/** So close to the edge of what scrolls it does, faster towards the edge. */
const edge = 56;
const maxSpeed = 14;

/**
 * Drags cards with a mouse, a pen or a finger. It finds columns and cards by their attributes
 * data-column and data-card, wherever the page puts them.
 */
export function useDrag(board: RefObject<HTMLElement | null>, onDrop: (item: WorkItem, target: Target) => void) {
  const [dragged, setDragged] = useState<Dragged>();
  /** Shows the card under the pointer. It moves without rendering the board. */
  const ghost = useRef<HTMLDivElement>(null);
  const drop = useEffectEvent(onDrop);
  const cancel = useRef<() => void>(undefined);
  useEffect(() => () => cancel.current?.(), []);

  const press = (event: PointerEvent<HTMLElement>, item: WorkItem) => {
    if (event.button !== 0 || !event.isPrimary || cancel.current || isControl(event.target as Element)) return;
    const { pointerId } = event;
    const isFinger = event.pointerType === "touch";
    const card = event.currentTarget;
    const start: Point = { x: event.clientX, y: event.clientY };
    let now = start;
    let lifted: Dragged | undefined;
    let frame = 0;

    const step = () => {
      if (!lifted) return;
      if (ghost.current) ghost.current.style.translate = `${now.x - start.x}px ${now.y - start.y}px`;
      scrollNear(board.current!, now);
      const target = targetAt(board.current!, now, item.id);
      if (target && (target.statusId !== lifted.target.statusId || target.index !== lifted.target.index)) {
        lifted = { ...lifted, target };
        setDragged(lifted);
      }
      // On and on, because columns also scroll below a pointer that rests.
      frame = requestAnimationFrame(step);
    };
    const lift = () => {
      const { left, top, width, height } = card.getBoundingClientRect();
      const target = targetAt(board.current!, now, item.id);
      if (!target) return;
      lifted = { item, target, left, top, width, height };
      setDragged(lifted);
      frame = requestAnimationFrame(step);
    };
    const timer = isFinger ? setTimeout(lift, pressFor) : undefined;

    const stop = new AbortController();
    const end = (dropped: boolean) => {
      stop.abort();
      clearTimeout(timer);
      cancelAnimationFrame(frame);
      cancel.current = undefined;
      if (!lifted) return;
      setDragged(undefined);
      if (dropped) drop(item, lifted.target);
    };
    cancel.current = () => end(false);

    const listen = <K extends keyof WindowEventMap>(type: K, on: (event: WindowEventMap[K]) => void) =>
      window.addEventListener(type, on, { signal: stop.signal, capture: true, passive: false });
    listen("pointermove", (move) => {
      if (move.pointerId !== pointerId) return;
      now = { x: move.clientX, y: move.clientY };
      if (lifted) return;
      const distance = Math.hypot(now.x - start.x, now.y - start.y);
      if (isFinger && distance > fingerSlop) end(false);
      else if (!isFinger && distance > slop) lift();
    });
    listen("pointerup", (up) => up.pointerId === pointerId && end(true));
    listen("pointercancel", (gone) => gone.pointerId === pointerId && end(false));
    listen("blur", (blur) => blur.target === window && end(false));
    listen("keydown", (key) => {
      if (key.key !== "Escape" || !lifted) return;
      key.preventDefault();
      key.stopPropagation();
      end(false);
    });
    // From here on the finger moves the card and not the page, and no menu opens under it.
    listen("touchmove", (move) => lifted && move.cancelable && move.preventDefault());
    listen("contextmenu", (menu) => isFinger && menu.preventDefault());
  };
  return { dragged, ghost, press };
}

/** Whether a press is meant for something in the card. The title starts a drag like the rest of it. */
const isControl = (target: Element) => target.closest("button:not([data-handle]), a, input, select, [popover]") !== null;

const distanceTo = ({ left, right, top, bottom }: DOMRect, { x, y }: Point) => Math.hypot(Math.max(left - x, 0, x - right), Math.max(top - y, 0, y - bottom));

/** The column under the pointer, or the nearest one. */
function columnAt(board: HTMLElement, point: Point): HTMLElement | undefined {
  const columns = [...board.querySelectorAll<HTMLElement>("[data-column]")].map((element) => ({ element, distance: distanceTo(element.getBoundingClientRect(), point) }));
  return columns.toSorted((a, b) => a.distance - b.distance)[0]?.element;
}

function targetAt(board: HTMLElement, point: Point, moving: string): Target | undefined {
  const column = columnAt(board, point);
  if (!column) return undefined;
  const others = [...column.querySelectorAll<HTMLElement>("[data-card]")].filter((card) => card.dataset.card !== moving);
  const index = others.filter((card) => {
    const { top, height } = card.getBoundingClientRect();
    return point.y > top + height / 2;
  }).length;
  return { statusId: column.dataset.column!, index };
}

/** Scrolls the column under the pointer, the board and the page when the pointer is near their edges. */
function scrollNear(board: HTMLElement, point: Point) {
  const list = columnAt(board, point)?.querySelector<HTMLElement>("[data-scrolls]");
  for (const element of [list, board, board.closest("main")]) {
    if (!element) continue;
    const { left, right, top, bottom } = element.getBoundingClientRect();
    const x = element === list ? 0 : speed(point.x, left, right);
    const y = element === board ? 0 : speed(point.y, top, bottom);
    element.scrollTop += y;
    element.scrollLeft += x;
  }
}

function speed(at: number, from: number, to: number): number {
  const over = at < from + edge ? at - from - edge : at > to - edge ? at - to + edge : 0;
  return maxSpeed * Math.max(-1, Math.min(1, over / edge));
}
