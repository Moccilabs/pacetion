import { readFileSync } from "node:fs";
import { mkdir, truncate, writeFile } from "node:fs/promises";
import { expect, type Locator, type Page, test } from "@playwright/test";
import { capture, drawPicture, dropFiles, heading, isShown, password, runInOrder, secondBrowser, signIn } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const dewi = "dewi@nusa.example";
const omar = "omar@nusa.example";
const api = "/api/v1/workspaces/nusa";
const address = "/nusa/work-items/SITE-1";

/** A file of a size that Playwright does not send by itself. It takes no space. */
async function largeFile(name: string, size: number) {
  await mkdir("test-results/files", { recursive: true });
  const path = `test-results/files/${name}`;
  await writeFile(path, "");
  await truncate(path, size);
  return path;
}
const megabyte = 1 << 20;
const pdf = (size: number) => Buffer.concat([Buffer.from("%PDF-1.7\n"), Buffer.alloc(size - 9, "0123456789abcdef")]);
const attachments = (page: Page) => page.getByRole("region", { name: "Attachments" });
const row = (list: Locator, name: string) => list.getByRole("listitem").filter({ hasText: name });

/** Slows uploads down, so that one is still on its way in the pictures of the page. */
async function slowUploads(page: Page) {
  const session = await page.context().newCDPSession(page);
  const limit = (uploadThroughput: number) => session.send("Network.emulateNetworkConditions", { offline: false, latency: 0, downloadThroughput: -1, uploadThroughput });
  await limit(2.5 * megabyte);
  return () => limit(-1);
}
const reaches = (bar: Locator, percent: number) =>
  expect.poll(async () => Number(await bar.getAttribute("aria-valuenow")), { intervals: [100], timeout: 40_000 }).toBeGreaterThanOrEqual(percent);

test("files are attached to a work item, for those who see its project", async ({ page, baseURL }) => {
  test.setTimeout(120_000);
  await signIn(page, rafi);
  const post = async (path: string, data: object) => {
    const answer = await page.request.post(path, { data });
    expect(answer.ok(), await answer.text()).toBe(true);
    return answer.status() === 204 ? undefined : ((await answer.json()) as { id: string });
  };
  await post("/api/v1/workspaces", { name: "Nusa", slug: "nusa" });
  const { url } = (await (await page.request.put(`${api}/join-link`)).json()) as { url: string };
  const join = async (name: string, email: string) => {
    const other = await secondBrowser(page, baseURL!);
    const joined = await other.request.post("/api/v1/auth/register", { data: { token: url.split("/").at(-1), name, email, password } });
    expect(joined.status(), await joined.text()).toBe(201);
    return { other, id: ((await (await other.request.get("/api/v1/me")).json()) as { id: string }).id };
  };
  const member = await join("Dewi Lestari", dewi);
  const outsider = await join("Omar Haddad", omar);
  await post(`${api}/projects`, { name: "Website", identifier: "SITE", visibility: "private" });
  expect((await page.request.put(`${api}/projects/SITE/members/${member.id}`, { data: { role: "member" } })).ok()).toBe(true);
  await post(`${api}/projects/SITE/work-items`, { title: "Loading state guidelines for empty and error screens", priority: "high" });

  // Dewi drops a file, and Rafi sees it without loading the page again.
  await page.goto(address);
  await expect(attachments(page).getByRole("button", { name: "Drop files here or choose them. Up to 50 MB each." })).toBeVisible();
  await member.other.goto(address);
  await expect(attachments(member.other).getByText("Up to 50 MB each.")).toBeVisible();
  const guidelines = pdf(2.4 * megabyte);
  await dropFiles(member.other, attachments(member.other), [{ name: "state-guidelines.pdf", type: "application/pdf", content: guidelines }]);
  const list = attachments(page).getByRole("list");
  await expect(row(list, "state-guidelines.pdf")).toContainText("2.4 MB · Dewi Lestari");
  // A copied link leads nowhere for somebody who does not see the project, nor for a stranger.
  const link = await row(list, "state-guidelines.pdf").getByRole("link", { name: "Download state-guidelines.pdf" }).getAttribute("href");
  expect((await outsider.other.request.get(link!)).status()).toBe(404);
  await outsider.other.goto(address);
  await expect(heading(outsider.other, "This page wandered off")).toBeVisible();
  await outsider.other.context().close();
  const downloading = page.waitForEvent("download");
  await row(list, "state-guidelines.pdf").getByRole("link", { name: "Download state-guidelines.pdf" }).click();
  const download = await downloading;
  expect(download.suggestedFilename()).toBe("state-guidelines.pdf");
  await download.saveAs("test-results/files/downloaded.pdf");
  expect(readFileSync("test-results/files/downloaded.pdf").equals(guidelines)).toBe(true);

  // One is on its way and one is too large, as in the design.
  const allowSpeed = await slowUploads(page);
  const chooser = page.waitForEvent("filechooser");
  await attachments(page).getByRole("button", { name: /^Drop files here/ }).focus();
  await page.keyboard.press("Enter");
  await (await chooser).setFiles([await largeFile("demo-recording.mp4", 48 * megabyte), await largeFile("backup.iso", 50 * megabyte + 1)]);
  await expect(row(list, "backup.iso")).toContainText("This file is larger than 50 MB");
  await reaches(page.getByRole("progressbar", { name: "Uploading demo-recording.mp4" }), 60);
  await page.evaluate(() => (document.activeElement as HTMLElement).blur());
  await page.setViewportSize({ width: 1440, height: 900 });
  await capture(page, "work-page-files", 1000);
  await expect(row(list, "demo-recording.mp4")).toContainText(/^demo-recording.mp4\d\d% of 48 MB/);

  // Leaving asks first.
  await page.getByRole("link", { name: "Work items" }).first().click();
  const question = page.getByRole("dialog", { name: "Leave this page?" });
  await expect(question).toContainText("Your files are not uploaded or sent yet, and will be lost.");
  await question.getByRole("button", { name: "Stay" }).click();
  await page.getByRole("button", { name: "Cancel: demo-recording.mp4" }).click();
  await page.getByRole("button", { name: "Dismiss: backup.iso" }).click();
  await expect(list.getByRole("listitem")).toHaveCount(1);
  await allowSpeed();

  // A name with everything that names can have, and a page that must not run.
  await dropFiles(page, attachments(page), [
    { name: 'laporan "Q4" 报告 📎.html', type: "text/html", content: Buffer.from("<script>alert(1)</script>") },
    { name: "shot.png", type: "image/png", content: await drawPicture(page, 640, 360, "#dbeafe", "#2563eb") },
  ]);
  await expect(list.getByRole("listitem")).toHaveCount(3);
  const html = row(list, "laporan").getByRole("link", { name: /^Download/ });
  const answer = await page.request.get((await html.getAttribute("href"))!);
  expect(answer.headers()["content-disposition"]).toMatch(/^attachment;/);
  expect(answer.headers()["x-content-type-options"]).toBe("nosniff");
  const saving = page.waitForEvent("download");
  await html.click();
  expect((await saving).suggestedFilename()).toMatch(/报告 📎\.html$/u);
  // The image opens in a tab of its own.
  const opening = page.waitForEvent("popup");
  await list.getByRole("link", { name: "shot.png", exact: true }).click();
  const tab = await opening;
  await expect.poll(() => isShown(tab.locator("img"))).toBe(true);
  await tab.close();

  await page.getByRole("button", { name: "Delete shot.png" }).click();
  await page.getByRole("dialog", { name: "Delete this file?" }).getByRole("button", { name: "Delete" }).click();
  await expect(list.getByRole("listitem")).toHaveCount(2);
  await expect(member.other.getByText("Rafi Pratama deleted the file shot.png")).toBeVisible();
  // Dewi may not delete what others have attached.
  await expect(member.other.getByRole("button", { name: "Delete state-guidelines.pdf" })).toBeVisible();
  await expect(member.other.getByRole("button", { name: /^Delete laporan/ })).toHaveCount(0);
  await member.other.context().close();
});

test("a comment takes files along", async ({ page, baseURL }) => {
  test.setTimeout(120_000);
  await signIn(page, rafi);
  await page.goto(address);
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, dewi);
  await other.goto(address);
  const field = page.getByRole("textbox", { name: "Comment" });
  const composer = page.locator("form").filter({ has: field });
  const waiting = page.getByRole("list", { name: "Files for the comment" });
  const picture = await drawPicture(page, 960, 540, "#f4f4f5", "#a1a1aa");
  await field.fill("Here is the recording.");
  await dropFiles(page, composer, [{ name: "empty-state.png", type: "image/png", content: picture }]);
  await expect(row(waiting, "empty-state.png").getByRole("button", { name: "Remove: empty-state.png" })).toBeVisible();

  // The connection breaks for one file, while another one is on its way.
  await page.route("**/attachments?name=notes.txt*", (route) => route.abort());
  await dropFiles(page, composer, [{ name: "notes.txt", content: Buffer.from("Notes") }]);
  await expect(row(waiting, "notes.txt")).toContainText("The connection was lost.");
  await page.unroute("**/attachments?name=notes.txt*");
  const allowSpeed = await slowUploads(page);
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Attach files" }).click();
  await (await chooser).setFiles(await largeFile("demo-recording.mp4", 48 * megabyte));
  await reaches(page.getByRole("progressbar", { name: "Uploading demo-recording.mp4" }), 60);
  await expect(page.getByText("Wait until the files are uploaded.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Comment", exact: true })).toBeDisabled();
  await composer.scrollIntoViewIfNeeded();
  await capture(page, "work-page-comment-uploads", 1600);
  // Still slow, or the upload could be done before the click.
  await page.getByRole("button", { name: "Cancel: demo-recording.mp4" }).click();
  await allowSpeed();
  await page.getByRole("button", { name: "Try again: notes.txt" }).click();
  await expect(page.getByRole("button", { name: "Comment", exact: true })).toBeEnabled();
  // Nobody sees them before the comment.
  await expect(other.getByText("empty-state.png")).toHaveCount(0);
  await page.getByRole("button", { name: "Comment", exact: true }).click();

  for (const reader of [page, other]) {
    const bubble = reader.getByRole("article", { name: "Comment by Rafi Pratama" });
    const image = bubble.getByRole("img", { name: "empty-state.png" });
    await image.scrollIntoViewIfNeeded();
    await expect.poll(() => isShown(image)).toBe(true);
    await expect(bubble.getByRole("link", { name: "Download notes.txt" })).toBeVisible();
  }
  await expect(waiting).toHaveCount(0);
  await capture(page, "work-page-comment-files", 1600);
  await other.context().close();
});

test("people and the workspace have pictures", async ({ page, baseURL }) => {
  test.setTimeout(90_000);
  await signIn(page, rafi);
  await page.goto("/nusa/settings/profile");
  await expect(heading(page, "Photo")).toBeVisible();
  const photo = page.getByLabel("File for the photo");
  await photo.setInputFiles({ name: "me.png", mimeType: "image/png", buffer: Buffer.from("not a picture") });
  await expect(page.getByRole("alert")).toBeVisible();
  await photo.setInputFiles({ name: "me.png", mimeType: "image/png", buffer: await drawPicture(page, 900, 600, "#f97316", "#7c3aed") });
  const mine = page.locator('img[src*="/pictures/"]');
  await expect(mine).toHaveCount(3);
  for (const image of await mine.all()) await expect.poll(() => isShown(image)).toBe(true);
  expect(await mine.first().evaluate((image: HTMLImageElement) => [image.naturalWidth, image.naturalHeight])).toEqual([256, 256]);
  await expect(page.getByRole("alert")).toHaveCount(0);
  await capture(page, "settings-profile-photo");

  await page.goto("/nusa/settings/general");
  await page.getByLabel("File for the logo").setInputFiles({ name: "logo.png", mimeType: "image/png", buffer: await drawPicture(page, 512, 512, "#10b981", "#0f766e") });
  await expect(page.getByRole("button", { name: "Remove the logo" })).toBeVisible();
  await expect.poll(() => isShown(page.getByRole("link", { name: "Pacetion home" }).locator("img"))).toBe(true);
  await capture(page, "settings-general-logo");

  // Others see both.
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, dewi);
  await other.goto(address);
  await expect.poll(() => isShown(other.getByRole("link", { name: "Pacetion home" }).locator("img"))).toBe(true);
  const author = other.getByRole("list", { name: "Activity" }).locator('img[src*="/pictures/"]');
  await author.first().scrollIntoViewIfNeeded();
  await expect.poll(() => isShown(author.first())).toBe(true);
  await other.context().close();
  await page.getByRole("button", { name: "Remove the logo" }).click();
  await expect(page.getByRole("button", { name: "Remove the logo" })).toHaveCount(0);
  await expect(page.locator('img[src*="/logo/"]')).toHaveCount(0);
});
