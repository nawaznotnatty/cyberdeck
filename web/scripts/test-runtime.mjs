import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { build } from "esbuild";

const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "cyberdeck-web-test-"));
const outFile = path.join(tmpDir, "runtime.test.mjs");

try {
  await build({
    entryPoints: ["tests/runtime.test.ts"],
    bundle: true,
    platform: "node",
    format: "esm",
    target: ["node20"],
    outfile: outFile,
  });

  const res = spawnSync(process.execPath, ["--test", outFile], {
    stdio: "inherit",
  });
  process.exitCode = res.status ?? 1;
} finally {
  fs.rmSync(tmpDir, { recursive: true, force: true });
}
