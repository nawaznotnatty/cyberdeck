#!/usr/bin/env bash
set -euo pipefail

BIN="${1:-}"
if [[ -z "$BIN" || ! -x "$BIN" ]]; then
  echo "usage: $0 <path-to-cyberdeck-binary>"
  exit 1
fi

TMP_DIR="$(mktemp -d)"
PID=""
cleanup() {
  if [[ -n "$PID" ]]; then
    kill "$PID" >/dev/null 2>&1 || true
    wait "$PID" >/dev/null 2>&1 || true
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

# Pick two free ephemeral ports via python3 or node.
PORTS="$(node -e '
const net = require("node:net");
const s1 = net.createServer();
s1.listen(0, "127.0.0.1", () => {
  const p1 = s1.address().port;
  const s2 = net.createServer();
  s2.listen(0, "127.0.0.1", () => {
    const p2 = s2.address().port;
    console.log(p1 + " " + p2);
    s2.close(() => s1.close());
  });
});
')"
ADMIN_PORT="${PORTS% *}"
PUB_PORT="${PORTS#* }"
ADMIN_URL="http://127.0.0.1:${ADMIN_PORT}"
PUB_URL="http://127.0.0.1:${PUB_PORT}"

"$BIN" --headless --allow-legacy-http --config "$TMP_DIR" \
  --bind-admin "127.0.0.1:${ADMIN_PORT}" \
  --bind-public "127.0.0.1:${PUB_PORT}" >"$TMP_DIR/server.log" 2>&1 &
PID=$!

# Wait for /healthz and launch.secret.
for _ in $(seq 1 50); do
  if [[ -f "$TMP_DIR/launch.secret" ]] && curl -sf "${PUB_URL}/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 0.1
done
if ! [[ -f "$TMP_DIR/launch.secret" ]]; then
  echo "FAIL: server did not write launch.secret"
  cat "$TMP_DIR/server.log"
  exit 1
fi
SECRET="$(cat "$TMP_DIR/launch.secret")"

# Check file permissions on launch.secret (0600).
PERM="$(stat -c '%a' "$TMP_DIR/launch.secret" 2>/dev/null || stat -f '%Lp' "$TMP_DIR/launch.secret")"
if [[ "$PERM" != "600" ]]; then
  echo "FAIL: launch.secret mode is $PERM, expected 600"
  exit 1
fi

# 1. Admin serves secret-free static /admin/v1/ui shell (200) while enforcing 401 on POST /admin/v1/ui and all /admin/v1/* APIs.
UI_HTML="$(curl -sf "${ADMIN_URL}/admin/v1/ui?bootstrap=fake-probe")"
[[ "$UI_HTML" == *'id="sec"'* ]] || { echo "FAIL: admin UI missing #sec input"; exit 1; }
[[ "$UI_HTML" == *'btn-dt-rotate'* ]] || { echo "FAIL: admin UI missing display token controls"; exit 1; }
if [[ "$UI_HTML" == *"$SECRET"* ]]; then
  echo "FAIL: /admin/v1/ui leaked launch.secret!"
  exit 1
fi
CODE="$(curl -s -o /dev/null -w '%{http_code}' -X POST "${ADMIN_URL}/admin/v1/ui")"
[[ "$CODE" == "401" ]] || { echo "FAIL: expected POST /admin/v1/ui 401 without secret, got $CODE"; exit 1; }
for ep in "/admin/v1/status" "/admin/v1/status?bootstrap=fake-probe" "/admin/v1/doctor" "/admin/v1/logs"; do
  CODE="$(curl -s -o /dev/null -w '%{http_code}' "${ADMIN_URL}${ep}")"
  [[ "$CODE" == "401" ]] || { echo "FAIL: expected admin ${ep} 401 without secret, got $CODE"; exit 1; }
done
for ep in "/admin/v1/status" "/admin/v1/doctor" "/admin/v1/logs"; do
  CODE="$(curl -s -o /dev/null -w '%{http_code}' -H "X-Cyberdeck-Launch-Secret: $SECRET" "${ADMIN_URL}${ep}")"
  [[ "$CODE" == "200" ]] || { echo "FAIL: expected admin ${ep} 200 with secret, got $CODE"; exit 1; }
done

# 2. Public listener blocks unpaired requests (401) and never exposes admin/mcp (404).
for p in /admin/v1/status /admin/v1/ui /mcp; do
  CODE="$(curl -s -o /dev/null -w '%{http_code}' "${PUB_URL}${p}")"
  [[ "$CODE" == "404" ]] || { echo "FAIL: expected public $p -> 404, got $CODE"; exit 1; }
done
CODE="$(curl -s -o /dev/null -w '%{http_code}' "${PUB_URL}/api/v1/deck")"
[[ "$CODE" == "401" ]] || { echo "FAIL: expected public unpaired /api/v1/deck -> 401, got $CODE"; exit 1; }

# 3. Full pairing flow: owner + non-owner least-privilege check.
PAIR_OPEN_JSON="$(curl -sf -X POST "${ADMIN_URL}/admin/v1/pairing/open" \
  -H "X-Cyberdeck-Launch-Secret: $SECRET" \
  -H "Content-Type: application/json" -d '{}')"
PAIR_TOKEN="$(printf '%s' "$PAIR_OPEN_JSON" | node -e '
const d = JSON.parse(require("fs").readFileSync(0,"utf8"));
const qr = JSON.parse(d.qrPayload);
for (const h of (qr.hosts || [])) {
  if (h.startsWith("0.0.0.0:") || h.startsWith("127.0.0.1:")) {
    console.error("FAIL: QR payload contains non-routable host:", h);
    process.exit(1);
  }
}
console.log(d.token);
')"

OWNER_JSON="$(curl -sf -X POST "${PUB_URL}/api/v1/pair/request" \
  -H "Content-Type: application/json" \
  -d "{\"deviceName\":\"Smoke Owner\",\"pairToken\":\"${PAIR_TOKEN}\",\"requestedScopes\":[\"hud:view\",\"telemetry:read\",\"macros:exec\",\"ops:admin\",\"terminal:pty\"]}")"
OWNER_CRED="$(printf '%s' "$OWNER_JSON" | node -e 'console.log(JSON.parse(require("fs").readFileSync(0,"utf8")).credential)')"
OWNER_ID="$(printf '%s' "$OWNER_JSON" | node -e 'console.log(JSON.parse(require("fs").readFileSync(0,"utf8")).deviceId)')"

# Verify QR token is one-time use (replay rejected with 401).
CODE="$(curl -s -o /dev/null -w '%{http_code}' -X POST "${PUB_URL}/api/v1/pair/request" \
  -H "Content-Type: application/json" -d "{\"deviceName\":\"Replay\",\"pairToken\":\"${PAIR_TOKEN}\"}")"
[[ "$CODE" == "401" ]] || { echo "FAIL: replayed QR token expected 401, got $CODE"; exit 1; }

# Verify QR auto-approve did NOT grant ops:admin automatically; grant explicitly via Loopback Admin.
CODE="$(curl -s -o /dev/null -w '%{http_code}' -X PUT "${PUB_URL}/api/v1/deck" -H "Authorization: Bearer ${OWNER_CRED}" -d '{}')"
[[ "$CODE" == "403" ]] || { echo "FAIL: QR owner PUT /api/v1/deck before explicit grant expected 403, got $CODE"; exit 1; }
curl -sf -X POST "${ADMIN_URL}/admin/v1/devices/${OWNER_ID}/scopes" \
  -H "X-Cyberdeck-Launch-Secret: $SECRET" \
  -H "Content-Type: application/json" \
  -d '{"scopes":["hud:view","telemetry:read","macros:exec","ops:admin","terminal:pty"]}' >/dev/null

# Open fresh pairing window for guest device.
PAIR_TOKEN_2="$(curl -sf -X POST "${ADMIN_URL}/admin/v1/pairing/open" \
  -H "X-Cyberdeck-Launch-Secret: $SECRET" \
  -H "Content-Type: application/json" -d '{}' | node -e 'console.log(JSON.parse(require("fs").readFileSync(0,"utf8")).token)')"

GUEST_JSON="$(curl -sf -X POST "${PUB_URL}/api/v1/pair/request" \
  -H "Content-Type: application/json" \
  -d "{\"deviceName\":\"Smoke Guest\",\"pairToken\":\"${PAIR_TOKEN_2}\",\"requestedScopes\":[\"hud:view\",\"telemetry:read\",\"ops:admin\",\"terminal:pty\"]}")"
GUEST_CRED="$(printf '%s' "$GUEST_JSON" | node -e 'console.log(JSON.parse(require("fs").readFileSync(0,"utf8")).legacySessionToken)')"
GUEST_ID="$(printf '%s' "$GUEST_JSON" | node -e 'console.log(JSON.parse(require("fs").readFileSync(0,"utf8")).deviceId)')"

# Verify guest is strictly blocked (403) from ops:admin and terminal:pty.
CODE="$(curl -s -o /dev/null -w '%{http_code}' -X PUT "${PUB_URL}/api/v1/deck" -H "Authorization: Bearer ${GUEST_CRED}" -d '{}')"
[[ "$CODE" == "403" ]] || { echo "FAIL: guest PUT /api/v1/deck expected 403, got $CODE"; exit 1; }
CODE="$(curl -s -o /dev/null -w '%{http_code}' "${PUB_URL}/api/v1/pty/ws" -H "Authorization: Bearer ${GUEST_CRED}")"
[[ "$CODE" == "403" ]] || { echo "FAIL: guest /api/v1/pty/ws expected 403, got $CODE"; exit 1; }

# Grant terminal:pty explicitly via Admin, verify unarmed still gets 403 (needs ARMED).
curl -sf -X POST "${ADMIN_URL}/admin/v1/devices/${GUEST_ID}/scopes" \
  -H "X-Cyberdeck-Launch-Secret: $SECRET" \
  -H "Content-Type: application/json" \
  -d '{"scopes":["hud:view","telemetry:read","terminal:pty"]}' >/dev/null
CODE="$(curl -s -o /dev/null -w '%{http_code}' "${PUB_URL}/api/v1/pty/ws" -H "Authorization: Bearer ${GUEST_CRED}")"
[[ "$CODE" == "403" ]] || { echo "FAIL: unarmed terminal:pty expected 403, got $CODE"; exit 1; }

# 4. Pure-Go e-ink PNG renderer & TRMNL display JSON require auth or displayToken.
CODE="$(curl -s -o /dev/null -w '%{http_code}' "${PUB_URL}/api/v1/render/frame.png")"
[[ "$CODE" == "401" ]] || { echo "FAIL: unauthenticated frame.png expected 401, got $CODE"; exit 1; }
DISPLAY_TOK="$(curl -sf -X POST "${ADMIN_URL}/admin/v1/display-token/rotate" \
  -H "X-Cyberdeck-Launch-Secret: $SECRET" | node -e 'console.log(JSON.parse(require("fs").readFileSync(0,"utf8")).displayToken)')"
curl -sf -D "$TMP_DIR/frame.hdr" -o "$TMP_DIR/frame.png" "${PUB_URL}/api/v1/render/frame.png?w=800&h=480&displayToken=${DISPLAY_TOK}"
PNG_SIZE="$(stat -c '%s' "$TMP_DIR/frame.png" 2>/dev/null || stat -f '%z' "$TMP_DIR/frame.png")"
PNG_MAGIC="$(od -An -tx1 -N8 "$TMP_DIR/frame.png" | tr -d ' \n')"
[[ "$PNG_MAGIC" == "89504e470d0a1a0a" ]] || { echo "FAIL: invalid PNG magic $PNG_MAGIC"; exit 1; }
(( PNG_SIZE <= 92160 )) || { echo "FAIL: frame.png size ${PNG_SIZE} > 90 KB"; exit 1; }
grep -qi '^X-Content-Type-Options: nosniff' "$TMP_DIR/frame.hdr" || { echo "FAIL: missing nosniff header"; exit 1; }
DISPLAY_JSON="$(curl -sf -H "X-Cyberdeck-Display-Token: ${DISPLAY_TOK}" "${PUB_URL}/api/v1/display")"
[[ "$DISPLAY_JSON" == *'"refresh_rate"'* ]] || { echo "FAIL: /api/v1/display missing refresh_rate"; exit 1; }

# 5. Loopback MCP tile status propagation + live WS, SSE, and XHR poll verification.
node -e '
const http = require("node:http");
const pubUrl = process.argv[1];
const adminUrl = process.argv[2];
const secret = process.argv[3];
const ownerCred = process.argv[4];
const guestCred = process.argv[5];

async function main() {
  // Open WebSocket client (Node built-in WebSocket)
  const ws = new WebSocket(pubUrl.replace("http://", "ws://") + "/api/v1/ws?token=" + encodeURIComponent(ownerCred));
  const wsGot = new Promise((resolve, reject) => {
    const t = setTimeout(() => reject(new Error("WS timeout")), 5000);
    ws.onmessage = (ev) => {
      if (String(ev.data).includes("SMOKE_OK")) {
        clearTimeout(t);
        ws.close();
        resolve(ev.data);
      }
    };
    ws.onerror = (e) => { clearTimeout(t); reject(new Error("WS error")); };
  });

  // Open SSE stream
  const sseRes = await fetch(pubUrl + "/api/v1/events", { headers: { Authorization: "Bearer " + guestCred } });
  if (sseRes.status !== 200) throw new Error("SSE HTTP " + sseRes.status);
  const sseReader = sseRes.body.getReader();
  const sseGot = (async () => {
    let text = "";
    const deadline = Date.now() + 5000;
    while (Date.now() < deadline) {
      const { value, done } = await sseReader.read();
      if (done) break;
      text += new TextDecoder().decode(value);
      if (text.includes("SMOKE_OK")) {
        await sseReader.cancel();
        return text;
      }
    }
    throw new Error("SSE timeout");
  })();

  // Wait briefly for streams to subscribe, then fire MCP cyberdeck_set_tile_status.
  await new Promise(r => setTimeout(r, 250));
  const mcpRes = await fetch(adminUrl + "/mcp", {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Cyberdeck-Launch-Secret": secret },
    body: JSON.stringify({
      jsonrpc: "2.0", id: 1, method: "tools/call",
      params: { name: "cyberdeck_set_tile_status", arguments: { tileId: "agent-1", state: "running", progress: 99, message: "SMOKE_OK", badge: "E2E" } }
    })
  });
  if (mcpRes.status !== 200) throw new Error("MCP HTTP " + mcpRes.status);

  await Promise.all([wsGot, sseGot]);

  // Verify XHR polling endpoint returns the same delta.
  const pollRes = await fetch(pubUrl + "/api/v1/poll?since=0&timeout=100", { headers: { Authorization: "Bearer " + guestCred } });
  const pollBody = await pollRes.text();
  if (!pollBody.includes("SMOKE_OK")) throw new Error("Poll missing SMOKE_OK delta");
  console.log("PASS: live WS, SSE, XHR poll, and MCP agent.status propagation verified");
}
main().catch((e) => { console.error("FAIL:", e.message); process.exit(1); });
' "$PUB_URL" "$ADMIN_URL" "$SECRET" "$OWNER_CRED" "$GUEST_CRED"

# Verify embedded /app/ and /legacy/ return 200.
CODE="$(curl -s -o /dev/null -w '%{http_code}' "${PUB_URL}/app/")"
[[ "$CODE" == "200" ]] || { echo "FAIL: /app/ expected 200, got $CODE"; exit 1; }
CODE="$(curl -s -o /dev/null -w '%{http_code}' "${PUB_URL}/legacy/")"
[[ "$CODE" == "200" ]] || { echo "FAIL: /legacy/ expected 200, got $CODE"; exit 1; }

echo "PASS: live E2E smoke test succeeded (frame.png=${PNG_SIZE}B, launch.secret=0600, dual-listener + scopes + MCP + WS/SSE/XHR verified)"
