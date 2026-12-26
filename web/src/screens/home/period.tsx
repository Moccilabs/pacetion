import { Calendar03Icon } from "@hugeicons/core-free-icons";
import type { Period } from "../../api/queries";
import { Icon } from "../../components/icon";
import { Select } from "../../components/select";

export const periods: Record<Period, string> = { last_7_days: "Last 7 days", last_30_days: "Last 30 days", last_90_days: "Last 90 days", all_time: "All time" };

export const usualPeriod: Period = "last_7_days";

/** What the home page shows, as it stands in the URL. Everything that is missing is as usual. */
export type HomeSearch = { within?: Period; /** The identifier of the project whose team is compared. */ team?: string };

export function parseHomeSearch({ within, team }: Record<string, unknown>): HomeSearch {
  return {
    ...(typeof within === "string" && Object.hasOwn(periods, within) && within !== usualPeriod && { within: within as Period }),
    ...(typeof team === "string" && /^[\w-]{1,64}$/.test(team) && { team }),
  };
}

export function PeriodSelect({ value, onChange }: { value: Period; onChange: (period: Period) => void }) {
  return (
    <Select size="small" aria-label="Period" className="w-[142px] font-medium" icon={<Icon icon={Calendar03Icon} size={14} />} value={value} onChange={(event) => onChange(event.target.value as Period)}>
      {Object.entries(periods).map(([period, name]) => (
        <option key={period} value={period}>
          {name}
        </option>
      ))}
    </Select>
  );
}
