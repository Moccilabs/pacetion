import { fileSize } from "../file-size";
import { count } from "../time";
import type { Billing, Plan, Usage } from "./billing-queries";

type Kind = Usage["kind"];

/** Such as "$8" and "$48.00". The amount is in the smallest unit of the currency. */
export function money(amount: number, currency: string, { short = false } = {}): string {
  const format = (digits?: number) =>
    new Intl.NumberFormat("en", { style: "currency", currency, currencyDisplay: "narrowSymbol", ...(digits !== undefined && { minimumFractionDigits: digits, maximumFractionDigits: digits }) });
  const usual = format().resolvedOptions().maximumFractionDigits ?? 2;
  const value = amount / 10 ** usual;
  return format(short && Number.isInteger(value) ? 0 : usual).format(value);
}

/** What stands next to the name of the current plan. */
export const priceOf = (plan: Plan) => `${money(plan.price, plan.currency, { short: true })} / ${plan.price === 0 ? "month" : "member / month"}`;

/** What a limit allows, such as "10 members", "Unlimited projects" and "5 GB of files". */
function allows(kind: Kind, max: number | undefined): string {
  if (kind === "storage") return max === undefined ? "Unlimited files" : `${fileSize(max)} of files`;
  const noun = kind === "seats" ? "member" : "project";
  return max === undefined ? `Unlimited ${noun}s` : count(max, noun);
}

const kinds: Kind[] = ["seats", "projects", "storage"];
/** Names that are not here belong to something that this page does not know yet. */
const features: Record<string, string> = { integrations: "GitHub and Slack", audit_log: "Audit log" };

const maxOf = (plan: Plan, kind: Kind) => plan.limits.find((limit) => limit.kind === kind)?.max;

/** What a plan has. One that has all of the paid plan before it only says what is different. */
export function contentOf(plan: Plan, plans: Plan[]): string[] {
  const before = plans.filter((other) => other.price > 0 && other.price < plan.price).toSorted((a, b) => b.price - a.price)[0];
  const hasAll =
    before !== undefined && before.features.every((name) => plan.features.includes(name)) && kinds.every((kind) => (maxOf(plan, kind) ?? Infinity) >= (maxOf(before, kind) ?? Infinity));
  const limits = kinds.filter((kind) => !hasAll || maxOf(plan, kind) !== maxOf(before, kind)).map((kind) => allows(kind, maxOf(plan, kind)));
  const names = plan.features.filter((name) => !(hasAll && before.features.includes(name))).flatMap((name) => features[name] ?? []);
  return [...(hasAll ? [`Everything in ${before.name}`] : []), ...limits, ...names];
}

/** Such as "6 / 10", "1.2 / 5 GB", "300 MB / 5 GB" and "6 / Unlimited". */
export function usageText({ kind, used, max }: Usage): string {
  const text = (n: number) => (kind === "storage" ? fileSize(n) : n.toLocaleString("en"));
  if (max === undefined) return `${text(used)} / Unlimited`;
  const [size, unit] = text(used).split(" ");
  return `${used === 0 || (unit && text(max).endsWith(` ${unit}`)) ? size : text(used)} / ${text(max)}`;
}

export const isOver = ({ used, max }: Usage) => max !== undefined && used > max;

/** What the current plan says about itself. `day` formats a moment as a day. */
export function aboutState(billing: Billing, day: (at: string) => string): string {
  const { plan, state, plans, usage } = billing;
  const free = plans.find(({ price }) => price === 0)?.name ?? "free";
  const after = `After that this workspace is on the ${free} plan: nothing is deleted, but over its limits you can't add members, projects or files.`;
  switch (state) {
    case "trialing":
      return `Your ${plan.name} trial ends on ${day(billing.trial_ends_at!)}. ${billing.ends_at ? after : "After that you pay for each member."}`;
    case "active":
      return billing.renews_at ? `Renews on ${day(billing.renews_at)}.` : "Your subscription is active.";
    case "cancelled":
      return `Active until ${day(billing.ends_at!)}. ${after}`;
    case "past_due":
      return billing.ends_at ? `Active until ${day(billing.ends_at)} while the payment is open.` : "You have this plan until the open payment is paid.";
    default:
      if (usage.some(isOver)) return "This workspace has more than its plan allows. Nothing is deleted and everything can be changed, but where it is over a limit, nothing can be added.";
      return "Upgrade when your team needs more members, storage or projects.";
  }
}

/** Whole days until a moment, and at least one while it is still to come. */
export const daysUntil = (at: string, now = Date.now()) => Math.max(0, Math.ceil((Date.parse(at) - now) / 86_400_000));
