import { blocksToYXmlFragment } from "@blocknote/core/yjs";
import type { Block } from "@pacetion/editor-schema";
import { forEditor } from "@pacetion/editor-schema/convert";
import { fragmentName } from "@pacetion/editor-schema/blocknote";
import type { EditorView } from "prosemirror-view";
import { Awareness } from "y-protocols/awareness";
import * as Y from "yjs";
import type { Page, References, StoredDocument } from "../api/client";
import type { Snapshot } from "../collab/shared-text";
import { createEditor } from "../screens/work-item/editor";
import type { FakeProject } from "./projects";
import { type Answer, problem } from "./server";

/** A page with the copy of its text for reading. An archived one has the page that it was archived with. */
export type FakePage = Page & { text: StoredDocument; position: string; archived?: string; opened?: string };

const author = { user_id: "u2", name: "Priya Nair" };

export const paragraph = (text: string): Block => ({
  id: crypto.randomUUID(),
  type: "paragraph",
  props: { textColor: "default", backgroundColor: "default", textAlignment: "left" },
  content: text ? [{ type: "text", text, styles: {} }] : [],
  children: [],
});

let last = 0;

export const page = (id: string, title: string, project: FakeProject, texts: string[] = [], change: Partial<FakePage> = {}): FakePage => ({
  id,
  title,
  project: { id: project.id, name: project.name, identifier: project.identifier },
  can_edit: true,
  favorite: false,
  position: `p${String(++last).padStart(4, "0")}`,
  version: 1,
  created_at: "2026-12-25T00:00:00Z",
  created_by: author,
  edited_at: "2026-12-25T00:00:00Z",
  edited_by: author,
  text: { version: 1, schema_version: 3, content: texts.map(paragraph) },
  ...change,
});

/** An archived project keeps its pages, which nobody can change. */
const asSeen = (found: FakePage, projects: FakeProject[]): Page => {
  const { text: _, position: _position, archived: _archived, opened: _opened, ...body } = found;
  const isArchived = projects.find(({ id }) => id === body.project.id)!.archived;
  return { ...body, can_edit: body.can_edit && !isArchived, project: { ...body.project, ...(isArchived && { archived_at: "2026-12-26T00:00:00Z" }) } };
};

type State = { projects: FakeProject[]; written: FakePage[]; references: References; user: { id: string; name: string } | null };

/** The page and everything below it. */
const familyOf = (written: FakePage[], id: string): string[] => [id, ...written.filter((one) => one.parent_id === id && !one.archived).flatMap((one) => familyOf(written, one.id))];

/** The pages below the same one, in their order. */
const row = (written: FakePage[], project: string, parent: string | undefined) =>
  written.filter((one) => one.project.id === project && one.parent_id === parent && !one.archived).toSorted((a, b) => (a.position < b.position ? -1 : 1));

/** Answers the operations about the pages of projects. */
export function answerPages(state: State, method: string, parts: string[], body: unknown, search: URLSearchParams): Answer | undefined {
  const [area, ref, part, id] = parts;
  if (area === "projects" && part === "pages") {
    const project = state.projects.find((known) => known.id === ref || known.identifier === ref);
    if (!project) return problem(404, "not_found");
    if (method === "POST") {
      if (project.archived) return problem(409, "project_archived", "This project is archived.");
      const me = { user_id: state.user!.id, name: state.user!.name };
      const now = new Date().toISOString();
      const { parent_id: parent } = (body ?? {}) as { parent_id?: string };
      const created = page(`page-${state.written.length + 1}`, "", project, [], { ...(parent && { parent_id: parent }), created_by: me, edited_by: me, created_at: now, edited_at: now });
      state.written.push(created);
      return { status: 201, body: asSeen(created, state.projects) };
    }
    const { id: projectId, name, identifier } = project;
    const its = state.written.filter((known) => known.project.id === projectId);
    const items = its.filter(({ archived }) => !archived).map(({ id: pageId, title, created_at, parent_id, position, favorite }) => ({ id: pageId, title, created_at, position, favorite, ...(parent_id && { parent_id }) }));
    return { body: { items, tree_version: 1, archived: its.filter(({ id: pageId, archived }) => archived === pageId).length, can_create: !project.archived, project: { id: projectId, name, identifier, ...(project.archived && { archived_at: "2026-12-26T00:00:00Z" }) } } };
  }
  if (area === "docs") {
    const its = state.written.filter(({ archived }) => !archived).toSorted((a, b) => b.edited_at.localeCompare(a.edited_at));
    const items = its.map(({ id: pageId, title, project, created_by: by, edited_at }) => ({ id: pageId, title, project, edited_at, ...(by && { author: by }) }));
    const recent = its.flatMap(({ id: pageId, title, project, opened }) => (opened ? { id: pageId, title, project, opened_at: opened } : []));
    return { body: { items, recent: recent.toSorted((a, b) => b.opened_at.localeCompare(a.opened_at)), total: items.length } };
  }
  const found = state.written.find((known) => known.id === (area === "pages" ? ref : area === "documents" && ref === "page" ? part : undefined));
  if (area === "documents" && id === "references") {
    const { user, item } = Object.fromEntries(["user", "item"].map((name) => [name, new Set(search.get(name)?.split(","))])) as Record<"user" | "item", Set<string>>;
    return { body: { people: state.references.people.filter((one) => user.has(one.user_id)), items: state.references.items.filter((one) => item.has(one.id)) } };
  }
  if (area === "documents" && ref === "page") return found && id === undefined ? { body: found.text } : problem(404, "not_found");
  if (area !== "pages") return undefined;
  if (!found || (found.archived && part !== "restore")) return problem(404, "not_found");
  switch (part) {
    case "visit":
      found.opened = new Date().toISOString();
      return { status: 204 };
    case "favorite":
      found.favorite = method === "PUT";
      return { status: 204 };
    case "archive": {
      const ids = familyOf(state.written, found.id);
      for (const one of state.written) if (ids.includes(one.id)) one.archived = found.id;
      return { body: { count: ids.length } };
    }
    case "restore":
      for (const one of state.written) if (one.archived === found.id) delete one.archived;
      return { body: asSeen(found, state.projects) };
    case "move": {
      const { parent_id: parent, after_id: after, first } = body as { parent_id?: string; after_id?: string; first?: boolean };
      const others = row(state.written, found.project.id, parent).filter((one) => one !== found);
      const at = first ? 0 : after ? others.findIndex((one) => one.id === after) + 1 : others.length;
      delete found.parent_id;
      if (parent) found.parent_id = parent;
      others.toSpliced(at, 0, found).forEach((one, n) => (one.position = `m${String(n).padStart(4, "0")}`));
      return { body: asSeen(found, state.projects) };
    }
  }
  if (method === "PATCH") {
    const { title, version } = body as Page;
    if (version !== found.version && title !== found.title) return problem(409, "version_conflict", "Someone else changed the title in the meantime.", { current: asSeen(found, state.projects) });
    Object.assign(found, { title, version: found.version + 1 });
  }
  return { body: asSeen(found, state.projects) };
}

/** What `openPageText` returns, without a server. Tests decide how it is. */
export class FakeText {
  readonly document = new Y.Doc();
  readonly awareness = new Awareness(this.document);
  snapshot: Snapshot = { status: "connecting", isLoaded: false, canWrite: false, isSaved: true, isKept: true };
  readonly calls: string[] = [];
  readonly #listeners = new Set<() => void>();

  constructor(user: { id: string; name: string }) {
    this.awareness.setLocalStateField("user", { id: user.id, name: user.name, color: "#7c3aed" });
  }
  /** The text has arrived. */
  load(texts: (string | Block)[]) {
    blocksToYXmlFragment(createEditor("", []), forEditor(texts.map((text) => (typeof text === "string" ? paragraph(text) : text))) as never, this.document.getXmlFragment(fragmentName));
    this.set({ status: "online", isLoaded: true, canWrite: true });
  }
  set(change: Partial<Snapshot>) {
    this.snapshot = { ...this.snapshot, ...change };
    this.#listeners.forEach((listener) => listener());
  }
  readonly subscribe = (listener: () => void) => {
    this.#listeners.add(listener);
    return () => void this.#listeners.delete(listener);
  };
  retry = () => void this.calls.push("retry");
  release = () => void this.calls.push("release");
  discard = async () => void this.calls.push("discard");
}

/** jsdom has no layout, which an editor asks for. */
export function withoutLayout() {
  Range.prototype.getBoundingClientRect = () => new DOMRect();
  Element.prototype.getBoundingClientRect = () => Object.assign(new DOMRect(), { toJSON: () => ({ left: 0, right: 0, top: 0, bottom: 0 }) });
  Range.prototype.getClientRects = () => [] as unknown as DOMRectList;
  Element.prototype.scrollIntoView = () => {};
  document.elementFromPoint = () => null;
  document.elementsFromPoint = () => [];
}

/** Types into an editor, which jsdom has no keyboard for. */
export function write(element: HTMLElement, words: string) {
  const { view } = (element as unknown as { editor: { view: EditorView } }).editor;
  for (const letter of words) {
    const { from, to } = view.state.selection;
    const insert = () => view.state.tr.insertText(letter, from, to);
    if (!view.someProp("handleTextInput", (handle) => handle(view, from, to, letter, insert))) view.dispatch(insert());
  }
}
