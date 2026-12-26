import type { QueryClient } from "@tanstack/react-query";
import type { Node } from "prosemirror-model";
import type { Transaction } from "prosemirror-state";
import { workItemDetailsQuery } from "../api/queries";
import type { Editor } from "./toolbar";

/** The code in the address of a work item of this workspace, if a text is that and nothing else. */
function codeIn(text: string, slug: string): string | undefined {
  const start = `${window.location.origin}/${slug}/work-items/`;
  const address = text.trim();
  return address.startsWith(start) ? /^[A-Za-z0-9]+-\d+$/.exec(address.slice(start.length).split(/[?#]/)[0]!)?.[0] : undefined;
}

/** On a change that puts a pasted address into the text: which paste it was. */
const pasted = "pastedItem";
let lastPaste = 0;

/**
 * Turns the pasted address of a work item into a link that knows its title. It says whether it did, or
 * else the editor pastes it as it is. That also happens to one that the person cannot see. The link
 * goes where it was pasted, whatever somebody types until the server answers.
 */
export function pasteItem(editor: Editor, queryClient: QueryClient, slug: string, transfer: DataTransfer | null): boolean {
  const text = transfer?.getData("text/plain") ?? "";
  const code = codeIn(text, slug);
  const { empty, $from } = editor.prosemirrorState.selection;
  // Pasted on selected words, an address is a link for them.
  if (!code || !empty || $from.parent.type.spec.code || !$from.parent.isTextblock) return false;
  const address = text.trim();
  const paste = ++lastPaste;
  let place: number | undefined = $from.pos;
  const follow = ({ transaction, appendedTransactions }: { transaction: Transaction; appendedTransactions: Transaction[] }) => {
    // What was pasted there earlier goes before this one.
    for (const change of [transaction, ...appendedTransactions]) place &&= placeAfter(change, place, Number(change.getMeta(pasted)) < paste ? 1 : -1);
  };
  // The hooks of BlockNote itself do not say where a place goes.
  const { _tiptapEditor: changes } = editor;
  changes.on("transaction", follow);
  const put = (toNode: (schema: Editor["prosemirrorState"]["schema"]) => Node, isItem: boolean) => {
    changes.off("transaction", follow);
    const view = editor.prosemirrorView;
    if (place === undefined || !editor.isEditable || view.isDestroyed) return;
    const { schema, doc, tr } = view.state;
    const { parent, nodeAfter } = doc.resolve(place);
    if (!parent.isTextblock || parent.type.spec.code) return;
    // One that has the line for itself shows more, see embeds.tsx.
    const isAlone = parent.type.name === "paragraph" && parent.childCount === 0;
    const needsSpace = isItem && !isAlone && !/^\s/.test(nodeAfter?.text ?? "");
    view.dispatch(tr.insert(place, needsSpace ? [toNode(schema), schema.text(" ")] : toNode(schema)).setMeta(pasted, paste));
  };
  queryClient.fetchQuery(workItemDetailsQuery(slug, code)).then(
    ({ work_item: { id } }) => put((schema) => schema.nodes.workItem!.create({ item: id }), true),
    () => put((schema) => schema.text(address, [schema.marks.link!.create({ href: address })]), false),
  );
  return true;
}

/** Where a place in the text is after a change, or undefined when what was around it is gone. */
function placeAfter({ mapping, before, doc }: Transaction, place: number, side: -1 | 1): number | undefined {
  const { pos, deletedAcross } = mapping.mapResult(place, side);
  if (!deletedAcross) return pos;
  // What other people type, and undoing, replaces the whole text. Then the same block still has the same words before or after the place.
  const at = before.resolve(place);
  let depth = at.depth;
  while (depth > 0 && !at.node(depth).attrs.id) depth--;
  const id = at.node(depth).attrs.id as string | null | undefined;
  let node: Node | undefined;
  let start = 0;
  if (id)
    doc.descendants((one, where) => {
      if (!node && one.attrs.id === id) [node, start] = [one, where];
      return !node;
    });
  // From the block to its line, or to a cell of a table.
  for (; node && depth < at.depth; depth++) {
    const index = at.index(depth);
    start++;
    for (let n = 0; n < Math.min(index, node.childCount); n++) start += node.child(n).nodeSize;
    node = node.maybeChild(index) ?? undefined;
  }
  if (!node?.isTextblock) return undefined;
  const [was, now, offset] = [at.parent.content, node.content, at.parentOffset];
  const after = was.size - offset;
  if (now.size >= offset && now.cut(0, offset).eq(was.cut(0, offset))) return start + 1 + offset;
  if (now.size >= after && now.cut(now.size - after).eq(was.cut(offset))) return start + 1 + now.size - after;
  return undefined;
}
