import { Tick02Icon, ViewIcon, ViewOffIcon } from "@hugeicons/core-free-icons";
import { type ComponentProps, type ReactNode, useId, useState } from "react";
import { Icon } from "./icon";
import { Select } from "./select";

type FieldProps = {
  label: string;
  /** Leaves the label to screen readers, for a field that explains itself. */
  hideLabel?: boolean;
  /** Replaces help. */
  error?: string | undefined;
  help?: ReactNode;
  helpTone?: "muted" | "success" | undefined;
};

/** Label, control and one line of help or error, connected for screen readers. */
function Field(props: FieldProps & { children: (control: { id: string; "aria-describedby": string; "aria-invalid": boolean }) => ReactNode }) {
  const { label, hideLabel, error, help, helpTone = "muted", children } = props;
  const id = useId();
  const tone = error ? "text-destructive" : helpTone === "success" ? "text-success" : "text-muted-foreground";
  return (
    <div className="flex w-full min-w-0 flex-col gap-2">
      <label htmlFor={id} className={hideLabel ? "sr-only" : "text-[13px] font-medium"}>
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

const inputClass = "h-full min-w-0 flex-1 text-ellipsis bg-transparent px-3 text-[14px] outline-none placeholder:text-muted-foreground";

export function TextField(props: InputProps) {
  const { label, hideLabel = false, error, help, helpTone, prefix, ...input } = props;
  return (
    <Field label={label} hideLabel={hideLabel} error={error} help={help} helpTone={helpTone}>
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

/** With `growing`, it starts as high as an input and grows with the text where the browser can do that. `tall` is for long texts. */
export function TextAreaField(props: FieldProps & { growing?: boolean; tall?: boolean; size?: "medium" | "large" } & Omit<ComponentProps<"textarea">, "id">) {
  const { label, hideLabel = false, error, help, helpTone, growing = false, tall = false, size, ...area } = props;
  return (
    <Field label={label} hideLabel={hideLabel} error={error} help={help} helpTone={helpTone}>
      {(control) => (
        <div className="control flex w-full overflow-hidden" data-invalid={control["aria-invalid"]}>
          <textarea
            {...area}
            {...control}
            {...(growing && { rows: 1 })}
            className={`min-w-0 flex-1 resize-none bg-transparent px-3 text-[14px] leading-[21px] outline-none placeholder:text-muted-foreground ${
              growing ? "field-sizing-content max-h-48 min-h-[34px] py-[6.5px]" : `${tall ? "h-[139px]" : size ? { medium: "h-[94px]", large: "h-[108px]" }[size] : "h-21"} py-2.5`
            }`}
          />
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

export function SelectField(props: FieldProps & Omit<ComponentProps<typeof Select>, "id">) {
  const { label, error, help, helpTone, children, ...select } = props;
  return (
    <Field label={label} error={error} help={help} helpTone={helpTone}>
      {(control) => (
        <Select {...select} {...control}>
          {children}
        </Select>
      )}
    </Field>
  );
}

/** `className` is for the label, which holds the box and its text. */
export function Checkbox({ label, hideLabel = false, className, ...input }: { label: ReactNode; hideLabel?: boolean } & Omit<ComponentProps<"input">, "type">) {
  return (
    <label className={`relative inline-flex min-w-0 cursor-pointer items-center gap-2 align-middle text-[13px] has-disabled:cursor-default ${className ?? ""}`}>
      <span className="relative flex size-4 shrink-0">
        <input
          type="checkbox"
          {...input}
          className="peer size-4 cursor-pointer appearance-none rounded-[4px] border border-input bg-background transition-colors duration-150 outline-none checked:border-primary checked:bg-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-default disabled:opacity-40"
        />
        <Icon
          icon={Tick02Icon}
          size={12}
          className="pointer-events-none absolute inset-0 m-auto text-primary-foreground opacity-0 peer-checked:opacity-100"
        />
      </span>
      <span className={hideLabel ? "sr-only" : "min-w-0"}>{label}</span>
    </label>
  );
}
