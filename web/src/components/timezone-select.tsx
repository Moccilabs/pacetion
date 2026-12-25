import { timezoneOptions } from "../timezone";

/** The options of a select for a timezone. */
export function TimezoneOptions({ value }: { value: string }) {
  return timezoneOptions(value).map((option) => (
    <option key={option.value} value={option.value}>
      {option.label}
    </option>
  ));
}
