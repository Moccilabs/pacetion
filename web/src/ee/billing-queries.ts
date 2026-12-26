import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";
import { paidApi } from "./queries";
import type { components } from "./schema";

export type Billing = components["schemas"]["BillingBody"];
export type Plan = components["schemas"]["BillingPlanBody"];
export type Usage = components["schemas"]["BillingUsageBody"];
export type Invoice = components["schemas"]["InvoiceBody"];

/** Everything about the plan of a workspace. */
export const billingKey = (slug: string) => ["workspaces", "billing", slug];

export const billingQuery = (slug: string) =>
  queryOptions({
    queryKey: [...billingKey(slug), "plan"],
    queryFn: async ({ signal }) => (await paidApi.GET("/api/v1/workspaces/{slug}/billing", { params: { path: { slug } }, signal })).data!,
  });

export const invoicesQuery = (slug: string) =>
  infiniteQueryOptions({
    queryKey: [...billingKey(slug), "invoices"],
    queryFn: async ({ pageParam, signal }) =>
      (await paidApi.GET("/api/v1/workspaces/{slug}/billing/invoices", { params: { path: { slug }, query: { ...(pageParam && { cursor: pageParam }) } }, signal })).data!,
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
  });

const invoices = (slug: string) => `/api/v1/workspaces/${encodeURIComponent(slug)}/billing/invoices`;
export const invoiceUrl = (slug: string, id: string) => `${invoices(slug)}/${encodeURIComponent(id)}/file`;
export const allInvoicesUrl = (slug: string) => `${invoices(slug)}/all`;
