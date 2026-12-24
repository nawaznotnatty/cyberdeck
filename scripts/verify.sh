#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "==> [1/6] Invariant & Banned-Artifact Audit"
BAD_WS="gorilla""/websocket"
BAD_DRV="WinRing""0"
BAD_PACK="up""x"

AUDIT_PATHS=()
for p in cmd internal web clients go.mod go.sum .goreleaser.yml .github; do
  if [[ -e "$p" ]]; then
    AUDIT_PATHS+=("$p")
  fi
done

if [[ ${#AUDIT_PATHS[@]} -gt 0 ]]; then
  if grep -rnE --exclude-dir=node_modules --exclude-dir=dist --exclude-dir=build "$BAD_WS" "${AUDIT_PATHS[@]}"; then
    echo "FAIL: banned dependency $BAD_WS detected"
    exit 1
  fi
  if grep -rniE --exclude-dir=node_modules --exclude-dir=dist --exclude-dir=build "$BAD_DRV" "${AUDIT_PATHS[@]}"; then
    echo "FAIL: banned driver reference $BAD_DRV detected"
    exit 1
  fi
fi

for cfg in .goreleaser.yml .github/workflows/release.yml .github/workflows/ci.yml scripts clients; do
  if [[ -e "$cfg" ]]; then
    if grep -rniE --exclude-dir=node_modules --exclude-dir=dist --exclude-dir=build --exclude='*.apk' --exclude='*.idsig' --exclude='*.png' "\\b${BAD_PACK}\\b" "$cfg"; then
      echo "FAIL: banned compressor $BAD_PACK detected in $cfg"
      exit 1
    fi
  fi
done
echo "PASS: invariant audit clean"

if [[ -f scripts/check-version.sh ]]; then
  bash scripts/check-version.sh
fi

echo "==> [2/6] Web Type-Check, Build & ES5 Gate"
if [[ -f web/package.json && -d web/node_modules ]]; then
  npm --prefix web run verify
elif [[ -f web/package.json ]]; then
  echo "FAIL: web/package.json exists but web/node_modules is missing; run npm --prefix web install"
  exit 1
else
  echo "SKIP: web/ not initialized yet"
fi

echo "==> [3/6] Go Vet"
go vet ./cmd/... ./internal/...

echo "==> [4/6] Go Test (with -race)"
export CYBERDECK_REQUIRE_EMBEDDED_WEB=1
go test -race -count=1 ./cmd/... ./internal/...

echo "==> [5/6] CGO_ENABLED=0 Cross-Compilation Matrix"
BUILD_TMP="$(mktemp -d)"
trap 'rm -rf "$BUILD_TMP"' EXIT

TARGETS=(
  "linux/amd64"
  "linux/arm64"
  "windows/amd64"
  "windows/arm64"
  "darwin/amd64"
  "darwin/arm64"
)

for target in "${TARGETS[@]}"; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  EXT=""
  TAGS=()
  if [[ "$GOOS" == "windows" ]]; then
    EXT=".exe"
  elif [[ "$GOOS" == "linux" ]]; then
    TAGS=(-tags osusergo,netgo)
  fi
  OUT="$BUILD_TMP/cyberdeck-${GOOS}-${GOARCH}${EXT}"
  echo "  building ${target}..."
  CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" go build "${TAGS[@]}" -o "$OUT" ./cmd/cyberdeck
done

if [[ -d cmd/cyberdeck-satellite ]]; then
  echo "  building satellite linux/arm (GOARM=7)..."
  CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -tags osusergo,netgo -o "$BUILD_TMP/cyberdeck-satellite-linux-armv7" ./cmd/cyberdeck-satellite
  echo "  building satellite linux/arm64..."
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags osusergo,netgo -o "$BUILD_TMP/cyberdeck-satellite-linux-arm64" ./cmd/cyberdeck-satellite
fi
echo "PASS: cross-compilation matrix succeeded"

echo "==> [6/6] Live End-to-End Smoke Test"
if [[ -x scripts/smoke_e2e.sh ]]; then
  ./scripts/smoke_e2e.sh "$BUILD_TMP/cyberdeck-linux-amd64"
else
  echo "SKIP: scripts/smoke_e2e.sh not added yet"
fi

if command -v javac >/dev/null 2>&1 && command -v java >/dev/null 2>&1; then
  echo "==> [Android Helper Unit Tests]"
  JAVA_TMP="$(mktemp -d)"
  javac -d "$JAVA_TMP" \
    clients/android/src/io/cyberdeck/kiosk/OriginPin.java \
    clients/android/src/io/cyberdeck/kiosk/DiscoveredHost.java \
    clients/android/src/io/cyberdeck/kiosk/KioskGesture.java \
    clients/android/src/io/cyberdeck/kiosk/ProfileList.java \
    clients/android/tests/OriginPinTest.java \
    clients/android/tests/KioskHelpersTest.java
  java -cp "$JAVA_TMP" io.cyberdeck.kiosk.OriginPinTest
  java -cp "$JAVA_TMP" io.cyberdeck.kiosk.KioskHelpersTest
  rm -rf "$JAVA_TMP"
fi

echo "=== ALL CYBERDECK VERIFICATION GATES PASSED ==="
