import { useIsMutating, useMutation, useQueryClient } from "@tanstack/react-query";
import { api, ApiError, type Import, type ImportMapping, type Person } from "../../api/client";
import { importQuery } from "../../api/queries";
import { useToast } from "../../components/toast";

export type Field = ImportMapping["columns"][number]["field"];

/** What somebody decides about a file. `value` is a value of the file. */
export type Decision =
  | { about: "column"; index: number; field: Field }
  | { about: "status"; value: string; statusId: string }
  | { about: "person"; value: string; person: Person | undefined }
  | { about: "dates"; order: "day_first" | "month_first" };

function decide(mapping: ImportMapping, decision: Decision): ImportMapping {
  switch (decision.about) {
    case "column": {
      const { index, field } = decision;
      // Only labels can come from several columns. The other column gives its field away.
      const columns = mapping.columns.map((column, n) => (n === index ? { ...column, field } : field !== "labels" && column.field === field ? { ...column, field: "" as const } : column));
      return { ...mapping, columns };
    }
    case "status":
      return { ...mapping, statuses: mapping.statuses.map((status) => (status.value === decision.value ? { ...status, status_id: decision.statusId } : status)) };
    case "person":
      return {
        ...mapping,
        people: mapping.people.map((found) => {
          if (found.value !== decision.value) return found;
          const { person: _, ...others } = found;
          return { ...others, decided: true, ...(decision.person && { person: decision.person }) };
        }),
      };
    case "dates":
      return { ...mapping, date_order: decision.order };
  }
}

const bodyOf = (version: number, mapping: ImportMapping, decision: Decision) => ({
  version,
  fields: mapping.columns.map(({ field }) => field),
  statuses: mapping.statuses.flatMap(({ value, status_id }) => (status_id ? [{ value, status_id }] : [])),
  // A name without an account stays a text by itself. Sent as a decision, it would stay one even after the person joins.
  // But somebody who goes back to the text has to say so, because the server keeps earlier choices.
  people: mapping.people.flatMap(({ value, person, decided, candidates }) => (person || (decided && (candidates.length > 0 || (decision.about === "person" && decision.value === value))) ? [{ value, user_id: person?.user_id ?? null }] : [])),
  ...(mapping.ask_date_order && { date_order: mapping.date_order }),
});

/** Saves every decision at once, one after the other. The page shows it right away. */
export function useMapping(slug: string, id: string) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const { queryKey } = importQuery(slug, id);
  const mutationKey = ["import", id];
  const save = useMutation<Import, Error, Decision>({
    mutationKey,
    scope: { id: `import-${id}` },
    mutationFn: async (decision) => {
      // As it is by now, with the decisions that were made since.
      const { version, mapping } = queryClient.getQueryData<Import>(queryKey)!;
      return (await api.PUT("/api/v1/workspaces/{slug}/imports/{import}/mapping", { params: { path: { slug, import: id } }, body: bodyOf(version, mapping!, decision) })).data!;
    },
    onMutate: async (decision) => {
      queryClient.setQueryData<Import>(queryKey, (current) => current?.mapping && { ...current, mapping: decide(current.mapping, decision) });
      await queryClient.cancelQueries({ queryKey, exact: true });
    },
    onSuccess: (answer) => {
      const isLast = queryClient.isMutating({ mutationKey }) <= 1;
      // The answer does not know the decisions that are still waiting for their turn.
      queryClient.setQueryData<Import>(queryKey, (current) => (isLast || !current?.mapping ? answer : { ...current, version: answer.version }));
    },
    onError: async (error) => {
      const conflict = error instanceof ApiError && error.code === "version_conflict";
      toast({
        failed: true,
        title: conflict ? "Someone else changed this import" : "Couldn't save your last change",
        description: conflict ? "This is their version now. Change it again if you still want to." : error.message,
      });
      await queryClient.invalidateQueries({ queryKey, exact: true });
    },
  });
  return { decide: save.mutate, error: save.error, isSaving: useIsMutating({ mutationKey }) > 0 };
}
