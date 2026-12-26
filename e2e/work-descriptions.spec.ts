import { execFileSync } from "node:child_process";
import { expect, type Page, test } from "@playwright/test";
import { capture, compose, heading, runInOrder, secondBrowser, signIn, sql, wordsOf } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const priya = "priya@company.com";
const api = "/api/v1/workspaces/acme-corp";

/** The description, which is no text box while nobody can write. */
const editor = (page: Page) => page.getByLabel("Description", { exact: true });
const says = (page: Page, state: string) => expect(page.getByText(state, { exact: true })).toBeVisible();
const bar = (page: Page) => page.getByRole("status").filter({ hasText: /./ });
const post = async <T>(page: Page, path: string, data: object) => {
  const answer = await page.request.post(api + path, { data });
  expect(answer.status(), await answer.text()).toBe(201);
  return (await answer.json()) as T;
};
const isReady = (page: Page) => expect(editor(page)).toHaveAttribute("contenteditable", "true");

type Item = { id: string; code: string };
let items: Item[] = [];
const descriptionOf = async (page: Page, { id }: Item) => (await page.request.get(`${api}/documents/work_item/${id}`)).text();

/**
 * How many of the descriptions from before a browser opens, the special cases first. Everyone who has
 * ten minutes can open more. The Go tests always open 1,000 (TestDescriptionsFromBefore).
 */
const count = Number(process.env.E2E_DESCRIPTIONS ?? 60);

// E10-REQ-11, INV-5
test("descriptions from before say the same after somebody has opened them", async ({ page }) => {
  test.setTimeout(120_000 + count * 2_000);
  await signIn(page, rafi);
  await post(page, "/projects", { name: "Old descriptions", identifier: "OLD" });
  const examples = JSON.parse(execFileSync("node", ["--no-warnings", "packages/editor-schema/samples/random.ts", String(count)], { cwd: "..", encoding: "utf8", maxBuffer: 256 << 20 })) as unknown[];
  for (const n of examples.keys()) items.push(await post<Item>(page, "/projects/OLD/work-items", { title: `Example ${n}`, description: "Replaced below", priority: "none" }));
  // This is how the version before has stored them.
  const literal = (value: unknown) => `'${JSON.stringify(value).replaceAll("'", "''")}'`;
  for (let n = 0; n < count; n += 50) {
    const rows = examples.slice(n, n + 50).map((blocks, at) => `('${items[n + at]!.id}'::uuid, ${literal(blocks)}::jsonb)`);
    sql(`UPDATE documents SET seed = old.blocks, content = old.blocks, state = NULL, version = 3, updated_at = now() - interval '9 days' FROM (VALUES ${rows.join(",\n")}) old (item, blocks) WHERE owner_id = old.item;`);
  }
  const state = () =>
    sql(`SELECT md5(string_agg(concat_ws(' ', d.owner_id, d.content, d.seed, d.version, d.updated_at), ',' ORDER BY d.owner_id)) FROM documents d JOIN work_items w ON w.id = d.owner_id JOIN projects p ON p.id = w.project_id WHERE p.identifier = 'OLD';
      SELECT md5(string_agg(w::text, ',' ORDER BY w.id)), max(w.updated_at) FROM work_items w JOIN projects p ON p.id = w.project_id WHERE p.identifier = 'OLD';
      SELECT count(*) FROM events;`);
  const [before, texts] = [state(), await Promise.all(items.map((item) => descriptionOf(page, item)))];

  for (const item of items) {
    await page.goto(`/acme-corp/work-items/${item.code}`);
    await isReady(page);
  }
  // The last one is stored after it was opened.
  await expect.poll(() => sql("SELECT count(*) FROM documents d JOIN work_items w ON w.id = d.owner_id JOIN projects p ON p.id = w.project_id WHERE p.identifier = 'OLD' AND d.state IS NOT NULL;").trim()).toBe(String(count));
  expect(state()).toBe(before);
  for (const [n, item] of items.entries()) expect(await descriptionOf(page, item), item.code).toBe(texts[n]);
});

test("two browsers change one of them", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  const old = await post<Item>(page, "/projects/OLD/work-items", { title: "Loading states", description: "Nobody has opened this yet.", priority: "high" });
  items = [old, ...items];
  const other = await secondBrowser(page, baseURL!);
  await signIn(other, priya);
  await Promise.all([page, other].map((who) => who.goto(`/acme-corp/work-items/${old.code}`)));
  for (const who of [page, other]) {
    await isReady(who);
    await expect(editor(who)).toHaveText("Nobody has opened this yet."); // and not twice
  }
  await editor(page).click();
  await page.keyboard.press("Control+End");
  await page.keyboard.type(" Rafi has.");
  await expect.poll(() => wordsOf(editor(other))).toBe("Nobody has opened this yet. Rafi has.");
  await expect(editor(other).getByText("Rafi Pratama")).toBeVisible();
  await editor(other).focus();
  await other.keyboard.press("Control+Home");
  await other.keyboard.type("Once: ");
  await expect.poll(() => wordsOf(editor(page))).toBe("Once: Nobody has opened this yet. Rafi has.");
  for (const who of [page, other]) await says(who, "Saved");
  expect(await descriptionOf(page, old)).toContain("Once: Nobody has opened this yet. Rafi has.");
  await other.context().close();
});

test("without the collab service, the description can be read and everything else is changed", async ({ page }) => {
  test.setTimeout(180_000);
  await signIn(page, rafi);
  const item = items[0]!;
  await page.goto(`/acme-corp/work-items/${item.code}`);
  await isReady(page);
  compose("kill", "collab");
  await expect(bar(page)).toContainText("Editing the description is paused while Pacetion reconnects. You can still read it, and change everything else.");
  await expect(editor(page)).toHaveAttribute("contenteditable", "false");
  await page.reload();
  await expect(bar(page)).toContainText("Editing the description is paused");
  await expect(page.getByText("Once: Nobody has opened this yet. Rafi has.")).toBeVisible();
  await capture(page, "work-page-paused");
  await page.getByRole("button", { name: "Loading states" }).click();
  await page.getByRole("textbox", { name: "Title" }).fill("Loading and empty states");
  await page.keyboard.press("Enter");
  await expect(heading(page, "Loading and empty states")).toBeVisible();
  // A new work item starts with a description, without the service.
  await post(page, "/projects/OLD/work-items", { title: "Meanwhile", description: "Written meanwhile", priority: "none" });

  compose("up", "--detach", "--wait", "collab");
  await expect(bar(page)).toHaveCount(0, { timeout: 45_000 });
  await isReady(page);
  await editor(page).focus();
  await page.keyboard.press("Control+End");
  await page.keyboard.type(" Back again.");
  await says(page, "Saved");
});

test("nobody writes in an archived work item, and what cannot be opened is shown as it is", async ({ page }) => {
  await signIn(page, rafi);
  const [item, strange] = items as [Item, Item];
  await page.goto(`/acme-corp/work-items/${item.code}`);
  await isReady(page);
  expect((await page.request.post(`${api}/work-items/archive`, { data: { ids: [item.id] } })).ok()).toBe(true);
  await expect(page.getByText("This work item is archived")).toBeVisible();
  await expect(editor(page)).toHaveCount(0);
  await expect(page.getByText("Rafi has. Back again.")).toBeVisible();
  await expect(bar(page)).toHaveCount(0);

  // A cell of a table that reaches further down than the table.
  const table = `[{"id":"t","type":"table","props":{"textColor":"default"},"content":{"type":"tableContent","columnWidths":[],"rows":[{"cells":[{"type":"tableCell","props":{"colspan":1,"rowspan":3,"textColor":"default","backgroundColor":"default","textAlignment":"left"},"content":[{"type":"text","text":"Too tall","styles":{}}]}]}]},"children":[]}]`;
  sql(`UPDATE documents SET seed = '${table}', content = '${table}', state = NULL WHERE owner_id = '${strange.id}';`);
  await page.goto(`/acme-corp/work-items/${strange.code}`);
  await expect(bar(page)).toContainText("This description can’t be opened for editing without changing it");
  await expect(page.getByText("Too tall")).toBeVisible();
  await expect(editor(page)).toHaveCount(0);
  await capture(page, "work-page-unreadable");
});
