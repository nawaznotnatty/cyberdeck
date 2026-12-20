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

# Enforce loopback-only target so launch.secret is never transmitted off-host.
case "$MCP_URL" in
  http://127.0.0.1:*|http://127.0.0.1/*|http://localhost:*|http://localhost/*|http://\[::1\]:*|http://\[::1\]/*)
    ;;
  *)
    echo "cyberdeck-mcp-bridge: refusing non-loopback CYBERDECK_MCP_URL" >&2
    exit 1
    ;;
esac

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
  raw="$(tr -d ' \t\r\n' < "$SECRET_FILE")"
  if [[ -z "$raw" ]]; then
    echo "cyberdeck-mcp-bridge: launch.secret at $SECRET_FILE is empty" >&2
    return 1
  fi
  SECRET="$raw"
}

load_secret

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
  fi
done
