import { expect, test } from "@playwright/test";
import { compose, heading, runInOrder, serverLog } from "./helpers";

runInOrder();

/** What the app asked of other servers since it was created: e2e/outgoing.yaml. */
const outgoing = () => [...serverLog().matchAll(/^outgoing (?:name|address) (.+)$/gm)].map((match) => match[1]!);
/** The other containers of the installation. Their names also get here while they restart. */
const isOwn = (name: string) => ["postgres", "collab", "github", "slack"].includes(name);

// E17-REQ-01, INV-3. By its name this is the last file, so it covers what all the others did.
test("an installation of one's own asks nothing of any other server", async ({ page }) => {
  const asked: string[] = [];
  page.on("request", (request) => asked.push(request.url()));
  const answer = await page.goto("/sign-in");
  await expect(heading(page, "Welcome back")).toBeVisible();
  await expect(page.getByLabel("Email")).toBeVisible();
  expect(asked.filter((url) => !url.startsWith(process.env.PACETION_BASE_URL!) || /clerk/i.test(url))).toEqual([]);
  expect(answer!.headers()["content-security-policy"]).not.toMatch(/clerk|https?:/);
  await page.goto("/sign-up");
  await expect(heading(page, "This page wandered off")).toBeVisible();

  expect(outgoing().filter((name) => !isOwn(name))).toEqual([]);

  // The log does see such requests, by name and by address.
  for (const url of ["http://clerk.example.com", "http://192.0.2.1"]) {
    expect(() => compose("exec", "-T", "app", "wget", "-q", "-T", "2", "-O", "-", url)).toThrow();
  }
  await expect.poll(outgoing).toEqual(expect.arrayContaining(["clerk.example.com", "192.0.2.1:80"]));
});
