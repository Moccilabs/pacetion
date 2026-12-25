// Fails when a package has a GPL or AGPL license, or none at all (AD-7).
import { readFileSync } from "node:fs";

const lockfiles = process.argv.slice(2);
const copyleft = /\bA?GPL\b/i; // does not match LGPL
let checked = 0;
let failed = false;

for (const file of lockfiles) {
  for (const [path, info] of Object.entries(JSON.parse(readFileSync(file, "utf8")).packages)) {
    // Our own packages, which are in this repository.
    if (path === "" || path.startsWith("../") || info.link) continue;
    checked++;
    // "(MIT OR GPL-3.0)" leaves the choice to us, "MIT AND GPL-3.0" does not.
    const choices = String(info.license ?? "UNKNOWN").replace(/[()]/g, "").split(/\s+OR\s+/i);
    if (choices.every((license) => license === "UNKNOWN" || copyleft.test(license))) {
      console.error(`${file}: ${path} has license ${info.license ?? "(none)"}`);
      failed = true;
    }
  }
}

if (checked === 0) {
  console.error("no packages checked: pass the paths of package-lock.json files");
  failed = true;
}
console.log(`${checked} package licenses checked`);
process.exit(failed ? 1 : 0);
