import { CyberdeckClient } from "../runtime/client";
import {
  drawDotClock,
  drawRadialGauge,
  drawSegmentedBar,
  drawSparkline,
  formatShortDate,
  formatTime,
} from "../runtime/dotmatrix";
import { MAX_CHART_POINTS, pushCappedPoint } from "../runtime/types";

var TOKEN_KEY = "cyberdeck_token";
var THEME_KEY = "cyberdeck_theme";
var themeList = ["dark", "light", "braun", "field", "eink"];
var themeIdx = 0;
var cpuPts: number[] = [];
var lastTelemetry: any = { cpuPercent: 0, memPercent: 0, diskPercent: 0, gpuPercent: 0 };
var lastAgentProgress = 0;
var lastAgentState = "idle";
var armToken = "";
var pendingId = "";
var streaming = false;
var muted = false;

function byId(id: string): any {
  return document.getElementById(id);
}

function palette(): any {
  var theme = themeList[themeIdx];
  if (theme === "light") {
    return { fg: "#0A0A0A", dim: "#C8C8C0", grid: "#B8B8B0", accent: "#D71921", clockDim: "#E2E2DC", shape: "circle" };
  }
  if (theme === "braun") {
    return { fg: "#111110", dim: "#D0D1CA", grid: "#B8B9B2", accent: "#D71921", clockDim: "#E5E6E0", shape: "square" };
  }
  if (theme === "field") {
    return { fg: "#F0EFEA", dim: "#34342E", grid: "#3D3D37", accent: "#D71921", clockDim: "#282824", shape: "square" };
  }
  if (theme === "eink") {
    return { fg: "#000000", dim: "#CFCFCF", grid: "#888888", accent: "#D71921", clockDim: "#EFEFEF", shape: "square" };
  }
  return { fg: "#F4F4F4", dim: "#262626", grid: "#2E2E2E", accent: "#D71921", clockDim: "#1D1D1D", shape: "circle" };
}

function getStoredToken(): string {
  try {
    return window.localStorage.getItem(TOKEN_KEY) || "";
  } catch (_e) {
    return "";
  }
}

function setStoredToken(tok: string): void {
  try {
    window.localStorage.setItem(TOKEN_KEY, tok);
  } catch (_e) {}
}

var client = new CyberdeckClient({
  token: getStoredToken(),
  onEnvelope: function (env) {
    if (!env) return;
    if (env.type === "telemetry.snapshot" && env.payload) {
      updateTelemetry(env.payload);
    } else if (env.type === "agent.status" && env.payload) {
      updateAgent(env.payload);
    } else if (env.type === "approval.request" && env.payload) {
      pendingId = String(env.payload.id || "");
      byId("l-apr-title").textContent = String(env.payload.title || "Approval");
      byId("l-approval").className = "l-banner";
    } else if (env.type === "approval.resolved") {
      pendingId = "";
      byId("l-approval").className = "l-banner hidden";
    }
  },
  onTransport: function (kind) {
    byId("l-conn").textContent = kind.toUpperCase();
    byId("l-dot").className = kind === "offline" ? "l-dot l-dot-off" : "l-dot";
  },
  onUnauthorized: function () {
    showPair();
  },
});

function drawBrands(): void {
  var p = palette();
  var b1 = byId("l-brand");
  if (b1) drawDotClock(b1, "CYBERDECK", p.fg, "transparent", { shape: p.shape });
  var b2 = byId("l-pair-brand");
  if (b2) drawDotClock(b2, "CYBERDECK", p.fg, "transparent", { shape: p.shape });
}

function showPair(): void {
  byId("l-app").className = "hidden";
  byId("l-pair").className = "l-pair";
  drawBrands();
  client.requestJSON("GET", "/api/v1/pair/info", null, function (err, _s, data) {
    if (!err && data) {
      byId("l-pair-info").textContent = "HOST " + String(data.hostId || "").slice(0, 12).toUpperCase() + " // " + (data.pairingOpen ? "PAIR OPEN" : "PAIR CLOSED");
    }
  });
}

function showApp(): void {
  byId("l-pair").className = "l-pair hidden";
  byId("l-app").className = "";
  drawBrands();
}

function updateAgent(at: any): void {
  lastAgentState = String(at.state || "idle").toLowerCase();
  lastAgentProgress = Math.max(0, Math.min(100, Number(at.progress) || 0));
  var isHot = lastAgentState === "blocked" || lastAgentState === "error";
  var isActive = isHot || lastAgentState === "running";
  byId("l-agent-txt").textContent = lastAgentState.toUpperCase();
  byId("l-agent-msg").textContent = String(at.message || "");
  byId("l-agent-dot").className = isActive ? "l-dot" : "l-dot l-dot-off";
  var p = palette();
  drawSegmentedBar(byId("l-agent-bar"), lastAgentProgress, p.fg, p.dim, p.accent, isHot, 20, p.shape);
}

function renderRingsAndSpark(): void {
  var p = palette();
  var t = lastTelemetry;
  var cpu = Math.round(Number(t.cpuPercent) || 0);
  var mem = Math.round(Number(t.memPercent) || 0);
  var dsk = Math.round(Number(t.diskPercent) || 0);
  var gpu = Math.round(Number(t.gpuPercent) || 0);

  byId("l-cpu-val").textContent = cpu + "%";
  drawSparkline(byId("l-cpu-spark"), cpuPts, p.fg, p.accent, 80, p.grid, p.shape);

  drawRadialGauge(byId("l-mem-ring"), mem, p.fg, p.dim, p.accent, 85, p.shape);
  byId("l-mem-sub").textContent = mem >= 85 ? "HIGH" : "NOMINAL";
  byId("l-mem-sub").className = mem >= 85 ? "l-sub l-sub-hot" : "l-sub";

  drawRadialGauge(byId("l-disk-ring"), dsk, p.fg, p.dim, p.accent, 85, p.shape);
  byId("l-disk-sub").textContent = dsk >= 85 ? "HIGH" : "NOMINAL";
  byId("l-disk-sub").className = dsk >= 85 ? "l-sub l-sub-hot" : "l-sub";

  drawRadialGauge(byId("l-gpu-ring"), gpu, p.fg, p.dim, p.accent, 85, p.shape);
  byId("l-gpu-sub").textContent = gpu >= 85 ? "HIGH" : "NOMINAL";
  byId("l-gpu-sub").className = gpu >= 85 ? "l-sub l-sub-hot" : "l-sub";

  var isHot = lastAgentState === "blocked" || lastAgentState === "error";
  drawSegmentedBar(byId("l-agent-bar"), lastAgentProgress, p.fg, p.dim, p.accent, isHot, 20, p.shape);
}

function updateTelemetry(t: any): void {
  lastTelemetry = t;
  var cpu = Math.round(Number(t.cpuPercent) || 0);
  cpuPts = pushCappedPoint(cpuPts, cpu, MAX_CHART_POINTS);
  renderRingsAndSpark();
}

function updateClock(): void {
  var now = new Date();
  var p = palette();
  var theme = themeList[themeIdx];
  var colon = theme === "eink" ? p.fg : (now.getSeconds() % 2 === 0 ? p.accent : p.fg);
  drawDotClock(byId("l-clock"), formatTime(now, false), p.fg, p.clockDim, { shape: p.shape, colonColor: colon });
  byId("l-date").textContent = formatShortDate(now);
}

function start(): void {
  try {
    var saved = window.localStorage.getItem(THEME_KEY) || "";
    var idx = themeList.indexOf(saved);
    if (idx >= 0) {
      themeIdx = idx;
      var scls = "theme-" + themeList[themeIdx];
      document.documentElement.className = scls;
      document.body.className = scls;
      byId("l-theme-btn").textContent = themeList[themeIdx].toUpperCase();
    }
  } catch (_e) {}
  byId("l-theme-btn").onclick = function () {
    themeIdx = (themeIdx + 1) % themeList.length;
    var cls = "theme-" + themeList[themeIdx];
    try { window.localStorage.setItem(THEME_KEY, themeList[themeIdx]); } catch (_e) {}
    document.documentElement.className = cls;
    document.body.className = cls;
    byId("l-theme-btn").textContent = themeList[themeIdx].toUpperCase();
    drawBrands();
    updateClock();
    renderRingsAndSpark();
  };
  byId("l-modern-btn").onclick = function () {
    window.location.href = "/app/";
  };
  byId("l-arm-btn").onclick = function () {
    if (armToken) {
      client.requestJSON("POST", "/api/v1/interlock/lock", {}, function () {
        armToken = "";
        byId("l-arm-btn").textContent = "LOCKED";
        byId("l-arm-btn").className = "l-btn";
      });
      return;
    }
    client.requestJSON("POST", "/api/v1/interlock/arm", { scope: "ops:admin" }, function (err, _s, d) {
      if (!err && d && d.armToken) {
        armToken = d.armToken;
        byId("l-arm-btn").textContent = "ARMED";
        byId("l-arm-btn").className = "l-btn l-btn-armed";
      }
    });
  };
  byId("l-apr-yes").onclick = function () {
    if (pendingId) client.sendCommand("approval.respond", pendingId, { approved: true });
    byId("l-approval").className = "l-banner hidden";
  };
  byId("l-apr-no").onclick = function () {
    if (pendingId) client.sendCommand("approval.respond", pendingId, { approved: false });
    byId("l-approval").className = "l-banner hidden";
  };
  byId("l-prev").onclick = function () { client.sendCommand("media.cmd", "Previous", {}); };
  byId("l-play").onclick = function () { client.sendCommand("media.cmd", "PlayPause", {}); };
  byId("l-next").onclick = function () { client.sendCommand("media.cmd", "Next", {}); };
  byId("l-mute").onclick = function () {
    muted = !muted;
    client.sendCommand("audio.set", "master", { muted: muted });
    byId("l-mute").textContent = muted ? "MUTED" : "MUTE";
    byId("l-mute").className = muted ? "l-btn l-btn-accent" : "l-btn";
  };
  byId("l-mirror").onerror = function () {
    if (!streaming) return;
    streaming = false;
    byId("l-mirror").removeAttribute("src");
    byId("l-mirror").className = "l-mirror hidden";
    byId("l-mirror-idle").className = "l-muted";
    byId("l-mirror-idle").textContent = "Stream unavailable. Check mirror:view permission or --doctor.";
    byId("l-mirror-btn").textContent = "START STREAM";
    byId("l-mirror-btn").className = "l-btn";
  };
  byId("l-mirror-btn").onclick = function () {
    streaming = !streaming;
    if (streaming) {
      var q = client.authQuery();
      byId("l-mirror-idle").className = "hidden";
      byId("l-mirror").className = "l-mirror";
      byId("l-mirror").src = "/api/v1/mirror/stream" + q + (q ? "&" : "?") + "w=640&fps=2";
      byId("l-mirror-btn").textContent = "STOP STREAM";
      byId("l-mirror-btn").className = "l-btn l-btn-accent";
    } else {
      byId("l-mirror").removeAttribute("src");
      byId("l-mirror").className = "l-mirror hidden";
      byId("l-mirror-idle").className = "l-muted";
      byId("l-mirror-idle").textContent = "Stream standby. Press START STREAM to begin MJPEG feed.";
      byId("l-mirror-btn").textContent = "START STREAM";
      byId("l-mirror-btn").className = "l-btn";
    }
  };
  byId("l-pair-btn").onclick = function () {
    var pin = (byId("l-pin").value || "").replace(/^\s+|\s+$/g, "");
    var pairToken = (byId("l-token").value || "").replace(/^\s+|\s+$/g, "");
    if (!pin && !pairToken) {
      byId("l-pair-msg").textContent = "Enter a 6-digit PIN or paste a QR pair token.";
      return;
    }
    byId("l-pair-btn").disabled = true;
    byId("l-pair-msg").textContent = "Pairing...";
    client.requestJSON("POST", "/api/v1/pair/request", { deviceName: "Legacy Tablet", deviceType: "tablet", pin: pin, pairToken: pairToken }, function (err, status, d) {
      byId("l-pair-btn").disabled = false;
      if (err) {
        byId("l-pair-msg").textContent = "Error: " + err.message;
        return;
      }
      if (status === 202) {
        byId("l-pair-msg").textContent = "Pending approval: " + d.requestId;
        return;
      }
      if (d && (d.legacySessionToken || d.credential)) {
        var tok = d.legacySessionToken || d.credential;
        setStoredToken(tok);
        client.setToken(tok);
        bootSession();
      }
    });
  };

  drawBrands();
  window.setInterval(updateClock, 1000);
  updateClock();
  renderRingsAndSpark();
  bootSession();
}

function bootSession(): void {
  client.requestJSON("GET", "/api/v1/deck", null, function (err, _s, d) {
    if (err || !d) {
      showPair();
      return;
    }
    showApp();
    client.start();
    client.requestJSON("GET", "/api/v1/telemetry/history?limit=60", null, function (hErr, _hs, h) {
      if (!hErr && h && h.points && h.points.length) {
        cpuPts = [];
        for (var i = 0; i < h.points.length; i++) {
          cpuPts = pushCappedPoint(cpuPts, Number(h.points[i].cpuPercent) || 0, MAX_CHART_POINTS);
        }
        renderRingsAndSpark();
      }
    });
    client.requestJSON("GET", "/api/v1/telemetry", null, function (tErr, _ts, t) {
      if (!tErr && t) updateTelemetry(t);
    });
    client.sendCommand("state.sync", "", {}, function (sErr, s) {
      if (!sErr && s && s.agentTiles && s.agentTiles["agent-1"]) {
        updateAgent(s.agentTiles["agent-1"]);
      }
    });
    client.sendCommand("media.state", "", {}, function (mErr, m) {
      if (!mErr && m && m.title) byId("l-media-title").textContent = String(m.title);
    });
  });
}

start();
