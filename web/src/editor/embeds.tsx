import { type Block, type Inline, isId } from "@pacetion/editor-schema";
import type { Embed } from "@pacetion/editor-schema/blocknote";
import type { NameOf } from "@pacetion/editor-schema/convert";
import { type QueryClient, useQueries } from "@tanstack/react-query";
import { createContext, type ReactNode, use, useEffect, useState } from "react";
import type { References } from "../api/client";
import { attachmentUrl, pageFileUrl } from "../api/files";
import { referencesKey, referencesQuery, type TextOwner } from "../api/queries";
import { Avatar } from "../components/avatar";
import { colorPill } from "../components/color";
import { ItemLink } from "../screens/work-item/item-link";
import { StatusIcon } from "../screens/work-items/fields";

/** What a formatted text belongs to, and where. */
export type TextPlace = { slug: string; owner: TextOwner };

type Person = References["people"][number];
type Item = References["items"][number];

/** What the IDs in a text stand for. Undefined until the server has said it, null when the reader may not know it. */
type Names = {
  slug: string;
  /** Where the content of an image is. */
  image: (id: string) => string;
  person: (id: string) => Person | null | undefined;
  item: (id: string) => Item | null | undefined;
};

const NamesContext = createContext<Names>({ slug: "", image: () => "", person: () => undefined, item: () => undefined });

/** The server answers about so many people and work items at once. */
const atOnce = 100;
/** How long to wait after an error, in milliseconds. */
const retryAfter = 10_000;

const sorted = (ids: string[]) => [...new Set(ids)].filter(isId).toSorted();

type Known = { place: string; people: ReadonlyMap<string, Person | null>; items: ReadonlyMap<string, Item | null> };

/** Adds what the server answered about these IDs. It returns the same map when that is nothing new. */
function learn<T>(known: ReadonlyMap<string, T | null>, ids: string[], answer: T[], idOf: (one: T) => string): ReadonlyMap<string, T | null> {
  const found = new Map(answer.map((one) => [idOf(one), one]));
  const news = ids.filter((id) => known.get(id) !== (found.get(id) ?? null));
  return news.length === 0 ? known : new Map([...known, ...news.map((id) => [id, found.get(id) ?? null] as const)]);
}

/** Looks up who and what a text means, as the reader may see it now. The text itself has only IDs (INV-1). */
export function EmbedNames({ place: { slug, owner }, embeds, children }: { place: TextPlace; embeds: readonly Embed[]; children: ReactNode }) {
  const people = sorted(embeds.flatMap((embed) => (embed.type === "mention" ? embed.user : [])));
  const items = sorted(embeds.flatMap((embed) => (embed.type === "workItem" ? embed.item : [])));
  const parts = Array.from({ length: Math.ceil(Math.max(people.length, items.length) / atOnce) }, (_, n) => ({ people: people.slice(n * atOnce, (n + 1) * atOnce), items: items.slice(n * atOnce, (n + 1) * atOnce) }));
  const answers = useQueries({
    // Nobody sees that names are missing because of an error, so it asks again on its own.
    queries: parts.map((part) => ({ ...referencesQuery(slug, owner, part.people, part.items), refetchInterval: ({ state }: { state: { status: string } }) => state.status === "error" && retryAfter })),
    combine: (results) => results.map(({ data }) => data),
  });
  // A new embed asks for all of them again. Those that were there keep their names meanwhile, and when that fails.
  const place = `${slug} ${owner.type} ${owner.id}`;
  const [before, setBefore] = useState<Known>({ place, people: new Map(), items: new Map() });
  let known: Known = before.place === place ? before : { place, people: new Map(), items: new Map() };
  parts.forEach((part, n) => {
    const answer = answers[n];
    if (!answer) return;
    const next = { place, people: learn(known.people, part.people, answer.people, (one) => one.user_id), items: learn(known.items, part.items, answer.items, (one) => one.id) };
    if (next.people !== known.people || next.items !== known.items) known = next;
  });
  if (known !== before) setBefore(known);
  const names: Names = { slug, image: (id) => (owner.type === "page" ? pageFileUrl : attachmentUrl)(slug, id), person: (id) => (isId(id) ? known.people.get(id) : null), item: (id) => (isId(id) ? known.items.get(id) : null) };
  return <NamesContext value={names}>{children}</NamesContext>;
}

/** The same for a text that leaves the page, from what this browser has looked up already. */
export function knownNames(queryClient: QueryClient, { slug, owner }: TextPlace): NameOf {
  const answers = queryClient.getQueriesData<References>({ queryKey: [...referencesKey(slug), owner.type, owner.id] }).filter(([, data]) => data);
  const known = answers.map(([, data]) => data!);
  // The key ends with the IDs that the answer is about.
  const isAnswered = (id: string) => answers.some(([key]) => key.slice(-2).flat().includes(id));
  return (part) => {
    if (part.type === "mention") return `@${known.flatMap(({ people }) => people).find(({ user_id: id }) => id === part.props.user)?.name ?? (isAnswered(part.props.user) ? "Someone" : "…")}`;
    const item = known.flatMap(({ items }) => items).find(({ id }) => id === part.props.item);
    if (item) return `${item.code} ${item.title}`;
    return isAnswered(part.props.item) ? "No access" : "…";
  };
}

/** Everyone and everything that a text refers to. */
export const embedsIn = (blocks: Block[]): Embed[] =>
  blocks.flatMap((block) => {
    const inside = embedsIn(block.children);
    if (block.type === "image") return [{ type: "image", ...block.props } as const, ...inside];
    const parts: Inline[] = block.type === "table" ? block.content.rows.flatMap(({ cells }) => cells.flatMap((cell) => cell.content)) : block.content;
    return [...parts.flatMap((part): Embed[] => (part.type === "mention" || part.type === "workItem" ? [embedOf(part)] : [])), ...inside];
  });

export const embedOf = (part: Extract<Inline, { type: "mention" | "workItem" }>): Embed =>
  part.type === "mention" ? { type: "mention", ...part.props } : { type: "workItem", ...part.props };

/** What stands in a text for an embed. `isAlone` is for one that has a paragraph for itself. */
export function EmbedView({ embed, isAlone = false }: { embed: Embed; isAlone?: boolean }) {
  switch (embed.type) {
    case "mention":
      return <Mention user={embed.user} />;
    case "workItem":
      return <Item id={embed.item} isAlone={isAlone} />;
    case "image":
      // Another file starts again.
      return <TextImage key={embed.file} file={embed.file} name={embed.name} />;
  }
}

const chip = "rounded-[4px] bg-muted px-1.5 py-0.5";

/** A person. For somebody who cannot see the text, it is only what somebody wrote. */
function Mention({ user }: { user: string }) {
  const person = use(NamesContext).person(user);
  if (person === undefined) return <span className={`${chip} text-muted-foreground`}>@…</span>;
  if (!person?.has_access) return <>@{person?.name ?? "Someone"}</>;
  return <span className={`${chip} font-medium text-foreground`}>@{person.name}</span>;
}

const card = "flex w-full items-center gap-2.5 rounded-lg border border-border px-3.5 py-3 text-[14px] leading-5 text-foreground";

function Item({ id, isAlone }: { id: string; isAlone: boolean }) {
  const { slug, item: find } = use(NamesContext);
  const item = find(id);
  if (item === undefined) return <span className={isAlone ? `${card} text-muted-foreground` : `${chip} text-muted-foreground`}>…</span>;
  if (item === null) {
    if (!isAlone) return <span className={`${chip} text-muted-foreground`}>No access</span>;
    return (
      <span className={`item-card ${card} flex-wrap bg-sidebar text-muted-foreground!`}>
        <span className="font-medium">No access</span>
        <span className="text-[13px]">This work item is in a project that you can’t see.</span>
      </span>
    );
  }
  const { code, title, assignee, status_name: status, status_color: color, status_category: category } = item;
  if (!isAlone) {
    return (
      <ItemLink slug={slug} code={code} className={`${chip} text-foreground! no-underline! hover:bg-accent`}>
        <span className="text-[0.93em]">{code}</span> <span className="font-medium">{title}</span>
        <span className="sr-only">, {status}</span>
      </ItemLink>
    );
  }
  return (
    <ItemLink slug={slug} code={code} className={`item-card ${card} text-foreground! no-underline! hover:bg-accent`}>
      <StatusIcon status={{ color, category }} />
      <span className="shrink-0 font-mono text-[12px] text-muted-foreground">{code}</span>
      <span className="min-w-0 flex-1 font-medium break-words">{title}</span>
      {assignee && (
        <span title={assignee.name} className="shrink-0">
          <Avatar id={assignee.user_id} name={assignee.name} size={22} />
          <span className="sr-only">{assignee.name}</span>
        </span>
      )}
      <span className={`flex max-w-32 shrink-0 items-center gap-1.5 rounded-full px-2 py-0.5 text-[12px] leading-4 font-medium ${colorPill(color)}`}>
        <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-current" />
        <span className="truncate">{status}</span>
      </span>
    </ItemLink>
  );
}

/** How long to wait before each new try to load an image, in milliseconds. One that was copied here can only be seen once the text is stored. */
const imagePauses = [1000, 2000, 4000, 8000];

function TextImage({ file, name }: { file: string; name: string }) {
  const { image } = use(NamesContext);
  const [failures, setFailures] = useState(0);
  const [isWaiting, setWaiting] = useState(false);
  useEffect(() => {
    if (!isWaiting) return;
    const timer = setTimeout(() => setWaiting(false), imagePauses[failures - 1]);
    return () => clearTimeout(timer);
  }, [isWaiting, failures]);
  const fail = () => {
    setFailures(failures + 1);
    setWaiting(failures < imagePauses.length);
  };
  if (isWaiting) return <span className={`${card} bg-sidebar text-muted-foreground!`}>…</span>;
  if (failures > imagePauses.length) return <span className={`${card} bg-sidebar text-muted-foreground!`}>{name ? `The image “${name}” can’t be shown.` : "This image can’t be shown."}</span>;
  return <img src={image(file)} alt={name} draggable={false} onError={fail} className="block max-w-full rounded-lg border border-border" />;
}
