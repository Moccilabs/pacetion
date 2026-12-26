import type { ReactNode } from "react";
import type { FoundWorkItem } from "../../api/client";

type Matches = FoundWorkItem["title_matches"];

/** A text with the words that were searched for. It stays text: nothing in it becomes HTML. */
export function Marked({ text, matches }: { text: string; matches: Matches }) {
  const parts: ReactNode[] = [];
  let at = 0;
  for (const { start, end } of matches) {
    parts.push(
      text.slice(at, start),
      <mark key={start} className="bg-transparent font-semibold text-foreground">
        {text.slice(start, end)}
      </mark>,
    );
    at = end;
  }
  return (
    <>
      {parts}
      {text.slice(at)}
    </>
  );
}

/** A line in which the first word that was found stays visible: what is before it is cut off sooner. */
export function Excerpt({ before, text, matches }: { before: string; text: string; matches: Matches }) {
  const [first, ...others] = matches;
  if (!first) return `${before}${text}”`;
  // Whole, even if only its beginning was found.
  const end = first.end + text.slice(first.end).search(/[^\p{L}\p{N}\p{M}]|$/u);
  const part = "overflow-hidden text-ellipsis whitespace-pre";
  return (
    <span className="flex">
      <span className={`min-w-0 ${part}`}>{before + text.slice(0, first.start)}</span>
      <span className={`max-w-full shrink-0 ${part}`}>
        <Marked text={text.slice(first.start, end)} matches={[{ start: 0, end: first.end - first.start }]} />
      </span>
      <span className={`min-w-0 flex-1 basis-0 ${part}`}>
        <Marked text={text.slice(end)} matches={others.map((match) => ({ start: match.start - end, end: match.end - end }))} />”
      </span>
    </span>
  );
}

const words = (text: string) => text.toLowerCase().match(/[\p{L}\p{N}\p{M}]+/gu) ?? [];

/** Whether a text has all the words of a search, or begins them, like the server decides it. */
export function hasWords(text: string, search: string) {
  const there = words(text);
  const wanted = words(search);
  return wanted.length > 0 && wanted.every((word) => there.some((other) => other.startsWith(word)));
}

/** What someone types or pastes, as one line without what has no letter. */
export const oneLine = (text: string) => text.replaceAll(/[\p{Cc}\s]+/gu, " ").trim();
