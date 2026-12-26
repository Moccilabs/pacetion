import { blocksToYXmlFragment } from "@blocknote/core/yjs";
import type { Block } from "@pacetion/editor-schema";
import { fragmentName } from "@pacetion/editor-schema/blocknote";
import { Awareness } from "y-protocols/awareness";
import * as Y from "yjs";
import type { Page, StoredDocument } from "../api/client";
import type { Snapshot } from "../collab/shared-text";
import { createEditor } from "../screens/work-item/editor";
import type { FakeProject } from "./projects";
import { type Answer, problem } from "./server";

/** A page with the copy of its text for reading. */
export type FakePage = Page & { text: StoredDocument };

const author = { user_id: "u2", name: "Priya Nair" };

export const paragraph = (text: string): Block => ({
  id: crypto.randomUUID(),
  type: "paragraph",
  props: { textColor: "default", backgroundColor: "default", textAlignment: "left" },
  content: text ? [{ type: "text", text, styles: {} }] : [],
  children: [],
});

export const page = (id: string, title: string, project: FakeProject, texts: string[] = [], change: Partial<FakePage> = {}): FakePage => ({
  id,
  title,
  project: { id: project.id, name: project.name, identifier: project.identifier },
  can_edit: true,
  version: 1,
  created_at: "2026-12-25T00:00:00Z",
  created_by: author,
  edited_at: "2026-12-25T00:00:00Z",
  edited_by: author,
  text: { version: 1, schema_version: 2, content: texts.map(paragraph) },
  ...change,
});

/** An archived project keeps its pages, which nobody can change. */
const asSeen = (found: FakePage, projects: FakeProject[]): Page => {
  const { text: _, ...body } = found;
  const isArchived = projects.find(({ id }) => id === body.project.id)!.archived;
  return { ...body, can_edit: body.can_edit && !isArchived, project: { ...body.project, ...(isArchived && { archived_at: "2026-12-26T00:00:00Z" }) } };
};

type State = { projects: FakeProject[]; written: FakePage[]; user: { id: string; name: string } | null };

/** Answers the operations about the pages of projects. */
export function answerPages(state: State, method: string, parts: string[], body: unknown): Answer | undefined {
  const [area, ref, part, id] = parts;
  if (area === "projects" && part === "pages") {
    const project = state.projects.find((known) => known.id === ref || known.identifier === ref);
    if (!project) return problem(404, "not_found");
    if (method === "POST") {
      if (project.archived) return problem(409, "project_archived", "This project is archived.");
      const me = { user_id: state.user!.id, name: state.user!.name };
      const now = new Date().toISOString();
      const created = page(`page-${state.written.length + 1}`, "", project, [], { created_by: me, edited_by: me, created_at: now, edited_at: now });
      state.written.push(created);
      return { status: 201, body: asSeen(created, state.projects) };
    }
    const { id: projectId, name, identifier } = project;
    const items = state.written.filter((known) => known.project.id === projectId).map(({ id: pageId, title, created_at }) => ({ id: pageId, title, created_at }));
    return { body: { items, can_create: !project.archived, project: { id: projectId, name, identifier, ...(project.archived && { archived_at: "2026-12-26T00:00:00Z" }) } } };
  }
  const found = state.written.find((known) => known.id === (area === "pages" ? ref : area === "documents" && ref === "page" ? part : undefined));
  if (area === "documents" && ref === "page") return found && id === undefined ? { body: found.text } : problem(404, "not_found");
  if (area !== "pages") return undefined;
  if (!found) return problem(404, "not_found");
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
  load(texts: string[]) {
    blocksToYXmlFragment(createEditor("", []), texts.map(paragraph) as never, this.document.getXmlFragment(fragmentName));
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
