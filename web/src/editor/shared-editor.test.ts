import type { Block } from "@pacetion/editor-schema";
import { sameForm } from "@pacetion/editor-schema/convert";
import { expect, test } from "vitest";
import * as Y from "yjs";
import { descriptions } from "../../../packages/editor-schema/samples/random";
import type { SharedText } from "../collab/shared-text";
import { FakeText, withoutLayout } from "../test/pages";
import { contentOf } from "./create";
import { Hosts } from "./hosts";
import { ImageUploads } from "./image-uploads";
import { openEditor } from "./shared-editor";

const look = { label: "Description", empty: "Add a description…", hintClassName: "" };

// E10-REQ-11, INV-5: what the service makes of an old description stays as it is in the editor of a browser,
// which would send every correction of its own to everyone. The first ones are the special cases, and
// TestDescriptionsFromBefore opens 1,000.
test("opening old descriptions changes none of them", async () => {
  withoutLayout();
  const element = document.body.appendChild(document.createElement("div"));
  const changed: string[] = [];
  for (const [n, blocks] of descriptions(300).entries()) {
    const text = new FakeText({ id: "u1", name: "Rafi Pratama" });
    if (blocks.length > 0) text.load(blocks as Block[]);
    const before = Y.encodeStateAsUpdate(text.document);
    let updates = 0;
    text.document.on("update", () => updates++);
    const editor = openEditor(text as unknown as SharedText, look, new Hosts(), new ImageUploads({ slug: "acme", owner: { type: "work_item", id: "w1" } }));
    editor.mount(element);
    await new Promise((resolve) => setTimeout(resolve)); // oxlint-disable-line no-await-in-loop -- some plugins wait for the first turn
    const isSame = JSON.stringify(sameForm(contentOf(editor))) === JSON.stringify(sameForm(blocks as Block[]));
    if (updates > 0 || !isSame) changed.push(`${n}: ${updates} updates, ${isSame ? "the same" : "another"} text, ${JSON.stringify(blocks).slice(0, 600)}`);
    expect(Y.encodeStateAsUpdate(text.document).length, `description ${n}`).toBe(before.length);
    editor.insertBlocks([{ type: "paragraph", content: "More" }], editor.document[0]!.id);
    expect(updates, `a change of description ${n}`).toBeGreaterThan(0);
    editor.unmount();
    text.document.destroy();
  }
  expect(changed).toEqual([]);
}, 300_000);
