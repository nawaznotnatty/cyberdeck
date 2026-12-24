import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const cssPath = path.resolve(__dirname, "..", "dist", "legacy", "styles.css");
const rawCss = fs.readFileSync(cssPath, "utf8");
const css = rawCss.replace(/\/\*[\s\S]*?\*\//g, "");

const forbidden = [
  { name: "CSS Grid (display: grid)", re: /display\s*:\s*grid/i },
  { name: "CSS Grid (display: inline-grid)", re: /display\s*:\s*inline-grid/i },
  { name: "CSS Grid (grid-template)", re: /grid-template/i },
  { name: "CSS Grid (grid-column)", re: /grid-column/i },
  { name: "CSS Grid (grid-row)", re: /grid-row/i },
  { name: "gap property", re: /(^|[\s;{])(row-|column-)?gap\s*:/i },
  { name: "CSS custom property var(--...)", re: /var\s*\(\s*--/i },
  { name: "position: sticky", re: /position\s*:\s*sticky/i },
  { name: "object-fit", re: /object-fit\s*:/i },
  { name: "clamp()", re: /clamp\s*\(/i },
  { name: "linear-gradient()", re: /linear-gradient\s*\(/i },
  { name: "radial-gradient()", re: /radial-gradient\s*\(/i },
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
console.log("PASS: legacy CSS invariant check clean (ES5/legacy CSS rules satisfied)");
