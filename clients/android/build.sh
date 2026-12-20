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

# Generate crisp monochrome obsidian + crimson dot launcher icon (no proprietary blobs).
python3 - <<'PY'
import struct, zlib
w = h = 96
rows = []
for y in range(h):
    row = bytearray([0])
    for x in range(w):
        if x < 2 or y < 2 or x >= w-2 or y >= h-2:
            r, g, b, a = 42, 42, 42, 255
        else:
            dx, dy = x - w//2, y - h//2
            if dx*dx + dy*dy <= 20*20:
                r, g, b, a = 215, 25, 33, 255
            else:
                r, g, b, a = 10, 10, 10, 255
        row.extend([r, g, b, a])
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

"${BUILD_TOOLS}/d8" --min-api 19 --lib "$ANDROID_JAR" --output "$OUT/dex" $(find "$OUT/classes" -name '*.class')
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
  KS_FILE="$OUT/debug.keystore"
  KS_PASS="android"
  KS_ALIAS="cyberdeck"
  KS_KEY_PASS="android"
  SIGN_MODE="debug"
  if [[ ! -f "$KS_FILE" ]]; then
    keytool -genkeypair -v -keystore "$KS_FILE" -storepass "$KS_PASS" -alias "$KS_ALIAS" \
      -keypass "$KS_KEY_PASS" -keyalg RSA -keysize 2048 -validity 3650 \
      -dname "CN=Cyberdeck Kiosk,O=Cyberdeck,C=US" >/dev/null 2>&1
  fi
fi

"${BUILD_TOOLS}/apksigner" sign \
  --ks "$KS_FILE" --ks-key-alias "$KS_ALIAS" \
  --ks-pass "pass:${KS_PASS}" --key-pass "pass:${KS_KEY_PASS}" \
  --out "$ROOT/cyberdeck-kiosk.apk" "$OUT/aligned.apk"

echo "Built signed (${SIGN_MODE}) APK: $ROOT/cyberdeck-kiosk.apk"
ls -lh "$ROOT/cyberdeck-kiosk.apk"
