import { ReloadIcon } from "@hugeicons/core-free-icons";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import type { TeamPerformance } from "../../api/client";
import { type Period, teamQuery, useAllProjects } from "../../api/queries";
import { Avatar } from "../../components/avatar";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Select } from "../../components/select";
import { isDenied } from "../members/table-parts";
import { Bar } from "./numbers";

type TeamProps = {
  slug: string;
  within: Period;
  /** The identifier of the chosen project. The server chooses when it is missing. */
  chosen: string | undefined;
  onChoose: (project: string | undefined) => void;
};

/** What the people in one project completed of what they got. */
export function Team({ slug, within, chosen, onChoose }: TeamProps) {
  const query = useQuery({ ...teamQuery(slug, within, chosen ?? ""), placeholderData: keepPreviousData });
  const projects = useAllProjects(slug).items;
  const { data, error } = query;
  const project = data?.project;
  if (data && !project) return null; // nothing to compare without a project
  return (
    <section aria-labelledby="team" className="flex flex-col gap-5 rounded-lg border border-border bg-background p-5 shadow-control">
      <div className="flex flex-wrap items-start gap-3">
        <div className="flex min-w-40 flex-1 flex-col gap-1">
          <h2 id="team" className="text-[15px] font-semibold">
            Team performance
          </h2>
          <p className="text-[13px] text-muted-foreground">Items completed vs. assigned</p>
        </div>
        {project && !error && (
          <Select size="tiny" aria-label="Project" className="w-fit max-w-52 font-medium" value={project.identifier} onChange={(event) => onChoose(event.target.value)}>
            {!projects.some(({ id }) => id === project.id) && <option value={project.identifier}>{project.name}</option>}
            {projects.map(({ id, identifier, name }) => (
              <option key={id} value={identifier}>
                {name}
              </option>
            ))}
          </Select>
        )}
      </div>
      {error ? (
        <Alert
          title={isDenied(error) ? "This project is gone, or you no longer see it" : "Couldn't load the team"}
          action={
            <Button variant="outline" size="small" icon={ReloadIcon} loading={query.isFetching} onClick={() => (isDenied(error) ? onChoose(undefined) : void query.refetch())}>
              {isDenied(error) ? "Show another project" : "Try again"}
            </Button>
          }
        >
          {error.message}
        </Alert>
      ) : !data ? (
        <Bar className="h-[254px]" />
      ) : data.people.length === 0 ? (
        <p className="py-8 text-center text-[13px] text-muted-foreground">Nobody got a work item of this project in this period.</p>
      ) : (
        <People people={data.people} total={data.total} />
      )}
    </section>
  );
}

const colors = ["bg-chart-3 text-on-brand", "bg-chart-2 text-on-brand", "bg-chart-1 text-on-brand", "bg-muted"];

/** A bar needs this much of the height for the number in it. */
const roomForNumber = 14;

function People({ people, total }: { people: TeamPerformance["people"]; total: number }) {
  return (
    <>
      {/* More people than there is room for: the rest is to the right. `relative` keeps their hidden text in there, too. */}
      <ul className="relative -mx-5 flex gap-4 overflow-x-auto px-5 pb-1">
        {people.map(({ person, assigned, completed: { count: completed, percent } }, n) => (
          <li key={person.user_id} title={`${person.name}: ${completed} of ${assigned} completed`} className="flex min-w-[68px] flex-1 flex-col items-center gap-3">
            <span aria-hidden className="relative flex h-[220px] w-full flex-col justify-end overflow-hidden rounded-md bg-hatch">
              {percent < roomForNumber && <span className="p-2.5 text-[13px] font-semibold">{percent}%</span>}
              <span style={{ height: `${percent}%` }} className={`flex flex-col justify-end rounded-md ${colors[n % colors.length]}`}>
                {percent >= roomForNumber && <span className="p-2.5 text-[13px] font-semibold">{percent}%</span>}
              </span>
            </span>
            <span className="flex max-w-full items-center gap-1.5 text-[13px]">
              <Avatar id={person.user_id} name={person.name} size={22} />
              <span aria-hidden className="truncate">
                {person.name.split(" ")[0]}
              </span>
              <span className="sr-only">{`${person.name}: ${completed} of ${assigned} completed, ${percent}%`}</span>
            </span>
          </li>
        ))}
      </ul>
      {total > people.length && <p className="text-[12px] text-muted-foreground">{`The ${people.length} people with the most work items, of ${total}.`}</p>}
    </>
  );
}
