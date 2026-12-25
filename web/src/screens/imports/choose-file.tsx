import { FileAddIcon, FileSpreadsheetIcon } from "@hugeicons/core-free-icons";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { type DragEvent, type FormEvent, useId, useRef, useState } from "react";
import { api, type User, type Workspace } from "../../api/client";
import { importQuery, useOwnProjects } from "../../api/queries";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { SelectField } from "../../components/field";
import { Icon } from "../../components/icon";
import { useAccessCheck } from "../members/table-parts";
import { panel, Wizard } from "./wizard";

const maxSize = 10 << 20;

const sizeOf = ({ size }: File) => (size < 1024 ? `${size} B` : size < 1 << 20 ? `${Math.round(size / 1024)} KB` : `${(size / (1 << 20)).toFixed(1)} MB`);

type ScreenProps = { user: User; workspace: Workspace; project: string | undefined };

/** The first step. `project` is the identifier of the project that somebody came from. */
export function ChooseFileScreen({ user, workspace, project }: ScreenProps) {
  const { slug } = workspace;
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const formId = useId();
  const projects = useOwnProjects(slug);
  const [picked, setPicked] = useState(project ?? "");
  // Without a choice there is nothing to choose.
  const target = projects.items.find(({ identifier }) => identifier === picked) ?? (projects.items.length === 1 ? projects.items[0] : undefined);
  const [file, setFile] = useState<File>();
  const [submitted, setSubmitted] = useState(false);
  const [refused, setRefused] = useState<string>();

  const upload = useMutation({
    mutationFn: async ({ file: chosen, into }: { file: File; into: string }) =>
      (
        await api.POST("/api/v1/workspaces/{slug}/projects/{project}/imports", {
          params: { path: { slug, project: into }, query: { file_name: chosen.name } },
          headers: { "Content-Type": "text/csv" },
          // The generated type of a file is a text.
          body: (await chosen.arrayBuffer()) as unknown as string,
          bodySerializer: (body) => body as unknown as ArrayBuffer,
        })
      ).data!,
    onSuccess: async (created) => {
      queryClient.setQueryData(importQuery(slug, created.id).queryKey, created);
      await navigate({ to: "/$slug/settings/import-export/$import", params: { slug, import: created.id } });
    },
  });
  useAccessCheck(upload.error ?? projects.error);

  const choose = (files: FileList | null) => {
    const chosen = files?.[0];
    if (!chosen) return;
    upload.reset();
    const problem = files.length > 1 ? "Choose one file at a time." : chosen.size > maxSize ? "This file is larger than 10 MB. Split it into smaller files." : undefined;
    setRefused(problem);
    setFile(problem ? undefined : chosen);
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    setSubmitted(true);
    if (target && file) upload.mutate({ file, into: target.id });
  };

  return (
    <Wizard
      user={user}
      workspace={workspace}
      project={target?.name}
      step={1}
      aside={
        <section aria-label="Good to know" className={`${panel} flex flex-col gap-2.5 p-4 text-[13px]`}>
          <h2 className="text-[14px] font-semibold">Good to know</h2>
          <p>Nothing is overwritten</p>
          <p>You check everything first</p>
        </section>
      }
      footer={
        <>
          <Link to="/$slug/settings/import-export" params={{ slug }} className={buttonClass({ variant: "ghost" })}>
            Cancel
          </Link>
          <Button type="submit" form={formId} loading={upload.isPending} className="ml-auto">
            Continue
          </Button>
        </>
      }
    >
      <form id={formId} noValidate onSubmit={submit} className={`${panel} flex flex-col gap-4 p-4 sm:p-5`}>
        {projects.error && <Alert title="Couldn't load the projects">{projects.error.message}</Alert>}
        <SelectField
          label="Import into"
          value={target?.identifier ?? ""}
          error={submitted && !target ? "Choose a project." : undefined}
          help={projects.isComplete && projects.items.length === 0 ? "There is no project yet that you may import into." : undefined}
          onChange={(event) => setPicked(event.target.value)}
        >
          {!target && <option value="">{projects.isComplete ? "Choose a project" : "Loading…"}</option>}
          {projects.items.map(({ id, name, identifier }) => (
            <option key={id} value={identifier}>{`${name} · ${identifier}`}</option>
          ))}
        </SelectField>
        <DropZone file={file} error={refused ?? (submitted && !file ? "Choose a file." : upload.error?.message)} onChoose={choose} />
      </form>
    </Wizard>
  );
}

type DropZoneProps = { file: File | undefined; error: string | undefined; onChoose: (files: FileList | null) => void };

function DropZone({ file, error, onChoose }: DropZoneProps) {
  const input = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  const drop = (event: DragEvent) => {
    event.preventDefault();
    setOver(false);
    onChoose(event.dataTransfer.files);
  };
  return (
    <div
      onDragOver={(event) => {
        event.preventDefault();
        setOver(true);
      }}
      onDragLeave={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOver(false);
      }}
      onDrop={drop}
      className={`flex min-h-[220px] flex-col items-center justify-center gap-2.5 rounded-lg border p-5 text-center transition-colors duration-150 ${
        over ? "border-ring bg-accent" : error ? "border-destructive bg-sidebar" : "border-border bg-sidebar"
      }`}
    >
      <Icon icon={file ? FileSpreadsheetIcon : FileAddIcon} size={28} className="text-muted-foreground" />
      <p className="max-w-full text-[15px] font-semibold break-words">{file ? file.name : "Drop a CSV file here"}</p>
      <p className="text-[13px] text-muted-foreground">{file ? sizeOf(file) : "Up to 10,000 rows and 10 MB. The first row holds the column names."}</p>
      <input
        ref={input}
        type="file"
        hidden
        aria-label="CSV file"
        accept=".csv,.tsv,.txt,text/csv,text/tab-separated-values"
        onChange={(event) => {
          onChoose(event.target.files);
          // So that the same file can be chosen again after it was corrected.
          event.target.value = "";
        }}
      />
      <Button variant="outline" size="small" onClick={() => input.current?.click()}>
        {file ? "Choose another file" : "Choose a file"}
      </Button>
      {/* Always present, so that changes are announced. */}
      <p aria-live="polite" className="max-w-[520px] text-[13px] break-words text-destructive empty:hidden">
        {error}
      </p>
    </div>
  );
}
