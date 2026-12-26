import type { Activity, LatestActivity, Notification } from "./api/client";

/** Who did something: a person, or a service that is connected. */
export const actorName = ({ actor, integration }: Pick<Activity | LatestActivity | Notification, "actor" | "integration">): string =>
  actor?.name ?? (integration === "github" ? "GitHub" : "Someone");
