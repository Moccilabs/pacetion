import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useEffectEvent } from "react";
import { api, ApiError, type Import, type ImportPreview, type User, type Workspace } from "../../api/client";
import { importPreviewQuery, importProblemsQuery, importQuery } from "../../api/queries";
import { Button, Spinner } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Cell, Row, Table } from "../../components/table";
import { count } from "../../time";
import { LoadMore, useAccessCheck } from "../members/table-parts";
import { Facts, FooterNote, Warning, Wizard } from "./wizard";

type ScreenProps = {
  user: User;
  workspace: Workspace;
  current: Import;
  /** Goes back to the mapping. `why` is set when that was not the user's idea. */
  onBack: (why?: string) => void;
};

/** Reasons to look at the mapping again, by the code of the error. */
const reasons: Record<string, string> = {
  import_project_changed: "The project has changed since this preview",
  import_mapping_incomplete: "Something needs a new decision",
  version_conflict: "Someone else changed this import",
};

const inFull = (date: string) => new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" }).format(new Date(`${date}T00:00:00Z`));

export function PreviewScreen({ user, workspace, current, onBack }: ScreenProps) {
  const { slug } = workspace;
  const { id, project, version } = current;
  const queryClient = useQueryClient();
  const preview = useQuery(importPreviewQuery(slug, id, version));
  const problems = useInfiniteQuery(importProblemsQuery(slug, id, version));

  const start = useMutation({
    mutationFn: async ({ version: seen, basis }: ImportPreview) =>
      (await api.POST("/api/v1/workspaces/{slug}/imports/{import}/start", { params: { path: { slug, import: id } }, body: { version: seen, basis } })).data!,
    onSuccess: (started) => {
      queryClient.setQueryData(importQuery(slug, id).queryKey, started);
      void queryClient.invalidateQueries({ queryKey: ["workspaces", "imports", slug, "list"] });
    },
  });

  const error = start.error ?? preview.error ?? problems.error;
  useAccessCheck(error);
  const code = error instanceof ApiError && error.status === 409 ? error.code : undefined;
  const reconsider = useEffectEvent(async (why: string) => {
    // It may be running by now, started in another window. Then this page is over.
    await queryClient.invalidateQueries({ queryKey: importQuery(slug, id).queryKey, exact: true });
    if (reasons[why]) onBack(reasons[why]);
  });
  useEffect(() => {
    if (code) void reconsider(code);
  }, [code]);

  const { data } = preview;
  const rows = problems.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <Wizard
      user={user}
      workspace={workspace}
      project={project.name}
      step={3}
      aside={
        data && (
          <>
            <Facts
              title="This import"
              facts={[
                { name: "Rows in the file", value: data.row_count },
                { name: "Work items to create", value: data.create_count },
                { name: "New labels", value: data.new_label_count },
                { name: "Rows with problems", value: data.problem_count },
              ]}
            />
            {data.kept_name_count > 0 && <KeptNames preview={data} />}
            {data.unknown_cycle_count > 0 && <UnknownCycles preview={data} project={project.name} />}
          </>
        )
      }
      footer={
        <>
          <Button variant="ghost" onClick={() => onBack()}>
            Back
          </Button>
          <FooterNote>{data && data.problem_count > 0 && `${count(data.problem_count, "row")} will be left out`}</FooterNote>
          <Button disabled={!data || data.create_count === 0} loading={start.isPending || start.isSuccess} onClick={() => data && start.mutate(data)}>
            {data ? `Import ${count(data.create_count, "work item")}` : "Import"}
          </Button>
        </>
      }
    >
      {error && !code && <Alert title={start.error ? "Couldn't start the import" : "Couldn't load the preview"}>{error.message}</Alert>}
      {!data && !error && (
        <output aria-label="Loading" className="flex justify-center py-16 text-muted-foreground">
          <Spinner size={24} />
        </output>
      )}
      {data && data.create_count > 0 && <Items preview={data} />}
      {data?.create_count === 0 && <Alert title="No row can be imported">Every row has a problem. Go back and check the columns, or correct the file.</Alert>}
      {rows.length > 0 && (
        <section aria-labelledby="problems" className="flex flex-col gap-5">
          <h2 id="problems" className="text-[14px] font-semibold">
            Rows that cannot be imported
          </h2>
          <Table label="Rows that cannot be imported" columns={[{ name: "Row", width: 102 }, { name: "Problem" }, { name: "Value", width: 252 }]} minWidth={560}>
            {rows.flatMap(({ row, problems: found }) =>
              found.map(({ message, value }) => (
                <Row key={`${row} ${message} ${value}`} className="h-12">
                  <Cell className="font-medium">Row {row}</Cell>
                  <Cell className="py-2 pr-3 text-muted-foreground">{message}</Cell>
                  <Cell className="py-2 break-words text-destructive">{value || "—"}</Cell>
                </Row>
              )),
            )}
          </Table>
          <LoadMore query={problems} />
        </section>
      )}
    </Wizard>
  );
}

function Items({ preview }: { preview: ImportPreview }) {
  const { items, create_count: total } = preview;
  const hasCycles = items.some(({ cycle }) => cycle);
  const title = items.length < total ? `First ${items.length} of ${total.toLocaleString("en")} rows` : `${count(total, "row")} to import`;
  return (
    <section aria-label={title} className="flex flex-col gap-5">
      <h2 className="text-[14px] font-semibold">{title}</h2>
      <Table
        label={title}
        columns={[{ name: "Title" }, { name: "Status", width: 126 }, { name: "Assignee", width: 166 }, { name: "Due", width: 116 }, ...(hasCycles ? [{ name: "Cycle", width: 126 }] : []), { name: "Labels", width: 142 }]}
        minWidth={hasCycles ? 840 : 720}
      >
        {items.map(({ row, title: name, status, assignee, assignee_text: text, due_date: due, cycle, labels }) => (
          <Row key={row} className="h-12 text-muted-foreground *:pr-3">
            <Cell className="truncate font-medium text-foreground">{name}</Cell>
            <Cell className="truncate">{status}</Cell>
            <Cell className={`truncate ${text ? "text-warning" : ""}`}>{text ? `${text} (as text)` : assignee?.name}</Cell>
            <Cell>{due && inFull(due)}</Cell>
            {hasCycles && <Cell className="truncate">{cycle}</Cell>}
            <Cell className="truncate">{labels.join(", ")}</Cell>
          </Row>
        ))}
      </Table>
    </section>
  );
}

/** How many names a sentence can take. */
const maxNames = 5;

function KeptNames({ preview: { kept_names: names, kept_name_count: total } }: { preview: ImportPreview }) {
  const [first] = names;
  if (total === 1 && first) {
    return (
      <Warning title="1 person has no account">
        <p className="break-words">
          {first.name} appears on {count(first.rows, "row")}. Their name is kept on the work item as text.
        </p>
      </Warning>
    );
  }
  const shown = names.slice(0, maxNames).map(({ name, rows }) => `${name} (${count(rows, "row")})`);
  return (
    <Warning title={`${total} people have no account`}>
      <p className="break-words">
        {shown.join(", ")}
        {total > shown.length && ` and ${total - shown.length} more`}. Their names are kept on the work items as text.
      </p>
    </Warning>
  );
}

/** Names in the column with the cycle that lead to none. */
function UnknownCycles({ preview: { unknown_cycles: names, unknown_cycle_count: total }, project }: { preview: ImportPreview; project: string }) {
  const shown = names.slice(0, maxNames).map(({ name, rows }) => `${name} (${count(rows, "row")})`);
  return (
    <Warning title={total === 1 ? "1 cycle is not there" : `${total} cycles are not there`}>
      <p className="break-words">
        {shown.join(", ")}
        {total > shown.length && ` and ${total - shown.length} more`}. {project} has no cycle with {total === 1 ? "this name" : "these names"}, or it is completed. The work items are imported without a cycle.
      </p>
    </Warning>
  );
}
