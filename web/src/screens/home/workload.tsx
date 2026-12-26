import { CloudIcon } from "@hugeicons/core-free-icons";
import { Link } from "@tanstack/react-router";
import type { Home } from "../../api/client";
import { Avatar } from "../../components/avatar";
import { Icon } from "../../components/icon";
import { count } from "../../time";
import { shortDate } from "../work-items/view";
import { categories } from "../your-work/view";
import { Bar } from "./numbers";

type Part = Home["workload"]["parts"][number];

const colors: Record<Part["category"], string> = { open: "text-chart-2", in_progress: "text-chart-1", done: "text-chart-3" };

/** The work items of the user by what their status means. Each project has statuses of its own, so these would not add up. */
export function Workload({ slug, workload, today }: { slug: string; workload: Home["workload"] | undefined; today: string }) {
  const all = workload?.parts.reduce((sum, part) => sum + part.count, 0) ?? 0;
  return (
    <section aria-labelledby="workload" className="flex flex-col gap-3.5">
      <div className="flex items-center gap-1.5">
        <h2 id="workload" className="flex-1 text-[16px] font-semibold">
          Workload
        </h2>
        {workload && (
          <Link to="/$slug/your-work" params={{ slug }} className="flex items-center gap-1.5 rounded-sm text-[13px] text-muted-foreground hover:underline">
            <Icon icon={CloudIcon} size={14} />
            {count(workload.open, "open item")}
          </Link>
        )}
      </div>
      {workload ? (
        <ul className="flex flex-col overflow-hidden rounded-lg border border-border @min-[600px]:flex-row">
          {workload.parts.map((part) => (
            <li key={part.category} className="relative flex flex-1 items-center gap-2 border-border px-3 py-3.5 not-first:border-t hover:bg-accent @min-[600px]:not-first:border-t-0 @min-[600px]:not-first:border-l">
              <Ring part={part.count} of={all} className={colors[part.category]} />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <Link
                  to="/$slug/your-work"
                  params={{ slug }}
                  search={{ category: part.category }}
                  aria-label={`${categories[part.category]}: ${count(part.count, "work item")}`}
                  className="truncate text-[13px] leading-4 font-medium after:absolute after:inset-0 focus-visible:outline-offset-[-2px]"
                >
                  {categories[part.category]}
                </Link>
                <span className={`text-[12px] leading-[15px] ${part.next_due && part.next_due < today ? "text-destructive" : "text-muted-foreground"}`}>{noteOf(part, all, today)}</span>
              </div>
              {part.creators.length > 0 && (
                <span title={`From ${part.creators.map(({ name }) => name).join(" and ")}`} className="flex shrink-0">
                  <span className="sr-only">From {part.creators.map(({ name }) => name).join(" and ")}</span>
                  {part.creators.map((person) => (
                    <span key={person.user_id} className="rounded-full bg-background p-px not-first:-ml-1.5">
                      <Avatar id={person.user_id} name={person.name} size={22} />
                    </span>
                  ))}
                </span>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <Bar className="h-[62px]" />
      )}
    </section>
  );
}

function noteOf({ category, count: items, next_due: due }: Part, all: number, today: string): string {
  if (category === "done") return `Of ${all} in total`;
  if (items === 0) return "Nothing";
  return due ? `Due ${shortDate(due, today)}` : "No due date";
}

/** How much of all work this is. */
function Ring({ part, of, className }: { part: number; of: number; className: string }) {
  const length = 2 * Math.PI * 14.7;
  return (
    <span className="relative flex size-8 shrink-0 items-center justify-center">
      <svg viewBox="0 0 32 32" fill="none" strokeWidth={2.6} aria-hidden className={`absolute inset-0 -rotate-90 ${className}`}>
        <circle cx={16} cy={16} r={14.7} className="stroke-muted" />
        {part > 0 && <circle cx={16} cy={16} r={14.7} stroke="currentColor" strokeDasharray={`${(length * part) / of} ${length}`} />}
      </svg>
      <span aria-hidden className={`relative font-semibold ${part > 99 ? "text-[10px]" : "text-[13px]"}`}>
        {part > 999 ? "999+" : part}
      </span>
    </span>
  );
}
