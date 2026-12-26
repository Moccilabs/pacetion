import { Download01Icon, InformationCircleIcon, SparklesIcon, Tick02Icon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { type ReactNode, useEffect, useEffectEvent } from "react";
import type { User, Workspace } from "../api/client";
import { Badge } from "../components/badge";
import { Button, buttonClass, Spinner } from "../components/button";
import { Alert } from "../components/feedback";
import { Icon } from "../components/icon";
import { Cell, Row, Table } from "../components/table";
import { useAccessCheck } from "../screens/members/table-parts";
import { SettingsPage } from "../screens/settings/settings-page";
import { codeOf } from "../screens/settings/use-workspace-settings";
import { dayOf, fullDate } from "../screens/work-items/view";
import { count } from "../time";
import { allInvoicesUrl, type Billing, billingKey, billingQuery, type Invoice, invoicesQuery, invoiceUrl, type Plan, type Usage } from "./billing-queries";
import { aboutState, contentOf, daysUntil, isOver, money, priceOf, usageText } from "./billing-text";
import { leave } from "./leave";
import { paidApi } from "./queries";

type PageProps = { user: User; workspace: Workspace };

export function BillingScreen({ user, workspace }: PageProps) {
  const { slug } = workspace;
  const comesBack = useComeBack(slug);
  const { data: billing, error } = useQuery({ ...billingQuery(slug), enabled: !comesBack });
  useAccessCheck(error);
  const payments = usePaymentPages(slug);
  const day = (at: string) => fullDate(dayOf(at, user.timezone));
  return (
    <SettingsPage user={user} workspace={workspace} title="Billing" description="Manage your plan, payment method and invoices." wide>
      <div className="@container flex flex-col gap-7 xl:pt-1">
        {error && !billing && <Alert title="Couldn't load the plan">{error.message}</Alert>}
        {!error && !billing && (
          <output aria-label="Loading" className="flex justify-center py-14 text-muted-foreground">
            <Spinner size={20} />
          </output>
        )}
        {payments.error && <Alert title="Couldn't open the payment page">{payments.error.message}</Alert>}
        {billing && (
          <>
            <Waiting billing={billing} payments={payments} />
            {billing.state === "past_due" && <PaymentFailed billing={billing} payments={payments} day={day} />}
            <CurrentPlan billing={billing} payments={payments} day={day} />
            <Plans billing={billing} payments={payments} day={day} />
            <div className="flex flex-col gap-4 @4xl:flex-row @4xl:items-start">
              {billing.can_pay && <Payment billing={billing} payments={payments} day={day} workspace={workspace} />}
              {billing.can_pay && <Invoices slug={slug} day={day} />}
            </div>
            <p className="flex items-center gap-2.5 rounded-md bg-muted px-4 py-3.5 text-[13px] text-muted-foreground">
              <Icon icon={InformationCircleIcon} className="shrink-0" />
              Prices exclude tax. Seats are prorated when you add or remove members mid-cycle.
            </p>
          </>
        )}
      </div>
    </SettingsPage>
  );
}

type Payments = ReturnType<typeof usePaymentPages>;
type PartProps = { billing: Billing; payments: Payments };
type WithDay = PartProps & {
  /** Formats a moment as a day. */
  day: (at: string) => string;
};

/** Opens the pages of the payment provider: for another plan by its ID, or for the payment itself. */
function usePaymentPages(slug: string) {
  const queryClient = useQueryClient();
  const params = { path: { slug } };
  const open = useMutation({
    mutationFn: async (plan: string | null) =>
      (plan === null ? await paidApi.POST("/api/v1/workspaces/{slug}/billing/portal", { params }) : await paidApi.POST("/api/v1/workspaces/{slug}/billing/checkout", { params, body: { plan } })).data!,
    onSuccess: ({ url }) => leave(url),
    onError: (error) => {
      if (codeOf(error) === "plan_current") void queryClient.invalidateQueries({ queryKey: billingKey(slug) });
    },
  });
  // Somebody who goes back finds this page as they left it, with a button that waits.
  const wake = useEffectEvent((event: PageTransitionEvent) => {
    if (!event.persisted) return;
    open.reset();
    void queryClient.invalidateQueries({ queryKey: billingKey(slug) });
  });
  useEffect(() => {
    const listener = (event: PageTransitionEvent) => wake(event);
    window.addEventListener("pageshow", listener);
    return () => window.removeEventListener("pageshow", listener);
  }, []);
  const busy = open.isPending || open.isSuccess;
  return {
    error: open.error,
    busy,
    /** Whether the page for this plan is on its way, or the one for the payment itself. */
    isOpening: (plan: string | null) => busy && open.variables === plan,
    open: open.mutate,
  };
}

/**
 * The provider sends people back with a word in the address. Whoever did not pay is not waited for:
 * the page loads after the server knows that. Returns whether that is still to come.
 */
function useComeBack(slug: string): boolean {
  const { checkout } = useSearch({ strict: false }) as { checkout?: string };
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const goOn = useEffectEvent(async () => {
    if (checkout === "back") {
      // Without an answer, the page goes on to say that it waits, which is still true for the server.
      await paidApi.DELETE("/api/v1/workspaces/{slug}/billing/checkout", { params: { path: { slug } } }).catch(() => undefined);
      await queryClient.invalidateQueries({ queryKey: billingKey(slug) });
    }
    await navigate({ to: "/$slug/settings/$page", params: { slug, page: "billing" }, replace: true });
  });
  useEffect(() => {
    if (checkout) void goOn();
  }, [checkout]);
  return checkout === "back";
}

function Waiting({ billing, payments }: PartProps) {
  const plan = billing.plans.find(({ id }) => id === billing.waiting?.plan);
  if (!plan) return null;
  return (
    <section aria-label="Waiting for payment" className="flex flex-wrap items-center gap-x-2.5 gap-y-2 rounded-lg border border-border bg-muted px-[18px] py-2.5 text-[13px]">
      <h2 className="font-semibold">Waiting for payment</h2>
      <p className="min-w-0 flex-1 basis-60 text-muted-foreground">The payment provider hasn't confirmed {plan.name} yet. This page changes by itself.</p>
      <Button variant="outline" size="small" disabled={payments.busy} onClick={() => payments.open(plan.id)}>
        Open payment again
      </Button>
    </section>
  );
}

function PaymentFailed({ billing, payments, day }: WithDay) {
  const free = billing.plans.find(({ price }) => price === 0);
  return (
    <section aria-label="The last payment failed" className="flex flex-col items-start gap-2 rounded-lg border border-border bg-warning-muted p-3.5 text-[12px]">
      <h2 className="text-[13px] font-semibold text-warning">The last payment failed</h2>
      <p>
        {billing.ends_at
          ? `Update the payment by ${day(billing.ends_at)}. After that this workspace is on the ${free?.name} plan: nothing is deleted, but over its limits you can't add members, projects or files.`
          : `This workspace is on the ${free?.name} plan because the payment is still open. Paying it brings your plan back. Nothing is deleted, but over the limits you can't add members, projects or files.`}
      </p>
      <Button variant="outline" size="small" disabled={payments.busy} onClick={() => payments.open(null)}>
        Update payment
      </Button>
    </section>
  );
}

function CurrentPlan({ billing, payments, day }: WithDay) {
  const { plan, plans } = billing;
  const next = plan.price === 0 ? (plans.find(({ popular, price }) => popular && price > 0) ?? plans.find(({ price }) => price > 0)) : undefined;
  return (
    <section aria-label="Current plan" className="bg-current-plan flex flex-col gap-6 rounded-lg border border-border p-4 @2xl:flex-row @2xl:items-center @2xl:gap-8 @2xl:p-6">
      <div className="flex min-w-0 flex-1 flex-col items-start gap-2.5">
        <div className="flex flex-wrap items-center gap-2.5">
          <h2 className="text-[13px] text-muted-foreground">Current plan</h2>
          {billing.state === "trialing" && (
            <Badge tone="warning" dot>
              {plan.name} trial · {count(daysUntil(billing.trial_ends_at!), "day")} left
            </Badge>
          )}
        </div>
        <p className="flex flex-wrap items-end gap-x-2 gap-y-1">
          <span className="text-[30px] leading-[30px] font-semibold tracking-[-1px] break-words">{plan.name}</span>
          <span className="text-[14px] text-muted-foreground">{priceOf(plan)}</span>
        </p>
        <p className="text-[14px] leading-[21px] text-muted-foreground">{aboutState(billing, day)}</p>
        {next && billing.can_pay && (
          <Button icon={SparklesIcon} className="mt-1.5" disabled={payments.busy} onClick={() => payments.open(next.id)}>
            Upgrade to {next.name}
          </Button>
        )}
      </div>
      <div className="flex flex-col gap-3.5 @2xl:w-[292px] @2xl:shrink-0 @2xl:border-l @2xl:border-border @2xl:pl-7 @4xl:w-[320px]">
        {(["seats", "storage", "projects"] as const).map((kind) => {
          const usage = billing.usage.find((one) => one.kind === kind);
          return usage && <UsageBar key={kind} usage={usage} />;
        })}
      </div>
    </section>
  );
}

const usageLooks: Record<Usage["kind"], { name: string; bar: string }> = {
  seats: { name: "Seats", bar: "bg-info" },
  storage: { name: "Storage", bar: "bg-success" },
  projects: { name: "Projects", bar: "bg-warning" },
};

function UsageBar({ usage }: { usage: Usage }) {
  const { name, bar } = usageLooks[usage.kind];
  const { used, max } = usage;
  const text = usageText(usage);
  return (
    <div className="flex flex-col gap-1.5 text-[13px]">
      <p className="flex justify-between gap-3">
        {name} <span className={isOver(usage) ? "font-medium text-destructive" : "text-muted-foreground"}>{text}</span>
      </p>
      {max !== undefined && (
        <>
          <progress max={Math.max(max, 1)} value={max === 0 ? 1 : Math.min(used, max)} aria-label={name} aria-valuetext={text} className="sr-only" />
          <span aria-hidden className="h-1.5 overflow-hidden rounded-full bg-muted">
            <span className={`block h-full rounded-full ${bar}`} style={{ width: `${max === 0 ? 100 : Math.min(100, (used / max) * 100)}%` }} />
          </span>
        </>
      )}
    </div>
  );
}

function Plans({ billing, payments, day }: WithDay) {
  return (
    <section aria-labelledby="plans" className="flex flex-col gap-7">
      <div className="flex flex-col gap-[3px]">
        <h2 id="plans" className="text-[18px] font-semibold">
          Plans
        </h2>
        <p className="text-[13px] text-muted-foreground">Simple per-seat pricing. Cancel anytime.</p>
        {!billing.can_pay && <p className="text-[13px] text-muted-foreground">Nobody can change to another plan here at the moment.</p>}
      </div>
      <ul className="grid gap-4 @3xl:grid-cols-[repeat(auto-fit,minmax(230px,1fr))]">
        {billing.plans.map((plan) => (
          <PlanCard key={plan.id} plan={plan} billing={billing} payments={payments} day={day} />
        ))}
      </ul>
    </section>
  );
}

function PlanCard({ plan, billing, payments, day }: WithDay & { plan: Plan }) {
  const { popular } = plan;
  return (
    <li
      aria-label={plan.name}
      className={`flex min-w-0 flex-col gap-[18px] rounded-lg bg-background p-4 outline -outline-offset-1 @3xl:p-6 ${popular ? "shadow-card outline-2 outline-foreground" : "outline-border"}`}
    >
      <div className="flex items-center justify-between gap-2">
        <h3 className="min-w-0 text-[16px] font-semibold break-words">{plan.name}</h3>
        {popular && <span className="shrink-0 rounded-full bg-primary px-2 py-0.5 text-[12px] font-medium text-primary-foreground">Most popular</span>}
      </div>
      <div className="flex flex-col gap-0.5">
        <p className="text-[24px] leading-[24px] font-bold tracking-[-1px] @3xl:text-[36px] @3xl:leading-[36px] @3xl:tracking-[-1.5px]">{money(plan.price, plan.currency, { short: true })}</p>
        <p className="text-[12px] text-muted-foreground">per user / month{plan.price > 0 && plan.billed === "yearly" && ", billed yearly"}</p>
      </div>
      {plan.description && <p className="text-[13px] leading-[19px] text-muted-foreground">{plan.description}</p>}
      <PlanAction plan={plan} billing={billing} payments={payments} day={day} />
      <ul className="flex flex-col gap-2.5 border-t border-border pt-4">
        {contentOf(plan, billing.plans).map((line) => (
          <li key={line} className="flex items-center gap-2.5 text-[13px]">
            <span className={`flex size-[18px] shrink-0 items-center justify-center rounded-full ${popular ? "bg-primary text-primary-foreground" : "bg-muted"}`}>
              <Icon icon={Tick02Icon} size={12} />
            </span>
            {line}
          </li>
        ))}
      </ul>
    </li>
  );
}

function PlanAction({ plan, billing, payments, day }: WithDay & { plan: Plan }) {
  const { plan: current, state } = billing;
  const isCancelled = billing.ends_at !== undefined && state !== "past_due";
  const open = (label: string, variant: "default" | "outline" = plan.popular ? "default" : "outline") => (
    <Button variant={variant} loading={payments.isOpening(plan.id)} disabled={payments.busy} onClick={() => payments.open(plan.id)} className="w-full">
      {label}
    </Button>
  );
  if (plan.id === current.id) return isCancelled && billing.can_pay ? open(`Keep ${plan.name}`) : <Said strong={plan.popular}>Current plan</Said>;
  if (plan.price === 0 && isCancelled) return <Said>From {day(billing.ends_at!)}</Said>;
  if (!billing.can_pay) return null;
  return open(`${plan.price > current.price ? "Upgrade" : "Change"} to ${plan.name}`);
}

/** Stands where other plans have their button, and is none. */
function Said({ strong = false, children }: { strong?: boolean; children: ReactNode }) {
  return (
    <p className={`flex h-9 items-center justify-center rounded-md text-[14px] font-medium ${strong ? "bg-primary text-primary-foreground" : "border border-border text-muted-foreground"}`}>{children}</p>
  );
}

const card = "flex min-w-0 flex-col gap-4 rounded-lg border border-border bg-background p-5";

function Payment({ billing, payments, day, workspace }: WithDay & { workspace: Workspace }) {
  const { payment, state } = billing;
  const known = payment?.card;
  const manage = () => payments.open(null);
  if (!known) {
    return (
      <section aria-label="Payment" className="flex flex-col items-start gap-2.5 rounded-lg border border-border bg-background p-5 @4xl:w-[360px] @4xl:shrink-0">
        <h2 className="text-[15px] font-semibold">Payment</h2>
        <p className="text-[13px] leading-5 text-muted-foreground">Cards and addresses are kept by the payment provider, not by Pacetion.</p>
        <Button variant="outline" size="small" disabled={payments.busy} onClick={manage}>
          Manage payment
        </Button>
      </section>
    );
  }
  const next = billing.renews_at ? `${state === "trialing" ? "After trial · " : ""}${day(billing.renews_at)}` : state === "past_due" ? "Payment is open" : "None";
  return (
    <section aria-label="Payment method" className={`${card} @4xl:w-[360px] @4xl:shrink-0`}>
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-[15px] font-semibold">Payment method</h2>
        <Button variant="ghost" size="tiny" aria-label="Edit the payment method" disabled={payments.busy} onClick={manage}>
          Edit
        </Button>
      </div>
      <div className="bg-payment-card flex h-[150px] flex-col justify-between rounded-[14px] p-[18px] text-on-brand">
        <div className="flex items-center justify-between gap-3">
          <span aria-hidden className="bg-chip h-6 w-8 rounded-[5px]" />
          <span className="truncate text-[18px] font-extrabold tracking-[1px] uppercase italic">{known.brand}</span>
        </div>
        <p className="font-mono text-[17px] tracking-[1px] whitespace-pre">
          <span aria-hidden>•••• •••• •••• </span>
          <span className="sr-only">Ends with </span>
          {known.last4}
        </p>
        <p className="flex justify-between gap-3 text-[12px] text-payment-card-muted">
          <span className="truncate">{workspace.name}</span>
          {known.expires && (
            <span>
              <span className="sr-only">Expires </span>
              {known.expires.replace("/", " / ")}
            </span>
          )}
        </p>
      </div>
      <dl className="flex flex-col gap-4 text-[13px]">
        {payment.billing_email && <Fact name="Billing email">{payment.billing_email}</Fact>}
        <Fact name="Next charge">{next}</Fact>
      </dl>
    </section>
  );
}

function Fact({ name, children }: { name: string; children: string }) {
  return (
    <div className="flex justify-between gap-3">
      <dt className="shrink-0 text-muted-foreground">{name}</dt>
      <dd className="min-w-0 font-medium break-words">{children}</dd>
    </div>
  );
}

const statuses: Record<string, { name: string; tone: "success" | "neutral" | "warning" }> = {
  paid: { name: "Paid", tone: "success" },
  open: { name: "Open", tone: "warning" },
  refunded: { name: "Refunded", tone: "neutral" },
  void: { name: "Void", tone: "neutral" },
};

const columns = [
  { name: "Invoice", width: 144 },
  { name: "Date", width: 132 },
  { name: "Description" },
  { name: "Amount", width: 102 },
  { name: "Status", width: 102 },
  { name: "Download", heading: <span className="sr-only">Download</span>, width: 48 },
];

/** Only when there are any. */
function Invoices({ slug, day }: { slug: string; day: WithDay["day"] }) {
  const query = useInfiniteQuery(invoicesQuery(slug));
  const list = query.data?.pages.flatMap((page) => page.items) ?? [];
  if (list.length === 0 && !query.error) return null;
  return (
    <section aria-label="Invoices" className={`${card} flex-1 gap-3.5`}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h2 className="text-[15px] font-semibold">Invoices</h2>
          <p className="text-[12px] text-muted-foreground">From the payment provider</p>
        </div>
        {list.length > 0 && (
          <a href={allInvoicesUrl(slug)} download className={buttonClass({ variant: "outline", size: "small" })}>
            <Icon icon={Download01Icon} size={14} />
            Download all
          </a>
        )}
      </div>
      {query.error && <Alert title="Couldn't load the invoices">{query.error.message}</Alert>}
      {list.length > 0 && (
        <Table label="Invoices" columns={columns} minWidth={640} compact>
          {list.map((invoice) => (
            <InvoiceRow key={invoice.id} slug={slug} invoice={invoice} day={day} />
          ))}
        </Table>
      )}
      {query.hasNextPage && (
        <Button variant="outline" size="small" className="self-start" loading={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
          Load older invoices
        </Button>
      )}
    </section>
  );
}

function InvoiceRow({ slug, invoice, day }: { slug: string; invoice: Invoice; day: WithDay["day"] }) {
  const status = statuses[invoice.status] ?? { name: invoice.status, tone: "neutral" as const };
  return (
    <Row className="h-[46px]">
      <Cell className="truncate pr-3 font-mono text-[12px]" title={invoice.number}>
        {invoice.number}
      </Cell>
      <Cell>{day(invoice.created_at)}</Cell>
      <Cell className="truncate pr-3 text-muted-foreground" title={invoice.description}>
        {invoice.description}
      </Cell>
      <Cell className="font-medium">{money(invoice.amount, invoice.currency)}</Cell>
      <Cell>
        <Badge tone={status.tone} dot>
          {status.name}
        </Badge>
      </Cell>
      <Cell>
        <a
          href={invoiceUrl(slug, invoice.id)}
          download
          aria-label={`Download ${invoice.number}`}
          title="Download"
          className="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
        >
          <Icon icon={Download01Icon} size={14} />
        </a>
      </Cell>
    </Row>
  );
}
