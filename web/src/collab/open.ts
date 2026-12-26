import { schemaVersion } from "@pacetion/editor-schema";
import { api, type User } from "../api/client";
import { colorOf } from "./colors";
import { localStore } from "./local-store";
import { SharedText } from "./shared-text";

/** Opens the text of a page for editing it together. */
export function openPageText(slug: string, page: string, { id, name }: User): SharedText {
  const url = new URL("/api/v1/collaboration", window.location.origin);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  return new SharedText({
    person: { id, name, color: colorOf(id) },
    key: `page:${page}`,
    url: url.href,
    store: localStore,
    open: async () =>
      (await api.POST("/api/v1/workspaces/{slug}/documents/{owner_type}/{owner_id}/open", { params: { path: { slug, owner_type: "page", owner_id: page } }, body: { schema_version: schemaVersion } })).data!,
  });
}
