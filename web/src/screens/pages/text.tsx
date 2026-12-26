import "@blocknote/core/style.css";
import "../../editor/editor.css";
import "./text.css";
import type { Block } from "@pacetion/editor-schema";
import { useEffect, useRef, useState } from "react";
import type { SharedText } from "../../collab/shared-text";
import { createEditor } from "../../editor/create";
import type { TextPlace } from "../../editor/embeds";
import { HostedEmbeds, Hosts } from "../../editor/hosts";
import { editorClass, type Look, type Point, setEditable, SharedEditor } from "../../editor/shared-editor";

type Props = {
  place: TextPlace;
  /** The project of the page, whose people can be mentioned. */
  project: string;
  /** The copy for reading, until the shared text is there. */
  blocks: Block[];
  shared: SharedText | undefined;
  canEdit: boolean;
  /** Gets a function that puts the cursor into the text. */
  onReady: (focus: (() => void) | undefined) => void;
};

const look: Look = {
  label: "Text",
  empty: "Write something, or type / for blocks",
  className: "pacetion-page",
  hintClassName: "mt-3 w-full text-[15px] opacity-70",
};

/** The text of a page. It is loaded after the page itself, because the editor is large. */
export default function PageText({ blocks, shared, ...props }: Props) {
  const [pressed, setPressed] = useState<Point>();
  if (!shared) return <Copy place={props.place} blocks={blocks} onPress={setPressed} />;
  return <SharedEditor key={shared.document.guid} look={look} shared={shared} pressed={pressed} {...props} />;
}

/** The same editor, which nobody can write in yet, so that nothing moves when the shared text comes. */
function Copy({ place, blocks, onPress }: { place: TextPlace; blocks: Block[]; onPress: (place: Point) => void }) {
  const [hosts] = useState(() => new Hosts());
  const [editor] = useState(() => createEditor(look.label, blocks, hosts));
  const text = useRef<HTMLDivElement>(null);
  useEffect(() => {
    setEditable(editor, false);
    editor.mount(text.current!);
    return () => editor.unmount();
  }, [editor]);
  // Whoever wants to write already gets the cursor there as soon as that works.
  return (
    <>
      <div ref={text} aria-busy onPointerUp={({ clientX, clientY }) => onPress({ left: clientX, top: clientY })} className={`${editorClass} ${look.className}`} />
      <HostedEmbeds editor={editor} hosts={hosts} place={place} />
    </>
  );
}
