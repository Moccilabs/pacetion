import { createHash } from "node:crypto";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { type APIRequestContext, expect, type Page, test } from "@playwright/test";
import { drawPicture, dropFiles, heading, isShown, password, runInOrder, secondBrowser, signIn } from "./helpers";

// e2e/storage.sh runs this for files on the disk and in S3. After a restore it runs the last test
// again, on another server.
runInOrder();

const rafi = "rafi@company.com";
const maya = "maya@company.com";
const api = "/api/v1/workspaces/first";
const address = "/first/work-items/FIL-1";
/** The file for what was attached, for the test after the restore: the checksums of the contents by their address. */
const attached = process.env.E2E_STORAGE!;

const pdf = Buffer.concat([Buffer.from("%PDF-1.7\n"), Buffer.from(Array.from({ length: 3_000_000 }, (_, n) => (n * n) % 251))]);
const checksum = (content: Buffer) => createHash("sha256").update(content).digest("hex");

const addresses = (page: Page) => page.getByRole("link", { name: /^Download / }).evaluateAll((links) => links.map((link) => new URL((link as HTMLAnchorElement).href).pathname));

async function expectSame(request: APIRequestContext, wanted: Record<string, string>) {
  for (const [path, sum] of Object.entries(wanted)) {
    const answer = await request.get(path);
    expect(answer.status(), path).toBe(200);
    expect(checksum(await answer.body()), path).toBe(sum);
  }
}

test("a PDF and an image are attached, and only those who see the project open them", async ({ page, baseURL }) => {
  test.skip(existsSync(attached), "this is the restored server");
  await signIn(page, rafi);
  const post = async (path: string, data: object) => {
    const answer = await page.request.post(path, { data });
    expect(answer.ok(), await answer.text()).toBe(true);
  };
  const { url } = (await (await page.request.put(`${api}/join-link`)).json()) as { url: string };
  const other = await secondBrowser(page, baseURL!);
  expect((await other.request.post("/api/v1/auth/register", { data: { token: url.split("/").at(-1), name: "Maya Arif", email: maya, password } })).status()).toBe(201);
  await post(`${api}/projects`, { name: "Files", identifier: "FIL", visibility: "private" });
  await post(`${api}/projects/FIL/work-items`, { title: "Keep everything" });

  await page.goto(address);
  const picture = await drawPicture(page, 640, 360, "#dbeafe", "#2563eb");
  const section = page.getByRole("region", { name: "Attachments" });
  await dropFiles(page, section, [{ name: "plan.pdf", type: "application/pdf", content: pdf }]);
  await expect(section.getByRole("link", { name: "Download plan.pdf" })).toBeVisible();
  const field = page.getByRole("textbox", { name: "Comment" });
  await field.fill("This is how it looks.");
  await dropFiles(page, page.locator("form").filter({ has: field }), [{ name: "screen.png", type: "image/png", content: picture }]);
  await expect(page.getByRole("button", { name: "Remove: screen.png" })).toBeVisible();
  await page.getByRole("button", { name: "Comment", exact: true }).click();
  const image = page.getByRole("img", { name: "screen.png" });
  await expect.poll(() => isShown(image)).toBe(true);

  const links = await addresses(page);
  expect(links).toHaveLength(2);
  const wanted = { [links[0]!]: checksum(pdf), [links[1]!]: checksum(picture) };
  await expectSame(page.request, wanted);

  // Maya is in the workspace, but not in the project.
  for (const link of links) expect((await other.request.get(link)).status()).toBe(404);
  await other.goto(address);
  await expect(heading(other, "This page wandered off")).toBeVisible();
  await other.context().close();
  writeFileSync(attached, JSON.stringify(wanted));
});

test("everything is there", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  await page.goto(address);
  await expect(page.getByRole("link", { name: "Download plan.pdf" })).toBeVisible();
  await expect.poll(() => isShown(page.getByRole("img", { name: "screen.png" }))).toBe(true);
  const wanted = JSON.parse(readFileSync(attached, "utf8")) as Record<string, string>;
  expect((await addresses(page)).toSorted()).toEqual(Object.keys(wanted).toSorted());
  await expectSame(page.request, wanted);
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, maya);
  for (const link of Object.keys(wanted)) expect((await other.request.get(link)).status()).toBe(404);
  await other.context().close();
});
