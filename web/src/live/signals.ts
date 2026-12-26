import type { QueryKey } from "@tanstack/react-query";
import { archiveKey, cyclesKey, inboxKey, overviewKey, viewsKey, workItemKey, workItemsKey } from "../api/queries";
import type { components } from "../api/schema";

/** Says that something changed, with names and IDs but without content (AD-5). */
export type Signal = components["schemas"]["SignalBody"];

/** For what the server does not store, so nobody can tell whether it was missed: only the inbox. */
export const inboxChanged: Signal = { id: "", type: "inbox.changed", subject_id: "" };

/** What a page has to load again. */
export type Outdated = {
  queries: QueryKey[];
  /** Also the workspace, the project and the user, which every page gets from its route. */
  route?: true;
};

/** The one place that knows which data an event is about. Names that it does not know mean nothing to this page. */
export function outdatedBy({ type, project_id: project = "" }: Signal, slug: string): Outdated {
  const about = (name: string, ...rest: string[]) => ["workspaces", name, slug, ...rest];
  const [subject] = type.split(".");
  switch (subject) {
    case "work_item":
      // The projects show how much of them is done, and the settings how often a label is used.
      // Pages of other work items may mention it: their parent, sub-tasks, links and history.
      return { queries: [workItemsKey(slug, project), workItemKey(slug), overviewKey(slug, project), archiveKey(slug), about("projects"), about("labels", "type"), about("labels", "area"), cyclesKey(slug, project), inboxKey(slug)] };
    case "comment":
      // Lists show how many there are, and the inbox how they begin.
      return { queries: [workItemsKey(slug, project), workItemKey(slug), inboxKey(slug)] };
    case "inbox":
      // Only the person whose inbox it is hears of it.
      return { queries: [inboxKey(slug)] };
    case "cycle":
      // Work items say which one they belong to, also in their history, and lose one that is deleted.
      // The inbox says what became of one that it reminds of.
      return { queries: [cyclesKey(slug, project), workItemsKey(slug, project), workItemKey(slug), inboxKey(slug)] };
    case "view":
      return { queries: [viewsKey(slug, project)] };
    case "attachment":
      return { queries: [workItemKey(slug)] };
    case "document":
      return { queries: [about("documents"), workItemKey(slug)] };
    case "project_status":
      return { queries: [about("project", project), overviewKey(slug, project), workItemsKey(slug, project), workItemKey(slug), about("projects"), cyclesKey(slug, project)] };
    case "project":
      // Codes of work items start with the identifier of the project.
      return { queries: [about("projects"), about("project"), overviewKey(slug), archiveKey(slug), workItemsKey(slug, project), workItemKey(slug), cyclesKey(slug, project), viewsKey(slug, project), inboxKey(slug)], route: true };
    case "project_member":
      // A filter by someone who has left finds nobody, and only their role lets some people change a view.
      return { queries: [about("projects"), about("project", project), overviewKey(slug, project), archiveKey(slug), cyclesKey(slug, project), viewsKey(slug, project), workItemsKey(slug, project), inboxKey(slug)] };
    case "label":
      return { queries: [about("labels"), ...(type === "label.deleted" ? [workItemsKey(slug), workItemKey(slug)] : [])] };
    case "import":
      return { queries: [about("imports")] };
    case "export":
      return { queries: [about("exports")] };
    case "member":
      return { queries: [about("members"), about("project"), about("pictures"), overviewKey(slug), archiveKey(slug), cyclesKey(slug), viewsKey(slug), workItemsKey(slug), inboxKey(slug)] };
    case "invite":
      return { queries: [about("invites")] };
    case "join_link":
      return { queries: [about("join-link")] };
    case "workspace":
      // Its timezone decides which day it is for a cycle, and what is due this week.
      return { queries: [cyclesKey(slug), workItemsKey(slug)], route: true };
    default:
      return { queries: [] };
  }
}

/** After a connection that was gone for a while, anything may have changed. */
export const everything: Outdated = { queries: [["workspaces"], ["sessions"]], route: true };
