import { readFileSync } from "node:fs";
import { expect, type Page, test } from "@playwright/test";
import { capture, heading, password, runInOrder, secondBrowser, signIn } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const maya = "maya@studio.example";
const api = "/api/v1/workspaces/studio";
const settings = "/studio/settings/import-export";

/** 130 rows like those of the design: two are broken, and Budi has no account. */
function spreadsheet(): string {
  const first = [
    "Homepage copy;To do;priya@studio.example;12/01/2027;Design;ok",
    "Pricing table;Doing;Maya Arif;15/01/2027;Frontend;ok",
    "Contact form;Backlog;Budi;;Bug;=1+1",
    'Footer links;Completed;Jon Dimas;04/01/2027;;"Two\nlines"',
    "Cookie notice;To do;;20/01/2027;Legal;ok",
  ];
  const others = Array.from({ length: 125 }, (_, n) => {
    const row = n + 7;
    if (row === 41) return "Newsletter;To do;Maya Arif;next friday;Design;=1+1";
    if (row === 77) return ";Doing;Maya Arif;;Design;ok";
    return `Page ${row};${row % 3 ? "To do" : "Completed"};${row % 25 ? "priya@studio.example" : "budi"};;Design;ok`;
  });
  return `\uFEFFTask;Status;Owner;Due date;Tags;Notes\r\n${[...first, ...others].join("\r\n")}\r\n`;
}

const upload = async (page: Page, name: string, content: string) => {
  await page.getByLabel("CSV file").setInputFiles({ name, mimeType: "text/csv", buffer: Buffer.from(content) });
  await expect(page.getByText(name)).toBeVisible();
};
const fact = (page: Page, name: string) => page.locator("dl > div", { has: page.locator("dt", { hasText: name }) }).locator("dd");

test("a lead turns a spreadsheet of 130 rows into work items", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  const post = async (path: string, data: object) => {
    const answer = await page.request.post(path, { data });
    expect(answer.ok(), await answer.text()).toBe(true);
    return (await answer.json()) as Record<string, string>;
  };
  await post("/api/v1/workspaces", { name: "Studio", slug: "studio" });
  const { url } = (await (await page.request.put(`${api}/join-link`)).json()) as { url: string };
  const people: Record<string, string> = {};
  for (const [name, email] of [["Maya Arif", maya], ["Priya Nair", "priya@studio.example"], ["Jon Dimas", "jon@studio.example"]] as const) {
    const guest = await secondBrowser(page, baseURL!);
    const joined = await guest.request.post("/api/v1/auth/register", { data: { token: url.split("/").at(-1), name, email, password } });
    expect(joined.status(), await joined.text()).toBe(201);
    people[name] = ((await (await guest.request.get("/api/v1/me")).json()) as { id: string }).id;
    await guest.context().close();
  }
  await post(`${api}/projects`, { name: "Website", identifier: "WEB", lead_id: people["Maya Arif"] });
  await post(`${api}/labels`, { name: "Design", group: "area", color: "chart-5", description: "" });

  // From here on it is Maya, the lead.
  await signIn(page, maya);
  await page.goto("/studio/projects/WEB/work-items");
  await expect(heading(page, "No work items yet")).toBeVisible();
  await capture(page, "work-items-empty-import");
  await page.getByRole("link", { name: "Import a CSV" }).click();

  // 1. File
  await expect(heading(page, "Import a spreadsheet")).toBeVisible();
  await expect(page.getByLabel("Import into")).toHaveValue("WEB");
  await capture(page, "import-csv-file");
  await upload(page, "photo.csv", "\u0000PNG");
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page.getByText("This is not a CSV file.")).toBeVisible();
  await capture(page, "import-csv-file-error");
  await upload(page, "website-tasks.csv", spreadsheet());
  await page.getByRole("button", { name: "Continue" }).click();

  // 2. Map columns
  await expect(heading(page, "Field mapping")).toBeVisible();
  await expect(page.getByLabel("Field for Task")).toHaveValue("title");
  await expect(page.getByLabel("Field for Owner")).toHaveValue("assignee");
  await expect(page.getByLabel("Field for Tags")).toHaveValue("labels");
  await expect(page.getByLabel("Status for Backlog")).toHaveValue(/./);
  await expect(page.getByLabel("Person for Budi")).toHaveValue("text");
  const go = page.getByRole("button", { name: "Continue to preview" });
  await expect(go).toBeDisabled();
  await capture(page, "import-map-columns-open", 1400);
  await page.getByLabel("Field for Notes").selectOption("");
  await page.getByLabel("Status for To do").selectOption({ label: "Not started" });
  await page.getByLabel("Status for Doing").selectOption({ label: "Working on" });
  await expect(go).toBeEnabled();
  await capture(page, "import-map-columns", 1400);
  // The choices are kept.
  await page.reload();
  await expect(page.getByLabel("Status for Doing").locator("option:checked")).toHaveText("Working on");
  await go.click();

  // 3. Preview
  await expect(heading(page, "First 5 of 128 rows")).toBeVisible();
  await expect(page.getByRole("row", { name: "Contact form Backlog Budi (as text) Bug" })).toBeVisible();
  await expect(page.getByRole("row", { name: "Row 41 The due date is not a date next friday" })).toBeVisible();
  await expect(page.getByRole("row", { name: "Row 77 The title is empty —" })).toBeVisible();
  await expect(page.getByText("Budi appears on 6 rows. Their name is kept on the work item as text.")).toBeVisible();
  for (const [name, value] of [["Rows in the file", "130"], ["Work items to create", "128"], ["New labels", "3"], ["Rows with problems", "2"]] as const) {
    await expect(fact(page, name)).toHaveText(value);
  }
  await capture(page, "import-csv-preview");

  // 4. Import. Nobody has to wait for it: the browser closes.
  const started = page.waitForResponse((answer) => answer.url().endsWith("/start"));
  await page.getByRole("button", { name: "Import 128 work items" }).click();
  expect((await started).status()).toBe(202);
  const address = page.url().split("?")[0]!;
  await page.goto("about:blank");
  await page.goto(settings);
  const history = page.getByRole("region", { name: "History" });
  await expect(history.getByText("Completed")).toBeVisible();
  await expect(history.getByText("Website · 128 work items, 2 left out · Maya Arif")).toBeVisible();
  await capture(page, "settings-import-export");
  await history.getByRole("link", { name: "website-tasks.csv" }).click();
  await expect(heading(page, "128 work items are in Website")).toBeVisible();
  expect(page.url()).toBe(address);
  for (const [name, value] of [["Created", "128"], ["Left out", "2"], ["New labels", "3"], ["Names kept as text", "1"]] as const) {
    await expect(fact(page, name)).toHaveText(value);
  }
  await capture(page, "import-csv-finished");

  const downloading = page.waitForEvent("download");
  await page.getByRole("link", { name: "Download the 2 rows" }).click();
  const download = await downloading;
  expect(download.suggestedFilename()).toMatch(/\.csv$/);
  const left = readFileSync(await download.path(), "utf8");
  expect(left.replace("\uFEFF", "").trimEnd().split("\r\n")).toEqual([
    "Task;Status;Owner;Due date;Tags;Notes;Import problem",
    "Newsletter;To do;Maya Arif;next friday;Design;'=1+1;The due date is not a date",
    ";Doing;Maya Arif;;Design;ok;The title is empty",
  ]);

  // Budi's name is on his work items, until somebody with an account takes over.
  await page.getByRole("link", { name: "Open work items" }).click();
  await expect(page.getByRole("main").getByText("128", { exact: true })).toBeVisible();
  const budis = page.getByRole("row", { name: "Contact form" }).getByRole("button", { name: /^Assignee of/ });
  await expect(budis).toHaveAccessibleName("Assignee of WEB-3: Budi (no account)");
  await budis.click();
  await expect(page.getByText("Budi has no account.")).toBeVisible();
  await page.screenshot({ path: "test-results/screens/work-items-text-assignee-1440-light.png" });
  await page.locator("section:popover-open").getByRole("button", { name: "Jon Dimas" }).click();
  await expect(budis).toHaveAccessibleName("Assignee of WEB-3: Jon Dimas");
  await page.reload();
  await expect(budis).toHaveAccessibleName("Assignee of WEB-3: Jon Dimas");

  // The rows that were left out, corrected.
  await page.goto(`${settings}/csv?project=WEB`);
  await upload(page, "left-out.csv", left.replace("next friday", "2027-01-08").replace("\n;Doing", "\nAbout us;Doing"));
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page.getByLabel("Field for Import problem")).toHaveValue("");
  await page.getByLabel("Status for To do").selectOption({ label: "Not started" });
  await page.getByLabel("Status for Doing").selectOption({ label: "Working on" });
  await go.click();
  await page.getByRole("button", { name: "Import 2 work items" }).click();
  await expect(heading(page, "2 work items are in Website")).toBeVisible();
  await expect(page.getByText("Every row of the file became a work item.")).toBeVisible();
});

test("a project that changes after the preview sends its lead back", async ({ page, baseURL }) => {
  await signIn(page, maya);
  await page.goto(`${settings}/csv`);
  await upload(page, "names.csv", "Task,Status,Owner,Due\nOne,Later,Maya Arif,04/01/2027\nTwo,Later,Sam,05/02/2027\n");
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByLabel("Status for Later").selectOption({ label: "Backlog" });
  await expect(page.getByRole("button", { name: "Continue to preview" })).toBeDisabled();
  await page.getByLabel("What comes first in the dates").selectOption("month_first");
  await capture(page, "import-map-columns-dates", 1100);
  await page.getByRole("button", { name: "Continue to preview" }).click();
  await expect(page.getByRole("row", { name: "One Backlog Maya Arif 1 Apr 2027" })).toBeVisible();

  // Meanwhile the owner deletes that status.
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, rafi);
  const { items } = (await (await other.request.get(`${api}/projects/WEB/statuses`)).json()) as { items: { id: string; name: string }[] };
  const id = (name: string) => items.find((status) => status.name === name)!.id;
  const deleted = await other.request.delete(`${api}/projects/WEB/statuses/${id("Backlog")}?replacement=${id("Not started")}`);
  expect(deleted.ok(), await deleted.text()).toBe(true);
  await page.getByRole("button", { name: "Import 2 work items" }).click();
  await expect(page.getByText("The project has changed since this preview")).toBeVisible();
  await expect(page.getByLabel("Status for Later")).toHaveValue("");
  await capture(page, "import-map-columns-changed", 1100);
});
