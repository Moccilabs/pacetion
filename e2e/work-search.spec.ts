import { expect, type Page, test } from "@playwright/test";
import { capture, heading, password, runInOrder, schemaVersion, secondBrowser, signIn } from "./helpers";

runInOrder();

const rafi = "rafi@company.com";
const api = "/api/v1/workspaces/acme-corp";
const palette = (page: Page) => page.getByRole("dialog", { name: "Search", exact: true });
const field = (page: Page) => palette(page).getByRole("combobox", { name: "Search work items or type a code" });
const hits = (page: Page) => palette(page).getByRole("group", { name: /^Work items/i }).getByRole("option");
const search = async (page: Page, words: string) => {
  if (!(await palette(page).isVisible())) {
    // Until the page is there, nobody listens to the shortcut.
    await expect(page.getByRole("banner").getByRole("button", { name: /^Search/ })).toBeVisible();
    await page.keyboard.press("Control+k");
  }
  await expect(field(page)).toBeFocused();
  await field(page).fill(words);
};
const send = async <T>(page: Page, method: "post" | "patch" | "put", path: string, data?: object) => {
  const answer = await page.request[method](api + path, data && { data });
  expect(answer.ok(), await answer.text()).toBe(true);
  return (answer.status() === 204 ? undefined : await answer.json()) as T;
};
const paragraph = (text: string) => ({
  id: "10000000-0000-4000-8000-000000000001",
  type: "paragraph",
  props: { textColor: "default", backgroundColor: "default", textAlignment: "left" },
  content: [{ type: "text", text, styles: {} }],
  children: [],
});

// E09: "Cari kata di komentar, kode, dan awalan kata"
test("words, codes and the beginning of words lead to work items from every page", async ({ page }) => {
  await signIn(page, rafi);
  await send(page, "post", "/projects", { name: "Search results", identifier: "SEA" });
  await send(page, "post", "/projects", { name: "Closed doors", identifier: "SHH", visibility: "private" });
  const create = (project: string, title: string) => send<{ id: string; version: number }>(page, "post", `/projects/${project}/work-items`, { title, priority: "none" });
  await create("SEA", "Zebra crossing on the start page");
  const talk = await create("SEA", "Colors of the season");
  await send(page, "post", `/work-items/${talk.id}/comments`, { body: "Could we show a zebra until <b>the</b> page is there?" });
  const plan = await create("SEA", "Plan for the zoo");
  await send(page, "put", `/documents/work_item/${plan.id}`, { version: 0, schema_version: schemaVersion, content: [paragraph("Every animal gets a page, first the zebras and then the lions.")] });
  await create("SHH", "Zebra surprise");

  await page.goto("/acme-corp/settings/profile");
  await search(page, "zeb pag");
  await expect(hits(page)).toHaveCount(3);
  await expect(hits(page).nth(0)).toContainText("Zebra crossing on the start page");
  await expect(hits(page).nth(1)).toContainText("SEA-3 · Description: “Every animal gets a page, first the zebras");
  await expect(hits(page).nth(2)).toContainText("SEA-2 · Comment: “Could we show a zebra until <b>the</b> page is there?”");
  await expect(hits(page).nth(2).locator("mark")).toHaveText(["zeb", "pag"]);
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("ArrowDown");
  await expect(hits(page).nth(2)).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Enter");
  await expect(heading(page, "Colors of the season")).toBeVisible();
  await expect(palette(page)).toHaveCount(0);

  // A code, also in lower case, and Enter before the answer is there.
  await search(page, "sea-3");
  await page.keyboard.press("Enter");
  await expect(heading(page, "Plan for the zoo")).toBeVisible();

  // The empty field knows both.
  await page.keyboard.press("Control+k");
  const recent = palette(page).getByRole("group", { name: "Recently opened" }).getByRole("option");
  await expect(recent.nth(0)).toContainText("Plan for the zoo");
  await expect(recent.nth(1)).toContainText("Colors of the season");
  await capture(page, "search-empty");

  const [tab] = await Promise.all([page.context().waitForEvent("page"), page.keyboard.press("Control+Enter")]);
  await expect(heading(tab, "Plan for the zoo")).toBeVisible();
  await tab.close();
  await expect(palette(page)).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(palette(page)).toHaveCount(0);

  // REQ-08: a new title is found, and the old one is gone.
  const change = Date.now();
  await send(page, "patch", `/work-items/${plan.id}`, { version: plan.version, title: "Aquarium opening" });
  const old = ((await (await page.request.get(`${api}/work-items/search?search=zoo`)).json()) as { items: unknown[] }).items;
  const now = ((await (await page.request.get(`${api}/work-items/search?search=aquar`)).json()) as { items: { code: string }[] }).items;
  expect(Date.now() - change).toBeLessThan(2000);
  expect([old, now.map(({ code }) => code)]).toEqual([[], ["SEA-3"]]);

  await search(page, "empty st");
  await expect(hits(page).first()).toContainText("mpty");
  await capture(page, "search-results");
  await search(page, "giraffe");
  await expect(palette(page).getByText("Check the spelling, or use fewer words.")).toBeVisible();
  await capture(page, "search-nothing");
  await palette(page).getByRole("button", { name: "Clear search" }).click();
  await expect(field(page)).toBeFocused();
  await expect(field(page)).toHaveValue("");

  await page.route("**/work-items/search?*", (route) => route.fulfill({ status: 500, contentType: "application/problem+json", body: '{"status": 500, "code": "internal", "detail": "Something went wrong on the server."}' }));
  await field(page).fill("lions");
  await expect(palette(page).getByRole("alert")).toBeVisible();
  await capture(page, "search-error");
  await page.unroute("**/work-items/search?*");
  await palette(page).getByRole("button", { name: "Try again" }).click();
  await expect(hits(page)).toHaveCount(1);
});

test("the word that was found is visible next to a long title", async ({ page }) => {
  await signIn(page, rafi);
  const item = await send<{ id: string }>(page, "post", "/projects/SEA/work-items", { title: "A title that is much longer than any row of the search on a phone or on a desktop has room for", priority: "none" });
  await send(page, "post", `/work-items/${item.id}/comments`, { body: "Yesterday we talked for a long time about the hippopotamus and its friends in the river" });
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await page.goto("/acme-corp");
    await search(page, "hippo");
    const mark = hits(page).locator("mark");
    await expect(mark).toHaveText("hippo");
    // What a box around it cuts off does not count.
    const isVisible = await mark.evaluate((element) => {
      const { left, right } = element.getBoundingClientRect();
      for (let box = element.parentElement; box; box = box.parentElement) {
        const around = box.getBoundingClientRect();
        if (left < around.left - 1 || right > around.right + 1) return false;
      }
      return true;
    });
    expect(isVisible, `at ${width} px`).toBe(true);
    await page.screenshot({ path: `test-results/screens/search-long-title-${width}.png` });
  }
});

// E09: "ulangi sebagai Guest"
test("a guest only finds what is shared with them", async ({ page, baseURL }) => {
  await signIn(page, rafi);
  const { items } = await send<{ items: { url: string }[] }>(page, "post", "/invites", { invites: [{ email: "sam@agency.co", role: "guest" }] });
  const guest = await secondBrowser(page, baseURL!);
  const joined = await guest.request.post("/api/v1/auth/register", { data: { token: items[0]!.url.split("/").at(-1)!, name: "Sam Outside", password } });
  expect(joined.ok()).toBe(true);
  await guest.goto("/acme-corp");
  await search(guest, "zebra");
  await expect(palette(guest).getByText("Check the spelling, or use fewer words.")).toBeVisible();

  const people = await (await page.request.get(`${api}/members?search=sam`)).json() as { items: { user_id: string }[] };
  await send(page, "put", `/projects/SEA/members/${people.items[0]!.user_id}`);
  await guest.goto("/acme-corp");
  await search(guest, "zebra");
  await expect(hits(guest)).toHaveCount(3);
  await expect(palette(guest)).not.toContainText("surprise");
  await search(guest, "SHH-1");
  await expect(palette(guest).getByText("Check the spelling, or use fewer words.")).toBeVisible();
  await guest.context().close();

  await page.goto("/acme-corp");
  await search(page, "SHH-1");
  await expect(hits(page)).toHaveCount(1);
});

test("a phone has the search in both bars", async ({ page }) => {
  await signIn(page, rafi);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/acme-corp/projects");
  for (const button of [page.getByRole("banner").getByRole("button", { name: "Search", exact: true }), page.getByRole("navigation", { name: "Main" }).getByRole("button", { name: "Search", exact: true })]) {
    await button.click();
    await expect(field(page)).toBeFocused();
    await palette(page).getByRole("button", { name: "Close" }).click();
    await expect(palette(page)).toHaveCount(0);
  }
});
