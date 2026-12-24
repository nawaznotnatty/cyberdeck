#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

usage() {
  cat <<'EOF'
Usage: scripts/build-appimage.sh [options]

Build a Linux AppImage wrapping the static Pure-Go (CGO_ENABLED=0) cyberdeck binary.

Options:
  --arch <amd64|arm64>     Target Go architecture (default: host arch)
  --version <X.Y.Z>        Version string (default: read from cmd/cyberdeck/main.go)
  --output-dir <dir>       Output directory (default: dist)
  --binary <path>          Use a prebuilt Linux binary instead of compiling
  --appimagetool <path>    Path to appimagetool binary (default: auto-detect or download)
  -h, --help               Show this help
EOF
}

ARCH=""
VERSION=""
OUTPUT_DIR="dist"
PREBUILT_BIN=""
APPIMAGETOOL=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch)
      ARCH="${2:-}"
      shift 2
      ;;
    --version)
      VERSION="${2:-}"
      shift 2
      ;;
    --output-dir)
      OUTPUT_DIR="${2:-}"
      shift 2
      ;;
    --binary)
      PREBUILT_BIN="${2:-}"
      shift 2
      ;;
    --appimagetool)
      APPIMAGETOOL="${2:-}"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if [[ -z "$ARCH" ]]; then
  case "$(uname -m)" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *)
      echo "ERROR: unsupported host architecture: $(uname -m)" >&2
      exit 1
      ;;
  esac
fi

case "$ARCH" in
  amd64) APPIMAGE_ARCH="x86_64" ;;
  arm64) APPIMAGE_ARCH="aarch64" ;;
  *)
    echo "ERROR: --arch must be amd64 or arm64 (got: $ARCH)" >&2
    exit 1
    ;;
esac

if [[ -z "$VERSION" ]]; then
  VERSION="$(sed -n 's/^var[[:space:]]\+version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' cmd/cyberdeck/main.go | head -n1)"
fi
if [[ -z "$VERSION" ]]; then
  echo "ERROR: could not determine version from cmd/cyberdeck/main.go" >&2
  exit 1
fi

HOST_ARCH="$(uname -m)"
case "$HOST_ARCH" in
  x86_64|amd64) TOOL_ARCH="x86_64" ;;
  aarch64|arm64) TOOL_ARCH="aarch64" ;;
  *)
    echo "ERROR: unsupported host architecture for appimagetool: $HOST_ARCH" >&2
    exit 1
    ;;
esac

WORK_DIR="$(mktemp -d)"
cleanup() {
  rm -rf "$WORK_DIR"
}
trap cleanup EXIT

APPDIR="$WORK_DIR/Cyberdeck.AppDir"
mkdir -p \
  "$OUTPUT_DIR" \
  "$APPDIR/usr/bin" \
  "$APPDIR/usr/share/applications" \
  "$APPDIR/usr/share/icons/hicolor/256x256/apps" \
  "$APPDIR/usr/share/icons/hicolor/512x512/apps" \
  "$APPDIR/usr/share/icons/hicolor/scalable/apps" \
  "$APPDIR/usr/share/metainfo"

if [[ -n "$PREBUILT_BIN" ]]; then
  if [[ ! -f "$PREBUILT_BIN" ]]; then
    echo "ERROR: prebuilt binary not found: $PREBUILT_BIN" >&2
    exit 1
  fi
  echo "==> Using prebuilt binary: $PREBUILT_BIN"
  cp "$PREBUILT_BIN" "$APPDIR/usr/bin/cyberdeck"
else
  if [[ ! -d internal/transport/static/app || ! -d internal/transport/static/legacy ]]; then
    echo "==> Building embedded web assets"
    npm --prefix web run build
  fi
  echo "==> Building Pure-Go cyberdeck (linux/${ARCH}, CGO_ENABLED=0, v${VERSION})"
  CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build \
    -tags osusergo,netgo \
    -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" \
    -o "$APPDIR/usr/bin/cyberdeck" \
    ./cmd/cyberdeck
fi
chmod 0755 "$APPDIR/usr/bin/cyberdeck"

echo "==> Generating AppImage icons from assets/brand/cyberdeck-mark.svg"
ICON_SVG="assets/brand/cyberdeck-mark.svg"
cp "$ICON_SVG" "$APPDIR/cyberdeck.svg"
cp "$ICON_SVG" "$APPDIR/usr/share/icons/hicolor/scalable/apps/cyberdeck.svg"

if command -v rsvg-convert >/dev/null 2>&1; then
  rsvg-convert -w 256 -h 256 "$ICON_SVG" -o "$APPDIR/cyberdeck.png"
  rsvg-convert -w 512 -h 512 "$ICON_SVG" -o "$APPDIR/usr/share/icons/hicolor/512x512/apps/cyberdeck.png"
elif command -v magick >/dev/null 2>&1; then
  magick -background none -resize 256x256 "$ICON_SVG" "$APPDIR/cyberdeck.png"
  magick -background none -resize 512x512 "$ICON_SVG" "$APPDIR/usr/share/icons/hicolor/512x512/apps/cyberdeck.png"
elif command -v convert >/dev/null 2>&1; then
  convert -background none -resize 256x256 "$ICON_SVG" "$APPDIR/cyberdeck.png"
  convert -background none -resize 512x512 "$ICON_SVG" "$APPDIR/usr/share/icons/hicolor/512x512/apps/cyberdeck.png"
else
  echo "ERROR: need rsvg-convert, magick, or convert to rasterize $ICON_SVG" >&2
  exit 1
fi
cp "$APPDIR/cyberdeck.png" "$APPDIR/usr/share/icons/hicolor/256x256/apps/cyberdeck.png"
ln -sfn cyberdeck.png "$APPDIR/.DirIcon"

cat > "$APPDIR/AppRun" <<'EOF'
#!/usr/bin/env sh
set -eu
HERE="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
exec "${HERE}/usr/bin/cyberdeck" "$@"
EOF
chmod 0755 "$APPDIR/AppRun"

cat > "$APPDIR/cyberdeck.desktop" <<'EOF'
[Desktop Entry]
Type=Application
Name=Cyberdeck
GenericName=Companion Deck & Telemetry HUD
Comment=Local-first companion deck, hardware telemetry HUD, remote input, AI-agent MCP deck, and e-ink host
Exec=cyberdeck
TryExec=cyberdeck
Icon=cyberdeck
Terminal=false
Categories=Utility;System;
Keywords=deck;macro;telemetry;hud;mcp;e-ink;trmnl;remote;
StartupNotify=false
Actions=Onboarding;Demo;

[Desktop Action Onboarding]
Name=Open Onboarding Wizard
Exec=cyberdeck --open-onboarding

[Desktop Action Demo]
Name=Launch Demo Mode
Exec=cyberdeck --demo --open-onboarding
EOF
cp "$APPDIR/cyberdeck.desktop" "$APPDIR/usr/share/applications/cyberdeck.desktop"

if command -v desktop-file-validate >/dev/null 2>&1; then
  echo "==> Validating desktop entry"
  desktop-file-validate "$APPDIR/cyberdeck.desktop"
fi

cat > "$APPDIR/usr/share/metainfo/io.github.nawaznotnatty.cyberdeck.appdata.xml" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<component type="desktop-application">
  <id>io.github.nawaznotnatty.cyberdeck</id>
  <metadata_license>MIT</metadata_license>
  <project_license>MIT</project_license>
  <name>Cyberdeck</name>
  <summary>Local-first companion deck, telemetry HUD, remote input, AI-agent MCP deck, and e-ink host</summary>
  <description>
    <p>Every spare screen on your desk becomes a tactile hardware deck. One static Pure-Go binary with dual-listener security, mandatory pairing, strict ES5 legacy web support, e-ink PNG rendering, and a loopback MCP server for AI coding agents.</p>
  </description>
  <launchable type="desktop-id">cyberdeck.desktop</launchable>
  <url type="homepage">https://github.com/nawaznotnatty/cyberdeck</url>
  <url type="bugtracker">https://github.com/nawaznotnatty/cyberdeck/issues</url>
  <releases>
    <release version="${VERSION}" date="$(date -u +%Y-%m-%d)"/>
  </releases>
</component>
EOF

if [[ -z "$APPIMAGETOOL" ]]; then
  if command -v appimagetool >/dev/null 2>&1; then
    APPIMAGETOOL="$(command -v appimagetool)"
  else
    APPIMAGETOOL="$WORK_DIR/appimagetool-${TOOL_ARCH}.AppImage"
    TOOL_URL="https://github.com/AppImage/appimagetool/releases/download/continuous/appimagetool-${TOOL_ARCH}.AppImage"
    echo "==> Downloading appimagetool from $TOOL_URL"
    curl -fsSL -o "$APPIMAGETOOL" "$TOOL_URL"
    chmod 0755 "$APPIMAGETOOL"
  fi
fi

OUT_FILE="${OUTPUT_DIR}/Cyberdeck-${VERSION}-${APPIMAGE_ARCH}.AppImage"
echo "==> Packaging $OUT_FILE"
ARCH="$APPIMAGE_ARCH" APPIMAGE_EXTRACT_AND_RUN=1 "$APPIMAGETOOL" --no-appstream "$APPDIR" "$OUT_FILE"
chmod 0755 "$OUT_FILE"

(
  cd "$OUTPUT_DIR"
  sha256sum "$(basename "$OUT_FILE")" > "$(basename "$OUT_FILE").sha256"
)

echo "==> Done:"
ls -lh "$OUT_FILE" "${OUT_FILE}.sha256"
cat "${OUT_FILE}.sha256"
