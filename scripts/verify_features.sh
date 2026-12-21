#!/usr/bin/env bash
set -euo pipefail

BIN="${1:-}"
TMP_DIR="$(mktemp -d)"
PID=""

cleanup() {
  if [[ -n "$PID" ]] && kill -0 "$PID" 2>/dev/null; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

if [[ -z "$BIN" ]]; then
  if [[ ! -f internal/transport/static/app/index.html || ! -f internal/transport/static/legacy/legacy.js ]]; then
    if [[ -f web/package.json && -d web/node_modules ]]; then
      npm --prefix web run verify
    else
      echo "FAIL: embedded web assets missing (internal/transport/static/app/index.html or internal/transport/static/legacy/legacy.js) and web/node_modules is absent; run npm --prefix web install && npm --prefix web run verify" >&2
      exit 1
    fi
  fi
  BIN="$TMP_DIR/cyberdeck"
  CGO_ENABLED=0 go build -tags osusergo,netgo -o "$BIN" ./cmd/cyberdeck
fi

# 1. --emit-mcp-config outputs valid zero-secret JSON snippet.
MCP_CFG="$("$BIN" --emit-mcp-config --bind-admin 127.0.0.1:9444)"
python3 - <<'PY' "$MCP_CFG"
import json, sys
cfg = json.loads(sys.argv[1])
assert "mcpServers" in cfg and "cyberdeck" in cfg["mcpServers"], cfg
entry = cfg["mcpServers"]["cyberdeck"]
assert "cyberdeck-mcp-bridge.sh" in entry["command"], entry
assert cfg["httpEndpoint"]["authHeader"] == "X-Cyberdeck-Launch-Secret", cfg
raw = sys.argv[1]
assert "launch.secret" in raw and len(raw) < 1024, raw
print("PASS: --emit-mcp-config valid zero-secret JSON")
PY

# Pick two free ephemeral loopback ports.
read -r ADMIN_PORT PUB_PORT < <(python3 - <<'PY'
import socket
def free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p
print(free_port(), free_port())
PY
)

STATE_DIR="$TMP_DIR/state"
mkdir -p "$STATE_DIR"
"$BIN" \
  --headless \
  --safe \
  --allow-legacy-http \
  --config "$STATE_DIR" \
  --bind-admin "127.0.0.1:$ADMIN_PORT" \
  --bind-public "127.0.0.1:$PUB_PORT" \
  >"$TMP_DIR/daemon.log" 2>&1 &
PID="$!"

ADMIN_BASE="http://127.0.0.1:$ADMIN_PORT"
PUB_BASE="http://127.0.0.1:$PUB_PORT"

# Wait for daemon readiness.
for _ in $(seq 1 50); do
  if [[ -f "$STATE_DIR/launch.secret" ]] && curl -fsS "$PUB_BASE/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 0.1
done
test -f "$STATE_DIR/launch.secret"
SECRET="$(tr -d ' \t\r\n' < "$STATE_DIR/launch.secret")"
test -n "$SECRET"

# 2. Run comprehensive feature assertions via Python urllib (zero extra deps).
python3 - <<'PY' "$ADMIN_BASE" "$PUB_BASE" "$SECRET" "$STATE_DIR"
import json, os, sys, urllib.error, urllib.request

admin_base, pub_base, secret, state_dir = sys.argv[1:5]

def req(method, url, headers=None, data=None):
    hdrs = dict(headers or {})
    body = None
    if data is not None:
        body = json.dumps(data).encode("utf-8")
        hdrs.setdefault("Content-Type", "application/json")
    r = urllib.request.Request(url, data=body, headers=hdrs, method=method)
    try:
        with urllib.request.urlopen(r, timeout=5) as resp:
            return resp.status, dict(resp.headers), resp.read()
    except urllib.error.HTTPError as e:
        return e.code, dict(e.headers), e.read()

adm_hdr = {"X-Cyberdeck-Launch-Secret": secret}

# Admin deck & UI boundary.
st, _, _ = req("GET", admin_base + "/admin/v1/deck")
assert st == 401, f"expected 401 /admin/v1/deck without secret, got {st}"
st, _, _ = req("GET", pub_base + "/admin/v1/deck")
assert st == 404, f"expected 404 public /admin/v1/deck, got {st}"
st, _, raw = req("GET", admin_base + "/admin/v1/deck", headers=adm_hdr)
assert st == 200, f"expected 200 admin deck, got {st}"
canon_deck = json.loads(raw)

st, _, ui_raw = req("GET", admin_base + "/admin/v1/ui", headers=adm_hdr)
assert st == 200, f"expected 200 admin ui, got {st}"
ui_txt = ui_raw.decode("utf-8")
for token in ("pending-out", "backups-list", "plugins-list", "probes-list", "btn-export", "btn-probe-save"):
    assert token in ui_txt, f"admin UI missing {token}"

# Pair owner (then grant all scopes) + guest (defaults strictly to hud:view + telemetry:read).
def pair_device(name):
    st, _, raw = req("POST", admin_base + "/admin/v1/pairing/open", headers=adm_hdr, data={"ttlSeconds": 60})
    assert st == 200, st
    tok = json.loads(raw)["token"]
    st, _, raw = req("POST", pub_base + "/api/v1/pair/request", data={"deviceName": name, "pairToken": tok})
    assert st == 200, (st, raw)
    return json.loads(raw)

owner = pair_device("FeatureOwner")
guest = pair_device("FeatureGuest")
all_scopes = ["hud:view","telemetry:read","macros:exec","audio:write","input:pointer","input:keyboard","mirror:view","terminal:pty","ops:admin"]
st, _, _ = req("POST", f"{admin_base}/admin/v1/devices/{owner['deviceId']}/scopes", headers=adm_hdr, data={"scopes": all_scopes})
assert st == 200, st

owner_hdr = {"Authorization": "Bearer " + owner["legacySessionToken"]}
guest_hdr = {"Authorization": "Bearer " + guest["legacySessionToken"]}

# Profile projection does not mutate canonical deck.
st, _, raw = req("GET", pub_base + "/api/v1/deck?profile=phone", headers=guest_hdr)
assert st == 200, st
st, _, raw2 = req("GET", admin_base + "/admin/v1/deck", headers=adm_hdr)
assert st == 200 and json.loads(raw2)["pages"][0]["widgets"] == canon_deck["pages"][0]["widgets"]

# Approvals & mirror displays scope gates.
st, _, raw = req("GET", pub_base + "/api/v1/approvals", headers=guest_hdr)
assert st == 200 and "approvals" in json.loads(raw), (st, raw)
st, _, _ = req("GET", pub_base + "/api/v1/mirror/displays", headers=guest_hdr)
assert st == 403, f"expected 403 guest mirror/displays, got {st}"
st, _, raw = req("GET", pub_base + "/api/v1/mirror/displays", headers=owner_hdr)
assert st == 200 and "displays" in json.loads(raw), (st, raw)

# state.sync includes feedbacks & vars; guest blocked from clipboard.read.
st, _, raw = req("POST", pub_base + "/api/v1/command", headers=guest_hdr, data={"action": "state.sync"})
assert st == 200, (st, raw)
sync_obj = json.loads(raw)
assert "feedbacks" in sync_obj and "vars" in sync_obj, sync_obj.keys()
st, _, _ = req("POST", pub_base + "/api/v1/command", headers=guest_hdr, data={"action": "clipboard.read"})
assert st == 403, f"expected 403 guest clipboard.read, got {st}"

# Save a nested HighRisk macro and verify transitive ARMED interlock.
st, _, raw = req("POST", pub_base + "/api/v1/interlock/arm", headers=owner_hdr, data={"scope": "ops:admin"})
assert st == 200, st
arm_tok = json.loads(raw)["armToken"]
upd_deck = json.loads(json.dumps(canon_deck))
upd_deck["macros"] = list(upd_deck.get("macros") or []) + [
    {"id": "fv-leaf", "label": "Leaf", "command": "echo", "args": ["ok"], "highRisk": True},
    {"id": "fv-wrap", "label": "Wrap", "command": "echo", "steps": [{"kind": "macro", "target": "fv-leaf"}]},
]
st, _, raw = req("PUT", pub_base + "/api/v1/deck", headers={**owner_hdr, "X-Cyberdeck-Arm-Token": arm_tok}, data=upd_deck)
assert st == 200, (st, raw)
st, _, _ = req("POST", pub_base + "/api/v1/command", headers=owner_hdr, data={"action": "macro.exec", "target": "fv-wrap"})
assert st == 403, f"expected 403 unarmed transitive macro, got {st}"

# MCP extended tools + tile step cap + notification + clear.
def mcp_call(call_id, name, args=None):
    st, _, raw = req("POST", admin_base + "/mcp", headers=adm_hdr, data={
        "jsonrpc": "2.0", "id": call_id, "method": "tools/call",
        "params": {"name": name, "arguments": args or {}},
    })
    assert st == 200, (st, raw)
    return json.loads(raw)["result"]

st, _, raw = req("POST", admin_base + "/mcp", headers=adm_hdr, data={"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
assert st == 200, st
tool_names = {t["name"] for t in json.loads(raw)["result"]["tools"]}
for req_tool in ("cyberdeck_set_tile_status", "cyberdeck_report_step", "cyberdeck_list_tiles", "cyberdeck_clear_tile", "cyberdeck_send_notification", "cyberdeck_get_telemetry"):
    assert req_tool in tool_names, f"missing MCP tool {req_tool}"

tel = mcp_call(2, "cyberdeck_get_telemetry")["data"]
for k in ("netRxBps", "netTxBps", "fanRpm", "uptimeSec"):
    assert k in tel, f"missing telemetry key {k}"

mcp_call(3, "cyberdeck_set_tile_status", {
    "tileId": "fv-agent", "state": "running", "progress": 40,
    "agentName": "Verifier", "model": "gemini-4-carbon", "branch": "main",
    "currentTool": "verify_features", "tokensUsed": 500, "tokenLimit": 10000, "costUsd": 0.05,
})
for i in range(6):
    mcp_call(10 + i, "cyberdeck_report_step", {"tileId": "fv-agent", "label": f"step-{i}", "status": "done"})
tiles = mcp_call(20, "cyberdeck_list_tiles", {"includeStale": True})["data"]["tiles"]
assert len(tiles["fv-agent"]["steps"]) == 5, tiles["fv-agent"]["steps"]
assert mcp_call(21, "cyberdeck_send_notification", {"title": "FV", "message": "Hello", "level": "ok"})["data"]["sent"] is True

# E-Ink all 4 layouts + ETag / 304 + /api/v1/display parity.
for layout in ("hud", "focus", "agent", "radar"):
    q = f"w=800&h=480&theme=eink&layout={layout}"
    st, hdrs, body = req("GET", f"{pub_base}/api/v1/display?{q}", headers=guest_hdr)
    assert st == 200, (layout, st, body)
    disp = json.loads(body)
    assert "full_refresh" in disp and "etag" in disp and disp["filename"].startswith("cyberdeck-"), disp
    assert f"layout={layout}" in disp["image_url"], disp

    st, phdrs, png = req("GET", f"{pub_base}{disp['image_url']}", headers=guest_hdr)
    assert st == 200, (layout, st)
    assert png[:8] == b"\x89PNG\r\n\x1a\n", layout
    assert len(png) <= 90 * 1024, (layout, len(png))
    etag = phdrs.get("Etag") or phdrs.get("ETag")
    assert etag == disp["etag"], (layout, etag, disp["etag"])

    st304, _, body304 = req("GET", f"{pub_base}{disp['image_url']}", headers={**guest_hdr, "If-None-Match": etag})
    assert st304 == 304 and len(body304) == 0, (layout, st304, len(body304))

assert mcp_call(22, "cyberdeck_clear_tile", {"tileId": "fv-agent"})["data"]["cleared"] is True

# Modern & Legacy UI serving + nosniff.
for path in ("/app/", "/legacy/"):
    st, hdrs, body = req("GET", pub_base + path)
    assert st == 200 and b"CYBERDECK" in body.upper(), (path, st)
    nosniff = hdrs.get("X-Content-Type-Options") or hdrs.get("X-Content-Options")
    assert (hdrs.get("X-Content-Type-Options") or "").lower() == "nosniff", (path, hdrs)

print("PASS: All M2-M5 API, scope, macro, MCP, E-Ink layout/ETag/304, and UI checks passed")
PY

# 3. Verify stdio-to-HTTP MCP bridge script without leaking launch.secret.
BRIDGE_OUT="$(printf '{"jsonrpc":"2.0","id":99,"method":"tools/list"}\n' | \
  CYBERDECK_CONFIG_DIR="$STATE_DIR" CYBERDECK_MCP_URL="$ADMIN_BASE/mcp" \
  ./scripts/cyberdeck-mcp-bridge.sh)"
case "$BRIDGE_OUT" in
  *"cyberdeck_report_step"*) ;;
  *) echo "FAIL: bridge output missing cyberdeck_report_step" >&2; exit 1 ;;
esac
case "$BRIDGE_OUT" in
  *"$SECRET"*) echo "FAIL: bridge leaked launch.secret!" >&2; exit 1 ;;
esac
echo "PASS: scripts/cyberdeck-mcp-bridge.sh round-trip clean (zero secret leak)"
