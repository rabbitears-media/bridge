// Fails when src/lucide-icons.gen.ts is stale against lucide-icons.json; with --unused, also
// when a listed icon is referenced nowhere in src. tsc catches references to unlisted icons.
import { readdirSync, readFileSync } from "node:fs";
import { LUCIDE_ICONS, LUCIDE_VERSION } from "../src/lucide-icons.gen.ts";

export type List = { version: string; icons: string[] };

export function problems(
  list: List,
  generated: { version: string; icons: string[] },
  sources: string[],
  unused: boolean,
): string[] {
  const out: string[] = [];
  const sorted = [...new Set(list.icons)].sort();
  if (sorted.join() !== list.icons.join())
    out.push("lucide-icons.json: icons not sorted and unique");
  if (generated.version !== list.version) out.push(`generated from Lucide ${generated.version}`);
  for (const name of list.icons) {
    if (!generated.icons.includes(name)) out.push(`${name}: listed but not generated`);
    if (unused && !sources.some((s) => s.includes(`"${name}"`))) out.push(`${name}: unused`);
  }
  for (const name of generated.icons) {
    if (!list.icons.includes(name)) out.push(`${name}: generated but not listed`);
  }
  return out;
}

if (import.meta.main) {
  const root = new URL("../", import.meta.url);
  const list: List = JSON.parse(readFileSync(new URL("lucide-icons.json", root), "utf8"));
  const src = new URL("src/", root);
  const sources = readdirSync(src, { recursive: true, encoding: "utf8" })
    .filter((f) => /\.tsx?$/.test(f) && !/\.(gen|test)\.tsx?$/.test(f))
    .map((f) => readFileSync(new URL(f, src), "utf8"));
  const found = problems(
    list,
    { version: LUCIDE_VERSION, icons: Object.keys(LUCIDE_ICONS) },
    sources,
    process.argv.includes("--unused"),
  );
  for (const p of found) console.error(p);
  if (found.length) {
    console.error("run make icons, or fix lucide-icons.json");
    process.exit(1);
  }
}
