import { type QueryClient, useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouter } from "@tanstack/react-router";
import { api, type Project } from "../../api/client";
import { useToast } from "../../components/toast";
import { isDenied } from "../members/table-parts";
import { reload } from "../work-items/changes";

type Named = Pick<Project, "id" | "name">;

/** A project takes its work items along, so everything that counts or lists them is loaded again too. */
const refresh = (queryClient: QueryClient, slug: string) => reload(queryClient, slug);

/** Brings an archived project back. `onRestored` runs before everything is loaded again. */
export function useRestoreProject(slug: string, onRestored?: () => void) {
  const queryClient = useQueryClient();
  const toast = useToast();
  return useMutation({
    mutationFn: ({ id }: Named) => api.POST("/api/v1/workspaces/{slug}/projects/{project}/restore", { params: { path: { slug, project: id } } }),
    onSuccess: (_, { name }) => {
      toast({ title: `${name} is back`, description: "Everything in it is as it was." });
      onRestored?.();
    },
    onError: (error, { name }) => toast({ failed: true, title: `Couldn't restore ${name}`, description: error.message }),
    onSettled: () => refresh(queryClient, slug),
  });
}

/** Archives a project, leaves its pages, and offers to bring it back. */
export function useArchiveProject(slug: string, project: Named) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const router = useRouter();
  const toast = useToast();
  const restore = useRestoreProject(slug);
  return useMutation({
    mutationFn: () => api.POST("/api/v1/workspaces/{slug}/projects/{project}/archive", { params: { path: { slug, project: project.id } } }),
    onSuccess: async () => {
      // The notice stays when this page is long gone.
      toast({ title: `${project.name} is archived`, description: "It's in the archive for 90 days.", action: { label: "Undo", run: () => restore.mutate(project) } });
      await navigate({ to: "/$slug/projects", params: { slug } });
      queryClient.removeQueries({ queryKey: ["workspaces", "project", slug], type: "inactive" });
      await refresh(queryClient, slug);
    },
    onError: (error) => (isDenied(error) ? router.invalidate() : undefined),
  });
}
