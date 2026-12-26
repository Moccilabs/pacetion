import { SuggestionMenu } from "@blocknote/core/extensions";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { type RefObject, useEffect, useState } from "react";
import { foundWorkItemsQuery, useProjectPeople } from "../api/queries";
import { Avatar } from "../components/avatar";
import { type Suggestion, Suggestions, type SuggestionsHandle, useSuggestionQuery } from "./suggestions";
import type { Editor } from "./toolbar";

/** Makes "@" open the menu at the start of a word. Code has nobody in it. */
export function listenForMentions(editor: Editor): void {
  editor.getExtension(SuggestionMenu)!.addSuggestionMenu({
    triggerCharacter: "@",
    shouldOpen: ({ selection: { $from } }) => /(^|[\s(])$/.test($from.parent.textBetween(0, $from.parentOffset, undefined, "x")) && !$from.parent.type.spec.code,
  });
}

type Props = {
  slug: string;
  project: string;
  editor: Editor;
  frame: RefObject<HTMLElement | null>;
  handle: RefObject<SuggestionsHandle | null>;
};

/** The people and work items to choose from after "@". */
export function MentionMenu(props: Props) {
  const query = useSuggestionQuery(props.editor, "@");
  // Something longer is a sentence, and so is a space after the sign.
  if (query === undefined || query.startsWith(" ") || query.length > 60) return null;
  return <Found {...props} query={query} />;
}

/** So many of each, so that the menu fits below the line. */
const most = 5;

function Found({ slug, project, editor, frame, handle, query }: Props & { query: string }) {
  const wanted = query.trim().toLowerCase();
  const search = useLater(wanted);
  const { items: people } = useProjectPeople(slug, project);
  const items = useQuery({ ...foundWorkItemsQuery(slug, search), enabled: search !== "", placeholderData: keepPreviousData });
  const suggestions: Suggestion[] = [
    ...people
      .filter(({ name }) => name.toLowerCase().includes(wanted))
      .slice(0, most)
      .map(({ user_id: user, name }) => ({
        id: user,
        group: "People",
        content: (
          <span className="flex min-w-0 items-center gap-2">
            <Avatar id={user} name={name} size={24} />
            <span className="truncate">{name}</span>
          </span>
        ),
        onPick: () => {
          editor.insertInlineContent([{ type: "mention", props: { id: crypto.randomUUID(), user } }, " "], { updateSelection: true });
          editor.focus();
        },
      })),
    ...(wanted && items.data ? items.data.slice(0, most) : []).map(({ id, code, title }) => ({
      id,
      group: "Work items",
      content: (
        <span className="flex min-w-0 items-baseline gap-2">
          <span className="shrink-0 text-[13px] text-muted-foreground">{code}</span>{" "}
          <span className="truncate">{title}</span>
        </span>
      ),
      onPick: () => {
        insertItem(editor, id);
        editor.focus();
      },
    })),
  ];
  return (
    <Suggestions
      editor={editor}
      frame={frame}
      handle={handle}
      label="People and work items"
      className="w-[380px] rounded-xl shadow-toast"
      rowClassName="h-[34px] text-[14px]"
      suggestions={suggestions}
    />
  );
}

/** Links a work item at the cursor. One that has the line for itself shows more, see embeds.tsx. */
export function insertItem(editor: Editor, item: string): void {
  const { block } = editor.getTextCursorPosition();
  const isFirst = block.type === "paragraph" && block.content.length === 0;
  editor.insertInlineContent([{ type: "workItem", props: { item } }, ...(isFirst ? [] : [" "])], { updateSelection: true });
}

/** The words once the typing pauses. */
function useLater(words: string): string {
  const [later, setLater] = useState(words);
  useEffect(() => {
    const timer = setTimeout(() => setLater(words), 200);
    return () => clearTimeout(timer);
  }, [words]);
  return later;
}
