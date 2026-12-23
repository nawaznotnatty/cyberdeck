package transport

import "net/http"

// adminConsoleHTML is mounted on the Loopback Admin Listener at GET/HEAD /admin/v1/ui.
// No secret is ever embedded in this markup; the operator pastes launch.secret into
// browser memory only for authenticated /admin/v1/* API requests.
const adminConsoleHTML = `<!doctype html>
<html lang="en" data-theme="dark">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>CYBERDECK // LOOPBACK ADMIN</title>
  <style>
    :root, html[data-theme="dark"] {
      --bg: #0A0A0A; --bg-inset: #050505; --surface: #141414; --surface-2: #1E1E1E;
      --border: #2A2A2A; --fg: #F4F4F4; --muted: #9A9A9A; --accent: #D71921; --accent-hover: #B8141B;
      --accent-fg: #FFFFFF; --radius-card: 20px; --radius-ctrl: 14px; --radius-pill: 999px;
      --sans: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", sans-serif;
      --mono: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      --dot-color: %231E1E1E;
    }
    html[data-theme="light"] {
      --bg: #EFEFEC; --bg-inset: #E5E5E0; --surface: #FFFFFF; --surface-2: #EAEAE5;
      --border: #CFCFC9; --fg: #0A0A0A; --muted: #525252; --accent: #D71921; --accent-hover: #B01219;
      --accent-fg: #FFFFFF; --radius-card: 20px; --radius-ctrl: 14px; --radius-pill: 999px;
    }
    html[data-theme="braun"] {
      --bg: #E3E4DF; --bg-inset: #D5D6D0; --surface: #F4F4F1; --surface-2: #EAEBE6;
      --border: #B8B9B2; --fg: #111110; --muted: #4E4F4A; --accent: #D71921; --accent-hover: #B01219;
      --accent-fg: #FFFFFF; --radius-card: 2px; --radius-ctrl: 2px; --radius-pill: 2px;
    }
    html[data-theme="field"] {
      --bg: #161614; --bg-inset: #0E0E0D; --surface: #22221F; --surface-2: #2E2E2A;
      --border: #3D3D37; --fg: #F4F3EE; --muted: #A5A49B; --accent: #D71921; --accent-hover: #B01219;
      --accent-fg: #FFFFFF; --radius-card: 6px; --radius-ctrl: 4px; --radius-pill: 4px;
    }
    html[data-theme="eink"] {
      --bg: #FFFFFF; --bg-inset: #FFFFFF; --surface: #FFFFFF; --surface-2: #F0F0F0;
      --border: #000000; --fg: #000000; --muted: #000000; --accent: #D71921; --accent-hover: #B01219;
      --accent-fg: #FFFFFF; --radius-card: 12px; --radius-ctrl: 8px; --radius-pill: 999px;
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      background-color: var(--bg);
      color: var(--fg);
      font-family: var(--sans);
      padding: 24px;
      line-height: 1.45;
    }
    html[data-theme="dark"] body {
      background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='20' height='20'%3E%3Ccircle cx='2' cy='2' r='1' fill='%231E1E1E'/%3E%3C/svg%3E");
      background-repeat: repeat;
    }
    .topbar {
      max-width: 1200px;
      margin: 0 0 14px;
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      justify-content: space-between;
      gap: 10px;
    }
    .topbar-right { display: flex; align-items: center; gap: 8px; }
    h1 { font-family: var(--mono); font-size: 16px; letter-spacing: 0.16em; margin: 0; display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
    .dot { width: 10px; height: 10px; border-radius: 50%; background: var(--accent); display: inline-block; flex-shrink: 0; }
    html[data-theme="braun"] .dot, html[data-theme="field"] .dot { border-radius: 2px; }
    .tag { font-family: var(--mono); font-size: 11px; border: 1px solid var(--border); background: var(--surface); padding: 3px 9px; border-radius: var(--radius-pill); letter-spacing: 0.1em; color: var(--muted); }
    .tag-locked { border-color: var(--accent); color: var(--fg); background: var(--surface-2); }
    .tag-unlocked { border-color: var(--fg); color: var(--bg); background: var(--fg); font-weight: 700; }
    .unlock-bar {
      max-width: 1200px;
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: var(--radius-card);
      padding: 16px 18px;
      margin-bottom: 14px;
    }
    .unlock-row { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
    .unlock-row .input { flex: 1; min-width: 240px; margin-bottom: 0; }
    .err-banner {
      margin-top: 10px;
      padding: 10px 14px;
      border: 1px solid var(--accent);
      border-radius: var(--radius-ctrl);
      background: var(--bg-inset);
      color: var(--fg);
      font-family: var(--mono);
      font-size: 12px;
    }
    .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(300px, 1fr)); gap: 12px; max-width: 1200px; }
    .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-card); padding: 18px; min-width: 0; }
    .label { font-family: var(--mono); font-size: 11px; font-weight: 700; color: var(--muted); letter-spacing: 0.12em; padding-bottom: 8px; margin-bottom: 12px; border-bottom: 1px dashed var(--border); display: block; }
    .input { width: 100%; min-height: 48px; background: var(--bg-inset); color: var(--fg); border: 1px solid var(--border); border-radius: var(--radius-ctrl); padding: 10px 14px; font-family: var(--mono); font-size: 13px; margin-bottom: 12px; }
    .input:focus { outline: 2px solid var(--accent); outline-offset: -1px; border-color: var(--accent); }
    .input:disabled { opacity: 0.45; cursor: not-allowed; }
    .row { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
    .stack { display: flex; flex-direction: column; gap: 10px; }
    .stack .input { margin-bottom: 0; }
    .btn { min-height: 48px; min-width: 48px; padding: 0 16px; background: var(--surface-2); color: var(--fg); border: 1px solid var(--border); border-radius: var(--radius-pill); font-family: var(--mono); font-size: 11px; font-weight: 700; letter-spacing: 0.1em; cursor: pointer; text-transform: uppercase; }
    .btn:hover:not(:disabled) { border-color: var(--fg); }
    .btn:active:not(:disabled) { background: var(--fg); color: var(--bg); }
    .btn:focus, .btn:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
    .btn:disabled { opacity: 0.42; border-style: dashed; cursor: not-allowed; }
    .btn-crimson { background: var(--accent); border-color: var(--accent); color: var(--accent-fg); }
    .btn-crimson:hover:not(:disabled) { background: var(--accent-hover); border-color: var(--accent-hover); }
    .qr-box { background: #FFFFFF; border: 1px solid var(--border); border-radius: var(--radius-ctrl); padding: 14px; display: inline-block; margin-top: 12px; }
    .qr-box img { display: block; width: 220px; height: 220px; }
    .mono-out { font-family: var(--mono); word-break: break-all; overflow-wrap: anywhere; font-size: 12px; background: var(--bg-inset); border: 1px solid var(--border); border-radius: var(--radius-ctrl); padding: 12px; margin-top: 12px; min-height: 36px; max-height: 240px; overflow-y: auto; scrollbar-width: thin; scrollbar-color: var(--border) transparent; white-space: pre-wrap; }
    .item-box { background: var(--bg-inset); border: 1px solid var(--border); border-radius: var(--radius-ctrl); padding: 12px; margin-top: 10px; }
    .item-title { font-family: var(--mono); font-size: 12px; font-weight: 700; margin-bottom: 6px; word-break: break-word; }
    .chk-row { display: flex; flex-wrap: wrap; gap: 6px; margin: 8px 0; }
    .chk { display: inline-flex; align-items: center; gap: 6px; min-height: 48px; padding: 0 10px; border: 1px solid var(--border); border-radius: var(--radius-ctrl); background: var(--surface); font-family: var(--mono); font-size: 11px; cursor: pointer; }
    .chk input { width: 18px; height: 18px; accent-color: var(--accent); }
    .badge { display: inline-block; font-family: var(--mono); font-size: 11px; font-weight: 700; letter-spacing: 0.08em; padding: 2px 8px; border-radius: var(--radius-pill); border: 1px solid var(--border); background: var(--surface); color: var(--muted); margin-left: 6px; text-transform: uppercase; }
    .badge-verified { border-color: var(--fg); color: var(--fg); background: var(--surface-2); }
    .badge-unverified { border-color: var(--accent); color: var(--fg); background: var(--bg-inset); }
    .log-line { font-family: var(--mono); padding: 4px 0; border-bottom: 1px dashed var(--border); font-size: 11px; }
    .log-line:last-child { border-bottom: none; }
    .muted { color: var(--muted); font-size: 12px; }
    .hidden { display: none !important; }
    .span-2 { grid-column: span 2; }
    @media (max-width: 720px) { body { padding: 12px; } .grid { grid-template-columns: 1fr; } .span-2 { grid-column: span 1; } .card { border-radius: 16px; } }
  </style>
</head>
<body>
  <div class="topbar">
    <h1><span class="dot"></span> CYBERDECK <span class="tag">LOOPBACK ADMIN</span></h1>
    <div class="topbar-right">
      <button id="btn-admin-theme" class="btn" type="button" aria-label="Switch theme">DARK</button>
      <span id="auth-status" class="tag tag-locked">LOCKED</span>
    </div>
  </div>

  <section class="unlock-bar" aria-label="Admin Session Unlock">
    <span class="label">ADMIN SESSION UNLOCK // LAUNCH SECRET (MEMORY ONLY)</span>
    <div class="unlock-row">
      <input id="sec" class="input" type="password" autocomplete="off" spellcheck="false" placeholder="Paste contents of launch.secret" aria-label="Launch secret" />
      <button id="btn-unlock" class="btn btn-crimson" type="button">UNLOCK CONSOLE</button>
      <button id="btn-refresh" class="btn" type="button" data-requires-unlock="1" disabled="disabled">LOAD STATUS</button>
      <button id="btn-lock" class="btn" type="button" data-requires-unlock="1" disabled="disabled">LOCK / CLEAR</button>
    </div>
    <div id="auth-error" class="err-banner hidden" role="alert"></div>
    <div id="status-out" class="mono-out muted" role="status" aria-live="polite">Locked. Paste launch.secret and press UNLOCK CONSOLE (stored in JS memory only).</div>
  </section>

  <div class="grid">
    <section class="card">
      <span class="label">E-INK DISPLAY TOKEN (/api/v1/render/frame.png)</span>
      <p class="muted">Read-only revocable token for ESP32 / TRMNL panels.</p>
      <div class="row">
        <button id="btn-dt-rotate" class="btn btn-crimson" type="button" data-requires-unlock="1" data-armed-crimson="1" disabled="disabled">ROTATE TOKEN</button>
        <button id="btn-dt-copy" class="btn" type="button" data-requires-unlock="1" disabled="disabled">COPY FRAME URL</button>
        <button id="btn-dt-revoke" class="btn" type="button" data-requires-unlock="1" disabled="disabled">REVOKE</button>
      </div>
      <div id="dt-url" class="mono-out muted">No token rotated in this session.</div>
    </section>

    <section class="card">
      <span class="label">PAIRING WINDOW (ONE-TIME QR + 6-DIGIT PIN)</span>
      <div class="row">
        <button id="btn-pair-open" class="btn btn-crimson" type="button" data-requires-unlock="1" data-armed-crimson="1" disabled="disabled">OPEN PAIRING</button>
      </div>
      <div id="pair-out" class="mono-out muted">Pairing closed.</div>
      <div id="qr-wrap" class="qr-box hidden"><img id="qr-img" alt="Pairing QR code" /></div>
    </section>

    <section class="card">
      <span class="label">PENDING PAIRING QUEUE</span>
      <div id="pending-out" class="muted">No pending requests loaded.</div>
    </section>

    <section class="card">
      <span class="label">BACKUPS &amp; EXPORT</span>
      <div class="row">
        <button id="btn-backup-create" class="btn btn-crimson" type="button" data-requires-unlock="1" data-armed-crimson="1" disabled="disabled">CREATE BACKUP</button>
        <button id="btn-export" class="btn" type="button" data-requires-unlock="1" disabled="disabled">EXPORT JSON</button>
      </div>
      <div id="backups-list" class="muted">Unlock console to inspect backups.</div>
    </section>

    <section class="card span-2">
      <span class="label">PAIRED DEVICES</span>
      <div id="devices-out" class="mono-out muted">Unlock console to inspect devices.</div>
      <div id="devices-list"></div>
    </section>

    <section class="card">
      <span class="label">APPROVALS &amp; PLUGINS</span>
      <div id="approvals-out" class="mono-out muted">No approvals loaded.</div>
      <div id="plugins-list" class="muted">No plugins loaded.</div>
    </section>

    <section class="card">
      <span class="label">TRUSTED PLUGIN KEYS &amp; SIGNATURES</span>
      <input id="pk-label" class="input" type="text" placeholder="Signer label (e.g. Official Plugin Key)" aria-label="Plugin signer label" data-requires-unlock="1" disabled="disabled" />
      <input id="pk-pub" class="input" type="text" placeholder="Ed25519 public key (base64, 64-hex, or PEM)" aria-label="Ed25519 public key" data-requires-unlock="1" disabled="disabled" />
      <div class="row">
        <button id="btn-pk-add" class="btn btn-crimson" type="button" data-requires-unlock="1" data-armed-crimson="1" disabled="disabled">ADD TRUSTED KEY</button>
      </div>
      <div id="plugin-keys-list" class="muted" style="margin-top:10px;">Unlock console to inspect trusted plugin keys.</div>
      <div id="pk-status" class="mono-out muted hidden" role="status" aria-live="polite"></div>
    </section>

    <section class="card span-2">
      <span class="label">SERVICE RADAR PROBES (http://, https://, tcp://)</span>
      <div class="row">
        <input id="probe-name" class="input" style="flex:1;min-width:140px;margin-bottom:0;" type="text" placeholder="Probe name (e.g. Local DNS)" aria-label="Probe name" data-requires-unlock="1" disabled="disabled" />
        <input id="probe-target" class="input" style="flex:2;min-width:200px;margin-bottom:0;" type="text" placeholder="tcp://127.0.0.1:53 or http://..." aria-label="Probe target URL" data-requires-unlock="1" disabled="disabled" />
        <button id="btn-probe-add" class="btn btn-crimson" type="button" data-requires-unlock="1" data-armed-crimson="1" disabled="disabled">ADD PROBE</button>
        <button id="btn-probe-save" class="btn" type="button" data-requires-unlock="1" disabled="disabled">SAVE DECK PROBES</button>
      </div>
      <div id="probes-list" class="muted" style="margin-top:10px;">Unlock console to inspect Service Radar probes.</div>
      <div id="probes-status" class="mono-out muted hidden" role="status" aria-live="polite"></div>
    </section>

    <section class="card span-2">
      <span class="label">STARTER DECK TEMPLATES</span>
      <p class="muted">Merge non-destructively or replace with automatic rolling backup.</p>
      <div id="templates-list" class="muted">Unlock console to inspect starter templates.</div>
      <div id="templates-status" class="mono-out muted hidden" role="status" aria-live="polite"></div>
    </section>

    <section class="card">
      <span class="label">STREAM DECK HID &amp; PACK IMPORT</span>
      <div id="sd-devices-list" class="mono-out muted">Unlock console to enumerate Stream Deck HID devices.</div>
      <input id="sd-file" class="input" style="margin-top:12px;" type="file" accept=".streamDeckProfile,.streamDeckPlugin,.zip" aria-label="Stream Deck pack file" data-requires-unlock="1" disabled="disabled" />
      <div class="row">
        <select id="sd-mode" class="input" style="flex:1;min-width:120px;margin-bottom:0;" aria-label="Stream Deck import mode" data-requires-unlock="1" disabled="disabled">
          <option value="merge">MERGE (NON-DESTRUCTIVE)</option>
          <option value="replace">REPLACE (BACKUP FIRST)</option>
        </select>
        <label class="chk"><input id="sd-confirm" type="checkbox" data-requires-unlock="1" disabled="disabled" />CONFIRM OVERWRITE</label>
        <button id="btn-sd-import" class="btn btn-crimson" type="button" data-requires-unlock="1" data-armed-crimson="1" disabled="disabled">IMPORT PACK</button>
      </div>
      <div id="sd-status" class="mono-out muted hidden" role="status" aria-live="polite"></div>
    </section>

    <section class="card">
      <span class="label">TRMNL OTA FIRMWARE (LOCAL)</span>
      <div id="fw-status" class="mono-out muted">Unlock console to inspect staged local OTA firmware.</div>
      <div class="stack" style="margin-top:12px;">
        <input id="fw-file" class="input" type="file" accept=".bin,.ota" aria-label="Firmware binary file" data-requires-unlock="1" disabled="disabled" />
        <input id="fw-version" class="input" type="text" placeholder="Version (e.g. 1.5.0)" aria-label="Firmware version" data-requires-unlock="1" disabled="disabled" />
        <input id="fw-sha256" class="input" type="text" placeholder="Optional expected SHA-256" aria-label="Optional expected SHA-256" data-requires-unlock="1" disabled="disabled" />
      </div>
      <div class="chk-row" style="margin-top:10px;">
        <label class="chk"><input id="fw-update" type="checkbox" data-requires-unlock="1" disabled="disabled" />PUSH UPDATE (update_firmware)</label>
        <label class="chk"><input id="fw-reset" type="checkbox" data-requires-unlock="1" disabled="disabled" />RESET FIRMWARE (reset_firmware)</label>
      </div>
      <div class="row">
        <button id="btn-fw-upload" class="btn btn-crimson" type="button" data-requires-unlock="1" data-armed-crimson="1" disabled="disabled">UPLOAD FIRMWARE</button>
        <button id="btn-fw-state" class="btn" type="button" data-requires-unlock="1" disabled="disabled">APPLY FLAGS</button>
        <button id="btn-fw-delete" class="btn" type="button" data-requires-unlock="1" disabled="disabled">DELETE FIRMWARE</button>
      </div>
      <div id="fw-out" class="mono-out muted hidden" role="status" aria-live="polite"></div>
    </section>

    <section class="card span-2">
      <span class="label">DOCTOR DIAGNOSTICS &amp; REDACTED AUDIT LOG (READ-ONLY)</span>
      <div class="row">
        <button id="btn-doctor-refresh" class="btn" type="button" data-requires-unlock="1" disabled="disabled">REFRESH DOCTOR</button>
        <select id="logs-level" class="input" style="width:auto;min-width:130px;margin-bottom:0;" aria-label="Filter logs level" data-requires-unlock="1" disabled="disabled">
          <option value="ALL">LEVEL: ALL</option>
          <option value="INFO">INFO</option>
          <option value="WARN">WARN</option>
          <option value="ERROR">ERROR</option>
        </select>
        <button id="btn-logs-refresh" class="btn" type="button" data-requires-unlock="1" disabled="disabled">REFRESH LOGS</button>
      </div>
      <div id="doctor-out" class="mono-out muted" role="status" aria-live="polite">Unlock console to run diagnostics.</div>
      <div id="logs-out" class="mono-out muted" role="status" aria-live="polite">Unlock console to inspect redacted audit logs.</div>
    </section>
  </div>

  <script src="/admin/v1/ui.js"></script>
</body>
</html>`

func handleAdminUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(adminConsoleHTML))
}

const adminConsoleJS = `    var ALL_SCOPES = ["hud:view","telemetry:read","macros:exec","audio:write","input:pointer","input:keyboard","mirror:view","terminal:pty","ops:admin"];
    var memorySecret = "";
    var publicOrigin = "";
    var activeDisplayUrl = "";
    var activeDeck = null;
    var qrBlobUrl = "";

    function sec() {
      var inputEl = document.getElementById("sec");
      var v = (inputEl && inputEl.value) ? inputEl.value.trim() : "";
      if (v) {
        memorySecret = v;
      }
      return memorySecret;
    }
    function hdrs() { return { "Content-Type": "application/json", "X-Cyberdeck-Launch-Secret": sec() }; }
    function el(tag, cls, txt) {
      var n = document.createElement(tag);
      if (cls) n.className = cls;
      if (txt !== undefined) n.textContent = txt;
      return n;
    }

    var ADMIN_THEMES = ["dark","light","braun","field","eink"];
    var adminThemeIdx = 0;
    var fwDeleteArmed = false;

    function syncMutatingControls(unlocked) {
      var nodes = document.querySelectorAll("[data-requires-unlock]");
      for (var i = 0; i < nodes.length; i++) {
        nodes[i].disabled = !unlocked;
        if (nodes[i].getAttribute("data-armed-crimson") === "1") {
          nodes[i].className = unlocked ? "btn btn-crimson" : "btn";
        }
      }
      var unlockBtn = document.getElementById("btn-unlock");
      if (unlockBtn) {
        unlockBtn.className = unlocked ? "btn" : "btn btn-crimson";
      }
      if (!unlocked) {
        fwDeleteArmed = false;
        var delBtn = document.getElementById("btn-fw-delete");
        if (delBtn) {
          delBtn.textContent = "DELETE FIRMWARE";
          delBtn.className = "btn";
        }
      }
    }

    function setAuthState(unlocked, errMsg) {
      var badge = document.getElementById("auth-status");
      var errBox = document.getElementById("auth-error");
      syncMutatingControls(!!unlocked);
      if (unlocked) {
        badge.textContent = "UNLOCKED";
        badge.className = "tag tag-unlocked";
        errBox.textContent = "";
        errBox.classList.add("hidden");
      } else {
        badge.textContent = "LOCKED";
        badge.className = "tag tag-locked";
        if (errMsg) {
          errBox.textContent = errMsg;
          errBox.classList.remove("hidden");
        } else {
          errBox.textContent = "";
          errBox.classList.add("hidden");
        }
      }
    }

    (function initAdminTheme() {
      var btn = document.getElementById("btn-admin-theme");
      if (!btn) return;
      btn.onclick = function () {
        adminThemeIdx = (adminThemeIdx + 1) % ADMIN_THEMES.length;
        var t = ADMIN_THEMES[adminThemeIdx];
        document.documentElement.setAttribute("data-theme", t);
        btn.textContent = t.toUpperCase();
      };
    })();
    syncMutatingControls(false);

    function handleApiFailure(err) {
      var msg = (err && err.message) ? err.message : String(err || "unknown error");
      if (msg.indexOf("401") === 0) {
        setAuthState(false, "Invalid launch secret (HTTP 401). Verify contents of launch.secret.");
      } else {
        setAuthState(false, msg);
      }
    }

    async function api(method, path, body) {
      var s = sec();
      if (!s) {
        var emptyErr = new Error("401 Launch secret required");
        handleApiFailure(emptyErr);
        throw emptyErr;
      }
      var res = await fetch(path, { method: method, headers: hdrs(), body: body ? JSON.stringify(body) : undefined });
      var txt = await res.text();
      if (!res.ok) {
        var apiErr = new Error(res.status + " " + txt);
        if (res.status === 401) {
          setAuthState(false, "Invalid launch secret (HTTP 401). Verify contents of launch.secret.");
        }
        throw apiErr;
      }
      return txt ? JSON.parse(txt) : null;
    }

    async function apiUpload(path, formData) {
      var s = sec();
      if (!s) {
        var emptyErr = new Error("401 Launch secret required");
        handleApiFailure(emptyErr);
        throw emptyErr;
      }
      var res = await fetch(path, {
        method: "POST",
        headers: { "X-Cyberdeck-Launch-Secret": s },
        body: formData
      });
      var txt = await res.text();
      if (!res.ok) {
        var apiErr = new Error(res.status + " " + txt);
        if (res.status === 401) {
          setAuthState(false, "Invalid launch secret (HTTP 401). Verify contents of launch.secret.");
        }
        throw apiErr;
      }
      return txt ? JSON.parse(txt) : null;
    }

    function renderPending(list) {
      var box = document.getElementById("pending-out");
      box.textContent = "";
      if (!list || !list.length) {
        box.textContent = "No pending pairing requests.";
        return;
      }
      list.forEach(function (req) {
        var card = el("div", "item-box");
        card.appendChild(el("div", "item-title", (req.deviceName || req.id) + " (" + (req.deviceType || "client") + ")"));
        var chkRow = el("div", "chk-row");
        var ownerLbl = el("label", "chk");
        var ownerChk = document.createElement("input");
        ownerChk.type = "checkbox";
        ownerLbl.appendChild(ownerChk);
        ownerLbl.appendChild(document.createTextNode("OWNER"));
        chkRow.appendChild(ownerLbl);
        var scopeChks = {};
        var requested = req.requestedScopes || ["hud:view", "telemetry:read"];
        ALL_SCOPES.forEach(function (sc) {
          var l = el("label", "chk");
          var c = document.createElement("input");
          c.type = "checkbox";
          c.checked = requested.indexOf(sc) >= 0 && (sc === "hud:view" || sc === "telemetry:read");
          scopeChks[sc] = c;
          l.appendChild(c);
          l.appendChild(document.createTextNode(sc));
          chkRow.appendChild(l);
        });
        card.appendChild(chkRow);
        var row = el("div", "row");
        var btnOk = el("button", "btn btn-crimson", "APPROVE");
        btnOk.type = "button";
        btnOk.onclick = async function () {
          var scopes = ALL_SCOPES.filter(function (sc) { return scopeChks[sc].checked; });
          await api("POST", "/admin/v1/pairing/approve", { requestId: req.id, owner: ownerChk.checked, scopes: scopes });
          await refreshAll();
        };
        var btnNo = el("button", "btn", "DENY");
        btnNo.type = "button";
        btnNo.onclick = async function () {
          await api("POST", "/admin/v1/pairing/deny", { requestId: req.id });
          await refreshAll();
        };
        row.appendChild(btnOk);
        row.appendChild(btnNo);
        card.appendChild(row);
        box.appendChild(card);
      });
    }

    function renderDevices(list) {
      document.getElementById("devices-out").textContent = JSON.stringify(list || [], null, 2);
      var box = document.getElementById("devices-list");
      box.textContent = "";
      (list || []).forEach(function (d) {
        var card = el("div", "item-box");
        card.appendChild(el("div", "item-title", (d.name || d.id) + (d.owner ? " [OWNER]" : " [GUEST]")));
        var chkRow = el("div", "chk-row");
        var scopeChks = {};
        var active = d.scopes || [];
        ALL_SCOPES.forEach(function (sc) {
          var l = el("label", "chk");
          var c = document.createElement("input");
          c.type = "checkbox";
          c.checked = active.indexOf(sc) >= 0;
          scopeChks[sc] = c;
          l.appendChild(c);
          l.appendChild(document.createTextNode(sc));
          chkRow.appendChild(l);
        });
        card.appendChild(chkRow);
        var row = el("div", "row");
        var btnSave = el("button", "btn", "SAVE SCOPES");
        btnSave.type = "button";
        btnSave.onclick = async function () {
          var scopes = ALL_SCOPES.filter(function (sc) { return scopeChks[sc].checked; });
          await api("POST", "/admin/v1/devices/" + encodeURIComponent(d.id) + "/scopes", { scopes: scopes });
          await refreshAll();
        };
        var btnRev = el("button", "btn btn-crimson", "REVOKE");
        btnRev.type = "button";
        btnRev.onclick = async function () {
          await api("DELETE", "/admin/v1/devices/" + encodeURIComponent(d.id));
          await refreshAll();
        };
        row.appendChild(btnSave);
        row.appendChild(btnRev);
        card.appendChild(row);
        box.appendChild(card);
      });
    }

    function renderBackups(list) {
      var box = document.getElementById("backups-list");
      box.textContent = "";
      if (!list || !list.length) {
        box.textContent = "No rolling backups yet.";
        return;
      }
      list.forEach(function (b) {
        var name = typeof b === "string" ? b : (b.name || "");
        var card = el("div", "item-box row");
        card.style.justifyContent = "space-between";
        card.appendChild(el("span", "muted", name));
        var btn = el("button", "btn", "RESTORE");
        btn.type = "button";
        btn.onclick = async function () {
          await api("POST", "/admin/v1/backups/restore", { name: name });
          await refreshAll();
        };
        card.appendChild(btn);
        box.appendChild(card);
      });
    }

    function renderPlugins(data) {
      var box = document.getElementById("plugins-list");
      box.textContent = "";
      var plugins = (data && data.plugins) ? data.plugins : [];
      if (!plugins.length) {
        box.appendChild(el("div", "muted", data && data.safeMode ? "Safe mode enabled (0 plugins)." : "No plugins installed."));
        return;
      }
      plugins.forEach(function (p) {
        var card = el("div", "item-box row");
        card.style.justifyContent = "space-between";
        var left = el("div", "item-title", (p.name || p.id) + (p.enabled ? " [ON]" : " [OFF]"));
        var status = (p.verificationStatus === "verified" || p.verified) ? "verified" : "unverified";
        var badge = el("span", status === "verified" ? "badge badge-verified" : "badge badge-unverified", status);
        left.appendChild(badge);
        if (p.signerKeyId) {
          left.appendChild(el("span", "muted", " key:" + p.signerKeyId));
        }
        card.appendChild(left);
        var btn = el("button", "btn", p.enabled ? "DISABLE" : "ENABLE");
        btn.type = "button";
        btn.onclick = async function () {
          var act = p.enabled ? "disable" : "enable";
          await api("POST", "/admin/v1/plugins/" + encodeURIComponent(p.id) + "/" + act);
          await refreshAll();
        };
        card.appendChild(btn);
        box.appendChild(card);
      });
    }

    function renderPluginKeys(data) {
      var box = document.getElementById("plugin-keys-list");
      box.textContent = "";
      var keys = (data && data.keys) ? data.keys : [];
      if (!keys.length) {
        box.textContent = "No trusted Ed25519 plugin signing keys registered.";
        return;
      }
      keys.forEach(function (k) {
        var card = el("div", "item-box row");
        card.style.justifyContent = "space-between";
        var label = (k.label || "Trusted Key") + " (" + k.keyId + ")";
        card.appendChild(el("span", "muted", label));
        var btn = el("button", "btn", "REMOVE");
        btn.type = "button";
        btn.onclick = async function () {
          await api("DELETE", "/admin/v1/plugins/keys/" + encodeURIComponent(k.keyId));
          await refreshAll();
        };
        card.appendChild(btn);
        box.appendChild(card);
      });
    }

    function renderTemplates(data) {
      var box = document.getElementById("templates-list");
      box.textContent = "";
      var list = (data && data.templates) ? data.templates : [];
      if (!list.length) {
        box.textContent = "No starter templates available.";
        return;
      }
      list.forEach(function (tpl) {
        var card = el("div", "item-box");
        var title = tpl.name + " [" + tpl.category + "] (" + tpl.pageCount + "p / " + tpl.widgetCount + "w)";
        card.appendChild(el("div", "item-title", title));
        card.appendChild(el("div", "muted", tpl.description || ""));
        var row = el("div", "row");
        row.style.marginTop = "10px";
        var btnMerge = el("button", "btn", "MERGE");
        btnMerge.type = "button";
        btnMerge.onclick = async function () {
          var st = document.getElementById("templates-status");
          st.classList.remove("hidden");
          try {
            var res = await api("POST", "/admin/v1/templates/apply", { templateId: tpl.id, mode: "merge" });
            st.textContent = "Merged template " + res.templateId + " (" + (res.deck.pages || []).length + " total pages).";
            await refreshAll();
          } catch (e) {
            st.textContent = "Error: " + e.message;
          }
        };
        var btnReplace = el("button", "btn btn-crimson", "REPLACE (BACKUP)");
        btnReplace.type = "button";
        btnReplace.onclick = async function () {
          if (!window.confirm("Replace current deck with '" + tpl.name + "'? A rolling backup will be created first.")) return;
          var st = document.getElementById("templates-status");
          st.classList.remove("hidden");
          try {
            var res = await api("POST", "/admin/v1/templates/apply", {
              templateId: tpl.id,
              mode: "replace",
              confirmOverwrite: true,
              backupFirst: true
            });
            st.textContent = "Replaced deck with " + res.templateId + (res.backup ? " (backup: " + res.backup.name + ")" : "") + ".";
            await refreshAll();
          } catch (e) {
            st.textContent = "Error: " + e.message;
          }
        };
        row.appendChild(btnMerge);
        row.appendChild(btnReplace);
        card.appendChild(row);
        box.appendChild(card);
      });
    }

    function renderStreamDeckDevices(data) {
      var box = document.getElementById("sd-devices-list");
      var cap = (data && data.capability) ? data.capability : {};
      var devs = (data && data.devices) ? data.devices : [];
      var summary = "Backend: " + (cap.backend || "none") + " (" + (cap.available ? "AVAILABLE" : "UNAVAILABLE") + ")";
      if (cap.detail) summary += " - " + cap.detail;
      if (!devs.length) {
        box.textContent = summary + "\nNo Elgato Stream Deck HID devices connected.";
        return;
      }
      box.textContent = summary + "\n" + JSON.stringify(devs, null, 2);
    }

    function renderFirmwareStatus(data) {
      var box = document.getElementById("fw-status");
      if (!data || !data.configured || !data.release) {
        box.textContent = "No local TRMNL OTA firmware staged.";
        return;
      }
      var r = data.release;
      document.getElementById("fw-update").checked = !!r.updateFirmware;
      document.getElementById("fw-reset").checked = !!r.resetFirmware;
      if (!document.getElementById("fw-version").value) {
        document.getElementById("fw-version").value = r.version || "";
      }
      box.textContent =
        "File: " + r.filename + " | Version: " + r.version + " | Size: " + r.size + " B\n" +
        "SHA-256: " + r.sha256 + "\n" +
        "update_firmware=" + (!!r.updateFirmware) + " | reset_firmware=" + (!!r.resetFirmware);
    }

    function renderProbes() {
      var box = document.getElementById("probes-list");
      box.textContent = "";
      var probes = (activeDeck && activeDeck.serviceProbes) ? activeDeck.serviceProbes : [];
      if (!probes.length) {
        box.textContent = "No probes configured.";
        return;
      }
      probes.forEach(function (p, idx) {
        var card = el("div", "item-box row");
        card.style.justifyContent = "space-between";
        card.appendChild(el("span", "muted", p.name + "  ->  " + p.target));
        var btn = el("button", "btn", "REMOVE");
        btn.type = "button";
        btn.onclick = function () {
          activeDeck.serviceProbes.splice(idx, 1);
          renderProbes();
        };
        card.appendChild(btn);
        box.appendChild(card);
      });
    }

    function renderDoctor(rep) {
      var box = document.getElementById("doctor-out");
      if (!rep) {
        box.textContent = "No doctor report loaded.";
        return;
      }
      var lines = [
        "Cyberdeck v" + (rep.version || "?") + " (" + (rep.os || "?") + "/" + (rep.arch || "?") + ")",
        "ConfigDir: " + (rep.configDir || "(hidden)") + " | SafeMode: " + (!!rep.safeMode) + " | LegacyHTTP: " + (!!rep.legacyHttpEnabled),
        "LAN IPs: " + JSON.stringify(rep.lanIPs || []) + " | Tailscale IPs: " + JSON.stringify(rep.tailscaleIPs || [])
      ];
      (rep.capabilities || []).forEach(function (c) {
        var st = c.available ? "OK" : "UNAVAILABLE";
        var ln = "  " + c.name + ": [" + st + "] " + (c.backend || "none");
        if (c.detail) ln += " (" + c.detail + ")";
        lines.push(ln);
      });
      box.textContent = lines.join("\n");
    }

    function renderAuditLogs(data) {
      var box = document.getElementById("logs-out");
      box.textContent = "";
      var entries = (data && data.entries) ? data.entries : [];
      if (!entries.length) {
        box.textContent = "No audit log entries recorded yet.";
        return;
      }
      entries.forEach(function (ent) {
        var line = "[" + (ent.time || "") + "] " + (ent.level || "INFO") + " " + (ent.msg || "");
        if (ent.attrs && Object.keys(ent.attrs).length) {
          line += " " + JSON.stringify(ent.attrs);
        }
        box.appendChild(el("div", "log-line", line));
      });
    }

    async function refreshDoctorAndLogs() {
      var doc = await api("GET", "/admin/v1/doctor");
      renderDoctor(doc);
      var lvl = document.getElementById("logs-level").value || "ALL";
      var logs = await api("GET", "/admin/v1/logs?limit=100&level=" + encodeURIComponent(lvl));
      renderAuditLogs(logs);
    }

    async function refreshAll() {
      var st = await api("GET", "/admin/v1/status");
      setAuthState(true, "");
      var scheme = st.legacyHttpEnabled ? "http://" : "https://";
      var port = (st.publicAddr || ":9443").split(":").pop();
      publicOrigin = scheme + (st.advertisedHosts && st.advertisedHosts[0] ? st.advertisedHosts[0] : "127.0.0.1:" + port);
      document.getElementById("status-out").textContent =
        "Host: " + st.hostId.slice(0, 12) + " | FP: " + st.certFp.slice(0, 16) +
        " | Devices: " + st.deviceCount + " | Public: " + publicOrigin;
      var devs = await api("GET", "/admin/v1/devices");
      renderDevices(devs.devices || []);
      var pend = await api("GET", "/admin/v1/pairing/pending");
      renderPending(pend.pending || []);
      var bkp = await api("GET", "/admin/v1/backups");
      renderBackups(bkp.backups || []);
      var apr = await api("GET", "/admin/v1/approvals");
      document.getElementById("approvals-out").textContent = JSON.stringify(apr.approvals || [], null, 2);
      var plg = await api("GET", "/admin/v1/plugins");
      renderPlugins(plg);
      var pkeys = await api("GET", "/admin/v1/plugins/keys");
      renderPluginKeys(pkeys);
      var tpls = await api("GET", "/admin/v1/templates");
      renderTemplates(tpls);
      var sdDevs = await api("GET", "/admin/v1/streamdeck/devices");
      renderStreamDeckDevices(sdDevs);
      var fw = await api("GET", "/admin/v1/firmware");
      renderFirmwareStatus(fw);
      activeDeck = await api("GET", "/admin/v1/deck");
      renderProbes();
      await refreshDoctorAndLogs();
    }

    async function unlockAndRefresh() {
      try {
        await refreshAll();
      } catch (e) {
        handleApiFailure(e);
        document.getElementById("status-out").textContent = "Error: " + e.message;
      }
    }

    function lockConsole() {
      memorySecret = "";
      publicOrigin = "";
      activeDisplayUrl = "";
      activeDeck = null;
      document.getElementById("sec").value = "";
      setAuthState(false, "");
      document.getElementById("status-out").textContent = "Locked. Paste launch.secret and press UNLOCK CONSOLE (stored in JS memory only).";
      document.getElementById("dt-url").textContent = "No token rotated in this session.";
      document.getElementById("pair-out").textContent = "Pairing closed.";
      if (qrBlobUrl) {
        URL.revokeObjectURL(qrBlobUrl);
        qrBlobUrl = "";
      }
      document.getElementById("qr-img").removeAttribute("src");
      document.getElementById("qr-wrap").classList.add("hidden");
      document.getElementById("pending-out").textContent = "No pending requests loaded.";
      document.getElementById("devices-out").textContent = "Unlock console to inspect devices.";
      document.getElementById("devices-list").textContent = "";
      document.getElementById("backups-list").textContent = "Unlock console to inspect backups.";
      document.getElementById("approvals-out").textContent = "No approvals loaded.";
      document.getElementById("plugins-list").textContent = "No plugins loaded.";
      document.getElementById("probes-list").textContent = "Unlock console to inspect Service Radar probes.";
      document.getElementById("templates-list").textContent = "Unlock console to inspect starter templates.";
      document.getElementById("plugin-keys-list").textContent = "Unlock console to inspect trusted plugin keys.";
      document.getElementById("sd-devices-list").textContent = "Unlock console to enumerate Stream Deck HID devices.";
      document.getElementById("fw-status").textContent = "Unlock console to inspect staged local OTA firmware.";
      document.getElementById("doctor-out").textContent = "Unlock console to run diagnostics.";
      document.getElementById("logs-out").textContent = "Unlock console to inspect redacted audit logs.";
    }

    document.getElementById("sec").addEventListener("keydown", function (ev) {
      if (ev.key === "Enter") {
        ev.preventDefault();
        unlockAndRefresh();
      }
    });
    document.getElementById("btn-unlock").onclick = unlockAndRefresh;
    document.getElementById("btn-refresh").onclick = unlockAndRefresh;
    document.getElementById("btn-lock").onclick = lockConsole;

    document.getElementById("btn-doctor-refresh").onclick = async function () {
      try {
        var doc = await api("GET", "/admin/v1/doctor");
        renderDoctor(doc);
      } catch (e) {
        document.getElementById("doctor-out").textContent = "Error: " + e.message;
      }
    };

    document.getElementById("btn-logs-refresh").onclick = async function () {
      try {
        var lvl = document.getElementById("logs-level").value || "ALL";
        var logs = await api("GET", "/admin/v1/logs?limit=100&level=" + encodeURIComponent(lvl));
        renderAuditLogs(logs);
      } catch (e) {
        document.getElementById("logs-out").textContent = "Error: " + e.message;
      }
    };

    document.getElementById("logs-level").onchange = function () {
      if (sec()) {
        document.getElementById("btn-logs-refresh").onclick();
      }
    };

    document.getElementById("btn-backup-create").onclick = async function () {
      try {
        await api("POST", "/admin/v1/backups/create");
        await refreshAll();
      } catch (e) {
        document.getElementById("status-out").textContent = "Backup error: " + e.message;
      }
    };

    document.getElementById("btn-export").onclick = async function () {
      try {
        var res = await fetch("/admin/v1/export", { method: "GET", headers: { "X-Cyberdeck-Launch-Secret": sec() } });
        if (!res.ok) throw new Error(res.status + " export failed");
        var blob = await res.blob();
        var url = URL.createObjectURL(blob);
        var a = document.createElement("a");
        a.href = url;
        a.download = "cyberdeck-backup.json";
        document.body.appendChild(a);
        a.click();
        a.remove();
        setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
      } catch (e) {
        document.getElementById("status-out").textContent = "Export error: " + e.message;
      }
    };

    document.getElementById("btn-probe-add").onclick = function () {
      if (!activeDeck) return;
      var name = document.getElementById("probe-name").value.trim();
      var target = document.getElementById("probe-target").value.trim();
      if (!name || !target) return;
      if (!activeDeck.serviceProbes) activeDeck.serviceProbes = [];
      activeDeck.serviceProbes.push({ name: name, target: target });
      document.getElementById("probe-name").value = "";
      document.getElementById("probe-target").value = "";
      renderProbes();
    };

    document.getElementById("btn-probe-save").onclick = async function () {
      var ps = document.getElementById("probes-status");
      ps.classList.remove("hidden");
      try {
        if (!activeDeck) throw new Error("Unlock console first");
        activeDeck = await api("POST", "/admin/v1/deck", activeDeck);
        renderProbes();
        ps.textContent = "Saved " + ((activeDeck.serviceProbes || []).length) + " probe(s).";
      } catch (e) {
        ps.textContent = "Error: " + e.message;
      }
    };

    document.getElementById("btn-dt-rotate").onclick = async function () {
      try {
        if (!publicOrigin) await unlockAndRefresh();
        var data = await api("POST", "/admin/v1/display-token/rotate");
        activeDisplayUrl = publicOrigin + "/api/v1/render/frame.png?w=800&h=480&displayToken=" + encodeURIComponent(data.displayToken);
        document.getElementById("dt-url").textContent = activeDisplayUrl;
      } catch (e) {
        document.getElementById("dt-url").textContent = "Error: " + e.message;
      }
    };

    document.getElementById("btn-dt-copy").onclick = async function () {
      if (!activeDisplayUrl) return;
      try {
        await navigator.clipboard.writeText(activeDisplayUrl);
        document.getElementById("btn-dt-copy").textContent = "COPIED";
        setTimeout(function () { document.getElementById("btn-dt-copy").textContent = "COPY FRAME URL"; }, 1200);
      } catch (_e) {
        window.prompt("Copy E-Ink Frame URL:", activeDisplayUrl);
      }
    };

    document.getElementById("btn-dt-revoke").onclick = async function () {
      try {
        await api("DELETE", "/admin/v1/display-token");
        activeDisplayUrl = "";
        document.getElementById("dt-url").textContent = "Display token revoked.";
      } catch (e) {
        document.getElementById("dt-url").textContent = "Error: " + e.message;
      }
    };

    document.getElementById("btn-pair-open").onclick = async function () {
      try {
        var data = await api("POST", "/admin/v1/pairing/open", { ttlSeconds: 120 });
        document.getElementById("pair-out").textContent = "PIN: " + data.pin + " | Payload: " + data.qrPayload;
        var qrRes = await fetch("/admin/v1/pairing/qr.png", { headers: hdrs() });
        if (qrRes.ok) {
          var blob = await qrRes.blob();
          if (qrBlobUrl) {
            URL.revokeObjectURL(qrBlobUrl);
            qrBlobUrl = "";
          }
          qrBlobUrl = URL.createObjectURL(blob);
          document.getElementById("qr-img").src = qrBlobUrl;
          document.getElementById("qr-wrap").classList.remove("hidden");
        }
      } catch (e) {
        document.getElementById("pair-out").textContent = "Error: " + e.message;
      }
    };

    document.getElementById("btn-pk-add").onclick = async function () {
      var st = document.getElementById("pk-status");
      st.classList.remove("hidden");
      try {
        var label = document.getElementById("pk-label").value.trim();
        var pub = document.getElementById("pk-pub").value.trim();
        var res = await api("POST", "/admin/v1/plugins/keys", { label: label, publicKey: pub });
        document.getElementById("pk-label").value = "";
        document.getElementById("pk-pub").value = "";
        st.textContent = "Added trusted key " + res.keyId + ".";
        await refreshAll();
      } catch (e) {
        st.textContent = "Error: " + e.message;
      }
    };

    document.getElementById("btn-sd-import").onclick = async function () {
      var st = document.getElementById("sd-status");
      st.classList.remove("hidden");
      try {
        var fileInput = document.getElementById("sd-file");
        if (!fileInput.files || !fileInput.files.length) throw new Error("Select a .streamDeckProfile or .streamDeckPlugin file");
        var mode = document.getElementById("sd-mode").value;
        var confirmOverwrite = document.getElementById("sd-confirm").checked;
        var fd = new FormData();
        fd.append("file", fileInput.files[0]);
        fd.append("mode", mode);
        fd.append("confirmOverwrite", confirmOverwrite ? "true" : "false");
        var res = await apiUpload("/admin/v1/streamdeck/import", fd);
        var rep = res.report || {};
        var msg = "Imported " + (rep.kind || "pack") + " '" + (rep.name || "") + "': +" + (rep.pagesAdded || 0) + " pages, +" + (rep.widgetsAdded || 0) + " widgets, +" + (rep.iconsImported || 0) + " icons.";
        if (rep.warnings && rep.warnings.length) msg += "\nWarnings: " + rep.warnings.join("; ");
        st.textContent = msg;
        fileInput.value = "";
        await refreshAll();
      } catch (e) {
        st.textContent = "Error: " + e.message;
      }
    };

    document.getElementById("btn-fw-upload").onclick = async function () {
      var out = document.getElementById("fw-out");
      out.classList.remove("hidden");
      try {
        var fileInput = document.getElementById("fw-file");
        if (!fileInput.files || !fileInput.files.length) throw new Error("Select a local .bin or .ota firmware binary");
        var fd = new FormData();
        fd.append("file", fileInput.files[0]);
        fd.append("version", document.getElementById("fw-version").value.trim());
        fd.append("sha256", document.getElementById("fw-sha256").value.trim());
        fd.append("updateFirmware", document.getElementById("fw-update").checked ? "true" : "false");
        fd.append("resetFirmware", document.getElementById("fw-reset").checked ? "true" : "false");
        var rel = await apiUpload("/admin/v1/firmware/upload", fd);
        out.textContent = "Staged " + rel.filename + " v" + rel.version + " (sha256=" + rel.sha256 + ").";
        fileInput.value = "";
        await refreshAll();
      } catch (e) {
        out.textContent = "Error: " + e.message;
      }
    };

    document.getElementById("btn-fw-state").onclick = async function () {
      var out = document.getElementById("fw-out");
      out.classList.remove("hidden");
      try {
        var rel = await api("POST", "/admin/v1/firmware/state", {
          updateFirmware: document.getElementById("fw-update").checked,
          resetFirmware: document.getElementById("fw-reset").checked,
          version: document.getElementById("fw-version").value.trim()
        });
        out.textContent = "Updated flags: update_firmware=" + (!!rel.updateFirmware) + " reset_firmware=" + (!!rel.resetFirmware);
        await refreshAll();
      } catch (e) {
        out.textContent = "Error: " + e.message;
      }
    };

    document.getElementById("btn-fw-delete").onclick = async function () {
      var out = document.getElementById("fw-out");
      var delBtn = document.getElementById("btn-fw-delete");
      out.classList.remove("hidden");
      if (!fwDeleteArmed) {
        fwDeleteArmed = true;
        delBtn.textContent = "CONFIRM DELETE";
        delBtn.className = "btn btn-crimson";
        out.textContent = "Press CONFIRM DELETE again to remove staged local firmware.";
        return;
      }
      fwDeleteArmed = false;
      delBtn.textContent = "DELETE FIRMWARE";
      delBtn.className = "btn";
      try {
        await api("DELETE", "/admin/v1/firmware");
        out.textContent = "Deleted staged local firmware.";
        await refreshAll();
      } catch (e) {
        out.textContent = "Error: " + e.message;
      }
    };`

func handleAdminUIJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(adminConsoleJS))
}
