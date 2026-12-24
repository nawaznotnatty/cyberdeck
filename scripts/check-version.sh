#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

EXPECTED_TAG=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --tag)
      if [[ $# -lt 2 ]]; then
        echo "FAIL: --tag requires a value (e.g. v1.2.0)" >&2
        exit 1
      fi
      EXPECTED_TAG="$2"
      shift 2
      ;;
    *)
      echo "Usage: $0 [--tag vX.Y.Z]" >&2
      exit 1
      ;;
  esac
done

python3 - "$EXPECTED_TAG" <<'PY'
import json
import pathlib
import re
import sys
import xml.etree.ElementTree as ET

expected_tag = sys.argv[1]
errors = []

def extract_regex(path, pattern, label):
    text = pathlib.Path(path).read_text(encoding="utf-8")
    m = re.search(pattern, text)
    if not m:
        errors.append(f"{path}: missing {label}")
        return None
    return m.group(1)

host_ver = extract_regex(
    "cmd/cyberdeck/main.go",
    r'(?m)^var\s+version\s*=\s*"([^"]+)"',
    'var version = "..."',
)
sat_ver = extract_regex(
    "cmd/cyberdeck-satellite/main.go",
    r'(?m)^var\s+version\s*=\s*"([^"]+)"',
    'var version = "..."',
)

# Ensure MCP serverInfo never regresses to a hardcoded SemVer literal.
mcp_text = pathlib.Path("internal/mcp/server.go").read_text(encoding="utf-8")
if re.search(r'"version":\s*"\d+\.\d+\.\d+"', mcp_text):
    errors.append("internal/mcp/server.go: hardcoded SemVer literal detected; use s.version")

# Check Windows PE metadata (winres.json).
winres = json.loads(pathlib.Path("cmd/cyberdeck/winres/winres.json").read_text(encoding="utf-8"))
win_manifest = winres["RT_MANIFEST"]["#1"]["0409"]["identity"]["version"]
win_fixed_file = winres["RT_VERSION"]["#1"]["0000"]["fixed"]["file_version"]
win_fixed_prod = winres["RT_VERSION"]["#1"]["0000"]["fixed"]["product_version"]
win_info_file = winres["RT_VERSION"]["#1"]["0000"]["info"]["0409"]["FileVersion"]
win_info_prod = winres["RT_VERSION"]["#1"]["0000"]["info"]["0409"]["ProductVersion"]

# Check web package metadata.
pkg = json.loads(pathlib.Path("web/package.json").read_text(encoding="utf-8"))
pkg_ver = pkg.get("version")
lock = json.loads(pathlib.Path("web/package-lock.json").read_text(encoding="utf-8"))
lock_ver = lock.get("version")
lock_root_ver = lock.get("packages", {}).get("", {}).get("version")

# Check Android manifest and F-Droid changelog.
android_ns = "{http://schemas.android.com/apk/res/android}"
manifest_root = ET.parse("clients/android/AndroidManifest.xml").getroot()
android_ver = manifest_root.attrib.get(android_ns + "versionName")
android_code = manifest_root.attrib.get(android_ns + "versionCode")

if not android_code or not android_code.isdigit():
    errors.append(f"clients/android/AndroidManifest.xml: invalid versionCode={android_code!r}")
else:
    cl_path = pathlib.Path(f"clients/android/fastlane/metadata/android/en-US/changelogs/{android_code}.txt")
    if not cl_path.exists():
        errors.append(f"missing Android changelog for versionCode {android_code}: {cl_path}")
    else:
        cl_text = cl_path.read_text(encoding="utf-8").strip()
        if not cl_text:
            errors.append(f"{cl_path}: empty changelog")
        if len(cl_text) > 500:
            errors.append(f"{cl_path}: {len(cl_text)} chars exceeds F-Droid 500-char limit")

# Determine canonical version.
canonical = host_ver
if expected_tag:
    m = re.fullmatch(r"v(\d+\.\d+\.\d+)(?:-[0-9A-Za-z.-]+)?", expected_tag)
    if not m:
        errors.append(f"tag {expected_tag!r} is not valid SemVer (expected vX.Y.Z or vX.Y.Z-pre)")
    else:
        canonical = m.group(1)
        changelog_path = pathlib.Path("CHANGELOG.md")
        if not changelog_path.exists():
            errors.append("CHANGELOG.md is missing")
        else:
            cl = changelog_path.read_text(encoding="utf-8")
            if f"## [{canonical}]" not in cl:
                errors.append(f"CHANGELOG.md: missing section '## [{canonical}]' for tag {expected_tag}")

if not canonical or not re.fullmatch(r"\d+\.\d+\.\d+", canonical):
    errors.append(f"canonical version {canonical!r} is not valid X.Y.Z SemVer")
else:
    expected_quad = f"{canonical}.0"
    checks = {
        "cmd/cyberdeck/main.go": (host_ver, canonical),
        "cmd/cyberdeck-satellite/main.go": (sat_ver, canonical),
        "cmd/cyberdeck/winres/winres.json (manifest)": (win_manifest, expected_quad),
        "cmd/cyberdeck/winres/winres.json (fixed.file_version)": (win_fixed_file, expected_quad),
        "cmd/cyberdeck/winres/winres.json (fixed.product_version)": (win_fixed_prod, expected_quad),
        "cmd/cyberdeck/winres/winres.json (info.FileVersion)": (win_info_file, canonical),
        "cmd/cyberdeck/winres/winres.json (info.ProductVersion)": (win_info_prod, canonical),
        "web/package.json": (pkg_ver, canonical),
        "web/package-lock.json": (lock_ver, canonical),
        "web/package-lock.json (packages[''])": (lock_root_ver, canonical),
        "clients/android/AndroidManifest.xml (versionName)": (android_ver, canonical),
    }
    for label, (actual, want) in checks.items():
        if actual != want:
            errors.append(f"{label}: expected {want!r}, got {actual!r}")

if errors:
    print("FAIL: version consistency check failed:", file=sys.stderr)
    for err in errors:
        print(f"  - {err}", file=sys.stderr)
    sys.exit(1)

if expected_tag:
    print(f"PASS: version metadata and CHANGELOG match tag {expected_tag} ({canonical}, Android versionCode={android_code})")
else:
    print(f"PASS: all version metadata synchronized at {canonical} (Android versionCode={android_code})")
PY
