import { AlertCircleIcon, CheckmarkCircle02Icon } from "@hugeicons/core-free-icons";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type { Import, User, Workspace } from "../../api/client";
import { buttonClass, Spinner } from "../../components/button";
import { Icon } from "../../components/icon";
import { count } from "../../time";
import { Facts, panel, Wizard } from "./wizard";

type ScreenProps = {
  user: User;
  workspace: Workspace;
  current: Import;
  /** Whether the numbers may be old, because the server did not answer. */
  offline: boolean;
};

/** The import while it runs and after it. Nobody has to stay on the page. */
export function ResultScreen({ user, workspace, current, offline }: ScreenProps) {
  const { slug } = workspace;
  const { project, state } = current;
  return (
    <Wizard
      user={user}
      workspace={workspace}
      project={project.name}
      step={4}
      aside={
        <Facts
          title={state === "running" ? "Until now" : "Result"}
          facts={[
            { name: "Created", value: current.created_count },
            { name: "Left out", value: current.left_out_count },
            { name: "New labels", value: current.label_count },
            ...(state === "running" ? [] : [{ name: "Names kept as text", value: current.text_name_count }]),
          ]}
        />
      }
      footer={
        <>
          <Link to="/$slug/settings/import-export" params={{ slug }} className={buttonClass({ variant: "ghost" })}>
            Back to Import & export
          </Link>
          {state !== "running" && (
            <Link to="/$slug/settings/import-export/csv" params={{ slug }} search={{ project: project.identifier }} className={`${buttonClass({})} ml-auto`}>
              Import another file
            </Link>
          )}
        </>
      }
    >
      <section aria-live={state === "running" ? "off" : "polite"} aria-label="Result" className={`${panel} flex min-h-[217px] flex-col items-center justify-center gap-3.5 px-5 py-8 text-center`}>
        {state === "running" ? <Progress current={current} offline={offline} /> : <Outcome slug={slug} current={current} />}
      </section>
    </Wizard>
  );
}

const Title = ({ children }: { children: ReactNode }) => <h2 className="max-w-full text-[18px] font-semibold tracking-[-0.2px] break-words">{children}</h2>;
const Text = ({ children }: { children: ReactNode }) => <p className="max-w-[560px] text-[13px] leading-normal break-words text-muted-foreground">{children}</p>;

function Progress({ current, offline }: { current: Import; offline: boolean }) {
  const { row_count: total, project } = current;
  const done = current.created_count + current.left_out_count;
  return (
    <>
      <span className="text-muted-foreground">
        <Spinner size={28} />
      </span>
      <Title>Importing into {project.name}</Title>
      <progress aria-label="Rows done" value={done} max={total} className="progress h-1.5 w-full max-w-[360px]" />
      <Text>
        {done.toLocaleString("en")} of {count(total, "row")} done.{" "}
        {offline ? "The server doesn't answer. This page tries again by itself." : "You can leave this page. The import goes on without it."}
      </Text>
    </>
  );
}

function Outcome({ slug, current }: { slug: string; current: Import }) {
  const { created_count: created, left_out_count: left, project, state } = current;
  const failed = state === "failed";
  const items = `${count(created, "work item")} ${created === 1 ? "is" : "are"} in ${project.name}`;
  const them = left === 1 ? "it" : "them";
  return (
    <>
      <Icon icon={failed ? AlertCircleIcon : CheckmarkCircle02Icon} size={36} className={failed ? "text-destructive" : "text-success"} />
      <Title>{failed ? "The import stopped early" : items}</Title>
      <Text>
        {failed && `${reasonOf(current)} ${created > 0 ? `${items}, and they stay there.` : "It created no work items."} `}
        {left === 0
          ? "Every row of the file became a work item."
          : `${count(left, "row")} ${left === 1 ? "was" : "were"} left out. ${
              current.can_download ? `Download ${them}, fix ${them} and import that file again.` : "The file with these rows was deleted 7 days after the import."
            }`}
      </Text>
      <div className="flex flex-wrap justify-center gap-2">
        {current.can_download && (
          <a href={`/api/v1/workspaces/${encodeURIComponent(slug)}/imports/${current.id}/left-out-rows`} download className={buttonClass({ variant: "outline" })}>
            {left === 1 ? "Download the row" : `Download the ${left.toLocaleString("en")} rows`}
          </a>
        )}
        <Link to="/$slug/projects/$project/work-items" params={{ slug, project: project.identifier }} className={buttonClass({})}>
          Open work items
        </Link>
      </div>
    </>
  );
}

const reasonOf = ({ failure, started_by: starter, project }: Import) =>
  failure === "access_lost" ? `${starter?.name ?? "The person who started it"} may no longer import into ${project.name}.` : "Something went wrong on the server.";
