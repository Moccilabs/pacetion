import type { QueryKey } from "@tanstack/react-query";
import { archiveKey, cyclesKey, docsKey, homeKey, inboxKey, overviewKey, pagesKey, referencesKey, viewsKey, workItemKey, workItemsKey, yourWorkKey } from "../api/queries";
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
  // The home page and the lists of the user cover all projects.
  const own = [homeKey(slug), yourWorkKey(slug)];
  const [subject] = type.split(".");
  switch (subject) {
    case "work_item":
      // The projects show how much of them is done, and the settings how often a label is used.
      // Pages of other work items may mention it: their parent, sub-tasks, links and history.
      return { queries: [workItemsKey(slug, project), workItemKey(slug), overviewKey(slug, project), archiveKey(slug), about("projects"), about("labels", "type"), about("labels", "area"), cyclesKey(slug, project), inboxKey(slug), referencesKey(slug), ...own] };
    case "comment":
      // Lists show how many there are, and the inbox how they begin.
      return { queries: [workItemsKey(slug, project), workItemKey(slug), inboxKey(slug), ...own] };
    case "inbox":
      // Only the person whose inbox it is hears of it. Every page also says this to itself when
      // its connection opens, so it must not load anything that is not about notifications.
      return { queries: [inboxKey(slug)] };
    case "subscription":
      // Only the person who follows something else now hears of it.
      return { queries: [inboxKey(slug), ...own] };
    case "cycle":
      // Work items say which one they belong to, also in their history, and lose one that is deleted.
      // The inbox says what became of one that it reminds of.
      return { queries: [cyclesKey(slug, project), workItemsKey(slug, project), workItemKey(slug), inboxKey(slug), ...own] };
    case "view":
      return { queries: [viewsKey(slug, project)] };
    case "attachment":
      return { queries: [workItemKey(slug), homeKey(slug)] };
    case "pull_request":
      return { queries: [workItemKey(slug)] };
    case "document":
      // A page says who has changed its text, and when.
      return { queries: [about("documents"), workItemKey(slug), homeKey(slug), pagesKey(slug), docsKey(slug)] };
    case "page":
      // Whoever is mentioned in it has it in the inbox.
      return { queries: [pagesKey(slug), docsKey(slug), archiveKey(slug), inboxKey(slug)] };
    case "favorites":
      // Only the person whose favorites they are hears of it.
      return { queries: [pagesKey(slug)] };
    case "project_status":
      return { queries: [about("project", project), overviewKey(slug, project), workItemsKey(slug, project), workItemKey(slug), about("projects"), cyclesKey(slug, project), referencesKey(slug), ...own] };
    case "project":
      // Codes of work items start with the identifier of the project.
      return { queries: [about("projects"), about("project"), overviewKey(slug), archiveKey(slug), workItemsKey(slug, project), workItemKey(slug), cyclesKey(slug, project), viewsKey(slug, project), inboxKey(slug), pagesKey(slug), docsKey(slug), referencesKey(slug), ...own], route: true };
    case "project_member":
      // A filter by someone who has left finds nobody, and only their role lets some people change a view.
      return { queries: [about("projects"), about("project", project), overviewKey(slug, project), archiveKey(slug), cyclesKey(slug, project), viewsKey(slug, project), workItemsKey(slug, project), inboxKey(slug), docsKey(slug), referencesKey(slug), ...own] };
    case "label":
      return { queries: [about("labels"), ...(type === "label.deleted" ? [workItemsKey(slug), workItemKey(slug), yourWorkKey(slug)] : [])] };
    case "integration":
      return { queries: [about("integrations")] };
    case "import":
      return { queries: [about("imports")] };
    case "billing":
      return { queries: [about("billing"), about("audit-log")] };
    case "export":
      return { queries: [about("exports")] };
    case "member":
      return { queries: [about("members"), about("project"), about("pictures"), overviewKey(slug), archiveKey(slug), cyclesKey(slug), viewsKey(slug), workItemsKey(slug), inboxKey(slug), referencesKey(slug), ...own] };
    case "invite":
      return { queries: [about("invites")] };
    case "join_link":
      return { queries: [about("join-link")] };
    case "workspace":
      // Its timezone and the start of its week decide which day it is for a cycle, and what is due this week.
      return { queries: [cyclesKey(slug), workItemsKey(slug), ...own], route: true };
    default:
      return { queries: [] };
  }
}

/** After a connection that was gone for a while, anything may have changed. */
export const everything: Outdated = { queries: [["workspaces"], ["sessions"]], route: true };
