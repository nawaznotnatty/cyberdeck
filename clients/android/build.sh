#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT"

ANDROID_HOME="${ANDROID_HOME:-/opt/android-sdk}"
ANDROID_JAR="${ANDROID_HOME}/platforms/android-35/android.jar"
BUILD_TOOLS="${ANDROID_HOME}/build-tools/35.0.0"
OUT="$ROOT/build"
rm -rf "$OUT"
mkdir -p "$OUT/classes" "$OUT/gen" "$OUT/dex" "$ROOT/res/mipmap-xxhdpi"

# Generate crisp N-Dot C-arc + crimson live dot launcher icon (no proprietary blobs).
python3 - <<'PY'
import math, struct, zlib
w = h = 96
buf = [[(10, 10, 10, 255) for _ in range(w)] for _ in range(h)]
for y in range(h):
    for x in range(w):
        if x < 2 or y < 2 or x >= w - 2 or y >= h - 2:
            buf[y][x] = (42, 42, 42, 255)
def fill_dot(cx, cy, r, col):
    r2 = r * r
    for y in range(max(0, int(cy - r - 1)), min(h, int(cy + r + 2))):
        for x in range(max(0, int(cx - r - 1)), min(w, int(cx + r + 2))):
            dx, dy = x + 0.5 - cx, y + 0.5 - cy
            if dx * dx + dy * dy <= r2:
                buf[y][x] = col
cx = cy = w / 2.0
rad = 28.0
for i in range(13):
    ang = math.radians(42.0 + (318.0 - 42.0) * (i / 12.0))
    fill_dot(cx + math.cos(ang) * rad, cy + math.sin(ang) * rad, 4.4, (244, 244, 244, 255))
fill_dot(cx + rad * 0.22, cy, 7.6, (215, 25, 33, 255))
rows = []
for y in range(h):
    row = bytearray([0])
    for x in range(w):
        row.extend(buf[y][x])
    rows.append(bytes(row))
raw = b"".join(rows)
def chunk(t, d):
    return struct.pack("!I", len(d)) + t + d + struct.pack("!I", zlib.crc32(t + d) & 0xffffffff)
png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack("!IIBBBBB", w, h, 8, 6, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b"")
open("res/mipmap-xxhdpi/ic_launcher.png", "wb").write(png)
PY

"${BUILD_TOOLS}/aapt2" compile --dir res -o "$OUT/res.zip"
"${BUILD_TOOLS}/aapt2" link \
  -I "$ANDROID_JAR" \
  --manifest AndroidManifest.xml \
  --java "$OUT/gen" \
  -o "$OUT/unsigned.apk" \
  "$OUT/res.zip"

find src "$OUT/gen" -name '*.java' > "$OUT/sources.txt"
javac -source 8 -target 8 -bootclasspath "$ANDROID_JAR" -classpath "$ANDROID_JAR" -d "$OUT/classes" @"$OUT/sources.txt"

mapfile -t CLASS_FILES < <(find "$OUT/classes" -name '*.class')
"${BUILD_TOOLS}/d8" --min-api 19 --lib "$ANDROID_JAR" --output "$OUT/dex" "${CLASS_FILES[@]}"
(cd "$OUT/dex" && zip -q "$OUT/unsigned.apk" classes.dex)

"${BUILD_TOOLS}/zipalign" -f -p 4 "$OUT/unsigned.apk" "$OUT/aligned.apk"

# Support persistent release keystore via env vars; fall back to debug keystore for local builds.
if [[ -n "${KEYSTORE_PATH:-}" ]]; then
  if [[ ! -f "$KEYSTORE_PATH" ]]; then
    echo "ERROR: KEYSTORE_PATH=${KEYSTORE_PATH} does not exist"
    exit 1
  fi
  if [[ -z "${KEYSTORE_PASS:-}" || -z "${KEY_ALIAS:-}" ]]; then
    echo "ERROR: KEYSTORE_PASS and KEY_ALIAS are required when KEYSTORE_PATH is set"
    exit 1
  fi
  KS_FILE="$KEYSTORE_PATH"
  KS_PASS="$KEYSTORE_PASS"
  KS_ALIAS="$KEY_ALIAS"
  KS_KEY_PASS="${KEY_PASS:-$KEYSTORE_PASS}"
  SIGN_MODE="release"
else
  KS_CACHE_DIR="${XDG_CACHE_HOME:-$HOME/.cache}/cyberdeck"
  mkdir -p "$KS_CACHE_DIR"
  chmod 700 "$KS_CACHE_DIR"
  KS_FILE="$KS_CACHE_DIR/debug.keystore"
  KS_PASS="android"
  KS_ALIAS="cyberdeck"
  KS_KEY_PASS="android"
  SIGN_MODE="debug"
  if [[ ! -f "$KS_FILE" ]]; then
    keytool -genkeypair -v -keystore "$KS_FILE" -storepass "$KS_PASS" -alias "$KS_ALIAS" \
      -keypass "$KS_KEY_PASS" -keyalg RSA -keysize 2048 -validity 3650 \
      -dname "CN=Cyberdeck Kiosk,O=Cyberdeck,C=US" >/dev/null
  fi
fi

KS_PASS="$KS_PASS" KS_KEY_PASS="$KS_KEY_PASS" "${BUILD_TOOLS}/apksigner" sign \
  --ks "$KS_FILE" --ks-key-alias "$KS_ALIAS" \
  --ks-pass "env:KS_PASS" --key-pass "env:KS_KEY_PASS" \
  --out "$ROOT/cyberdeck-kiosk.apk" "$OUT/aligned.apk"

echo "Built signed (${SIGN_MODE}) APK: $ROOT/cyberdeck-kiosk.apk"
ls -lh "$ROOT/cyberdeck-kiosk.apk"
