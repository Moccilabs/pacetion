import type { Person } from "../../api/client";

/** A comment while somebody writes it. People stand in it as names after an @. */
export type Draft = {
  text: string;
  /** The people who were chosen, by the words that stand for them. */
  people: ReadonlyMap<string, string>;
};

export const emptyDraft: Draft = { text: "", people: new Map() };

/** The words for a person. Two people with the same name get different ones. */
function wordsFor({ user_id: id, name }: Person, people: Draft["people"]): string {
  for (let n = 1; ; n++) {
    const words = n === 1 ? name : `${name} (${n})`;
    if ((people.get(words) ?? id) === id) return words;
  }
}

/** Puts a person into the text, instead of what stands from `from` to `to`. Returns also where the text goes on. */
export function mention({ text, people }: Draft, person: Person, from: number, to: number): { draft: Draft; caret: number } {
  const words = wordsFor(person, people);
  const inserted = `@${words} `;
  return {
    draft: { text: text.slice(0, from) + inserted + text.slice(to).replace(/^ /, ""), people: new Map(people).set(words, person.user_id) },
    caret: from + inserted.length,
  };
}

const token = /<@([0-9a-f-]{36})>/gi;

/** The text for the server, which stores people by their ID. */
export function toBody({ text, people }: Draft): string {
  if (people.size === 0) return text;
  // "@Jon Doe" before "@Jon".
  const words = [...people.keys()].toSorted((a, b) => b.length - a.length).map((name) => name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
  return text.replace(new RegExp(`@(${words.join("|")})(?![\\p{L}\\p{N}_])`, "gu"), (_, name: string) => `<@${people.get(name)!}>`);
}

/** A stored text for changing it. */
export function toDraft(body: string, mentions: Person[]): Draft {
  const people = new Map<string, string>();
  const text = body.replace(token, (found, id: string) => {
    const person = mentions.find((other) => other.user_id === id.toLowerCase());
    if (!person) return found;
    const words = wordsFor(person, people);
    people.set(words, person.user_id);
    return `@${words}`;
  });
  return { text, people };
}

export type Part = { type: "text"; text: string } | { type: "person"; name: string } | { type: "link"; href: string };

const link = /https?:\/\/[^\s<>"]+/gi;

/** Splits a stored text into what people see. Everything that is no person and no address stays text. */
export function partsOf(body: string, mentions: Person[]): Part[] {
  const parts: Part[] = [];
  const text = (piece: string) => {
    let from = 0;
    for (const { 0: found, index } of piece.matchAll(link)) {
      const href = withoutEnd(found);
      if (!URL.canParse(href)) continue;
      if (index > from) parts.push({ type: "text", text: piece.slice(from, index) });
      parts.push({ type: "link", href });
      from = index + href.length;
    }
    if (from < piece.length) parts.push({ type: "text", text: piece.slice(from) });
  };
  let from = 0;
  for (const { 0: found, 1: id, index } of body.matchAll(token)) {
    const person = mentions.find((other) => other.user_id === id!.toLowerCase());
    if (!person) continue;
    text(body.slice(from, index));
    parts.push({ type: "person", name: person.name });
    from = index + found.length;
  }
  text(body.slice(from));
  return parts;
}

/** The end of a sentence is no part of the address, nor is a bracket that was opened before it. */
function withoutEnd(address: string): string {
  const cut = address.replace(/[.,;:!?'*_]+$/, "");
  return cut.endsWith(")") && !cut.includes("(") ? withoutEnd(cut.slice(0, -1)) : cut;
}

/** Where the @ signs at these places stand after the text changed. Those that are gone are left out. */
export function moved(places: readonly number[], before: string, after: string): number[] {
  const shorter = Math.min(before.length, after.length);
  let start = 0;
  while (start < shorter && before[start] === after[start]) start++;
  let end = 0;
  while (end < shorter - start && before[before.length - 1 - end] === after[after.length - 1 - end]) end++;
  return places.flatMap((place) => {
    if (before[place] !== "@") return [];
    if (place < start) return place;
    return place >= before.length - end ? place + after.length - before.length : [];
  });
}

/** The @ before the cursor and what follows it, if somebody may be looking for a person. */
export function searchAt(text: string, caret: number): { from: number; search: string } | undefined {
  const found = /(?:^|[\s(])@([^\s@][^\n@]{0,40}|)$/u.exec(text.slice(0, caret));
  if (!found) return undefined;
  const search = found[1]!;
  return { from: caret - search.length - 1, search };
}
