import createClient from "openapi-fetch";
import type { components, paths } from "./schema";

export type User = components["schemas"]["UserBody"];
export type Workspace = components["schemas"]["WorkspaceBody"];
export type Instance = components["schemas"]["InstanceBody"];
export type SlugAvailability = components["schemas"]["SlugAvailabilityBody"];
export type Member = components["schemas"]["MemberBody"];
export type Invite = components["schemas"]["InviteBody"];
export type Session = components["schemas"]["SessionBody"];
export type Invitation = components["schemas"]["InvitationBody"];
export type Project = components["schemas"]["ProjectBody"];
export type ProjectItem = components["schemas"]["ProjectItemBody"];
export type ProjectMember = components["schemas"]["ProjectMemberBody"];
export type ProjectOverview = components["schemas"]["ProjectOverviewBody"];
export type ArchivedItem = components["schemas"]["ArchivedItemBody"];
export type Status = components["schemas"]["StatusBody"];
export type Label = components["schemas"]["LabelItemBody"];
export type WorkItem = components["schemas"]["ListedWorkItemBody"];
/** One without the numbers about its comments and sub-tasks, as changes answer it. */
export type SavedWorkItem = components["schemas"]["WorkItemBody"];
export type WorkItemDetails = components["schemas"]["WorkItemDetailsBody"];
/** Another work item, where a page mentions it. */
export type WorkItemRef = components["schemas"]["WorkItemRefBody"];
/** One that a search found, with the words that it was found by. */
export type FoundWorkItem = components["schemas"]["FoundWorkItemBody"];
export type Activity = components["schemas"]["ActivityBody"];
export type FieldChange = components["schemas"]["FieldChangeBody"];
export type Comment = components["schemas"]["ActivityCommentBody"];
export type Attachment = components["schemas"]["AttachmentBody"];
export type PageFile = components["schemas"]["PageFileBody"];
export type StoredDocument = components["schemas"]["DocumentBody"];
export type Page = components["schemas"]["PageBody"];
export type ListedPage = components["schemas"]["ListedPageBody"];
export type ListedDoc = components["schemas"]["DocBody"];
export type RecentDoc = components["schemas"]["RecentDocBody"];
/** Who and what a text means with its IDs, as far as the user may know. */
export type References = components["schemas"]["ReferencesBody"];
export type WorkItemGroup = components["schemas"]["WorkItemGroupBody"];
export type NewWorkItem = components["schemas"]["NewWorkItemBody"];
export type Priority = WorkItem["priority"];
/** A saved view of the work items of a project. */
export type SavedView = components["schemas"]["ListedViewBody"];
export type ViewSettings = components["schemas"]["ViewSettings"];
export type MissingFilter = components["schemas"]["MissingFilterBody"];
export type Cycle = components["schemas"]["ListedCycleBody"];
export type CycleProgress = components["schemas"]["CycleProgressBody"];
export type Burndown = components["schemas"]["BurndownBody"];
export type Person = components["schemas"]["PersonBody"];
/** What tells the user that somebody else did something. */
export type Notification = components["schemas"]["NotificationBody"];
/** What the user hears about, and where. */
export type NotificationSettings = components["schemas"]["NotificationSettingsBody"];
/** Who a link to stop emails is for, and what those are about. */
export type Subscriber = components["schemas"]["SubscriberBody"];
export type InboxCounts = components["schemas"]["InboxCountsBody"];
export type Home = components["schemas"]["HomeBody"];
export type TeamPerformance = components["schemas"]["TeamPerformanceBody"];
/** Something that happened to a work item in any project. */
export type LatestActivity = components["schemas"]["LatestActivityBody"];
/** A work item in a list that covers all projects. */
export type YourWorkItem = components["schemas"]["YourWorkItemBody"];
export type YourWorkGroup = components["schemas"]["YourWorkGroupBody"];
export type Import = components["schemas"]["ImportBody"];
export type ImportMapping = components["schemas"]["ImportMappingBody"];
export type ListedImport = components["schemas"]["ListedImportBody"];
export type Export = components["schemas"]["ExportBody"];
export type ImportPreview = components["schemas"]["ImportPreviewBody"];
/** A service that can be connected, and whether it works. */
export type Integration = components["schemas"]["IntegrationBody"];
/** A connection with GitHub, without its secrets. */
export type GitHub = components["schemas"]["ConnectionBody"];
/** A connection with Slack, without its token. */
export type Slack = components["schemas"]["SlackBody"];
/** A member, and whether Slack knows them. */
export type SlackPerson = components["schemas"]["SlackPersonBody"];
export type Repository = components["schemas"]["RepositoryBody"];
export type StatusChanges = components["schemas"]["StatusChangesBody"];
/** A webhook from GitHub, and what became of it. */
export type Delivery = components["schemas"]["DeliveryBody"];
export type PullRequest = components["schemas"]["PullRequestBody"];
type Problem = components["schemas"]["Problem"];
export type PlanLimit = components["schemas"]["PlanLimit"];

/** Every failed request, including the ones that never reached the server. */
export class ApiError extends Error {
  readonly status: number;
  /** Stable name of the error. "network_error" when there was no answer. */
  readonly code: string;
  readonly requestId: string | undefined;
  /** Messages for single fields, by field name. */
  readonly fields: Readonly<Record<string, string>>;
  /** What is stored now, when someone else changed it first. */
  readonly current: unknown;
  /** What the plan of the workspace allows, when that is the reason. */
  readonly limit: PlanLimit | undefined;
  readonly request: string;
  readonly at = new Date();

  constructor(request: Request, status: number, problem: Partial<Problem>) {
    super(problem.detail ?? "Something went wrong. Try again in a minute.");
    this.name = "ApiError";
    this.status = status;
    this.code = problem.code ?? "unknown_error";
    this.requestId = problem.request_id;
    this.fields = Object.fromEntries((problem.errors ?? []).map((e) => [e.location.replace(/^body\./, ""), e.message]));
    this.current = problem.current;
    this.limit = problem.limit;
    this.request = `${request.method} ${new URL(request.url).pathname}`;
  }
}

type Listener = (error: ApiError) => void;
const planListeners = new Set<Listener>();

/** Calls the listener whenever a change is refused because of the plan of a workspace, wherever it was asked for. Returns how to stop that. */
export function onPlanRefusal(listener: Listener): () => void {
  planListeners.add(listener);
  return () => void planListeners.delete(listener);
}

export const isPlanRefusal = (error: unknown): error is ApiError => error instanceof ApiError && (error.code === "plan_limit" || error.code === "plan_feature");

/** The error for an answer that is not the expected one. */
export function refused(request: Request, status: number, problem: Partial<Problem>): ApiError {
  const error = new ApiError(request, status, problem);
  // A page that cannot load says so itself.
  if (request.method !== "GET" && isPlanRefusal(error)) for (const listener of planListeners) listener(error);
  return error;
}

/** Long enough for a laptop that changes from one network to another, which breaks every open request. */
const retryAfter = 300;

/**
 * Loads once more when there was no answer at all. Whatever changes something is never repeated,
 * because it may have reached the server.
 */
async function send(request: Request): Promise<Response> {
  try {
    return await globalThis.fetch(request);
  } catch (error) {
    if (request.method !== "GET" || request.signal.aborted) throw error;
    await new Promise((resolve) => setTimeout(resolve, retryAfter));
    return globalThis.fetch(request);
  }
}

/** The caller asks for the current origin on each request, so tests can replace fetch. */
export const api = createClient<paths>({
  baseUrl: window.location.origin,
  querySerializer: { array: { style: "form", explode: false } },
  fetch: send,
});

api.use({
  async onResponse({ request, response }) {
    if (response.ok) return;
    // A proxy in front of Pacetion may answer with something else than JSON.
    const problem: Partial<Problem> = await response.json().catch(() => ({}));
    throw refused(request, response.status, problem);
  },
  onError({ request, error }) {
    if (error instanceof DOMException && error.name === "AbortError") return;
    return new ApiError(request, 0, {
      code: "network_error",
      detail: "The server doesn't answer. Check your connection and try again.",
    });
  },
});
