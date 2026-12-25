import { ArrowDown01Icon, Tick02Icon, ViewIcon, ViewOffIcon } from "@hugeicons/core-free-icons";
import { type ComponentProps, type ReactNode, useId, useState } from "react";
import { Icon } from "./icon";

type FieldProps = {
  label: string;
  /** Replaces help. */
  error?: string | undefined;
  help?: ReactNode;
  helpTone?: "muted" | "success" | undefined;
};

/** Label, control and one line of help or error, connected for screen readers. */
function Field(props: FieldProps & { children: (control: { id: string; "aria-describedby": string; "aria-invalid": boolean }) => ReactNode }) {
  const { label, error, help, helpTone = "muted", children } = props;
  const id = useId();
  const tone = error ? "text-destructive" : helpTone === "success" ? "text-success" : "text-muted-foreground";
  return (
    <div className="flex w-full flex-col gap-2">
      <label htmlFor={id} className="text-[13px] font-medium">
        {label}
      </label>
      {children({ id, "aria-describedby": `${id}-help`, "aria-invalid": Boolean(error) })}
      {/* Always present, so that changes are announced. */}
      <p id={`${id}-help`} aria-live="polite" className={`text-[12px] break-words empty:hidden ${tone}`}>
        {error ?? help}
      </p>
    </div>
  );
}

type InputProps = FieldProps & { prefix?: string } & Omit<ComponentProps<"input">, "id" | "prefix">;

const inputClass = "h-full min-w-0 flex-1 bg-transparent px-3 text-[14px] outline-none placeholder:text-muted-foreground";

export function TextField(props: InputProps) {
  const { label, error, help, helpTone, prefix, ...input } = props;
  return (
    <Field label={label} error={error} help={help} helpTone={helpTone}>
      {(control) => (
        <div className="control flex h-9 w-full items-center overflow-hidden" data-invalid={control["aria-invalid"]}>
          {prefix && (
            <span className="flex h-full max-w-1/2 shrink-0 items-center border-r border-input bg-muted px-2.5 text-[13px] text-muted-foreground">
              <span className="truncate">{prefix}</span>
            </span>
          )}
          <input type="text" {...input} {...control} className={inputClass} />
        </div>
      )}
    </Field>
  );
}

/** A password input with a button that shows what was typed. */
export function PasswordField(props: Omit<InputProps, "prefix" | "type">) {
  const { label, error, help, helpTone, ...input } = props;
  const [visible, setVisible] = useState(false);
  return (
    <Field label={label} error={error} help={help} helpTone={helpTone}>
      {(control) => (
        <div className="control flex h-9 w-full items-center overflow-hidden pr-1" data-invalid={control["aria-invalid"]}>
          <input {...input} {...control} type={visible ? "text" : "password"} className={`${inputClass} ${visible ? "" : "tracking-[1px]"}`} />
          <button
            type="button"
            aria-label="Show password"
            aria-pressed={visible}
            onClick={() => setVisible(!visible)}
            className="flex size-7 items-center justify-center rounded-sm text-muted-foreground hover:bg-accent focus-visible:outline-offset-[-2px]"
          >
            <Icon icon={visible ? ViewIcon : ViewOffIcon} />
          </button>
        </div>
      )}
    </Field>
  );
}

export function SelectField(props: FieldProps & Omit<ComponentProps<"select">, "id">) {
  const { label, error, help, helpTone, children, ...select } = props;
  return (
    <Field label={label} error={error} help={help} helpTone={helpTone}>
      {(control) => (
        <div className="control relative flex h-9 w-full items-center" data-invalid={control["aria-invalid"]}>
          <select
            {...select}
            {...control}
            className={`h-full w-full appearance-none rounded-md bg-transparent pr-9 pl-3 text-[14px] outline-none ${select.value === "" ? "text-muted-foreground" : ""}`}
          >
            {children}
          </select>
          <Icon icon={ArrowDown01Icon} size={14} className="pointer-events-none absolute right-3 text-muted-foreground" />
        </div>
      )}
    </Field>
  );
}

export function Checkbox({ label, ...input }: { label: string } & Omit<ComponentProps<"input">, "type">) {
  return (
    <label className="inline-flex cursor-pointer items-center gap-2 text-[13px]">
      <span className="relative flex size-4">
        <input
          type="checkbox"
          {...input}
          className="peer size-4 cursor-pointer appearance-none rounded-[4px] border border-input bg-background transition-colors duration-150 outline-none checked:border-primary checked:bg-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        />
        <Icon
          icon={Tick02Icon}
          size={12}
          className="pointer-events-none absolute inset-0 m-auto text-primary-foreground opacity-0 peer-checked:opacity-100"
        />
      </span>
      {label}
    </label>
  );
}
