import { Tick02Icon } from "@hugeicons/core-free-icons";
import { Fragment } from "react";
import { Icon } from "./icon";

type StepperProps = { label: string; steps: string[]; current: number; compact?: boolean; className?: string };

/** Shows where someone is in a fixed order of steps. current counts from 1. `compact` fits next to a page title. */
export function Stepper({ label, steps, current, compact = false, className }: StepperProps) {
  return (
    <ol aria-label={label} className={`items-center ${compact ? "gap-2" : "gap-1.5 sm:gap-2.5"} ${className ?? "flex"}`}>
      {steps.map((step, index) => {
        const number = index + 1;
        const done = number < current;
        const reached = number <= current;
        return (
          <Fragment key={step}>
            {index > 0 && <li aria-hidden className={`h-0.5 w-3 rounded-[1px] ${compact ? "sm:w-5 lg:w-7" : "sm:w-12"} ${reached ? "bg-primary" : "bg-border"}`} />}
            <li aria-current={number === current ? "step" : undefined} className={`flex items-center text-[13px] whitespace-nowrap ${compact ? "gap-1.5" : "gap-2"}`}>
              <span
                className={`flex items-center justify-center rounded-full font-semibold ${compact ? "size-[22px] text-[11px]" : "size-6 text-[12px]"} ${
                  reached ? "bg-primary text-primary-foreground" : "border border-border bg-background text-muted-foreground"
                }`}
              >
                {done ? <Icon icon={Tick02Icon} size={13} /> : number}
              </span>
              <span className={number === current ? "font-semibold" : `font-medium ${done ? "" : "text-muted-foreground"}`}>
                {step}
                {done && <span className="sr-only"> (done)</span>}
              </span>
            </li>
          </Fragment>
        );
      })}
    </ol>
  );
}
