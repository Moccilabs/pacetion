import { BulbIcon } from "@hugeicons/core-free-icons";
import type { Embed, ShowEmbed } from "@pacetion/editor-schema/blocknote";
import type { NameOf } from "@pacetion/editor-schema/convert";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { EmbedNames, EmbedView, knownNames, type TextPlace } from "./embeds";
import type { Editor } from "./toolbar";

/** An element that the editor has for an embed. */
type Host = { key: number; dom: HTMLElement; embed: Embed };

/** The places in an editor that React fills: the editor makes and removes them as the text changes. */
export class Hosts {
  #nameOf: NameOf = () => "";
  #last = 0;
  readonly #all = new Map<number, Host>();
  #shown: readonly Host[] = [];
  #isWaiting = false;
  readonly #listeners = new Set<() => void>();

  readonly show: ShowEmbed = (embed, live) => {
    const dom = document.createElement(embed.type === "image" ? "div" : "span");
    if (!live) {
      dom.textContent = this.#textOf(embed);
      return { dom };
    }
    const key = ++this.#last;
    this.#all.set(key, { key, dom, embed });
    this.#tell();
    return {
      dom,
      destroy: () => {
        this.#all.delete(key);
        this.#tell();
      },
    };
  };
  /** For the clipboard, which gets words instead of an embed. */
  nameWith(nameOf: NameOf): void {
    this.#nameOf = nameOf;
  }
  readonly subscribe = (listener: () => void) => {
    this.#listeners.add(listener);
    return () => void this.#listeners.delete(listener);
  };
  readonly shown = () => this.#shown;

  #textOf(embed: Embed): string {
    if (embed.type === "image") return embed.name;
    return this.#nameOf(embed.type === "mention" ? { type: "mention", props: { id: embed.id, user: embed.user } } : { type: "workItem", props: { item: embed.item } });
  }
  /** The editor makes many at once when a text opens. */
  #tell() {
    if (this.#isWaiting) return;
    this.#isWaiting = true;
    queueMicrotask(() => {
      this.#isWaiting = false;
      this.#shown = [...this.#all.values()];
      this.#listeners.forEach((listener) => listener());
    });
  }
}

/** Whether nothing else is in the paragraph of an embed. The cursor of somebody else does not count. */
function isAlone({ dom, embed }: Host): boolean {
  const line = embed.type === "workItem" && dom.closest('[data-content-type="paragraph"] > .bn-inline-content');
  if (!line || line.querySelectorAll("[data-inline-content-type]").length !== 1) return false;
  return [...line.childNodes].every((node) => node.contains(dom) || node.textContent === "" || (node instanceof Element && node.matches(".text-cursor")));
}

const same = (a: ReadonlySet<number>, b: ReadonlySet<number>) => a.size === b.size && [...a].every((key) => b.has(key));

/** Shows the people, work items and images in an editor. */
export function HostedEmbeds({ editor, hosts, place }: { editor: Editor; hosts: Hosts; place: TextPlace }) {
  const queryClient = useQueryClient();
  const shown = useSyncExternalStore(hosts.subscribe, hosts.shown);
  const [alone, setAlone] = useState<ReadonlySet<number>>(new Set());
  const embeds = useMemo(() => shown.map(({ embed }) => embed), [shown]);
  useEffect(() => {
    const look = () => {
      const next = new Set(shown.filter(isAlone).map(({ key }) => key));
      setAlone((now) => (same(now, next) ? now : next));
    };
    look();
    return editor.onChange(look);
  }, [editor, shown]);
  useEffect(() => hosts.nameWith((part) => knownNames(queryClient, place)(part)), [hosts, queryClient, place]);
  return (
    <EmbedNames place={place} embeds={embeds}>
      {shown.map(({ key, dom, embed }) => createPortal(<EmbedView embed={embed} isAlone={alone.has(key)} />, dom, key))}
    </EmbedNames>
  );
}

function drawing(tag: string, attributes: object) {
  const element = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [name, value] of Object.entries(attributes)) if (name !== "key") element.setAttribute(name.replace(/[A-Z]/g, (letter) => `-${letter.toLowerCase()}`), String(value));
  return element;
}

/** The icon of a callout, which never changes, so that it needs no React. */
export function calloutIcon(): Element {
  const icon = drawing("svg", { "aria-hidden": true, width: 18, height: 18, fill: "none", contenteditable: false });
  icon.setAttribute("viewBox", "0 0 24 24");
  icon.append(...BulbIcon.map(([tag, attributes]) => drawing(tag, attributes)));
  return icon;
}
