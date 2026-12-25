import { api, type Workspace } from "./client";

/** Finds a workspace of the user, whatever its URL is now. */
export async function findWorkspace(id: string): Promise<Workspace | undefined> {
  for (let cursor: string | undefined = ""; cursor !== undefined; ) {
    const query = { limit: 100, ...(cursor && { cursor }) };
    // Each page needs the cursor of the one before.
    // oxlint-disable-next-line no-await-in-loop
    const page: { items: Workspace[]; next_cursor?: string } = (await api.GET("/api/v1/workspaces", { params: { query } })).data!;
    const found = page.items.find((workspace) => workspace.id === id);
    if (found) return found;
    cursor = page.next_cursor;
  }
  return undefined;
}
