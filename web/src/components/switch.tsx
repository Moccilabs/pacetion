import type { ComponentProps } from "react";

/** Something that is on or off, with its label before or after it. */
export function Switch({ label, hideLabel = false, labelFirst = false, checked, ...input }: { label: string; hideLabel?: boolean; labelFirst?: boolean; checked: boolean } & Omit<ComponentProps<"input">, "type">) {
  return (
    <label className={`flex cursor-pointer items-center gap-2.5 text-[13px] ${labelFirst ? "flex-row-reverse justify-between" : ""}`}>
      <span className="relative flex h-5 w-9 shrink-0">
        <input
          type="checkbox"
          role="switch"
          aria-checked={checked}
          checked={checked}
          {...input}
          className="peer h-5 w-9 cursor-pointer appearance-none rounded-full bg-input transition-colors duration-150 outline-none checked:bg-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        />
        <span
          aria-hidden
          className="pointer-events-none absolute top-0.5 left-0.5 size-4 rounded-full bg-background shadow-control transition-[translate] duration-150 peer-checked:translate-x-4"
        />
      </span>
      {hideLabel ? <span className="sr-only">{label}</span> : label}
    </label>
  );
}
