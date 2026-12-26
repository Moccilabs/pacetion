import { type QueryClient, useMutation, useQueryClient } from "@tanstack/react-query";
import { api, ApiError, type SavedView, type ViewSettings } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { viewQuery, viewsKey } from "../../api/queries";

export type Place = { slug: string; project: string };

/** Shows a view as the server has it, and loads the list with its name. */
export function keep(queryClient: QueryClient, { slug, project }: Place, view: SavedView) {
  queryClient.setQueryData(viewQuery(slug, project, view.id).queryKey, view);
  void loadAgain(queryClient, viewsKey(slug, project));
}

/** The view as it is now, if someone else changed it first. */
export const newerView = (error: Error | null) => (error instanceof ApiError && error.code === "version_conflict" ? (error.current as SavedView) : undefined);

/** What the server says about one field, or about all of it. */
export const explain = (error: Error) => (error instanceof ApiError && Object.values(error.fields)[0]) || error.message;

type Fields = Partial<Pick<SavedView, "name" | "visibility"> & { settings: ViewSettings }>;

/** Changes some fields of a view. After a conflict the page has the newer version, and nothing of it is overwritten. */
export function useViewChange(place: Place, id: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async ({ version, ...fields }: Fields & { version: number }): Promise<SavedView> => {
      const params = { path: { ...place, view: id } };
      return (await api.PATCH("/api/v1/workspaces/{slug}/projects/{project}/views/{view}", { params, body: { version, ...fields } })).data!;
    },
    onSuccess: (view) => keep(queryClient, place, view),
    onError: (error) => {
      const newer = newerView(error);
      if (newer) keep(queryClient, place, newer);
      else if (error instanceof ApiError && error.status === 404) void loadAgain(queryClient, viewsKey(place.slug, place.project));
    },
  });
}
