#!/usr/bin/env bash
set -euo pipefail

if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
  cat <<'EOF'
Usage: cyberdeck-mcp-bridge.sh

Stdio-to-HTTP JSON-RPC 2.0 bridge for Cyberdeck's Loopback MCP server (/mcp).
Suitable for Claude Code, Codex, and Gemini CLI MCP client configurations.

Environment:
  CYBERDECK_CONFIG_DIR  Override Cyberdeck state directory containing launch.secret
                        (defaults to ~/.config/cyberdeck or $XDG_CONFIG_HOME/cyberdeck)
  CYBERDECK_MCP_URL     Override loopback MCP endpoint
                        (default: http://127.0.0.1:9444/mcp; must be loopback)
EOF
  exit 0
fi

MCP_URL="${CYBERDECK_MCP_URL:-http://127.0.0.1:9444/mcp}"

# Enforce strict loopback-only target so launch.secret is never transmitted off-host.
validate_loopback_url() {
  local url="$1"
  if [[ -z "$url" ]]; then
    return 1
  fi
  # Reject whitespace, control chars, userinfo separator '@', and backslashes upfront.
  if [[ "$url" =~ [[:space:][:cntrl:]@\\] ]]; then
    return 1
  fi
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$url" <<'PY'
import sys
from urllib.parse import urlsplit

url = sys.argv[1]
if any(ord(c) <= 0x20 or ord(c) == 0x7f for c in url) or "@" in url or "\\" in url:
    sys.exit(1)
try:
    parts = urlsplit(url)
    port = parts.port
except ValueError:
    sys.exit(1)
if parts.scheme != "http":
    sys.exit(1)
if parts.username is not None or parts.password is not None or "@" in parts.netloc:
    sys.exit(1)
host = parts.hostname
if host not in ("127.0.0.1", "localhost", "::1"):
    sys.exit(1)
if port is not None and not (1 <= port <= 65535):
    sys.exit(1)
PY
    return $?
  fi
  # Strict shell fallback when python3 is unavailable.
  if [[ ! "$url" =~ ^http://(127\.0\.0\.1|localhost|\[::1\])(:([0-9]{1,5}))?(/[^#?]*)?(\?[^#]*)?$ ]]; then
    return 1
  fi
  local port="${BASH_REMATCH[3]:-}"
  if [[ -n "$port" ]]; then
    if (( 10#$port < 1 || 10#$port > 65535 )); then
      return 1
    fi
  fi
  return 0
}

if ! validate_loopback_url "$MCP_URL"; then
  echo "cyberdeck-mcp-bridge: refusing non-loopback or malformed CYBERDECK_MCP_URL" >&2
  exit 1
fi

resolve_secret_file() {
  if [[ -n "${CYBERDECK_CONFIG_DIR:-}" ]]; then
    printf '%s/launch.secret\n' "${CYBERDECK_CONFIG_DIR%/}"
    return
  fi
  local xdg_cfg="${XDG_CONFIG_HOME:-$HOME/.config}/cyberdeck/launch.secret"
  local default_cfg="$HOME/.config/cyberdeck/launch.secret"
  local mac_cfg="$HOME/Library/Application Support/cyberdeck/launch.secret"
  if [[ -f "$xdg_cfg" ]]; then
    printf '%s\n' "$xdg_cfg"
  elif [[ -f "$default_cfg" ]]; then
    printf '%s\n' "$default_cfg"
  elif [[ -f "$mac_cfg" ]]; then
    printf '%s\n' "$mac_cfg"
  else
    printf '%s\n' "$default_cfg"
  fi
}

SECRET_FILE="$(resolve_secret_file)"
SECRET=""

load_secret() {
  if [[ ! -r "$SECRET_FILE" ]]; then
    echo "cyberdeck-mcp-bridge: cannot read launch.secret at $SECRET_FILE (is cyberdeck running?)" >&2
    return 1
  fi
  local raw
  raw="$(< "$SECRET_FILE")"
  raw="${raw%$'\r'}"
  if [[ -z "$raw" ]]; then
    echo "cyberdeck-mcp-bridge: launch.secret at $SECRET_FILE is empty" >&2
    return 1
  fi
  if [[ ! "$raw" =~ ^[A-Za-z0-9_-]+=*$ ]]; then
    echo "cyberdeck-mcp-bridge: launch.secret at $SECRET_FILE contains unsafe characters" >&2
    return 1
  fi
  SECRET="$raw"
}

load_secret

emit_jsonrpc_error() {
  local req="$1"
  local msg="$2"
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$req" "$msg" <<'PY' || true
import json, sys

req_raw, msg = sys.argv[1], sys.argv[2]
try:
    req = json.loads(req_raw)
except Exception:
    sys.exit(0)
if isinstance(req, dict) and "id" in req and req["id"] is not None:
    print(json.dumps({
        "jsonrpc": "2.0",
        "id": req["id"],
        "error": {"code": -32000, "message": msg},
    }, separators=(",", ":")))
PY
  elif command -v node >/dev/null 2>&1; then
    node -e '
const [reqRaw, msg] = process.argv.slice(1);
let req;
try { req = JSON.parse(reqRaw); } catch { process.exit(0); }
if (req && typeof req === "object" && !Array.isArray(req) && Object.prototype.hasOwnProperty.call(req, "id") && req.id !== null) {
  process.stdout.write(JSON.stringify({ jsonrpc: "2.0", id: req.id, error: { code: -32000, message: msg } }) + "\n");
}
' "$req" "$msg" || true
  fi
}

post_jsonrpc() {
  local payload="$1"
  local resp status body
  resp="$(printf '%s' "$payload" | curl -sS \
    -X POST \
    -H 'Content-Type: application/json' \
    -K <(printf 'header = "X-Cyberdeck-Launch-Secret: %s"\n' "$SECRET") \
    --data-binary @- \
    -w $'\n%{http_code}' \
    "$MCP_URL")" || return 1

  status="${resp##*$'\n'}"
  if [[ "$resp" == *$'\n'* ]]; then
    body="${resp%$'\n'*}"
  else
    body=""
  fi

  if [[ "$status" == "401" ]]; then
    return 41
  fi
  if [[ "$status" == "204" ]]; then
    return 0
  fi
  if [[ "$status" != "200" ]]; then
    echo "cyberdeck-mcp-bridge: MCP endpoint returned HTTP $status" >&2
    if [[ -n "$body" && "$body" == \{* ]]; then
      printf '%s\n' "$body" | tr -d '\r\n'
      printf '\n'
    else
      emit_jsonrpc_error "$payload" "MCP endpoint returned HTTP $status"
    fi
    return 0
  fi
  if [[ -n "$body" ]]; then
    printf '%s\n' "$body" | tr -d '\r\n'
    printf '\n'
  fi
  return 0
}

while IFS= read -r line || [[ -n "$line" ]]; do
  if [[ -z "${line//[[:space:]]/}" ]]; then
    continue
  fi
  rc=0
  post_jsonrpc "$line" || rc=$?
  if [[ "$rc" -eq 41 ]]; then
    # Daemon may have restarted and rotated launch.secret; reload once and retry.
    if load_secret; then
      rc=0
      post_jsonrpc "$line" || rc=$?
    fi
  fi
  if [[ "$rc" -ne 0 ]]; then
    echo "cyberdeck-mcp-bridge: request failed (code $rc)" >&2
    emit_jsonrpc_error "$line" "cyberdeck-mcp-bridge request failed (code $rc)"
  fi
done
