import { readFileSync } from "node:fs";
import { type Page, test as base } from "@playwright/test";
import { cloud, listenWithTLS, password } from "./helpers";

export const app = "https://cloud.example";
/** It acts as Clerk: cmd/fake-clerk. The real form of Clerk is not in these tests. */
export const clerk = "https://clerk.cloud.example";
/** It acts as the payment provider: ee/billing/fake-payments. */
export const payments = "https://payments.cloud.example";

/** Only this browser finds the three servers by their names. */
export const test = base.extend<object, { clerkAddress: string; paymentsAddress: string }>({
  clerkAddress: [async ({}, use) => use(cloud("port", "clerk", "443")), { scope: "worker" }],
  paymentsAddress: [async ({}, use) => use(cloud("port", "payments", "443")), { scope: "worker" }],
  browser: [
    async ({ playwright, clerkAddress, paymentsAddress }, use) => {
      const file = (name: string) => readFileSync(`${process.env.E2E_CERTIFICATES}/${name}`);
      const proxy = await listenWithTLS({ key: file("cloud.key"), cert: file("cloud.pem") }, cloud("port", "app", "8080"));
      const hosts = { "cloud.example": `127.0.0.1:${proxy.port}`, "clerk.cloud.example": clerkAddress, "payments.cloud.example": paymentsAddress };
      const rules = Object.entries(hosts).map(([name, address]) => `MAP ${name} ${address}`);
      const browser = await playwright.chromium.launch({ args: [`--host-resolver-rules=${rules.join(",")}`] });
      await use(browser);
      await browser.close();
      proxy.close();
    },
    { scope: "worker" },
  ],
});

type Someone = { first: string; last: string; email: string };
const submit = (page: Page) => page.getByRole("button", { name: "Continue" }).click();

export async function signUp(page: Page, person: Someone) {
  await page.getByLabel("First name").fill(person.first);
  await page.getByLabel("Last name").fill(person.last);
  await page.getByLabel("Email address").fill(person.email);
  await page.getByLabel("Password").fill(password);
  await submit(page);
}

export async function signIn(page: Page, email: string) {
  await page.getByLabel("Email address").fill(email);
  await page.getByLabel("Password").fill(password);
  await submit(page);
}

export const sql = (query: string) => cloud("exec", "-T", "postgres", "psql", "-U", "pacetion_owner", "-d", "pacetion", "-At", "-c", query);

/** Calls the API from a page, because only the browser knows where the installation is. */
export const call = (page: Page, method: string, path: string, body?: unknown) =>
  page.evaluate(
    async ([method, path, body]) => {
      const answer = await fetch(path!, { method, headers: { "Content-Type": "application/json" }, body });
      return { status: answer.status, body: await answer.json().catch(() => null) };
    },
    [method, `/api/v1${path}`, body === undefined ? undefined : JSON.stringify(body)] as const,
  );
