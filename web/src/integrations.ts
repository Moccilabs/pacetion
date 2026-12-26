import type { Activity, GitHub, LatestActivity, Notification, Slack } from "./api/client";
import { dayOf, fullDate } from "./screens/work-items/view";

/** Whom a workspace is connected to, by whom and since when. */
export function connectedTo({ account, connected_by: by, connected_at: at }: Pick<GitHub | Slack, "account" | "connected_by" | "connected_at">, timezone: string): string {
  return `Connected to ${account}${by && ` by ${by}`}${at ? ` · ${fullDate(dayOf(at, timezone))}` : ""}`;
}

/** Who did something: a person, or a service that is connected. */
export const actorName = ({ actor, integration }: Pick<Activity | LatestActivity | Notification, "actor" | "integration">): string =>
  actor?.name ?? (integration === "github" ? "GitHub" : "Someone");
