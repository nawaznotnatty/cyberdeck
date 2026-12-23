#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
BIN="${1:-}"
if [[ -n "$BIN" && "$BIN" != /* ]]; then
  BIN="$(pwd)/$BIN"
fi
cd "$ROOT_DIR"

TMP_DIR="$(mktemp -d)"
PID=""
DEMO_PID=""

cleanup() {
  if [[ -n "$DEMO_PID" ]] && kill -0 "$DEMO_PID" 2>/dev/null; then
    kill "$DEMO_PID" 2>/dev/null || true
    wait "$DEMO_PID" 2>/dev/null || true
  fi
  if [[ -n "$PID" ]] && kill -0 "$PID" 2>/dev/null; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

echo "==> [1/5] Web Build, Type-Check & ES5 Gate"
if [[ -f web/package.json && -d web/node_modules ]]; then
  npm --prefix web run verify
elif [[ -f internal/transport/static/app/index.html && -f internal/transport/static/legacy/legacy.js ]]; then
  echo "PASS: prebuilt embedded static web assets present"
else
  echo "FAIL: embedded web assets missing and web/node_modules is absent; run npm --prefix web install && npm --prefix web run verify" >&2
  exit 1
fi

echo "==> [2/5] Feature Package Race Tests"
export CYBERDECK_REQUIRE_EMBEDDED_WEB=1
go test -race -count=1 \
  ./internal/domain/... \
  ./internal/infra/store/... \
  ./internal/infra/hooks/... \
  ./internal/providers/audio/... \
  ./internal/providers/mirror/... \
  ./internal/providers/feeds/... \
  ./internal/providers/calendar/... \
  ./internal/providers/network/... \
  ./internal/providers/demo/... \
  ./internal/integrations/... \
  ./internal/app/... \
  ./internal/mcp/... \
  ./internal/transport/... \
  ./cmd/cyberdeck/...
echo "PASS: feature package go test -race suite succeeded"

if [[ -z "$BIN" ]]; then
  BIN="$TMP_DIR/cyberdeck"
  CGO_ENABLED=0 go build -tags osusergo,netgo -o "$BIN" ./cmd/cyberdeck
fi

echo "==> [3/5] Standard Headless E2E & R1-R7 Checks"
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

# Pick free ephemeral loopback ports.
read -r ADMIN_PORT PUB_PORT DEMO_ADMIN_PORT DEMO_PUB_PORT < <(python3 - <<'PY'
import socket
def free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p
print(free_port(), free_port(), free_port(), free_port())
PY
)

STATE_DIR="$TMP_DIR/state"
mkdir -p "$STATE_DIR"
"$BIN" \
  --headless \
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

# 2. Run comprehensive R1-R7 feature assertions via Python urllib + stdlib/openssl.
python3 - <<'PY' "$ADMIN_BASE" "$PUB_BASE" "$SECRET" "$STATE_DIR" "$TMP_DIR"
import base64
import hashlib
import io
import json
import os
import subprocess
import sys
import urllib.error
import urllib.request
import zipfile

admin_base, pub_base, secret, state_dir, tmp_dir = sys.argv[1:6]

def req_raw(method, url, headers=None, body=None):
    hdrs = dict(headers or {})
    r = urllib.request.Request(url, data=body, headers=hdrs, method=method)
    try:
        with urllib.request.urlopen(r, timeout=5) as resp:
            return resp.status, dict(resp.headers), resp.read()
    except urllib.error.HTTPError as e:
        return e.code, dict(e.headers), e.read()

def req(method, url, headers=None, data=None):
    hdrs = dict(headers or {})
    body = None
    if data is not None:
        body = json.dumps(data).encode("utf-8")
        hdrs.setdefault("Content-Type", "application/json")
    return req_raw(method, url, headers=hdrs, body=body)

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
for token in ("pending-out", "backups-list", "plugins-list", "probes-list", "btn-export", "btn-probe-save", "templates-list", "plugin-keys-list", "sd-devices-list", "btn-fw-upload"):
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

owner_tok = owner["legacySessionToken"]
guest_tok = guest["legacySessionToken"]
owner_hdr = {"Authorization": "Bearer " + owner_tok}
guest_hdr = {"Authorization": "Bearer " + guest_tok}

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

# state.sync includes feedbacks, vars & audioProfiles; guest blocked from clipboard.read.
st, _, raw = req("POST", pub_base + "/api/v1/command", headers=guest_hdr, data={"action": "state.sync"})
assert st == 200, (st, raw)
sync_obj = json.loads(raw)
for k in ("feedbacks", "vars", "audioProfiles", "glyphs", "beacons", "tally", "focus", "audioPeak", "agentBudget", "obs", "mqtt", "fleetHosts"):
    assert k in sync_obj, f"state.sync missing key {k}: {list(sync_obj.keys())}"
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

# MCP extended tools + tile step cap + notification + clear + new expansion tools.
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
for req_tool in (
    "cyberdeck_set_tile_status", "cyberdeck_report_step", "cyberdeck_list_tiles",
    "cyberdeck_clear_tile", "cyberdeck_send_notification", "cyberdeck_get_telemetry",
    "cyberdeck_set_glyph", "cyberdeck_set_beacon", "cyberdeck_get_budget", "cyberdeck_set_focus",
):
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
assert mcp_call(23, "cyberdeck_set_glyph", {"tileId": "default", "preset": "check"})["data"]["tileId"] == "default"
assert mcp_call(24, "cyberdeck_set_beacon", {"tileId": "default", "state": "pass", "command": "go test"})["data"]["state"] == "pass"
assert mcp_call(25, "cyberdeck_get_budget")["data"]["totalTokens"] >= 500
assert mcp_call(26, "cyberdeck_set_focus", {"action": "call_mode"})["data"]["inMeeting"] is True
assert mcp_call(27, "cyberdeck_set_focus", {"action": "end_meeting"})["data"]["inMeeting"] is False

# R1: WebRTC capabilities, signaling validation, scope enforcement, and legacy bundle check.
st, _, cap_raw = req("GET", pub_base + "/api/v1/capabilities", headers=guest_hdr)
assert st == 200, (st, cap_raw)
caps = json.loads(cap_raw)
webrtc_cap = caps.get("providers", {}).get("webrtc", {})
assert webrtc_cap.get("available") is True, f"expected providers.webrtc.available == true, got {webrtc_cap}"

st, _, _ = req("POST", pub_base + "/api/v1/mirror/webrtc/offer", headers=guest_hdr, data={"type": "offer", "sdp": "v=0\r\n"})
assert st == 403, f"expected 403 guest /api/v1/mirror/webrtc/offer without mirror:view, got {st}"

st, _, bad_raw = req("POST", pub_base + "/api/v1/mirror/webrtc/offer", headers=owner_hdr, data={"type": "offer", "sdp": ""})
assert st == 400, f"expected 400 empty SDP offer, got {st} {bad_raw}"
st, _, bad_raw2 = req("POST", pub_base + "/api/v1/mirror/webrtc/offer", headers=owner_hdr, data={"type": "offer", "sdp": "not-valid-sdp"})
assert st == 400, f"expected 400 malformed SDP offer, got {st} {bad_raw2}"

st, _, legacy_js_raw = req("GET", pub_base + "/legacy/legacy.js")
assert st == 200, st
legacy_js = legacy_js_raw.decode("utf-8")
for forbidden in ("RTCPeerConnection", "webkitRTCPeerConnection", "mozRTCPeerConnection", "createDataChannel", "setLocalDescription", ".sendWebRTCOffer("):
    assert forbidden not in legacy_js, f"legacy bundle must not contain WebRTC call {forbidden}"
print("PASS: R1 WebRTC capabilities, offer validation/scope gate & legacy bundle verified")

# R2: E-Ink all 4 layouts + dirty_rects + ETag / 304 + /api/v1/display parity.
for layout in ("hud", "focus", "agent", "radar"):
    q = f"w=800&h=480&theme=eink&layout={layout}"
    st, hdrs, body = req("GET", f"{pub_base}/api/v1/display?{q}", headers=guest_hdr)
    assert st == 200, (layout, st, body)
    disp = json.loads(body)
    assert "full_refresh" in disp and "etag" in disp and "refresh_rate" in disp and disp["filename"].startswith("cyberdeck-"), disp
    assert isinstance(disp.get("dirty_rects"), list) and len(disp["dirty_rects"]) >= 1, (layout, disp)
    for dr in disp["dirty_rects"]:
        for k in ("region", "x", "y", "w", "h"):
            assert k in dr, (layout, dr)
    assert f"layout={layout}" in disp["image_url"], disp

    st2, _, body2 = req("GET", f"{pub_base}/api/v1/display?{q}", headers=guest_hdr)
    assert st2 == 200, (layout, st2)
    disp2 = json.loads(body2)
    assert isinstance(disp2.get("dirty_rects"), list), (layout, disp2)
    if disp2["etag"] == disp["etag"] and not disp2["full_refresh"]:
        assert disp2["dirty_rects"] == [], (layout, disp2)

    st, phdrs, png = req("GET", f"{pub_base}{disp['image_url']}", headers=guest_hdr)
    assert st == 200, (layout, st)
    assert png[:8] == b"\x89PNG\r\n\x1a\n", layout
    assert len(png) <= 90 * 1024, (layout, len(png))
    etag = phdrs.get("Etag") or phdrs.get("ETag")
    assert etag == disp["etag"], (layout, etag, disp["etag"])

    st304, _, body304 = req("GET", f"{pub_base}{disp['image_url']}", headers={**guest_hdr, "If-None-Match": etag})
    assert st304 == 304 and len(body304) == 0, (layout, st304, len(body304))

assert mcp_call(22, "cyberdeck_clear_tile", {"tileId": "fv-agent"})["data"]["cleared"] is True
print("PASS: R2 E-Ink dirty_rects, 4 layouts, <=90KB PNG & ETag/304 verified")

# R3: Starter Templates discovery, ARMED interlock, non-destructive merge, replace confirm guard.
st, _, tpl_raw = req("GET", pub_base + "/api/v1/templates", headers=guest_hdr)
assert st == 200, (st, tpl_raw)
tpls = json.loads(tpl_raw).get("templates", [])
tpl_ids = {t["id"] for t in tpls}
for req_id in ("obs-broadcast", "kubernetes-ops", "ai-coding-fleet", "sim-racing-telemetry"):
    assert req_id in tpl_ids, f"missing starter template {req_id} in {tpl_ids}"

st, _, _ = req("POST", pub_base + "/api/v1/deck/templates/apply", headers=owner_hdr, data={"templateId": "obs-broadcast", "mode": "merge"})
assert st == 403, f"expected 403 unarmed templates/apply, got {st}"

st, _, raw = req("POST", pub_base + "/api/v1/interlock/arm", headers=owner_hdr, data={"scope": "ops:admin"})
assert st == 200, st
arm_tok = json.loads(raw)["armToken"]
st, _, merge_raw = req("POST", pub_base + "/api/v1/deck/templates/apply", headers={**owner_hdr, "X-Cyberdeck-Arm-Token": arm_tok}, data={"templateId": "obs-broadcast", "mode": "merge"})
assert st == 200, (st, merge_raw)
merge_res = json.loads(merge_raw)
assert merge_res.get("templateId") == "obs-broadcast" and merge_res.get("mode") == "merge", merge_res
merged_widgets = {w["id"] for p in merge_res["deck"]["pages"] for w in p.get("widgets", [])}
for orig_w in canon_deck["pages"][0]["widgets"]:
    assert orig_w["id"] in merged_widgets, f"existing widget {orig_w['id']} overwritten during merge"
merged_macros = {m["id"] for m in merge_res["deck"].get("macros", [])}
assert "fv-leaf" in merged_macros and "fv-wrap" in merged_macros, "existing macros lost during template merge"
assert "obs-live" in {p["id"] for p in merge_res["deck"]["pages"]}, "obs-broadcast page missing after merge"

st, _, raw = req("POST", pub_base + "/api/v1/interlock/arm", headers=owner_hdr, data={"scope": "ops:admin"})
assert st == 200, st
arm_tok = json.loads(raw)["armToken"]
st, _, _ = req("POST", pub_base + "/api/v1/deck/templates/apply", headers={**owner_hdr, "X-Cyberdeck-Arm-Token": arm_tok}, data={"templateId": "kubernetes-ops", "mode": "replace"})
assert st == 409, f"expected 409 templates/apply replace without confirmOverwrite, got {st}"
print("PASS: R3 Starter Templates list, ARMED merge & overwrite guard verified")

# R4: Ed25519-signed /plugin/v1 manifests & trusted keys trust boundary.
st, _, _ = req("GET", pub_base + "/admin/v1/plugins/keys")
assert st == 404, f"expected 404 public /admin/v1/plugins/keys, got {st}"
st, _, _ = req("POST", pub_base + "/plugin/v1/register", data={"id": "x"})
assert st == 404, f"expected 404 public /plugin/v1/register, got {st}"

unsigned_manifest = {
    "id": "fv-unsigned-plugin",
    "name": "FV Unsigned",
    "version": "1.0.0",
    "minProtocol": "plugin/v1",
    "actions": ["ping"],
    "feedbacks": [],
    "variables": [],
}
st, _, reg_raw = req("POST", admin_base + "/plugin/v1/register", headers=adm_hdr, data=unsigned_manifest)
assert st == 200, (st, reg_raw)
reg_obj = json.loads(reg_raw)
assert reg_obj.get("verificationStatus") == "unverified", reg_obj
assert reg_obj.get("verified") is False and reg_obj.get("trustedMacrosExec") is False, reg_obj

priv_pem_path = os.path.join(tmp_dir, "plugin_priv.pem")
pub_pem_path = os.path.join(tmp_dir, "plugin_pub.pem")
canon_msg_path = os.path.join(tmp_dir, "plugin_canon.bin")
sig_bin_path = os.path.join(tmp_dir, "plugin_sig.bin")
subprocess.check_call(["openssl", "genpkey", "-algorithm", "ED25519", "-out", priv_pem_path], stderr=subprocess.DEVNULL)
subprocess.check_call(["openssl", "pkey", "-in", priv_pem_path, "-pubout", "-out", pub_pem_path], stderr=subprocess.DEVNULL)
with open(pub_pem_path, "r", encoding="utf-8") as f:
    pub_pem = f.read()

signed_payload = {
    "id": "fv-signed-plugin",
    "name": "FV Signed",
    "version": "1.0.0",
    "minProtocol": "plugin/v1",
    "actions": ["deploy"],
    "feedbacks": ["ready"],
    "variables": ["status"],
}
canon_bytes = b"cyberdeck-plugin-manifest-v1\n" + json.dumps(signed_payload, separators=(",", ":")).encode("utf-8")
with open(canon_msg_path, "wb") as f:
    f.write(canon_bytes)
subprocess.check_call(["openssl", "pkeyutl", "-sign", "-inkey", priv_pem_path, "-rawin", "-in", canon_msg_path, "-out", sig_bin_path])
with open(sig_bin_path, "rb") as f:
    sig_bytes = f.read()
sig_b64 = base64.b64encode(sig_bytes).decode("ascii")

signed_manifest = {**signed_payload, "publicKey": pub_pem, "signature": sig_b64}
st, _, _ = req("POST", admin_base + "/plugin/v1/register", headers=adm_hdr, data=signed_manifest)
assert st == 403, f"expected 403 untrusted signed plugin manifest, got {st}"

st, _, key_raw = req("POST", admin_base + "/admin/v1/plugins/keys", headers=adm_hdr, data={"label": "FV Signer", "publicKey": pub_pem})
assert st == 200, (st, key_raw)
key_id = json.loads(key_raw)["keyId"]

bad_sig = bytearray(sig_bytes)
bad_sig[0] ^= 0xFF
tampered_manifest = {**signed_payload, "publicKey": pub_pem, "signature": base64.b64encode(bytes(bad_sig)).decode("ascii")}
st, _, _ = req("POST", admin_base + "/plugin/v1/register", headers=adm_hdr, data=tampered_manifest)
assert st == 403, f"expected 403 tampered plugin manifest signature, got {st}"

tampered_body = {**signed_payload, "version": "9.9.9", "publicKey": pub_pem, "signature": sig_b64}
st, _, _ = req("POST", admin_base + "/plugin/v1/register", headers=adm_hdr, data=tampered_body)
assert st == 403, f"expected 403 tampered plugin manifest fields, got {st}"

st, _, ok_reg_raw = req("POST", admin_base + "/plugin/v1/register", headers=adm_hdr, data=signed_manifest)
assert st == 200, (st, ok_reg_raw)
ok_reg = json.loads(ok_reg_raw)
assert ok_reg.get("verificationStatus") == "verified", ok_reg
assert ok_reg.get("verified") is True and ok_reg.get("trustedMacrosExec") is True, ok_reg
assert ok_reg.get("signerKeyId") == key_id, ok_reg

st, _, keys_list_raw = req("GET", admin_base + "/admin/v1/plugins/keys", headers=adm_hdr)
assert st == 200 and any(k["keyId"] == key_id for k in json.loads(keys_list_raw).get("keys", []))
st, _, _ = req("DELETE", f"{admin_base}/admin/v1/plugins/keys/{key_id}", headers=adm_hdr)
assert st == 200, st
print("PASS: R4 Ed25519 plugin signing, trusted keys & boundary verified")

# R5: Audio Routing Profiles list, audio:write scope gate & atomic persistence.
st, _, ap_raw = req("GET", pub_base + "/api/v1/audio/profiles", headers=guest_hdr)
assert st == 200, (st, ap_raw)
ap_ids = {p["id"] for p in json.loads(ap_raw).get("profiles", [])}
for req_prof in ("focus", "call", "stream"):
    assert req_prof in ap_ids, f"missing default audio profile {req_prof} in {ap_ids}"

st, _, _ = req("PUT", pub_base + "/api/v1/audio/profiles/fv-custom", headers=guest_hdr, data={"name": "GuestFail", "masterVolume": 0.5, "masterMuted": False})
assert st == 403, f"expected 403 guest PUT /api/v1/audio/profiles/fv-custom, got {st}"
st, _, _ = req("POST", pub_base + "/api/v1/audio/profiles/focus/apply", headers=guest_hdr, data={})
assert st == 403, f"expected 403 guest POST /api/v1/audio/profiles/focus/apply, got {st}"

st, _, put_raw = req("PUT", pub_base + "/api/v1/audio/profiles/fv-custom", headers=owner_hdr, data={"name": "FV Custom", "masterVolume": 0.42, "masterMuted": True})
assert st == 200, (st, put_raw)
with open(os.path.join(state_dir, "deck.json"), "r", encoding="utf-8") as f:
    persisted_deck = json.load(f)
assert any(p["id"] == "fv-custom" and abs(p["masterVolume"] - 0.42) < 1e-6 for p in persisted_deck.get("audioProfiles", [])), "fv-custom audio profile not atomically persisted"

st, _, _ = req("DELETE", pub_base + "/api/v1/audio/profiles/fv-custom", headers=owner_hdr)
assert st == 200, st
print("PASS: R5 Audio Routing Profiles scope gate & atomic persistence verified")

# R6: Stream Deck HID capability, Marketplace import (ARMED) & icon serving.
st, _, sd_raw = req("GET", pub_base + "/api/v1/streamdeck/devices", headers=guest_hdr)
assert st == 200, (st, sd_raw)
sd_obj = json.loads(sd_raw)
assert "devices" in sd_obj and "capability" in sd_obj and sd_obj["capability"].get("backend"), sd_obj

mini_png = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=")
zip_buf = io.BytesIO()
with zipfile.ZipFile(zip_buf, "w", zipfile.ZIP_DEFLATED) as zf:
    zf.writestr("FVTest.sdProfile/manifest.json", json.dumps({"Name": "FV Pack", "Pages": {"Current": "p1", "Pages": ["p1"]}}))
    zf.writestr("FVTest.sdProfile/Profiles/p1/manifest.json", json.dumps({
        "Name": "FV Deck Page",
        "Controllers": [{"Type": "Keypad", "Actions": {"0,0": {"Name": "Play Media", "UUID": "com.elgato.streamdeck.system.multimedia", "States": [{"Title": "PLAY", "Image": "Icons/play.png"}]}}}],
    }))
    zf.writestr("FVTest.sdProfile/Profiles/p1/Icons/play.png", mini_png)
    zf.writestr("FVTest.sdProfile/unsafe.sh", "#!/bin/sh\necho ignored\n")
zip_bytes = zip_buf.getvalue()

st, _, _ = req_raw("POST", pub_base + "/api/v1/deck/import/streamdeck?mode=merge", headers={**owner_hdr, "Content-Type": "application/zip"}, body=zip_bytes)
assert st == 403, f"expected 403 unarmed streamdeck import, got {st}"

st, _, raw = req("POST", pub_base + "/api/v1/interlock/arm", headers=owner_hdr, data={"scope": "ops:admin"})
assert st == 200, st
arm_tok = json.loads(raw)["armToken"]
st, _, imp_raw = req_raw("POST", pub_base + "/api/v1/deck/import/streamdeck?mode=merge", headers={**owner_hdr, "X-Cyberdeck-Arm-Token": arm_tok, "Content-Type": "application/zip"}, body=zip_bytes)
assert st == 200, (st, imp_raw)
imp_res = json.loads(imp_raw)
rep = imp_res.get("report", {})
assert rep.get("kind") == "profile" and rep.get("pagesAdded") == 1 and rep.get("widgetsAdded") == 1 and rep.get("iconsImported") == 1, rep
assert any("ignored executable/script payload" in w for w in rep.get("warnings", [])), rep

icon_url = None
for p in imp_res["deck"]["pages"]:
    for w in p.get("widgets", []):
        u = (w.get("config") or {}).get("iconUrl")
        if u and u.startswith("/api/v1/icons/"):
            icon_url = u
            break
assert icon_url, "imported widget missing iconUrl"

st, _, _ = req("GET", pub_base + icon_url)
assert st == 401, f"expected 401 unauthenticated icon fetch, got {st}"
st, ihdrs, ibody = req_raw("GET", f"{pub_base}{icon_url}?token={guest_tok}")
assert st == 200 and ibody == mini_png, (st, len(ibody))
assert (ihdrs.get("X-Content-Type-Options") or "").lower() == "nosniff", ihdrs
assert "sandbox" in (ihdrs.get("Content-Security-Policy") or "").lower(), ihdrs
print("PASS: R6 Stream Deck capabilities, ARMED pack import & icon endpoint verified")

# R7: TRMNL Local OTA Firmware upload, /api/v1/display metadata, download & SHA-256 check.
st, _, _ = req("GET", pub_base + "/admin/v1/firmware")
assert st == 404, f"expected 404 public /admin/v1/firmware, got {st}"

fw_bytes = b"CYBERDECK-TRMNL-OTA-TEST-BIN-1.5.0\x00\x01\x02\x03" * 32
fw_sha = hashlib.sha256(fw_bytes).hexdigest()
st, _, fw_up_raw = req_raw(
    "POST",
    admin_base + "/admin/v1/firmware/upload",
    headers={
        **adm_hdr,
        "Content-Type": "application/octet-stream",
        "X-Firmware-Filename": "trmnl-fv.bin",
        "X-Firmware-Version": "1.5.0",
        "X-Firmware-SHA256": fw_sha,
        "X-Firmware-Update": "true",
        "X-Firmware-Reset": "false",
    },
    body=fw_bytes,
)
assert st == 200, (st, fw_up_raw)
fw_rel = json.loads(fw_up_raw)
assert fw_rel["filename"] == "trmnl-fv.bin" and fw_rel["sha256"] == fw_sha and fw_rel["size"] == len(fw_bytes), fw_rel

st, _, disp_fw_raw = req("GET", pub_base + "/api/v1/display?w=800&h=480&theme=eink&layout=hud", headers=guest_hdr)
assert st == 200, (st, disp_fw_raw)
disp_fw = json.loads(disp_fw_raw)
assert disp_fw.get("update_firmware") is True, disp_fw
assert disp_fw.get("firmware_url") == "/api/v1/display/firmware/trmnl-fv.bin", disp_fw
assert disp_fw.get("firmware_sha256") == fw_sha, disp_fw
assert disp_fw.get("firmware_size") == len(fw_bytes), disp_fw
assert disp_fw.get("firmware_version") == "1.5.0", disp_fw

st, _, disp_same_raw = req("GET", pub_base + "/api/v1/display?fw_version=1.5.0&w=800&h=480&theme=eink&layout=hud", headers=guest_hdr)
assert st == 200 and json.loads(disp_same_raw).get("update_firmware") is False, disp_same_raw

st, fwhdrs, dl_bytes = req_raw("GET", pub_base + disp_fw["firmware_url"], headers=guest_hdr)
assert st == 200 and dl_bytes == fw_bytes, (st, len(dl_bytes))
fwhdrs_low = {k.lower(): v for k, v in fwhdrs.items()}
assert fwhdrs_low.get("x-firmware-sha256") == fw_sha, fwhdrs
assert fwhdrs_low.get("x-content-type-options", "").lower() == "nosniff", fwhdrs

st, _, _ = req("GET", f"{pub_base}{disp_fw['firmware_url']}?sha256={'0'*64}", headers=guest_hdr)
assert st == 409, f"expected 409 firmware sha256 mismatch, got {st}"

st, _, _ = req("DELETE", admin_base + "/admin/v1/firmware", headers=adm_hdr)
assert st == 200, st
st, _, disp_cleared_raw = req("GET", pub_base + "/api/v1/display?w=800&h=480&theme=eink&layout=hud", headers=guest_hdr)
assert st == 200 and json.loads(disp_cleared_raw).get("update_firmware") is False, disp_cleared_raw
print("PASS: R7 TRMNL local OTA firmware upload, display push, download & cleanup verified")

# Modern & Legacy UI serving + nosniff.
for path in ("/app/", "/legacy/"):
    st, hdrs, body = req("GET", pub_base + path)
    assert st == 200 and b"CYBERDECK" in body.upper(), (path, st)
    assert (hdrs.get("X-Content-Type-Options") or "").lower() == "nosniff", (path, hdrs)
    if path == "/legacy/":
        for widget_tok in (b"l-vu-meter", b"l-dial-mode", b"l-meeting-state", b"l-beacon-card", b"l-safety-cover", b"l-core-matrix", b"l-glyph-matrix", b"l-split-flap", b"l-watch-crop"):
            assert widget_tok in body, f"/legacy/index.html missing parity element {widget_tok}"

print("PASS: All R1-R7 API, scope, macro, MCP, E-Ink, template, plugin, audio, Stream Deck, OTA, and UI checks passed")
PY

# Verify stdio-to-HTTP MCP bridge script without leaking launch.secret.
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

# Tear down first daemon before launching --demo daemon.
kill "$PID" 2>/dev/null || true
wait "$PID" 2>/dev/null || true
PID=""

echo "==> [4/5] Live --demo Daemon Feature Matrix Smoke Check"
DEMO_DIR="$TMP_DIR/demo"
mkdir -p "$DEMO_DIR"
"$BIN" \
  --demo \
  --headless \
  --allow-legacy-http \
  --config "$DEMO_DIR" \
  --bind-admin "127.0.0.1:$DEMO_ADMIN_PORT" \
  --bind-public "127.0.0.1:$DEMO_PUB_PORT" \
  >"$TMP_DIR/demo.log" 2>&1 &
DEMO_PID="$!"

DEMO_ADMIN_BASE="http://127.0.0.1:$DEMO_ADMIN_PORT"
DEMO_PUB_BASE="http://127.0.0.1:$DEMO_PUB_PORT"

for _ in $(seq 1 50); do
  if [[ -f "$DEMO_DIR/launch.secret" ]] && curl -fsS "$DEMO_PUB_BASE/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 0.1
done
test -f "$DEMO_DIR/launch.secret"
DEMO_SECRET="$(tr -d ' \t\r\n' < "$DEMO_DIR/launch.secret")"
test -n "$DEMO_SECRET"

python3 - <<'PY' "$DEMO_ADMIN_BASE" "$DEMO_PUB_BASE" "$DEMO_SECRET"
import json
import sys
import urllib.error
import urllib.request

admin_base, pub_base, secret = sys.argv[1:4]
adm_hdr = {"X-Cyberdeck-Launch-Secret": secret}

def req_raw(method, url, headers=None, body=None):
    hdrs = dict(headers or {})
    r = urllib.request.Request(url, data=body, headers=hdrs, method=method)
    try:
        with urllib.request.urlopen(r, timeout=5) as resp:
            return resp.status, dict(resp.headers), resp.read()
    except urllib.error.HTTPError as e:
        return e.code, dict(e.headers), e.read()

def req(method, url, headers=None, data=None):
    hdrs = dict(headers or {})
    body = None
    if data is not None:
        body = json.dumps(data).encode("utf-8")
        hdrs.setdefault("Content-Type", "application/json")
    return req_raw(method, url, headers=hdrs, body=body)

# Pair owner & guest on --demo daemon.
st, _, raw = req("POST", admin_base + "/admin/v1/pairing/open", headers=adm_hdr, data={"ttlSeconds": 60})
assert st == 200, st
tok = json.loads(raw)["token"]
st, _, raw = req("POST", pub_base + "/api/v1/pair/request", data={"deviceName": "DemoOwner", "pairToken": tok})
assert st == 200, (st, raw)
owner = json.loads(raw)
all_scopes = ["hud:view","telemetry:read","macros:exec","audio:write","input:pointer","input:keyboard","mirror:view","terminal:pty","ops:admin"]
st, _, _ = req("POST", f"{admin_base}/admin/v1/devices/{owner['deviceId']}/scopes", headers=adm_hdr, data={"scopes": all_scopes})
assert st == 200, st
owner_hdr = {"Authorization": "Bearer " + owner["legacySessionToken"]}

# 1. /api/v1/audio/peak
st, _, raw = req("GET", pub_base + "/api/v1/audio/peak", headers=owner_hdr)
assert st == 200, (st, raw)
pk = json.loads(raw)
assert "peak" in pk and "rms" in pk and pk.get("available") is True, pk

# 2. /api/v1/agents/budget
st, _, raw = req("GET", pub_base + "/api/v1/agents/budget", headers=owner_hdr)
assert st == 200, (st, raw)
bdg = json.loads(raw)
assert "day" in bdg and "totalTokens" in bdg and "totalCostUsd" in bdg, bdg

# 3. /api/v1/git/status (missing widgetId rejected with 404; allowlisted demo-git-status allowed)
st_missing, _, _ = req("GET", pub_base + "/api/v1/git/status", headers=owner_hdr)
assert st_missing == 404, f"expected 404 without widgetId, got {st_missing}"
st, _, raw = req("GET", pub_base + "/api/v1/git/status?widgetId=demo-git-status", headers=owner_hdr)
assert st == 200, (st, raw)
gs = json.loads(raw)
assert "available" in gs and "insertions" in gs and "deletions" in gs, gs

# 4. /api/v1/calendar/next + /api/v1/focus/pomodoro
st, _, raw = req("GET", pub_base + "/api/v1/calendar/next", headers=owner_hdr)
assert st == 200, (st, raw)
cal = json.loads(raw)
assert "focus" in cal and "inMeeting" in cal, cal

st, _, raw = req("POST", pub_base + "/api/v1/focus/pomodoro", headers=owner_hdr, data={"action": "start"})
assert st == 200 and json.loads(raw)["mode"] == "work", (st, raw)
st, _, raw = req("POST", pub_base + "/api/v1/focus/pomodoro", headers=owner_hdr, data={"action": "reset"})
assert st == 200 and json.loads(raw)["mode"] == "idle", (st, raw)

# 5. /api/v1/theme/validate
valid_pack = {
    "schemaVersion": 1, "id": "fv-braun", "name": "FV Braun",
    "baseTheme": "braun", "accentPreset": "braun_orange", "accentHex": "#FF5500",
    "dotDensity": "normal", "cornerRadiusScale": 1.0, "fontScale": 1.0,
}
st, _, _ = req("POST", pub_base + "/api/v1/theme/validate", headers=owner_hdr, data=valid_pack)
assert st == 200, st
st, _, _ = req("POST", pub_base + "/api/v1/theme/validate", headers=owner_hdr, data={**valid_pack, "accentHex": "bad"})
assert st == 400, st

# 6. /api/v1/deck/card.svg & /api/v1/deck/card.png (and strip check)
st, svg_hdrs, svg = req_raw("GET", pub_base + "/api/v1/deck/card.svg", headers=owner_hdr)
assert st == 200 and b"<svg" in svg and (svg_hdrs.get("X-Content-Type-Options") or "").lower() == "nosniff", (st, svg_hdrs)
assert b"127.0.0.1" not in svg and secret.encode("utf-8") not in svg, "deck/card.svg leaked sensitive data"
st, png_hdrs, png = req_raw("GET", pub_base + "/api/v1/deck/card.png", headers=owner_hdr)
assert st == 200 and png[:8] == b"\x89PNG\r\n\x1a\n" and (png_hdrs.get("X-Content-Type-Options") or "").lower() == "nosniff", (st, png_hdrs)

# 7. /api/v1/render/frame.png
st, _, dtok_raw = req("POST", admin_base + "/admin/v1/display-token/rotate", headers=adm_hdr)
assert st == 200, st
dtok = json.loads(dtok_raw)["displayToken"]
st, _, frame_png = req_raw("GET", f"{pub_base}/api/v1/render/frame.png?w=800&h=480&theme=eink&layout=hud&displayToken={dtok}")
assert st == 200 and frame_png[:8] == b"\x89PNG\r\n\x1a\n" and len(frame_png) <= 92160, (st, len(frame_png))

# 8. ?crop= validation, /api/v1/fleet/hosts, /api/v1/wol/wake interlock, onboarding single-use token, /admin/v1/summary
st, _, _ = req("GET", pub_base + "/api/v1/mirror/frame.jpg?crop=bad", headers=owner_hdr)
assert st == 400, f"expected 400 invalid ?crop=, got {st}"
st, _, _ = req("GET", pub_base + "/api/v1/mirror/stream?crop=bad", headers=owner_hdr)
assert st == 400, f"expected 400 invalid stream ?crop=, got {st}"
st, _, raw = req("GET", pub_base + "/api/v1/fleet/hosts", headers=owner_hdr)
assert st == 200 and "hosts" in json.loads(raw), (st, raw)
st, _, _ = req("POST", pub_base + "/api/v1/wol/wake", headers=owner_hdr, data={"mac": "AA:BB:CC:DD:EE:FF"})
assert st == 403, f"expected 403 unarmed wol/wake, got {st}"

st, _, ob_raw = req("POST", admin_base + "/admin/v1/onboarding/open", headers=adm_hdr, data={})
assert st == 200, (st, ob_raw)
ob_url = json.loads(ob_raw)["url"]
st, _, ob_html = req_raw("GET", ob_url)
assert st == 200 and b"ONBOARDING" in ob_html.upper() and secret.encode("utf-8") not in ob_html, st
st, _, _ = req_raw("GET", ob_url)
assert st == 401, f"expected 401 replayed bootstrap token, got {st}"
st, _, _ = req_raw("GET", pub_base + "/admin/v1/onboard")
assert st == 404, f"expected 404 public /admin/v1/onboard, got {st}"

st, _, sum_raw = req("GET", admin_base + "/admin/v1/summary", headers=adm_hdr)
assert st == 200, (st, sum_raw)
sum_obj = json.loads(sum_raw)
for k in ("cpuPercent", "memPercent", "agentsRunning", "beacons", "tally", "focus"):
    assert k in sum_obj, f"/admin/v1/summary missing {k}"
print("PASS: --demo API endpoints, card exports, crop validation, onboarding & summary verified")

# Satellite Edge Node Federation (Phase 6: FED-01..FED-04)
st, _, sat_open = req("POST", admin_base + "/admin/v1/pairing/open", headers=adm_hdr, data={"ttlSeconds": 60})
assert st == 200, (st, sat_open)
sat_pin = json.loads(sat_open)["pin"]
st, _, sat_req = req("POST", pub_base + "/api/v1/pair/request", data={"deviceName": "verify-sat", "deviceType": "satellite", "pin": sat_pin})
assert st == 202, (st, sat_req)
sat_rid = json.loads(sat_req)["requestId"]
st, _, sat_app = req("POST", admin_base + "/admin/v1/pairing/approve", headers=adm_hdr, data={"requestId": sat_rid, "scopes": ["hud:view", "telemetry:read", "macros:exec"]})
assert st == 200, (st, sat_app)
sat_obj = json.loads(sat_app)
sat_id = sat_obj["deviceId"]
sat_hdr = {"Authorization": "Bearer " + sat_obj["credential"]}

st, _, rep_raw = req("POST", pub_base + "/api/v1/satellites/report", headers=sat_hdr, data={"name": "verify-sat", "arch": "linux/arm64", "batteryPct": 77, "tempC": 41.2, "dnsSinkholeActive": True, "dnsBlockedCount": 9, "buttons": ["event0"]})
assert st == 200, (st, rep_raw)
st, _, ev_raw = req("POST", pub_base + "/api/v1/satellites/event", headers=sat_hdr, data={"kind": "button", "control": "key:1", "value": 1})
assert st == 200, (st, ev_raw)
st, _, pub_sats = req("GET", pub_base + "/api/v1/satellites", headers=owner_hdr)
assert st == 200, (st, pub_sats)
sats_list = json.loads(pub_sats)["satellites"]
assert any(s["deviceId"] == sat_id and s["report"]["batteryPct"] == 77 and len(s.get("recentEvents", [])) >= 1 for s in sats_list), sats_list
st, _, adm_sats = req("GET", admin_base + "/admin/v1/satellites", headers=adm_hdr)
assert st == 200 and any(s["deviceId"] == sat_id for s in json.loads(adm_sats)["satellites"]), adm_sats
st, _, _ = req("DELETE", admin_base + "/admin/v1/devices/" + sat_id, headers=adm_hdr)
assert st == 200, st
st, _, _ = req("POST", pub_base + "/api/v1/satellites/report", headers=sat_hdr, data={"batteryPct": 50})
assert st == 401, f"expected 401 from revoked satellite, got {st}"
print("PASS: Satellite Edge Node Federation report/event/listing/revocation verified")
PY

echo "==> [5/5] CLI Subcommands Check (status --short, install-hooks --dry-run, watch)"
STATUS_OUT="$("$BIN" status --short --config "$DEMO_DIR" --bind-admin "127.0.0.1:$DEMO_ADMIN_PORT")"
case "$STATUS_OUT" in
  *"CPU "*"AGENTS"*"APPROVAL"*) ;;
  *) echo "FAIL: unexpected status --short output: $STATUS_OUT" >&2; exit 1 ;;
esac

HOOKS_OUT="$("$BIN" install-hooks claude --dry-run --config "$DEMO_DIR" --bind-admin "127.0.0.1:$DEMO_ADMIN_PORT")"
case "$HOOKS_OUT" in
  *"$DEMO_SECRET"*) echo "FAIL: install-hooks --dry-run leaked launch.secret!" >&2; exit 1 ;;
esac
case "$HOOKS_OUT" in
  *"hook-event"*) ;;
  *) echo "FAIL: install-hooks --dry-run missing hook-event command" >&2; exit 1 ;;
esac

"$BIN" watch --config "$DEMO_DIR" --bind-admin "127.0.0.1:$DEMO_ADMIN_PORT" -- true
set +e
"$BIN" watch --config "$DEMO_DIR" --bind-admin "127.0.0.1:$DEMO_ADMIN_PORT" -- false
WATCH_FAIL_RC=$?
set -e
if [[ "$WATCH_FAIL_RC" -eq 0 ]]; then
  echo "FAIL: cyberdeck watch -- false unexpectedly exited 0" >&2
  exit 1
fi

SUMMARY_AFTER="$(curl -fsS -H "X-Cyberdeck-Launch-Secret: $DEMO_SECRET" "$DEMO_ADMIN_BASE/admin/v1/summary")"
python3 - <<'PY' "$SUMMARY_AFTER"
import json, sys
s = json.loads(sys.argv[1])
beacons = s.get("beacons") or {}
assert any(b.get("state") == "fail" for b in beacons.values()), beacons
print("PASS: status --short, install-hooks --dry-run, and watch beacon pass/fail verified")
PY

echo "=== ALL CYBERDECK 20-FEATURE VERIFICATION GATES PASSED ==="
