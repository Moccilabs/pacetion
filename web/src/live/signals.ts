import type { QueryKey } from "@tanstack/react-query";
import { workItemsKey } from "../api/queries";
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
      return { queries: [workItemsKey(slug, project), about("projects"), about("labels", "type"), about("labels", "area")] };
    case "project_status":
      return { queries: [about("project", project), workItemsKey(slug, project), about("projects")] };
    case "project":
      // Codes of work items start with the identifier of the project.
      return { queries: [about("projects"), about("project"), workItemsKey(slug, project)], route: true };
    case "project_member":
      return { queries: [about("projects"), about("project", project)] };
    case "label":
      return { queries: [about("labels"), ...(type === "label.deleted" ? [workItemsKey(slug)] : [])] };
    case "import":
      return { queries: [about("imports")] };
    case "export":
      return { queries: [about("exports")] };
    case "member":
      return { queries: [about("members"), about("project")] };
    case "invite":
      return { queries: [about("invites")] };
    case "join_link":
      return { queries: [about("join-link")] };
    case "workspace":
      return { queries: [], route: true };
    default:
      return { queries: [] };
  }
}

/** After a connection that was gone for a while, anything may have changed. */
export const everything: Outdated = { queries: [["workspaces"], ["sessions"]], route: true };
