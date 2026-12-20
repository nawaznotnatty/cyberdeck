package transport

import "net/http"

// adminConsoleHTML is mounted strictly on the Loopback Admin Listener at GET /admin/v1/ui
// behind X-Cyberdeck-Launch-Secret. No secret is ever embedded in this markup; the operator
// enters launch.secret into browser memory for subsequent admin calls.
const adminConsoleHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>CYBERDECK // LOOPBACK ADMIN</title>
  <style>
    * { box-sizing: border-box; }
    body {
      margin: 0;
      background-color: #0A0A0A;
      background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='20' height='20'%3E%3Ccircle cx='2' cy='2' r='1' fill='%231E1E1E'/%3E%3C/svg%3E");
      background-repeat: repeat;
      color: #F4F4F4;
      font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      padding: 24px;
      line-height: 1.45;
    }
    h1 { font-size: 16px; letter-spacing: 0.16em; margin: 0 0 18px; display: flex; align-items: center; gap: 10px; }
    .dot { width: 10px; height: 10px; border-radius: 50%; background: #D71921; display: inline-block; flex-shrink: 0; }
    .tag { font-size: 10px; border: 1px solid #2A2A2A; background: #141414; padding: 3px 9px; border-radius: 999px; letter-spacing: 0.12em; color: #9A9A9A; }
    .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(300px, 1fr)); gap: 12px; max-width: 1200px; }
    .card { background: #141414; border: 1px solid #2A2A2A; border-radius: 20px; padding: 18px; min-width: 0; }
    .label { font-size: 10px; font-weight: 700; color: #9A9A9A; letter-spacing: 0.14em; padding-bottom: 8px; margin-bottom: 12px; border-bottom: 1px dashed #2A2A2A; display: block; }
    .input { width: 100%; min-height: 48px; background: #050505; color: #F4F4F4; border: 1px solid #2A2A2A; border-radius: 14px; padding: 10px 14px; font-family: inherit; font-size: 13px; margin-bottom: 12px; }
    .input:focus { outline: 2px solid #D71921; outline-offset: -1px; border-color: #D71921; }
    .row { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
    .btn { min-height: 48px; min-width: 48px; padding: 0 16px; background: #1E1E1E; color: #F4F4F4; border: 1px solid #2A2A2A; border-radius: 999px; font-family: inherit; font-size: 11px; font-weight: 700; letter-spacing: 0.1em; cursor: pointer; text-transform: uppercase; }
    .btn:hover { border-color: #F4F4F4; }
    .btn:active { background: #F4F4F4; color: #0A0A0A; }
    .btn:focus-visible { outline: 2px solid #D71921; outline-offset: 2px; }
    .btn-crimson { background: #D71921; border-color: #D71921; color: #F4F4F4; }
    .btn-crimson:hover { background: #B8141B; border-color: #B8141B; }
    .qr-box { background: #FFFFFF; border: 1px solid #2A2A2A; border-radius: 14px; padding: 14px; display: inline-block; margin-top: 12px; }
    .qr-box img { display: block; width: 220px; height: 220px; }
    .mono-out { word-break: break-all; overflow-wrap: anywhere; font-size: 12px; background: #050505; border: 1px solid #2A2A2A; border-radius: 12px; padding: 12px; margin-top: 12px; min-height: 36px; max-height: 220px; overflow-y: auto; scrollbar-width: thin; scrollbar-color: #4A4A4A transparent; }
    .muted { color: #9A9A9A; font-size: 12px; }
    .hidden { display: none !important; }
    @media (max-width: 640px) { body { padding: 12px; } .grid { grid-template-columns: 1fr; } .card { border-radius: 16px; } }
  </style>
</head>
<body>
  <h1><span class="dot"></span> CYBERDECK <span class="tag">LOOPBACK ADMIN</span></h1>
  <div class="grid">
    <section class="card">
      <span class="label">LAUNCH SECRET (MEMORY ONLY)</span>
      <input id="sec" class="input" type="password" placeholder="Paste contents of launch.secret" />
      <div class="row">
        <button id="btn-refresh" class="btn btn-crimson" type="button">LOAD STATUS</button>
      </div>
      <div id="status-out" class="mono-out muted">Awaiting launch secret...</div>
    </section>

    <section class="card">
      <span class="label">E-INK DISPLAY TOKEN (/api/v1/render/frame.png)</span>
      <p class="muted">Read-only revocable token for ESP32 / TRMNL panels.</p>
      <div class="row">
        <button id="btn-dt-rotate" class="btn btn-crimson" type="button">ROTATE TOKEN</button>
        <button id="btn-dt-copy" class="btn" type="button">COPY FRAME URL</button>
        <button id="btn-dt-revoke" class="btn" type="button">REVOKE</button>
      </div>
      <div id="dt-url" class="mono-out muted">No token rotated in this session.</div>
    </section>

    <section class="card">
      <span class="label">PAIRING WINDOW (ONE-TIME QR + 6-DIGIT PIN)</span>
      <div class="row">
        <button id="btn-pair-open" class="btn btn-crimson" type="button">OPEN PAIRING</button>
      </div>
      <div id="pair-out" class="mono-out muted">Pairing closed.</div>
      <div id="qr-wrap" class="qr-box hidden"><img id="qr-img" alt="Pairing QR code" /></div>
    </section>

    <section class="card">
      <span class="label">PAIRED DEVICES</span>
      <div id="devices-out" class="mono-out muted">Load status to inspect devices.</div>
    </section>
  </div>

  <script>
    var publicOrigin = "";
    var activeDisplayUrl = "";

    function sec() { return document.getElementById("sec").value.trim(); }
    function hdrs() { return { "Content-Type": "application/json", "X-Cyberdeck-Launch-Secret": sec() }; }

    async function api(method, path, body) {
      var res = await fetch(path, { method: method, headers: hdrs(), body: body ? JSON.stringify(body) : undefined });
      var txt = await res.text();
      if (!res.ok) throw new Error(res.status + " " + txt);
      return txt ? JSON.parse(txt) : null;
    }

    document.getElementById("btn-refresh").onclick = async function () {
      try {
        var st = await api("GET", "/admin/v1/status");
        var scheme = st.legacyHttpEnabled ? "http://" : "https://";
        var port = (st.publicAddr || ":9443").split(":").pop();
        publicOrigin = scheme + (st.advertisedHosts && st.advertisedHosts[0] ? st.advertisedHosts[0] : "127.0.0.1:" + port);
        document.getElementById("status-out").textContent =
          "Host: " + st.hostId.slice(0, 12) + " | FP: " + st.certFp.slice(0, 16) +
          " | Devices: " + st.deviceCount + " | Public: " + publicOrigin;
        var devs = await api("GET", "/admin/v1/devices");
        document.getElementById("devices-out").textContent = JSON.stringify(devs.devices || [], null, 2);
      } catch (e) {
        document.getElementById("status-out").textContent = "Error: " + e.message;
      }
    };

    document.getElementById("btn-dt-rotate").onclick = async function () {
      try {
        if (!publicOrigin) await document.getElementById("btn-refresh").onclick();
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
          document.getElementById("qr-img").src = URL.createObjectURL(blob);
          document.getElementById("qr-wrap").classList.remove("hidden");
        }
      } catch (e) {
        document.getElementById("pair-out").textContent = "Error: " + e.message;
      }
    };
  </script>
</body>
</html>`

func handleAdminUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(adminConsoleHTML))
}
