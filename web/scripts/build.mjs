import { build, transform } from "esbuild";
import babel from "@babel/core";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webRoot = path.resolve(__dirname, "..");
const distDir = path.join(webRoot, "dist");
const goStaticDir = path.resolve(webRoot, "..", "internal", "transport", "static");

function ensureDir(dir) {
  fs.mkdirSync(dir, { recursive: true });
}

function cleanDir(dir) {
  if (fs.existsSync(dir)) {
    fs.rmSync(dir, { recursive: true, force: true });
  }
  ensureDir(dir);
}

async function minifyCSS(srcPath, destPath) {
  const css = fs.readFileSync(srcPath, "utf8");
  const result = await transform(css, { loader: "css", minify: true });
  fs.writeFileSync(destPath, result.code, "utf8");
}

cleanDir(distDir);
ensureDir(path.join(distDir, "app"));
ensureDir(path.join(distDir, "legacy"));

// 1. Build modern ES2020+ bundle (/app/)
await build({
  entryPoints: [path.join(webRoot, "modern", "app.ts")],
  bundle: true,
  minify: true,
  format: "iife",
  target: ["es2020"],
  outfile: path.join(distDir, "app", "app.js"),
});
fs.copyFileSync(path.join(webRoot, "modern", "index.html"), path.join(distDir, "app", "index.html"));
await minifyCSS(path.join(webRoot, "modern", "styles.css"), path.join(distDir, "app", "styles.css"));
const faviconSrc = path.resolve(webRoot, "..", "assets", "brand", "favicon.svg");
if (fs.existsSync(faviconSrc)) {
  fs.copyFileSync(faviconSrc, path.join(distDir, "app", "favicon.svg"));
}

// 2. Bundle legacy entry as classic IIFE, then strictly downlevel to ES5 via Babel preset-env (sourceType: "script")
const legacyBundle = await build({
  entryPoints: [path.join(webRoot, "legacy", "legacy.ts")],
  bundle: true,
  write: false,
  format: "iife",
  target: ["es2015"],
});

const rawLegacyCode = legacyBundle.outputFiles[0].text;
const babelResult = await babel.transformAsync(rawLegacyCode, {
  filename: "legacy.js",
  sourceType: "script",
  compact: true,
  minified: true,
  comments: false,
  presets: [
    [
      "@babel/preset-env",
      {
        targets: {
          chrome: "30",
          ios: "9",
          safari: "9",
        },
        useBuiltIns: false,
        modules: false,
        exclude: ["transform-typeof-symbol"],
      },
    ],
  ],
});

if (!babelResult || !babelResult.code) {
  throw new Error("Babel ES5 transform returned empty output");
}

fs.writeFileSync(path.join(distDir, "legacy", "legacy.js"), babelResult.code, "utf8");
fs.copyFileSync(path.join(webRoot, "legacy", "index.html"), path.join(distDir, "legacy", "index.html"));
await minifyCSS(path.join(webRoot, "legacy", "styles.css"), path.join(distDir, "legacy", "styles.css"));
if (fs.existsSync(faviconSrc)) {
  fs.copyFileSync(faviconSrc, path.join(distDir, "legacy", "favicon.svg"));
}

// 3. Copy built assets into internal/transport/static/ for //go:embed
// Clean only app/ and legacy/ subdirectories so .gitkeep is preserved without ENOTEMPTY races.
ensureDir(goStaticDir);
cleanDir(path.join(goStaticDir, "app"));
cleanDir(path.join(goStaticDir, "legacy"));
if (!fs.existsSync(path.join(goStaticDir, ".gitkeep"))) {
  fs.writeFileSync(path.join(goStaticDir, ".gitkeep"), "", "utf8");
}
fs.cpSync(path.join(distDir, "app"), path.join(goStaticDir, "app"), { recursive: true });
fs.cpSync(path.join(distDir, "legacy"), path.join(goStaticDir, "legacy"), { recursive: true });

console.log("Built modern (/app/) + strict ES5 legacy (/legacy/) and synced to internal/transport/static/");
