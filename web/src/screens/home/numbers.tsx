import { ArrowUpRight01Icon, Briefcase01Icon, Clock01Icon, File02Icon, InformationCircleIcon, UserGroupIcon } from "@hugeicons/core-free-icons";
import { Link } from "@tanstack/react-router";
import type { Home } from "../../api/client";
import type { Period } from "../../api/queries";
import { Icon, type IconSvgElement } from "../../components/icon";
import { Popover } from "../../components/popover";
import type { WorkSearch } from "../your-work/view";

type NumbersProps = { slug: string; within: Period; home: Home | undefined };

/** What the user created, has and follows. Each number leads to a list with as many work items. */
export function Numbers({ slug, within, home }: NumbersProps) {
  // The list knows all time as no limit.
  const during = { completed: true, ...(within !== "all_time" && { within }) } as const;
  return (
    <div className="grid gap-4 @min-[600px]:grid-cols-3">
      <Card
        slug={slug}
        name="Work items created"
        about="Work items that you created in this period."
        icon={File02Icon}
        iconClass="text-info"
        number={home?.created.count}
        list={{ tab: "created", ...during }}
        change={{ icon: ArrowUpRight01Icon, look: "success", number: home?.created.this_week, sign: "+", text: "this week", list: { tab: "created", within: "this_week", completed: true } }}
      />
      <Card
        slug={slug}
        name="Work items assigned"
        about="Work items that you got in this period and still have, also completed ones."
        icon={Briefcase01Icon}
        iconClass="text-destructive"
        number={home?.assigned.count}
        list={during}
        change={{ icon: Clock01Icon, look: "warning", number: home?.assigned.due_today, sign: "", text: "due today", list: { ...during, due: "today" } }}
      />
      <Card
        slug={slug}
        name="Work items subscribed"
        about="Work items that you started to follow in this period. New are those since the start of today."
        icon={UserGroupIcon}
        iconClass="text-violet"
        number={home?.subscribed.count}
        list={{ tab: "subscribed", ...during }}
        change={{ icon: ArrowUpRight01Icon, look: "success", number: home?.subscribed.today, sign: "+", text: "new", list: { tab: "subscribed", within: "today", completed: true } }}
      />
    </div>
  );
}

type CardProps = {
  slug: string;
  name: string;
  about: string;
  icon: IconSvgElement;
  iconClass: string;
  /** Undefined until it is known. */
  number: number | undefined;
  list: WorkSearch;
  change: { icon: IconSvgElement; look: keyof typeof looks; number: number | undefined; sign: string; text: string; list: WorkSearch };
};

const looks = { success: { box: "bg-success-muted", text: "text-success" }, warning: { box: "bg-warning-muted", text: "text-warning" } };

function Card({ slug, name, about, icon, iconClass, number, list, change }: CardProps) {
  const { box, text } = looks[change.look];
  // Nothing is new, or due: that needs no color.
  const quiet = change.number === 0;
  return (
    <section aria-label={name} className="relative flex flex-col gap-3 rounded-lg border border-border bg-background p-5 shadow-control transition-colors duration-150 hover:border-ring">
      <span aria-hidden className="absolute top-11 right-[26px] h-[50px] w-[94px] bg-dots opacity-70" />
      <div className="flex items-center gap-1.5">
        <h3 className="truncate text-[13px] font-normal text-muted-foreground">{name}</h3>
        <Popover
          label={`About ${name.toLowerCase()}`}
          width={220}
          triggerClassName="relative z-10 -m-1.5 flex shrink-0 rounded-full p-1.5 text-muted-foreground hover:text-foreground"
          trigger={<Icon icon={InformationCircleIcon} size={14} />}
        >
          {() => <p className="px-2 py-1.5 text-[13px] leading-normal">{about}</p>}
        </Popover>
        <span className={`-my-0.5 ml-auto flex size-8 shrink-0 items-center justify-center ${iconClass}`}>
          <Icon icon={icon} size={22} />
        </span>
      </div>
      <Link
        to="/$slug/your-work"
        params={{ slug }}
        search={list}
        aria-label={number === undefined ? name : `${name}: ${number}`}
        className="flex h-11 w-fit items-center rounded-sm text-[36px] leading-none font-semibold tracking-[-1px] after:absolute after:inset-0 after:rounded-lg"
      >
        {number ?? <Bar className="h-7 w-12" />}
      </Link>
      <Link to="/$slug/your-work" params={{ slug }} search={change.list} className="relative z-10 flex w-fit items-center gap-1.5 rounded-sm text-[12px] hover:underline">
        <span className={`flex size-4 items-center justify-center rounded-[4px] ${quiet ? "bg-muted text-muted-foreground" : `${box} ${text}`}`}>
          <Icon icon={change.icon} size={11} />
        </span>
        <span className={`font-semibold ${quiet ? "text-muted-foreground" : text}`}>{change.number === undefined ? "…" : `${quiet ? "" : change.sign}${change.number}`}</span>{" "}
        <span className="text-muted-foreground">{change.text}</span>
      </Link>
    </section>
  );
}

/** Stands for something that is on its way. */
export const Bar = ({ className }: { className: string }) => <span aria-hidden className={`block rounded-md bg-muted motion-safe:animate-pulse ${className}`} />;
