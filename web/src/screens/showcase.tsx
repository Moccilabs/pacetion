import {
  ArrowUpRight01Icon,
  Calendar03Icon,
  Comment01Icon,
  File02Icon,
  GitBranchIcon,
  InformationCircleIcon,
} from "@hugeicons/core-free-icons";
import { useCloud } from "../cloud";
import { Icon } from "../components/icon";

/** Decoration next to the sign-in and setup forms. The cards stay light in dark mode, as in the design. */
export function Showcase() {
  return (
    <aside className="sticky top-0 hidden h-dvh min-h-[640px] w-[640px] shrink-0 p-3 xl:block">
      <div className="bg-showcase flex h-full flex-col justify-between gap-7 overflow-hidden rounded-[14px] p-12">
        <div aria-hidden data-theme="light" className="relative h-[440px] w-full text-foreground">
          <StatCard />
          <WorkItemCard
            className="top-[120px] left-[250px] w-[280px] rotate-3"
            code="PAC-41"
            title="Onboarding empty state"
            assignee="J"
            assigneeStyle="bg-info-muted text-[9px]"
            labels={[["Design", "bg-violet"]]}
          />
          <WorkItemCard
            className="top-[220px] left-10 w-[300px] -rotate-2"
            code="PAC-39"
            title="Loading state guidelines for empty and error screens"
            assignee="JD"
            assigneeStyle="bg-muted text-[11px]"
            labels={[
              ["Design", "bg-violet"],
              ["Frontend", "bg-info"],
            ]}
          />
        </div>
        <p className="text-[20px] leading-[29px] font-medium text-on-brand">Plan, track and ship. {useCloud() ? "All in one place." : "On your own server."}</p>
      </div>
    </aside>
  );
}

const card = "absolute origin-top-left flex flex-col rounded-lg bg-background shadow-control outline outline-offset-[-0.5px] outline-border";

function StatCard() {
  return (
    <div className={`${card} top-2.5 left-5 w-[290px] gap-3 p-5`}>
      <div className="flex items-center gap-1.5 text-[13px] text-muted-foreground">
        Work items created
        <Icon icon={InformationCircleIcon} size={14} strokeWidth={1.3} />
        <span className="ml-auto flex size-8 items-center justify-center text-info">
          <Icon icon={File02Icon} size={22} />
        </span>
      </div>
      <p className="text-[36px] font-semibold tracking-[-1px]">15</p>
      <p className="flex items-center gap-1.5 text-[12px] text-muted-foreground">
        <span className="flex size-4 items-center justify-center rounded-[4px] bg-success-muted text-success">
          <Icon icon={ArrowUpRight01Icon} size={11} />
        </span>
        <span className="font-semibold text-success">+3</span>
        this week
      </p>
      <span className="bg-dots absolute top-10 left-[186px] h-[58px] w-[94px] opacity-70" />
    </div>
  );
}

function WorkItemCard(props: { className: string; code: string; title: string; assignee: string; assigneeStyle: string; labels: [name: string, dot: string][] }) {
  return (
    <div className={`${card} gap-2.5 p-3.5 ${props.className}`}>
      <div className="flex items-center gap-2">
        <span className="flex size-3.5 items-end justify-center gap-0.5">
          <span className="h-[5px] w-[3px] rounded-[1px] bg-foreground" />
          <span className="h-2 w-[3px] rounded-[1px] bg-foreground" />
          <span className="h-[11px] w-[3px] rounded-[1px] bg-foreground" />
        </span>
        <span className="flex-1 font-mono text-[12px] text-muted-foreground">{props.code}</span>
        <span className={`flex size-[22px] items-center justify-center rounded-full font-semibold text-muted-foreground ${props.assigneeStyle}`}>
          {props.assignee}
        </span>
      </div>
      <p className="text-[14px] leading-5 font-medium">{props.title}</p>
      <div className="flex gap-1.5">
        {props.labels.map(([name, dot]) => (
          <span key={name} className="flex items-center gap-1.5 rounded-full px-2 py-0.5 outline outline-offset-[-0.5px] outline-border text-[12px] text-muted-foreground">
            <span className={`size-1.5 rounded-full ${dot}`} />
            {name}
          </span>
        ))}
      </div>
      <div className="flex items-center gap-3 border-t border-border pt-2.5 text-[12px] text-muted-foreground">
        <span className="flex flex-1 items-center gap-[5px]">
          <Icon icon={Calendar03Icon} size={14} strokeWidth={1.3} />
          12 Nov
        </span>
        <span className="flex items-center gap-1">
          <Icon icon={GitBranchIcon} size={14} strokeWidth={1.3} />
          2/4
        </span>
        <span className="flex items-center gap-1">
          <Icon icon={Comment01Icon} size={14} strokeWidth={1.3} />3
        </span>
      </div>
    </div>
  );
}
