import type { QueryKey } from "@tanstack/react-query";
import { archiveKey, cyclesKey, overviewKey, workItemKey, workItemsKey } from "../api/queries";
import type { components } from "../api/schema";

/** Says that something changed, with names and IDs but without content (AD-5). */
export type Signal = components["schemas"]["SignalBody"];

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
      return { queries: [workItemsKey(slug, project), workItemKey(slug), overviewKey(slug, project), archiveKey(slug), about("projects"), about("labels", "type"), about("labels", "area"), cyclesKey(slug, project)] };
    case "comment":
      // Lists show how many there are.
      return { queries: [workItemsKey(slug, project), workItemKey(slug)] };
    case "cycle":
      // Work items say which one they belong to, also in their history, and lose one that is deleted.
      return { queries: [cyclesKey(slug, project), workItemsKey(slug, project), workItemKey(slug)] };
    case "attachment":
      return { queries: [workItemKey(slug)] };
    case "document":
      return { queries: [about("documents"), workItemKey(slug)] };
    case "project_status":
      return { queries: [about("project", project), overviewKey(slug, project), workItemsKey(slug, project), workItemKey(slug), about("projects"), cyclesKey(slug, project)] };
    case "project":
      // Codes of work items start with the identifier of the project.
      return { queries: [about("projects"), about("project"), overviewKey(slug), archiveKey(slug), workItemsKey(slug, project), workItemKey(slug), cyclesKey(slug, project)], route: true };
    case "project_member":
      return { queries: [about("projects"), about("project", project), overviewKey(slug, project), archiveKey(slug), cyclesKey(slug, project)] };
    case "label":
      return { queries: [about("labels"), ...(type === "label.deleted" ? [workItemsKey(slug), workItemKey(slug)] : [])] };
    case "import":
      return { queries: [about("imports")] };
    case "export":
      return { queries: [about("exports")] };
    case "member":
      return { queries: [about("members"), about("project"), about("pictures"), overviewKey(slug), archiveKey(slug), cyclesKey(slug)] };
    case "invite":
      return { queries: [about("invites")] };
    case "join_link":
      return { queries: [about("join-link")] };
    case "workspace":
      // Its timezone decides which day it is for a cycle.
      return { queries: [cyclesKey(slug)], route: true };
    default:
      return { queries: [] };
  }
}

/** After a connection that was gone for a while, anything may have changed. */
export const everything: Outdated = { queries: [["workspaces"], ["sessions"]], route: true };
