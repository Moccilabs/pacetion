import { ArrowDown01Icon, CloudOffIcon, Copy01Icon, Home03Icon, RefreshIcon, Tick02Icon } from "@hugeicons/core-free-icons";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { ApiError } from "../api/client";
import { demoQuery } from "../api/queries";
import { Brand } from "../components/brand";
import { Button, buttonClass } from "../components/button";
import { DemoNotice } from "../components/demo-notice";
import { Icon } from "../components/icon";
import { useCloud } from "../cloud";
import { useDemo } from "../demo";

function ErrorLayout({ title, children }: { title: string; children: ReactNode }) {
  // Somebody without a demo can get here, too. Without an answer, the page is as on any other installation.
  const demo = useQuery({ ...demoQuery, enabled: useDemo() });
  const isOver = demo.error instanceof ApiError && demo.error.status === 401;
  return (
    <div className="flex min-h-dvh flex-col">
      {demo.data && !isOver && <DemoNotice />}
      <div className="relative flex flex-1 flex-col gap-10 overflow-hidden px-4 py-8 md:gap-0 md:px-12">
        <title>{`${title} · Pacetion`}</title>
        <div aria-hidden className="bg-error-grid absolute inset-0" />
        <div className="relative">
          <Brand compact />
        </div>
        <main className="relative flex flex-1 flex-col items-center gap-5 text-center md:justify-center">{children}</main>
      </div>
    </div>
  );
}

export function NotFoundScreen() {
  return (
    <ErrorLayout title="Page not found">
      <span className="flex items-center gap-1.5 rounded-full border border-border px-2 py-0.5 text-[12px] font-medium">
        <span className="size-1.5 rounded-full bg-warning" />
        Error 404
      </span>
      <p aria-hidden className="text-fade pr-[6px] text-[104px] leading-none font-bold tracking-[-6px] md:pr-[10px] md:text-[168px] md:tracking-[-10px]">
        404
      </p>
      <div className="flex flex-col items-center gap-2">
        <h1 className="text-[28px] font-semibold tracking-[-0.6px]">This page wandered off</h1>
        <p className="max-w-[460px] text-[15px] leading-[23px] text-muted-foreground">
          The link may be broken, or the page was moved. You may also not have access to it.
        </p>
      </div>
      <Link to="/" className={`mt-1.5 ${buttonClass({ size: "large" })}`}>
        <Icon icon={Home03Icon} />
        Back to dashboard
      </Link>
    </ErrorLayout>
  );
}

export function ServerErrorScreen({ error, retry }: { error: Error; retry: () => void }) {
  const api = error instanceof ApiError ? error : undefined;
  const offline = api?.status === 0;
  const cloud = useCloud();
  const label = offline ? "NO CONNECTION" : api ? `${api.status} · ${api.status === 500 ? "INTERNAL ERROR" : "SERVER ERROR"}` : "APP ERROR";
  return (
    <ErrorLayout title="Something went wrong">
      <span className="flex size-[72px] items-center justify-center rounded-[20px] border border-destructive-border bg-destructive-muted text-destructive">
        <Icon icon={CloudOffIcon} size={34} />
      </span>
      <div className="flex flex-col items-center gap-2">
        <p className="text-[12px] font-semibold tracking-[1px] text-destructive">{label}</p>
        <h1 className="text-[30px] font-semibold tracking-[-0.7px]">
          {offline ? "The server doesn't answer" : "Something went wrong on our end"}
        </h1>
        <p className="max-w-[480px] text-[15px] leading-[23px] text-muted-foreground">
          {offline
            ? `Check your connection${cloud ? "" : " and that Pacetion is running"}, then try again.`
            : `Try again in a minute. If it keeps happening, send the details below to ${cloud ? "our support" : "the admin of this installation"}.`}
        </p>
      </div>
      <Button size="large" icon={RefreshIcon} onClick={retry} className="mt-1.5">
        Try again
      </Button>
      {api?.requestId && <ErrorId id={api.requestId} />}
      <details open className="group w-full max-w-[520px] rounded-lg border border-border bg-card p-4 text-left">
        <summary className="flex cursor-pointer list-none items-center gap-2 text-[13px] font-semibold">
          <Icon icon={ArrowDown01Icon} size={14} strokeWidth={1.3} className="-rotate-90 text-muted-foreground group-open:rotate-0" />
          Technical details
        </summary>
        <div className="mt-2 flex flex-col gap-2 font-mono text-[12px] break-words text-muted-foreground">
          {api ? (
            <>
              <p>
                {api.request} → {api.status || "no answer"}
              </p>
              <p>
                {api.at.toISOString().slice(0, 19).replace("T", " ")} UTC · {api.code}
              </p>
            </>
          ) : (
            <p>{String(error)}</p>
          )}
        </div>
      </details>
    </ErrorLayout>
  );
}

function ErrorId({ id }: { id: string }) {
  const [copied, setCopied] = useState(false);
  // Browsers offer the clipboard only on https and localhost.
  const canCopy = Boolean(navigator.clipboard);
  return (
    <div className="flex max-w-full items-center gap-2 rounded-md bg-muted py-2 pr-2 pl-3.5 text-[12px]">
      <span className="shrink-0 text-muted-foreground">Error ID</span>
      <span className="min-w-0 truncate font-mono font-medium select-all">{id}</span>
      {canCopy && (
        <button
          type="button"
          aria-label={copied ? "Copied" : "Copy error ID"}
          onClick={() => navigator.clipboard.writeText(id).then(() => setCopied(true), () => setCopied(false))}
          className="flex size-[26px] shrink-0 items-center justify-center rounded-sm border border-border bg-background text-muted-foreground hover:bg-accent"
        >
          <Icon icon={copied ? Tick02Icon : Copy01Icon} size={13} strokeWidth={1.2} />
        </button>
      )}
    </div>
  );
}
