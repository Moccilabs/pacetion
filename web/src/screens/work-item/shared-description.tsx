import type { Block } from "@pacetion/editor-schema";
import type { ComponentProps } from "react";
import { type Look, SharedEditor } from "../../editor/shared-editor";

const look: Look = {
  label: "Description",
  empty: "Add a description…",
  // Every block has some space around it. Before the first and after the last one, the page has its own.
  className: "pacetion-description -my-[5px]",
  // In the space below the text, so that nothing moves when somebody starts to write.
  hintClassName: "absolute inset-x-0 top-full text-[13px] opacity-0 group-focus-within/text:opacity-70",
};

type Props = Omit<ComponentProps<typeof SharedEditor>, "look"> & {
  /** The copy for reading. What stands here when the editor cannot come needs it. */
  blocks: Block[];
};

/** The description of a work item, where people write it together. */
export default function SharedDescription(props: Props) {
  const { blocks: _, ...shared } = props;
  return <SharedEditor look={look} {...shared} />;
}
