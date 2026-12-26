import { type ReactNode, useId } from "react";

type OptionProps = {
  /** The same for all options of one question. */
  name: string;
  checked: boolean;
  onChoose: () => void;
  title: string;
  description?: string;
  /** More to decide, once it is chosen. */
  children?: ReactNode;
};

/** One of a few answers, as a card with a radio button. */
export function Option({ name, checked, onChoose, title, description, children }: OptionProps) {
  const id = useId();
  return (
    <div className={`rounded-md border ${checked ? "border-foreground" : "border-border"}`}>
      <label htmlFor={id} className="flex cursor-pointer items-center gap-3 px-3.5 py-[13px]">
        <input
          id={id}
          type="radio"
          name={name}
          checked={checked}
          onChange={onChoose}
          className="size-4 shrink-0 cursor-pointer appearance-none rounded-full border border-input bg-background outline-none checked:border-foreground checked:bg-foreground checked:shadow-[inset_0_0_0_3px_var(--background)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        />
        <span className="flex min-w-0 flex-col gap-0.5 text-[14px] leading-[normal] font-medium break-words">
          {title}
          {description && <span className="text-[13px] font-normal text-muted-foreground">{description}</span>}
        </span>
      </label>
      {checked && children && <div className="flex flex-col gap-4 px-3.5 pb-3.5">{children}</div>}
    </div>
  );
}
