import type { Status } from "../../api/client";

export const categories: Record<Status["category"], string> = { open: "Open", in_progress: "In progress", done: "Done" };
