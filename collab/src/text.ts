import { isDeepStrictEqual } from "node:util";
import { BlockNoteEditor } from "@blocknote/core";
import { _blocksToProsemirrorNode, blocksToYDoc, yDocToBlocks } from "@blocknote/core/yjs";
import type { Block } from "@pacetion/editor-schema";
import { blockNoteSchema, fragmentName } from "@pacetion/editor-schema/blocknote";
import { clean, type EditorBlock, forEditor, sameForm } from "@pacetion/editor-schema/convert";
import { updateYFragment } from "y-prosemirror";
import * as Y from "yjs";

/** It only knows the schema. Nothing is ever shown in it. */
const editor = BlockNoteEditor.create({ schema: blockNoteSchema });
type EditorBlocks = Parameters<typeof blocksToYDoc<typeof editor.schema.blockSchema, typeof editor.schema.inlineContentSchema, typeof editor.schema.styleSchema>>[1];

/** What an editor needs to have: without a line, everyone who opens an empty text would add their own. */
const oneLine = (blocks: unknown[]) => (blocks.length > 0 ? forEditor(blocks as Block[]) : [{ id: crypto.randomUUID(), type: "paragraph" }]) as EditorBlocks;

/** A text that an editor cannot show as it is. Whoever opened it would change what somebody has written. */
export class Unreadable extends Error {}

/** The first state of a text that was not made here. It says exactly what the blocks say, or there is none (INV-5). */
export function firstState(seed: unknown[]): Uint8Array {
  let document: Y.Doc;
  let blocks: Block[];
  try {
    document = blocksToYDoc(editor, oneLine(seed), fragmentName);
    blocks = blocksOf(document);
  } catch (error) {
    throw new Unreadable("the blocks cannot be turned into a state", { cause: error });
  }
  if (!isSame(blocks, seed)) throw new Unreadable("the state would not say the same as the blocks");
  return Y.encodeStateAsUpdate(document);
}

/** The blocks of a text, for everyone who only reads it. */
export const blocksOf = (document: Y.Doc): Block[] => clean(yDocToBlocks(editor, document, fragmentName) as EditorBlock[]);

/** Whether two texts say the same. */
export const isSame = (blocks: unknown[], others: unknown[]) => isDeepStrictEqual(sameForm(blocks as Block[]), sameForm(others as Block[]));

/**
 * Returns a copy of a text that has these blocks instead, and says exactly what they say. What stays the same is
 * not touched, so the cursors in it stay, too.
 */
export function replaced(document: Y.Doc, blocks: unknown[]): Y.Doc {
  const copy = new Y.Doc();
  Y.applyUpdate(copy, Y.encodeStateAsUpdate(document));
  let after: Block[];
  try {
    const node = _blocksToProsemirrorNode(editor, oneLine(blocks));
    copy.transact(() => updateYFragment(copy, copy.getXmlFragment(fragmentName), node, { mapping: new Map(), isOMark: new Map() }));
    after = blocksOf(copy);
  } catch (error) {
    throw new Unreadable("the blocks cannot be turned into a text", { cause: error });
  }
  if (!isSame(after, blocks)) throw new Unreadable("the text would not say the same as the blocks");
  return copy;
}

/** Whether an update brings anything new, apart from deletions. Those only make a text smaller for people. */
export const adds = (update: Uint8Array) => Y.decodeUpdate(update).structs.length > 0;
