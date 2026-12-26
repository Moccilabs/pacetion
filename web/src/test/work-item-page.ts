import type { Activity, Attachment, Comment, PullRequest, StoredDocument, WorkItemRef } from "../api/client";
import type { FakeProject, State } from "./projects";
import { notFound } from "./projects";
import { type Answer, problem } from "./server";
import type { FakeWorkItem } from "./work-items";

/** What only the page of a work item shows, by the ID of the work item. */
export type Page = {
  description?: StoredDocument;
  /** The IDs of linked work items. The other one has to have it too. */
  links?: string[];
  /** The oldest first. */
  activity?: Activity[];
  /** Files that are not in a comment, the oldest first. */
  attachments?: Attachment[];
  pullRequests?: PullRequest[];
  /** Files that wait for a comment. */
  drafts?: Attachment[];
  archived_at?: string;
};

/** A paragraph as the editor stores it. */
export const paragraph = (text: string, id = `p-${text.length}`) => ({
  id,
  type: "paragraph",
  props: { textColor: "default", backgroundColor: "default", textAlignment: "left" },
  content: [{ type: "text", text, styles: {} }],
  children: [],
});

export const attachment = (id: string, name: string, change: Partial<Attachment> = {}): Attachment => ({
  id,
  name,
  size: 2.4 * (1 << 20),
  is_image: false,
  uploaded_by: { user_id: "u1", name: "Rafi Pratama" },
  created_at: "2026-12-25T01:00:00Z",
  can_delete: true,
  ...change,
});

export const comment = (id: string, author: { user_id: string; name: string }, body: string, change: Partial<Comment> = {}): Activity => ({
  id,
  type: "comment",
  at: "2026-12-25T01:00:00Z",
  actor: author,
  comment: { id, body, mentions: [], attachments: [], author, can_edit: true, version: 1, created_at: "2026-12-25T01:00:00Z", ...change },
});

const statusOf = (state: State, item: FakeWorkItem) => state.projects.find((p) => p.id === item.project)?.statuses.find((s) => s.id === item.status_id);

export function withCounts(state: State, item: FakeWorkItem): FakeWorkItem {
  const subTasks = state.workItems.filter((other) => other.parent_id === item.id && !other.archived);
  const comments = (state.pages[item.id]?.activity ?? []).filter(({ type }) => type === "comment").length;
  return {
    ...item,
    sub_task_count: subTasks.length || item.sub_task_count,
    done_sub_task_count: subTasks.filter((other) => statusOf(state, other)?.category === "done").length || item.done_sub_task_count,
    comment_count: comments || item.comment_count,
  };
}

function ref(state: State, item: FakeWorkItem): WorkItemRef {
  const status = statusOf(state, item)!;
  return { id: item.id, code: item.code, title: item.title, status_name: status.name, status_color: status.color, status_category: status.category };
}

const pageOf = (state: State, item: FakeWorkItem) => (state.pages[item.id] ??= {});

const mentionsIn = (state: State, body: string) =>
  state.members.filter(({ user_id: id }) => body.includes(`<@${id}>`)).map(({ user_id, name }) => ({ user_id, name }));

/** Answers what the page of a work item asks for. `parts` is the path below the workspace. */
export function answerWorkItemPage(state: State, method: string, parts: string[], url: URL, body: unknown): Answer | undefined {
  const [area, id = "", part, other = ""] = parts;
  const find = (key: string) => state.workItems.find((item) => item.id === key || item.code === key || formerCode(state.projects, item) === key);
  const me = { user_id: state.user!.id, name: state.user!.name };
  if (area === "documents") {
    const item = find(part ?? "")!;
    const page = pageOf(state, item);
    page.description ??= { version: 0, schema_version: 3, content: [] };
    if (method === "GET") return { body: page.description };
    // Tests about writing have a text without a server, see FakeText.
    if (other === "open") return problem(503, "collaboration_missing", "This installation cannot edit texts together.");
    const { version, content, schema_version: schema } = body as StoredDocument;
    if (version !== page.description.version) return problem(409, "version_conflict", "Someone else changed the text in the meantime.", { current: page.description });
    page.description = { version: version + 1, schema_version: schema, content, updated_by: me };
    return { body: page.description };
  }
  if (area === "comments") {
    const page = Object.values(state.pages).find(({ activity }) => activity?.some((entry) => entry.id === id));
    if (!page) return notFound();
    const entry = page.activity!.find((found) => found.id === id)!;
    if (method === "DELETE") {
      page.activity = page.activity!.filter((found) => found !== entry);
      return { status: 204 };
    }
    const { body: text, version } = body as { body: string; version: number };
    if (version !== entry.comment!.version) return problem(409, "version_conflict", "This comment has been changed in the meantime.", { current: entry.comment });
    entry.comment = { ...entry.comment!, body: text, mentions: mentionsIn(state, text), version: entry.comment!.version + 1, edited_at: "2026-12-25T02:00:00Z" };
    return { body: entry.comment };
  }
  if (area === "attachments" && method === "DELETE") {
    const isOther = (file: Attachment) => file.id !== id;
    for (const page of Object.values(state.pages)) {
      page.attachments = page.attachments?.filter(isOther) ?? [];
      page.drafts = page.drafts?.filter(isOther) ?? [];
      for (const entry of page.activity ?? []) if (entry.comment) entry.comment = { ...entry.comment, attachments: entry.comment.attachments.filter(isOther) };
    }
    return { status: 204 };
  }
  if (area !== "work-items") return undefined;
  if (id === "search") {
    const search = url.searchParams.get("search")!.toLowerCase();
    const project = url.searchParams.get("project");
    const limit = Number(url.searchParams.get("limit"));
    const found = state.workItems.filter((item) => `${item.code} ${item.title}`.toLowerCase().includes(search) && (!project || item.project === project));
    const hits = found.map((item) => {
      const start = item.title.toLowerCase().indexOf(search);
      return { ...ref(state, item), found_in: start < 0 ? "code" : "title", title_matches: start < 0 ? [] : [{ start, end: start + search.length }] };
    });
    return { body: { items: hits.slice(0, limit), has_more: hits.length > limit } };
  }
  if (id === "refs") {
    const ids = url.searchParams.get("id")!.split(",");
    return { body: { items: ids.flatMap((wanted) => state.workItems.filter((item) => item.id === wanted)).map((item) => ref(state, item)) } };
  }
  const item = find(id);
  if (!part || !["details", "links", "neighbors", "activity", "comments", "attachments", "pull-requests"].includes(part)) return undefined;
  if (!item) return notFound();
  const page = pageOf(state, item);
  switch (`${method} ${part}`) {
    case "GET details": {
      const { id: projectId, identifier, name } = state.projects.find((p) => p.id === item.project)!;
      const parent = state.workItems.find((found) => found.id === item.parent_id);
      return {
        body: {
          work_item: withCounts(state, item),
          project: { id: projectId, identifier, name },
          ...(parent && { parent: ref(state, parent) }),
          ...(item.archived && { archived_at: "2026-12-25T03:00:00Z" }),
        },
      };
    }
    case "GET links":
      return { body: { items: (page.links ?? []).map((link) => ref(state, find(link)!)) } };
    case "POST links": {
      const { item: linked } = body as { item: string };
      page.links = [...(page.links ?? []), linked];
      return { status: 204 };
    }
    case "DELETE links":
      page.links = (page.links ?? []).filter((link) => link !== other);
      return { status: 204 };
    case "GET neighbors": {
      const all = state.workItems.filter((found) => found.project === item.project && !found.archived);
      const at = all.indexOf(item);
      return { body: { position: at + 1, total: all.length, ...(all[at - 1] && { previous: all[at - 1]!.code }), ...(all[at + 1] && { next: all[at + 1]!.code }) } };
    }
    case "GET activity": {
      const show = url.searchParams.get("show");
      const entries = (page.activity ?? []).filter(({ type }) => show === "all" || (type === "comment") === (show === "comments")).toReversed();
      const from = Number(url.searchParams.get("cursor") ?? 0);
      const to = from + Number(url.searchParams.get("limit"));
      return { body: { items: entries.slice(from, to), ...(to < entries.length && { next_cursor: String(to) }) } };
    }
    case "GET pull-requests":
      return { body: { items: page.pullRequests ?? [] } };
    case "GET attachments":
      return { body: { items: page.attachments ?? [] } };
    case "POST comments": {
      const { body: text, attachment_ids: ids = [] } = body as { body: string; attachment_ids?: string[] };
      const attachments = (page.drafts ?? []).filter((file) => ids.includes(file.id));
      page.drafts = (page.drafts ?? []).filter((file) => !ids.includes(file.id));
      const entry = comment(`comment-${(page.activity ?? []).length + 1}`, me, text, { mentions: mentionsIn(state, text), attachments });
      page.activity = [...(page.activity ?? []), entry];
      return { status: 201, body: entry.comment };
    }
    default:
      return undefined;
  }
}

function formerCode(projects: FakeProject[], item: FakeWorkItem): string | undefined {
  const former = projects.find((p) => p.id === item.project)?.former[0];
  return former && `${former}-${item.code.split("-")[1]}`;
}
