import { expect, test } from "vitest";

// AD-7: the core builds without the paid code, so only paid.ts may know of it.
const sources = import.meta.glob<string>(["./**/*.ts", "./**/*.tsx"], { eager: true, query: "?raw", import: "default" });

/** The modules that a file names: in imports, exports, import() and import.meta.glob(). */
const named = (source: string) => [...source.matchAll(/(?:\bfrom|\bimport|\bimport\(|\bglob(?:<[^>]*>)?\(\[?)\s*["'`]([^"'`]+)["'`]/g)].map((match) => match[1]!);

const leadsToPaidCode = (file: string, target: string) => {
  if (!target.startsWith(".")) return /(^|\/)ee(\/|$)/.test(target);
  const { pathname } = new URL(target, new URL(file, "file:///src/"));
  return /^\/src\/ee(\/|$)/.test(pathname);
};

test("only one file of the core imports paid code", () => {
  const core = Object.entries(sources).filter(([file]) => !file.startsWith("./ee/"));
  expect(core.length).toBeGreaterThan(50);
  const importing = core.filter(([file, source]) => named(source).some((target) => leadsToPaidCode(file, target))).map(([file]) => file);
  expect(importing).toEqual(["./paid.ts"]);
});

test.each([
  ['import { paid } from "./ee/index";', "./main.tsx", true],
  ['import "../ee/x.css";', "./screens/a.tsx", true],
  ['const x = await import("../../ee/license");', "./screens/settings/a.tsx", true],
  ['export * from "./ee";', "./main.tsx", true],
  ['import x from "/src/ee/license";', "./main.tsx", true],
  ['import { x } from "../see/ee-y";', "./screens/a.tsx", false],
  ['import { x } from "./ee/y";', "./screens/a.tsx", false],
])("%s in %s: %s", (source, file, found) => {
  expect(named(source).some((target) => leadsToPaidCode(file, target))).toBe(found);
});
