import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const cssPath = path.resolve(__dirname, "..", "dist", "legacy", "styles.css");
const css = fs.readFileSync(cssPath, "utf8");

const forbidden = [
  { name: "CSS Grid (display: grid)", re: /display\s*:\s*grid/i },
  { name: "CSS Grid (grid-template)", re: /grid-template/i },
  { name: "aspect-ratio", re: /aspect-ratio\s*:/i },
  { name: "backdrop-filter", re: /backdrop-filter\s*:/i },
];

let failed = false;
for (const rule of forbidden) {
  if (rule.re.test(css)) {
    console.error(`FAIL: legacy CSS contains forbidden feature: ${rule.name}`);
    failed = true;
  }
}
if (failed) {
  process.exit(1);
}
console.log("PASS: legacy CSS invariant check clean (no Grid, no aspect-ratio, no backdrop-filter)");
