import type { ReactNode } from "react";
import { Brand } from "../components/brand";
import { Showcase } from "./showcase";

/** `oneLine` lets a title be wider than the form, where there is room for it. */
export function AuthLayout(props: { title: string; oneLine?: boolean; description: string; children: ReactNode }) {
  return (
    <div className="flex min-h-dvh">
      <title>{`${props.title} · Pacetion`}</title>
      <main className="flex min-w-0 flex-1 flex-col gap-10 px-4 py-8 sm:px-12 md:gap-0">
        <Brand />
        <div className="flex flex-1 justify-center md:items-center md:py-8">
          <div className="flex w-full flex-col gap-5 md:w-[380px]">
            <div className="flex flex-col gap-1.5">
              <h1 className={`text-[28px] font-semibold tracking-[-0.7px] ${props.oneLine ? "md:whitespace-nowrap" : ""}`}>{props.title}</h1>
              <p className="text-[14px] leading-[21px] text-muted-foreground">{props.description}</p>
            </div>
            {props.children}
          </div>
        </div>
      </main>
      <Showcase />
    </div>
  );
}
