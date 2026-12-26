import type { Activity, Notification } from "./api/client";

/** Who did something: a person, or a service that is connected. */
export const actorName = ({ actor, integration }: Pick<Activity | Notification, "actor" | "integration">): string =>
  actor?.name ?? (integration === "github" ? "GitHub" : "Someone");
