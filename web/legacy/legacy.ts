import { CyberdeckClient } from "../runtime/client";
import { drawDotClock, drawSparkline, formatTime } from "../runtime/dotmatrix";
import { MAX_CHART_POINTS, pushCappedPoint } from "../runtime/types";

var TOKEN_KEY = "cyberdeck_token";
var themeList = ["dark", "light", "eink"];
var themeIdx = 0;
var cpuPts: number[] = [];
var armToken = "";
var pendingId = "";
var streaming = false;
var muted = false;

function byId(id: string): any {
  return document.getElementById(id);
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
      byId("l-agent-state").textContent = String(env.payload.state || "idle").toUpperCase();
      byId("l-agent-msg").textContent = String(env.payload.message || "");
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

function showPair(): void {
  byId("l-app").className = "hidden";
  byId("l-pair").className = "l-pair";
  client.requestJSON("GET", "/api/v1/pair/info", null, function (err, _s, data) {
    if (!err && data) {
      byId("l-pair-info").textContent = "Host " + String(data.hostId || "").slice(0, 12) + " | " + (data.pairingOpen ? "PAIR OPEN" : "PAIR CLOSED");
    }
  });
}

function showApp(): void {
  byId("l-pair").className = "l-pair hidden";
  byId("l-app").className = "";
}

function updateTelemetry(t: any): void {
  var cpu = Math.round(Number(t.cpuPercent) || 0);
  var mem = Math.round(Number(t.memPercent) || 0);
  var dsk = Math.round(Number(t.diskPercent) || 0);
  var gpu = Math.round(Number(t.gpuPercent) || 0);

  byId("l-cpu-val").textContent = cpu + "%";
  cpuPts = pushCappedPoint(cpuPts, cpu, MAX_CHART_POINTS);
  var theme = themeList[themeIdx];
  var fg = theme === "dark" ? "#F4F4F4" : "#0A0A0A";
  var gc = theme === "dark" ? "#2A2A2A" : theme === "light" ? "#D0D0D0" : "#888888";
  drawSparkline(byId("l-cpu-spark"), cpuPts, fg, "#D71921", 80, gc);

  byId("l-mem-val").textContent = mem + "%";
  byId("l-mem-bar").style.width = Math.max(0, Math.min(100, mem)) + "%";
  byId("l-mem-bar").className = mem >= 85 ? "l-fill l-fill-crit" : "l-fill";

  byId("l-disk-val").textContent = dsk + "%";
  byId("l-disk-bar").style.width = Math.max(0, Math.min(100, dsk)) + "%";
  byId("l-disk-bar").className = dsk >= 85 ? "l-fill l-fill-crit" : "l-fill";

  byId("l-gpu-val").textContent = gpu + "%";
  byId("l-gpu-bar").style.width = Math.max(0, Math.min(100, gpu)) + "%";
  byId("l-gpu-bar").className = gpu >= 85 ? "l-fill l-fill-crit" : "l-fill";
}

function updateClock(): void {
  var theme = themeList[themeIdx];
  var fg = theme === "dark" ? "#F4F4F4" : "#0A0A0A";
  var dim = theme === "dark" ? "#1E1E1E" : theme === "light" ? "#E2E2E2" : "#FFFFFF";
  drawDotClock(byId("l-clock"), formatTime(new Date(), false), fg, dim);
}

function start(): void {
  byId("l-theme-btn").onclick = function () {
    themeIdx = (themeIdx + 1) % themeList.length;
    var cls = "theme-" + themeList[themeIdx];
    document.documentElement.className = cls;
    document.body.className = cls;
    byId("l-theme-btn").textContent = themeList[themeIdx].toUpperCase();
    updateClock();
    var fg2 = themeList[themeIdx] === "dark" ? "#F4F4F4" : "#0A0A0A";
    var gc2 = themeList[themeIdx] === "dark" ? "#2A2A2A" : themeList[themeIdx] === "light" ? "#D0D0D0" : "#888888";
    drawSparkline(byId("l-cpu-spark"), cpuPts, fg2, "#D71921", 80, gc2);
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
  };
  byId("l-mirror-btn").onclick = function () {
    streaming = !streaming;
    if (streaming) {
      var q = client.authQuery();
      byId("l-mirror-idle").className = "hidden";
      byId("l-mirror").className = "l-mirror";
      byId("l-mirror").src = "/api/v1/mirror/stream" + q + (q ? "&" : "?") + "w=640&fps=2";
      byId("l-mirror-btn").textContent = "STOP STREAM";
    } else {
      byId("l-mirror").src = "";
      byId("l-mirror").className = "l-mirror hidden";
      byId("l-mirror-idle").className = "l-muted";
      byId("l-mirror-btn").textContent = "START STREAM";
    }
  };
  byId("l-pair-btn").onclick = function () {
    var pin = byId("l-pin").value || "";
    var pairToken = byId("l-token").value || "";
    client.requestJSON("POST", "/api/v1/pair/request", { deviceName: "Legacy Tablet", deviceType: "tablet", pin: pin, pairToken: pairToken }, function (err, status, d) {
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

  window.setInterval(updateClock, 1000);
  updateClock();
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
        var lt = themeList[themeIdx];
        var fg = lt === "dark" ? "#F4F4F4" : "#0A0A0A";
        var gc = lt === "dark" ? "#2A2A2A" : lt === "light" ? "#D0D0D0" : "#888888";
        drawSparkline(byId("l-cpu-spark"), cpuPts, fg, "#D71921", 80, gc);
      }
    });
    client.requestJSON("GET", "/api/v1/telemetry", null, function (tErr, _ts, t) {
      if (!tErr && t) updateTelemetry(t);
    });
    client.sendCommand("state.sync", "", {}, function (sErr, s) {
      if (!sErr && s && s.agentTiles && s.agentTiles["agent-1"]) {
        var at = s.agentTiles["agent-1"];
        byId("l-agent-state").textContent = String(at.state || "idle").toUpperCase();
        byId("l-agent-msg").textContent = String(at.message || "");
      }
    });
    client.sendCommand("media.state", "", {}, function (mErr, m) {
      if (!mErr && m && m.title) byId("l-media-title").textContent = String(m.title);
    });
  });
}

start();
