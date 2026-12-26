import { Link } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import type { Home, User } from "../../api/client";
import { initials, Picture } from "../../components/avatar";
import { usePicture } from "../../components/pictures";
import { monthAndDay } from "../../time";
import { Bar } from "./numbers";

/** Who the user is here, and how far the cycles are that they work in. */
export function Profile({ slug, user, home }: { slug: string; user: User; home: Home | undefined }) {
  const picture = usePicture(user.id);
  const look = "ml-3 size-[92px] text-[30px]";
  return (
    <aside aria-label="Your profile" className="flex shrink-0 flex-col gap-5 border-t border-border px-2.5 py-5 xl:w-[324px] xl:border-t-0 xl:border-l">
      {picture ? (
        <Picture key={picture} url={picture} className={look} fallback={initials(user.name)} />
      ) : (
        <span aria-hidden className={`flex items-center justify-center rounded-full bg-muted font-semibold text-muted-foreground ${look}`}>
          {initials(user.name)}
        </span>
      )}
      <div className="flex flex-col gap-1 px-3">
        <h2 className="text-[22px] leading-[27px] font-semibold tracking-[-0.4px] break-words">{user.name}</h2>
        {user.title && <p className="text-[13px] text-muted-foreground">{user.title}</p>}
      </div>
      <div className="flex flex-col gap-2 px-3">
        <dl className="flex gap-2">
          <Tile name="Joined">{home ? joined(home.joined_at, user.timezone) : <Bar className="h-5 w-24 bg-border" />}</Tile>
          <Tile name="Timezone">
            <Clock timezone={user.timezone} />
          </Tile>
        </dl>
        {home?.cycles.map((cycle) => (
          <Cycle key={cycle.id} slug={slug} cycle={cycle} withProject={home.cycles.length > 1} />
        ))}
      </div>
    </aside>
  );
}

/** With the year, also for this one. */
const joined = (at: string, timezone: string) => {
  const day = monthAndDay(at, timezone);
  return day.includes(",") ? day : `${day}, ${new Date(at).getFullYear()}`;
};

function Tile({ name, children }: { name: string; children: React.ReactNode }) {
  return (
    <div className="flex min-w-0 flex-1 flex-col gap-1.5 rounded-md bg-muted px-3.5 py-3">
      <dt className="text-[12px] text-muted-foreground">{name}</dt>
      <dd className="text-[17px] leading-[21px] font-medium tracking-[-0.3px]">{children}</dd>
    </div>
  );
}

function timeIn(timezone: string, now: Date): string {
  const format = (timeZone?: string) => new Intl.DateTimeFormat("en-GB", { timeZone, hour: "2-digit", minute: "2-digit", timeZoneName: "short" }).format(now);
  try {
    return format(timezone || undefined);
  } catch {
    return format(); // the server knows more timezones than this browser
  }
}

/** What time it is for the user. */
function Clock({ timezone }: { timezone: string }) {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 10_000);
    return () => clearInterval(timer);
  }, []);
  return <time dateTime={now.toISOString()}>{timeIn(timezone, now)}</time>;
}

function Cycle({ slug, cycle: { name, project, completed }, withProject }: { slug: string; cycle: Home["cycles"][number]; withProject: boolean }) {
  const { percent } = completed;
  return (
    <Link
      to="/$slug/projects/$project/cycles"
      params={{ slug, project: project.identifier }}
      className="flex flex-col gap-2.5 rounded-md bg-muted px-3.5 py-3 text-[14px]"
    >
      <span className="flex gap-3">
        <span className="min-w-0 flex-1 truncate text-muted-foreground">
          {name} progress{withProject && ` · ${project.name}`}
        </span>
        <span className="font-medium">{percent}%</span>
      </span>
      <span aria-hidden className="flex h-2.5 items-center gap-1">
        {percent > 0 && <span style={{ width: `${percent}%` }} className="h-1.5 rounded-full bg-cycle" />}
        <span className="size-2.5 shrink-0 rounded-full border border-background bg-destructive" />
        {percent < 100 && <span className="h-2.5 min-w-0 flex-1 bg-ticks" />}
      </span>
    </Link>
  );
}
