import { Tick02Icon } from "@hugeicons/core-free-icons";
import { Fragment } from "react";
import { Icon } from "./icon";

/** Shows where someone is in a fixed order of steps. current counts from 1. */
export function Stepper({ label, steps, current }: { label: string; steps: string[]; current: number }) {
  return (
    <ol aria-label={label} className="flex items-center gap-1.5 sm:gap-2.5">
      {steps.map((step, index) => {
        const number = index + 1;
        const done = number < current;
        const reached = number <= current;
        return (
          <Fragment key={step}>
            {index > 0 && <li aria-hidden className={`h-0.5 w-3 rounded-[1px] sm:w-12 ${reached ? "bg-primary" : "bg-border"}`} />}
            <li aria-current={number === current ? "step" : undefined} className="flex items-center gap-2 text-[13px] whitespace-nowrap">
              <span
                className={`flex size-6 items-center justify-center rounded-full text-[12px] font-semibold ${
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
