import { cleanup, configure } from "@testing-library/react";
import { afterEach, vi } from "vitest";
import { FakeEventSource, fakeLocks } from "./stream";

// One second, the default, is not enough on a busy machine.
configure({ asyncUtilTimeout: 10_000 });

// jsdom has no scrolling.
window.scrollTo = vi.fn();
Element.prototype.scrollIntoView = vi.fn();

// Nor can it open dialogs.
HTMLDialogElement.prototype.showModal = function showModal() {
  this.setAttribute("open", "");
};
HTMLDialogElement.prototype.close = function close() {
  this.removeAttribute("open");
};

// Nor popovers, but it does hide closed ones. This is what a click on their button and the script calls do.
const togglePopover = (panel: HTMLElement, newState: "open" | "closed") => {
  const oldState = panel.hasAttribute("data-open") ? "open" : "closed";
  if (oldState === newState) return;
  const announce = (type: string) => panel.dispatchEvent(Object.assign(new Event(type), { oldState, newState }));
  announce("beforetoggle");
  panel.toggleAttribute("data-open", newState === "open");
  panel.style.display = newState === "open" ? "block" : "";
  announce("toggle");
};
HTMLElement.prototype.showPopover = function showPopover() {
  togglePopover(this, "open");
};
HTMLElement.prototype.hidePopover = function hidePopover() {
  togglePopover(this, "closed");
};
document.addEventListener("click", (event) => {
  const button = (event.target as Element).closest("button[popovertarget]");
  const panel = button && document.getElementById(button.getAttribute("popovertarget")!);
  if (panel) togglePopover(panel, button.getAttribute("popovertargetaction") === "hide" || panel.hasAttribute("data-open") ? "closed" : "open");
});

// Without a layout, everything is in view.
globalThis.IntersectionObserver = class {
  readonly root = null;
  readonly rootMargin = "";
  readonly scrollMargin = "";
  readonly thresholds = [];
  readonly #callback: IntersectionObserverCallback;
  #active = true;
  constructor(callback: IntersectionObserverCallback) {
    this.#callback = callback;
  }
  observe() {
    queueMicrotask(() => this.#active && this.#callback([{ isIntersecting: true } as IntersectionObserverEntry], this));
  }
  disconnect() {
    this.#active = false;
  }
  unobserve() {}
  takeRecords() {
    return [];
  }
};

// Nor a width: this is a desktop.
window.matchMedia = () => Object.assign(new EventTarget(), { matches: true }) as unknown as MediaQueryList;

globalThis.EventSource = FakeEventSource as unknown as typeof EventSource;
Object.defineProperty(navigator, "locks", { get: () => fakeLocks, configurable: true });

afterEach(cleanup);
