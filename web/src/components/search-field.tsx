import { Search01Icon } from "@hugeicons/core-free-icons";
import { useEffect, useState } from "react";
import { Icon } from "./icon";

/** What someone types into a search field. The search follows once the typing pauses, for so many milliseconds. */
export function useSearch(initial = "", pause = 300) {
  const [typed, setTyped] = useState(initial);
  const [search, setSearch] = useState(initial);
  useEffect(() => {
    const timer = setTimeout(() => setSearch(typed.trim()), pause);
    return () => clearTimeout(timer);
  }, [typed, pause]);
  return { typed, setTyped, search };
}

type SearchFieldProps = {
  label: string;
  /** Shown in the empty field instead of the label. */
  placeholder?: string;
  search: Pick<ReturnType<typeof useSearch>, "typed" | "setTyped">;
  maxLength: number;
  /** With the height. */
  className: string;
};

export function SearchField({ label, placeholder = label, search, maxLength, className }: SearchFieldProps) {
  return (
    <div className={`control flex min-w-0 items-center gap-2 px-3 ${className}`}>
      <Icon icon={Search01Icon} className="text-muted-foreground" />
      <input
        type="search"
        aria-label={label}
        placeholder={placeholder}
        maxLength={maxLength}
        value={search.typed}
        onChange={(event) => search.setTyped(event.target.value)}
        className="h-full min-w-0 flex-1 bg-transparent outline-none placeholder:text-muted-foreground"
      />
    </div>
  );
}
