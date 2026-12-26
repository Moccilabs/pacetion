import type { Burndown as BurndownData } from "../../api/client";
import { count } from "../../time";
import { fullDate, plainDate } from "../work-items/view";

/** The highest bar. Above it is room for the label of today. */
const barHeight = 160;

/** More days than this get fewer numbers below them. */
const manyDays = 16;

/** Which days have a date below them: all, or some at the same distance. Today always has one, instead of those next to it. */
export function labelledDays(days: number, today: number): Set<number> {
  const step = days <= manyDays ? 1 : days <= 2 * manyDays ? 2 : Math.ceil(days / 8);
  const labelled = new Set(Array.from({ length: Math.ceil(days / step) }, (_, n) => n * step).filter((n) => today < 0 || Math.abs(n - today) >= step));
  if (today >= 0) labelled.add(today);
  return labelled;
}

type BurndownProps = {
  burndown: BurndownData;
  /** Missing for a cycle that is completed. */
  today: string | undefined;
};

/** How much work remained at the end of each day, next to a line that gets to nothing on the last one. */
export function Burndown({ burndown: { unit, scope, days }, today }: BurndownProps) {
  const highest = Math.max(1, scope, ...days.map(({ remaining = 0 }) => remaining));
  const height = (amount: number) => (barHeight * amount) / highest;
  const amount = (n: number) => count(n, unit === "points" ? "point" : "item");
  const current = days.findIndex(({ day }) => day === today);
  const labelled = labelledDays(days.length, current);
  const inMonths = days.length > 2 * manyDays;

  // Days have a narrow space between them, unless there are too many for that.
  const gap = `min(6px, ${25 / days.length}%)`;
  /** How far from the left the middle of a day is. With 1 more half: the middle of the space after it. */
  const at = (n: number, halves = 1) => `calc((100% + ${gap}) * ${(n + halves / 2) / days.length} - ${gap} / 2)`;
  const line = days.length > 1 ? { left: at(0), right: `calc(100% - ${at(days.length - 1)})` } : { left: 0, right: 0 };

  return (
    <figure aria-labelledby="burndown" className="relative flex flex-col gap-3 pt-2">
      <figcaption className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[12px] leading-[normal] text-muted-foreground">
        <span className="flex flex-1 items-baseline gap-1.5">
          <span id="burndown" className="text-[14px] leading-[normal] font-semibold text-foreground">
            Burndown
          </span>
          in {unit}
        </span>
        <span className="flex items-center gap-1.5">
          <span aria-hidden className="size-2.5 rounded-[2px] bg-chart-1" />
          Remaining
        </span>
        <span className="flex items-center gap-1.5">
          <span aria-hidden className="w-3.5 border-t-2 border-dashed border-ring" />
          Ideal
        </span>
      </figcaption>
      <div aria-hidden className="flex flex-col gap-3">
        <div className="relative flex h-[170px] items-end border-b border-border" style={{ gap }}>
          {days.map(({ day, ideal, remaining }) => (
            <span
              key={day}
              title={`${fullDate(day)}: ${remaining === undefined ? "" : `${amount(remaining)} remaining, `}ideal ${round(ideal)}`}
              className="flex h-full min-w-0 flex-1 items-end"
            >
              {remaining !== undefined && <span className="w-full rounded-t-[4px] bg-chart-1" style={{ height: height(remaining) }} />}
            </span>
          ))}
          <span className="pointer-events-none absolute bottom-0 text-ring" style={{ ...line, height: height(scope) }}>
            <svg viewBox="0 0 100 100" preserveAspectRatio="none" className="size-full overflow-visible">
              <line x1={0} y1={0} x2={100} y2={100} stroke="currentColor" strokeWidth={1.5} strokeDasharray="12 12" vectorEffect="non-scaling-stroke" />
            </svg>
          </span>
          {current >= 0 && (
            <>
              <span className="absolute top-0 h-full w-px -translate-x-1/2 bg-foreground opacity-50" style={{ left: at(current, 2) }} />
              <span className="absolute -top-1 -translate-x-1/2 rounded-[4px] bg-primary px-1.5 py-0.5 text-[10px] leading-[normal] font-semibold text-primary-foreground" style={{ left: at(current, 2) }}>
                Today
              </span>
            </>
          )}
        </div>
        <div className="relative h-[13px] text-[11px] leading-[normal] text-muted-foreground">
          {days.map(
            ({ day }, n) =>
              labelled.has(n) && (
                <span key={day} className={`absolute -translate-x-1/2 whitespace-nowrap ${n === current ? "font-semibold text-foreground" : ""}`} style={{ left: at(n) }}>
                  {inMonths ? plainDate(day, days[0]!.day) : Number(day.slice(8))}
                </span>
              ),
          )}
        </div>
      </div>
      {/* Around the table, because a table is never narrower than its text. */}
      <div className="sr-only">
        <table>
          <caption>
            Remaining {unit} at the end of each day. {amount(scope)} in total.
          </caption>
          <thead>
            <tr>
              <th scope="col">Day</th>
              <th scope="col">Remaining</th>
              <th scope="col">Ideal</th>
            </tr>
          </thead>
          <tbody>
            {days.map(({ day, ideal, remaining }) => (
              <tr key={day}>
                <th scope="row">
                  {fullDate(day)}
                  {day === today && ", today"}
                </th>
                <td>{remaining ?? (today ? "Not yet known" : "Completed before")}</td>
                <td>{round(ideal)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </figure>
  );
}

const round = (amount: number) => amount.toLocaleString("en", { maximumFractionDigits: 1 });
