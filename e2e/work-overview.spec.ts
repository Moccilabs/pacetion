import { expect, type Page, test } from "@playwright/test";
import { capture, heading, runInOrder, signIn } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const priya = "priya@company.com";
const api = "/api/v1/workspaces/acme-corp";

const post = async <T>(page: Page, path: string, data: object) => {
  const answer = await page.request.post(api + path, { data });
  expect(answer.status(), await answer.text()).toBe(201);
  return (await answer.json()) as T;
};
/** The items of a list by their name. */
const ids = async (page: Page, path: string, name = "name", id = "id") => {
  const { items } = (await (await page.request.get(api + path)).json()) as { items: Record<string, string>[] };
  return Object.fromEntries(items.map((item) => [item[name], item[id]!]));
};
/** The four numbers of the overview. */
const numbers = (page: Page) => page.getByRole("region", { name: "Progress" }).getByRole("definition").allInnerTexts();
const rows = (page: Page) => page.getByRole("list", { name: "Archived" }).getByRole("listitem");

// E02-REQ-34
test("the overview says how far a project is", async ({ page }) => {
  await signIn(page, rafi);
  const people = await ids(page, "/members?limit=100", "name", "user_id");
  await post(page, "/projects", {
    name: "Core app",
    identifier: "COR",
    description: "The core work-management app: dashboard, work items, cycles and modules.",
    lead_id: people["Rafi Pratama"],
  });
  const statuses = await ids(page, "/projects/COR/statuses");
  for (const [amount, status, due] of [
    [30, "Completed", "2026-01-05"],
    [10, "Working on", "2999-01-05"],
    [6, "Not started", undefined],
    [2, "Working on", "2026-01-05"],
  ] as const) {
    for (let n = 1; n <= amount; n++) {
      await post(page, "/projects/COR/work-items", { title: `${status} ${n}${due === "2026-01-05" ? " due long ago" : ""}`, priority: "none", status_id: statuses[status], ...(due && { due_date: due }) });
    }
  }
  await page.goto("/acme-corp/projects");
  await page.getByRole("list", { name: "Projects" }).getByRole("link", { name: "Core app" }).click();
  await expect(heading(page, "Core app")).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/acme-corp/projects/COR");
  await expect(page.getByText("30 of 48 work items")).toBeVisible();
  expect((await numbers(page)).map((text) => text.split(/\s+/))).toEqual([
    ["30", "62%"],
    ["10", "21%"],
    ["6", "13%"],
    ["2", "4%"],
  ]);
  const about = page.getByRole("complementary", { name: "About the project" });
  await expect(about.getByRole("listitem").first()).toContainText("Rafi Pratama");
  await expect(about).toContainText("Priya Nair");
  await capture(page, "overview", 1261);
});

// E02-REQ-35
test("an archived work item leaves the numbers, and comes back from the archive", async ({ page }) => {
  await signIn(page, rafi);
  await page.goto("/acme-corp/projects/COR/work-items");
  await page.getByRole("link", { name: "Not started 6" }).click();
  await expect(heading(page, "Not started 6")).toBeVisible();
  await page.getByRole("button", { name: /^Actions for COR-/ }).click();
  await page.getByRole("button", { name: "Archive" }).click();
  await expect(page.getByText("This work item is archived")).toBeVisible();
  await page.goto("/acme-corp/projects/COR");
  await expect(page.getByText("30 of 47 work items")).toBeVisible();

  const old = await post<{ id: string }>(page, "/projects", { name: "Marketing site", identifier: "MKT" });
  await post(page, "/projects/MKT/work-items", { title: "Comes with its project", priority: "none" });
  expect((await page.request.post(`${api}/projects/${old.id}/archive`)).status()).toBe(204);
  await page.getByRole("link", { name: "Archive", exact: true }).click();
  await expect(heading(page, "Archive")).toBeVisible();
  await expect(rows(page).first()).toContainText("Marketing site");
  const row = rows(page).filter({ hasText: "Not started 6" });
  await expect(row).toContainText(/Archived by Rafi Pratama · .+ · 90 days left/);
  await expect(page.getByText("Archived items are kept for 90 days, then deleted permanently.")).toBeVisible();
  await expect(rows(page).filter({ hasText: "Comes with its project" })).toHaveCount(0);
  await capture(page, "archive");

  await page.getByRole("tab", { name: "Projects" }).click();
  await expect(rows(page)).toHaveCount(1);
  await page.getByRole("tab", { name: "Work items" }).click();
  await row.getByRole("button", { name: /^Restore/ }).click();
  await expect(row).toHaveCount(0);
  await page.goto("/acme-corp/projects/COR");
  await expect(page.getByText("30 of 48 work items")).toBeVisible();

  // Members see what is archived in the projects they see, and restore only what is theirs to restore.
  await signIn(page, priya);
  await page.goto("/acme-corp/archive?tab=projects");
  await expect(rows(page).filter({ hasText: "Marketing site" })).toBeVisible();
  await signIn(page, rafi);
  await page.reload();
  await page.getByRole("button", { name: "Restore Marketing site" }).click();
  await expect(page.getByText("Marketing site is back")).toBeVisible();
  await expect(heading(page, "No archived projects")).toBeVisible();
  await capture(page, "archive-empty");
});
