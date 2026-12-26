import type { ListedPage } from "../../api/client";

/** What the screens show for a page without a title. */
export const untitled = "Untitled";

export type Branch = { page: ListedPage; children: Branch[] };

/** Where a page goes: below another one or at the top of the project, and there after another one, first, or at the end. */
export type Spot = { parent?: string | undefined; after?: string; first?: true };

/** As the server compares them. */
const order = (a: ListedPage, b: ListedPage) => {
  const [one, other] = a.position === b.position ? [a.id, b.id] : [a.position, b.position];
  return one < other ? -1 : one > other ? 1 : 0;
};

/** The pages in their places. One whose parent is not there stands at the top. */
export function treeOf(pages: ListedPage[]): Branch[] {
  const branches = new Map(pages.toSorted(order).map((page): [string, Branch] => [page.id, { page, children: [] }]));
  const top: Branch[] = [];
  for (const branch of branches.values()) (branches.get(branch.page.parent_id ?? "")?.children ?? top).push(branch);
  return top;
}

/** The tree from the top to the bottom, with the depth of each page. */
export const flat = (branches: Branch[], level = 0): { branch: Branch; level: number }[] => branches.flatMap((branch) => [{ branch, level }, ...flat(branch.children, level + 1)]);

/** Everything that a page is below, from the top on. */
export function pathOf(pages: ListedPage[], id: string): ListedPage[] {
  const byId = new Map(pages.map((page) => [page.id, page]));
  const path: ListedPage[] = [];
  for (let next = byId.get(byId.get(id)?.parent_id ?? ""); next && !path.includes(next); next = byId.get(next.parent_id ?? "")) path.unshift(next);
  return path;
}

export const find = (branches: Branch[], id: string): Branch | undefined => flat(branches).find(({ branch }) => branch.page.id === id)?.branch;

/** The page and everything below it, which goes along when it moves. */
export const family = (branch: Branch | undefined): ReadonlySet<string> => new Set(branch ? flat([branch]).map((one) => one.branch.page.id) : []);

/** The pages below the same one, in their order. */
export const below = (branches: Branch[], parent: string | undefined): Branch[] => (parent === undefined ? branches : (find(branches, parent)?.children ?? []));

/** Where somebody lets a page go: above, below or on another one, or above the first one inside it. */
export type Where = "before" | "inside" | "first" | "after";

/** The place in the tree that this means. */
export function spotAt(branches: Branch[], moved: string, target: string, where: Where): Spot | undefined {
  if (family(find(branches, moved)).has(target)) return undefined;
  if (where === "inside") return { parent: target };
  if (where === "first") return { parent: target, first: true };
  const parent = find(branches, target)?.page.parent_id;
  if (where === "after") return { parent, after: target };
  const others = below(branches, parent).filter(({ page }) => page.id !== moved);
  const before = others[others.findIndex(({ page }) => page.id === target) - 1];
  return before ? { parent, after: before.page.id } : { parent, first: true };
}

export type Direction = "up" | "down" | "in" | "out";

/** Where one step with the keyboard leads: past a neighbor, into the one above it, or out of the page that it is below. */
export function step(branches: Branch[], id: string, direction: Direction): Spot | undefined {
  const parent = find(branches, id)?.page.parent_id;
  const row = below(branches, parent);
  const at = row.findIndex(({ page }) => page.id === id);
  const neighbor = (n: number) => row[n]?.page.id;
  switch (direction) {
    case "up":
      if (at < 1) return undefined;
      return at === 1 ? { parent, first: true } : { parent, after: neighbor(at - 2)! };
    case "down":
      return at === -1 || at === row.length - 1 ? undefined : { parent, after: neighbor(at + 1)! };
    case "in":
      return at < 1 ? undefined : { parent: neighbor(at - 1)! };
    case "out":
      return parent === undefined ? undefined : { parent: find(branches, parent)?.page.parent_id, after: parent };
  }
}

/** The pages with these words in their titles. */
export function matching(pages: ListedPage[], search: string): ListedPage[] {
  const wanted = search.toLowerCase();
  return pages.filter(({ title }) => (title || untitled).toLowerCase().includes(wanted));
}
