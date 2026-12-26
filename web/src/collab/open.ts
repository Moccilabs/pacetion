import { schemaVersion } from "@pacetion/editor-schema";
import { api, type User } from "../api/client";
import type { TextOwner } from "../api/queries";
import { colorOf } from "./colors";
import { localStore } from "./local-store";
import { SharedText } from "./shared-text";

/** Opens the text of a page or a work item for editing it together. */
export function openText(slug: string, owner: TextOwner, { id, name }: User): SharedText {
  const url = new URL("/api/v1/collaboration", window.location.origin);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  return new SharedText({
    person: { id, name, color: colorOf(id) },
    key: `${owner.type}:${owner.id}`,
    url: url.href,
    store: localStore,
    open: async () =>
      (await api.POST("/api/v1/workspaces/{slug}/documents/{owner_type}/{owner_id}/open", { params: { path: { slug, owner_type: owner.type, owner_id: owner.id } }, body: { schema_version: schemaVersion } })).data!,
  });
}
