import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { type Download, expect, test } from "@playwright/test";
import { capture, heading, password, runInOrder, secondBrowser, signIn } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const maya = "maya@atlas.example";
const api = "/api/v1/workspaces/atlas";
const settings = "/atlas/settings/import-export";

/** One file of a ZIP file. */
const unzip = (path: string, ...names: string[]) => execFileSync("unzip", ["-p", path, ...names], { encoding: "utf8" });
const save = async (download: Download, name: string) => {
  const path = `test-results/${name}`;
  await download.saveAs(path);
  return path;
};

test("an owner takes the whole workspace out, and brings a project back in", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  const post = async (path: string, data: object) => {
    const answer = await page.request.post(path, { data });
    expect(answer.ok(), await answer.text()).toBe(true);
    return answer.status() === 204 ? {} : ((await answer.json()) as Record<string, string>);
  };
  await post("/api/v1/workspaces", { name: "Atlas", slug: "atlas" });
  const { url } = (await (await page.request.put(`${api}/join-link`)).json()) as { url: string };
  const member = await secondBrowser(page, baseURL!);
  const joined = await member.request.post("/api/v1/auth/register", { data: { token: url.split("/").at(-1), name: "Maya Arif", email: maya, password } });
  expect(joined.status(), await joined.text()).toBe(201);
  const { id } = (await (await member.request.get("/api/v1/me")).json()) as { id: string };

  await post(`${api}/projects`, { name: "Website", identifier: "WEB" });
  await post(`${api}/projects`, { name: "Salaries", identifier: "SAL", visibility: "private" });
  await post(`${api}/projects`, { name: "Website again", identifier: "NEW" });
  const design = await post(`${api}/labels`, { name: "Design", group: "area", color: "chart-5", description: "" });
  await post(`${api}/projects/WEB/work-items`, {
    title: '=HYPERLINK("http://evil.example","Homepage copy")', assignee_id: id, priority: "high", due_date: "2027-01-12", estimate: 3, label_ids: [design["id"]],
    description: "First line\n\nSecond line",
  });
  const pricing = await post(`${api}/projects/WEB/work-items`, { title: "Pricing table" });
  await post(`${api}/work-items/${pricing["id"]}/comments`, { body: "Three columns are enough." });
  const old = await post(`${api}/projects/WEB/work-items`, { title: "Put away" });
  await post(`${api}/work-items/archive`, { ids: [old["id"]] });
  await post(`${api}/projects/SAL/work-items`, { title: "Raise for everyone" });

  // The whole workspace
  await page.goto(settings);
  await expect(page.getByText("Nothing was imported or exported yet.")).toBeVisible();
  await page.getByRole("button", { name: "Export workspace" }).click();
  const history = page.getByRole("region", { name: "History" });
  await expect(history.getByText("Workspace export")).toBeVisible();
  const link = history.getByRole("link", { name: /^Download the export of/ });
  await expect(link).toBeVisible({ timeout: 20_000 });
  await expect(history.getByText(/^3 projects · 4 work items · \d+ KB · Rafi Pratama$/)).toBeVisible();
  let downloading = page.waitForEvent("download");
  await link.click();
  let download = await downloading;
  expect(download.suggestedFilename()).toMatch(/^atlas-export-\d{8}-\d{4}\.zip$/);
  const zip = await save(download, "workspace.zip");
  execFileSync("unzip", ["-tq", zip]);
  expect(unzip(zip, "README.txt")).toContain("PACETION WORKSPACE EXPORT");
  const items = JSON.parse(unzip(zip, "json/work_items.json")) as { title: string }[];
  expect(items.map(({ title }) => title).toSorted()).toEqual(['=HYPERLINK("http://evil.example","Homepage copy")', "Pricing table", "Put away", "Raise for everyone"]);
  expect(unzip(zip, "csv/SAL/work-items.csv")).toContain("Raise for everyone");
  expect(JSON.parse(unzip(zip, "json/work_item_comments.json"))).toHaveLength(1);
  expect(unzip(zip, "csv/WEB/comments.csv")).toContain("Three columns are enough.");
  expect(unzip(zip, "csv/members.csv")).toContain(maya);

  // One project, by somebody who is not an owner
  await signIn(member, maya);
  await member.goto("/atlas/projects/WEB/work-items");
  await expect(member.getByRole("row", { name: "Pricing table" })).toBeVisible();
  await capture(member, "work-items-export");
  downloading = member.waitForEvent("download");
  await member.getByRole("link", { name: "Export", exact: true }).click();
  download = await downloading;
  expect(download.suggestedFilename()).toBe("WEB-work-items.csv");
  const csv = readFileSync(await save(download, "WEB-work-items.csv"));
  expect(csv.toString()).toContain(`"'=HYPERLINK(""http://evil.example"",""Homepage copy"")"`);
  expect(csv.toString()).not.toContain("Put away");

  await page.goto(`${settings}/csv?project=NEW`);
  await page.getByLabel("CSV file").setInputFiles({ name: "WEB-work-items.csv", mimeType: "text/csv", buffer: csv });
  await page.getByRole("button", { name: "Continue" }).click();
  // Nothing is left to choose.
  await page.getByRole("button", { name: "Continue to preview" }).click();
  await page.getByRole("button", { name: "Import 2 work items" }).click();
  await expect(heading(page, "2 work items are in Website again")).toBeVisible();
  const list = async (project: string) => {
    const answer = await page.request.get(`${api}/projects/${project}/work-items?sort=manual`);
    const { items: found } = (await answer.json()) as { items: Record<string, unknown>[] };
    return found.map(({ title, priority, assignee, due_date, estimate, label_ids }) => ({ title, priority, assignee, due_date, estimate, label_ids }));
  };
  expect(await list("NEW")).toEqual(await list("WEB"));

  // What has ended, and what never worked
  await page.goto(settings);
  await expect(history.getByRole("listitem")).toHaveCount(2);
  await capture(page, "settings-import-export-owner", 1000);
  await member.goto(settings);
  await expect(member.getByRole("button", { name: "Export workspace" })).toHaveCount(0);
  expect((await member.request.post(`${api}/exports`)).status()).toBe(403);
});
