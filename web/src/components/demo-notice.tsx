import { InformationCircleIcon } from "@hugeicons/core-free-icons";
import { useQuery } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { useEffect, useEffectEvent, useState } from "react";
import { ApiError } from "../api/client";
import { demoQuery } from "../api/queries";
import { installGuide } from "../demo";
import { count } from "../time";
import { buttonClass } from "./button";
import { Icon } from "./icon";

const minute = 60_000;

/** Above every page of a demo: how long it stays, and what comes after it. */
export function DemoNotice() {
  const router = useRouter();
  const { data, error, refetch } = useQuery(demoQuery);
  const [now, setNow] = useState(Date.now);
  const end = data && Date.parse(data.expires_at);
  const tick = useEffectEvent(() => {
    setNow(Date.now());
    // The server decides when it is over: the clock here may be wrong.
    if (end !== undefined && end <= Date.now()) void refetch();
  });
  useEffect(() => {
    const timer = setInterval(() => tick(), minute / 2);
    return () => clearInterval(timer);
  }, []);
  // Nothing on the page works any more. The router then opens the page that explains it.
  const isOver = error instanceof ApiError && error.status === 401;
  useEffect(() => {
    if (isOver) void router.invalidate();
  }, [isOver, router]);

  const until = end === undefined ? undefined : timeLeft(end - now);
  return (
    <aside aria-label="Demo" className="flex h-11 shrink-0 items-center gap-3 border-b border-border bg-sidebar px-4 text-[13px] md:h-10">
      <Icon icon={InformationCircleIcon} className="hidden text-muted-foreground md:block" />
      <p className="mr-auto truncate max-md:hidden">This is your own demo workspace.{until && ` It is deleted in ${until}.`}</p>
      <p className="mr-auto truncate md:hidden">Demo workspace{until ? `, deleted in ${until}.` : "."}</p>
      <a href={installGuide} target="_blank" rel="noopener" aria-label="Install Pacetion" className={buttonClass({ variant: "outline", size: "tiny" })}>
        <span className="max-md:hidden">Install Pacetion</span>
        <span className="md:hidden">Install</span>
      </a>
    </aside>
  );
}

function timeLeft(left: number): string {
  const minutes = Math.floor(left / minute);
  if (minutes < 1) return "less than a minute";
  return minutes < 60 ? count(minutes, "minute") : count(Math.floor(minutes / 60), "hour");
}
