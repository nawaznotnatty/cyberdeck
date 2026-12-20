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
var approvalQueue: any[] = [];
var notifyTimer: any = null;
var streaming = false;
var mirrorFlipH = false;
var muted = false;

function byId(id: string): any {
  return document.getElementById(id);
}

function vibrateTap(): void {
  try {
    var nav: any = (window as any).CyberdeckNative;
    if (nav && typeof nav.vibrate === "function") nav.vibrate(15);
  } catch (_e) {}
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

function showNotify(title: string, msg: string, level: string): void {
  var el = byId("l-notify");
  if (!el) return;
  var prefix = level ? "[" + level.toUpperCase() + "] " : "";
  el.textContent = prefix + (title ? title + ": " : "") + msg;
  el.className = "l-notify";
  if (notifyTimer) window.clearTimeout(notifyTimer);
  notifyTimer = window.setTimeout(function () {
    el.className = "l-notify hidden";
  }, 5000);
}

function fmtRate(bps: number): string {
  var n = Number(bps) || 0;
  if (n >= 1048576) return (n / 1048576).toFixed(1) + "M";
  return Math.round(n / 1024) + "K";
}

function upsertApproval(item: any): void {
  if (!item || !item.id) return;
  for (var i = 0; i < approvalQueue.length; i++) {
    if (approvalQueue[i].id === item.id) {
      approvalQueue[i] = item;
      renderApprovals();
      return;
    }
  }
  approvalQueue.push(item);
  renderApprovals();
}

function removeApproval(id: string): void {
  var next: any[] = [];
  for (var i = 0; i < approvalQueue.length; i++) {
    if (approvalQueue[i].id !== id) next.push(approvalQueue[i]);
  }
  approvalQueue = next;
  renderApprovals();
}

function renderApprovals(): void {
  var wrap = byId("l-approval");
  var listEl = byId("l-approval-list");
  if (!wrap || !listEl) return;
  listEl.innerHTML = "";
  if (!approvalQueue.length) {
    wrap.className = "l-banner hidden";
    return;
  }
  wrap.className = "l-banner";
  var nowMs = new Date().getTime();
  for (var i = 0; i < approvalQueue.length; i++) {
    (function (apr: any) {
      var row = document.createElement("div");
      row.className = "l-apr-item";
      var badge = document.createElement("span");
      badge.className = "l-badge";
      var expMs = apr.expiresAt ? Date.parse(apr.expiresAt) : 0;
      var rem = expMs ? Math.max(0, Math.round((expMs - nowMs) / 1000)) : 0;
      badge.textContent = rem > 0 ? "APPROVAL " + rem + "S" : "APPROVAL";
      row.appendChild(badge);
      var txt = document.createElement("span");
      txt.textContent = String(apr.title || "Approval") + " ";
      row.appendChild(txt);
      var reasonInp = document.createElement("input");
      reasonInp.type = "text";
      reasonInp.className = "l-apr-reason";
      reasonInp.placeholder = "reason (optional)";
      row.appendChild(reasonInp);
      var yesBtn = document.createElement("button");
      yesBtn.type = "button";
      yesBtn.className = "l-btn l-btn-accent";
      yesBtn.textContent = "APPROVE";
      yesBtn.onclick = function () {
        vibrateTap();
        client.sendCommand("approval.respond", apr.id, { approved: true, reason: reasonInp.value || "" });
        removeApproval(apr.id);
      };
      var noBtn = document.createElement("button");
      noBtn.type = "button";
      noBtn.className = "l-btn";
      noBtn.textContent = "DENY";
      noBtn.onclick = function () {
        vibrateTap();
        client.sendCommand("approval.respond", apr.id, { approved: false, reason: reasonInp.value || "" });
        removeApproval(apr.id);
      };
      row.appendChild(yesBtn);
      row.appendChild(noBtn);
      listEl.appendChild(row);
    })(approvalQueue[i]);
  }
}

var client = new CyberdeckClient({
  token: getStoredToken(),
  onEnvelope: function (env) {
    if (!env) return;
    if (env.type === "telemetry.snapshot" && env.payload) {
      updateTelemetry(env.payload);
    } else if (env.type === "agent.status" && env.payload) {
      updateAgent(env.payload);
    } else if (env.type === "agent.cleared") {
      updateAgent({ state: "idle", progress: 0, message: "Cleared", steps: [] });
    } else if (env.type === "notify" && env.payload) {
      showNotify(String(env.payload.title || ""), String(env.payload.message || ""), String(env.payload.level || "info"));
    } else if (env.type === "approval.request" && env.payload) {
      upsertApproval(env.payload);
    } else if (env.type === "approval.resolved" && env.payload) {
      removeApproval(String(env.payload.id || ""));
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
  byId("l-agent-txt").textContent = (at.agentName ? String(at.agentName).toUpperCase() + " // " : "") + lastAgentState.toUpperCase();
  byId("l-agent-msg").textContent = String(at.message || "");
  var metaParts: string[] = [];
  if (at.model) metaParts.push(String(at.model));
  if (at.branch) metaParts.push(String(at.branch));
  byId("l-agent-meta").textContent = metaParts.join(" / ");
  var tokParts: string[] = [];
  if (at.currentTool) tokParts.push("TOOL: " + String(at.currentTool));
  if (at.tokensUsed || at.tokenLimit) tokParts.push("TOK: " + (Number(at.tokensUsed) || 0) + (at.tokenLimit ? "/" + Number(at.tokenLimit) : ""));
  if (at.costUsd) tokParts.push("$" + Number(at.costUsd).toFixed(3));
  byId("l-agent-tokens").textContent = tokParts.join(" | ");
  var stepsEl = byId("l-agent-steps");
  if (stepsEl) {
    stepsEl.innerHTML = "";
    var steps = at.steps || [];
    for (var i = 0; i < steps.length; i++) {
      var sr = document.createElement("div");
      sr.className = "l-step-row";
      sr.textContent = "[" + String(steps[i].status || "done").toUpperCase() + "] " + String(steps[i].label || "");
      stepsEl.appendChild(sr);
    }
  }
  byId("l-agent-dot").className = isActive ? "l-dot" : "l-dot l-dot-off";
  var p = palette();
  drawSegmentedBar(byId("l-agent-bar"), lastAgentProgress, p.fg, p.dim, p.accent, isHot, 20, p.shape);
}

function renderSensorsAndProcs(): void {
  var t = lastTelemetry;
  var sens = byId("l-sensors");
  if (sens) {
    sens.textContent =
      "CPU " + Math.round(Number(t.cpuTempC) || 0) + "C | GPU " + Math.round(Number(t.gpuTempC) || 0) +
      "C | FAN " + (Number(t.fanRpm) || 0) + " RPM | RX " + fmtRate(t.netRxBps) + " | TX " + fmtRate(t.netTxBps);
  }
  var procsEl = byId("l-procs");
  if (procsEl) {
    procsEl.innerHTML = "";
    var list = t.topProcs || [];
    if (!list.length) {
      procsEl.textContent = "No process samples.";
      return;
    }
    var maxN = list.length < 5 ? list.length : 5;
    for (var i = 0; i < maxN; i++) {
      var row = document.createElement("div");
      row.className = "l-proc-row";
      var nm = document.createElement("span");
      nm.className = "l-proc-name";
      nm.textContent = String(list[i].name || list[i].pid || "proc");
      var val = document.createElement("span");
      val.className = "l-proc-val";
      val.textContent = (Number(list[i].cpuPct) || 0).toFixed(1) + "% / " + Math.round(Number(list[i].memMb) || 0) + "MB";
      row.appendChild(nm);
      row.appendChild(val);
      procsEl.appendChild(row);
    }
  }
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

  drawRadialGauge(byId("l-mem-ring"), mem, p.fg, p.dim, p.accent, 85, p.shape, "MEM");
  drawRadialGauge(byId("l-disk-ring"), dsk, p.fg, p.dim, p.accent, 85, p.shape, "DSK");
  drawRadialGauge(byId("l-gpu-ring"), gpu, p.fg, p.dim, p.accent, 85, p.shape, "GPU");

  var isHot = lastAgentState === "blocked" || lastAgentState === "error";
  drawSegmentedBar(byId("l-agent-bar"), lastAgentProgress, p.fg, p.dim, p.accent, isHot, 20, p.shape);
  renderSensorsAndProcs();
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
  drawDotClock(byId("l-clock"), formatTime(now, false), p.fg, "transparent", { shape: p.shape, colonColor: colon });
  byId("l-date").textContent = formatShortDate(now);
  if (approvalQueue.length) renderApprovals();
}

function applyMirrorURL(): void {
  if (!streaming) return;
  var w = byId("l-mirror-w") ? byId("l-mirror-w").value : "640";
  var fps = byId("l-mirror-fps") ? byId("l-mirror-fps").value : "2";
  var q = client.authQuery();
  byId("l-mirror-idle").className = "hidden";
  byId("l-mirror").className = mirrorFlipH ? "l-mirror l-mirror-flip" : "l-mirror";
  byId("l-mirror").src = "/api/v1/mirror/stream" + q + (q ? "&" : "?") + "w=" + encodeURIComponent(w) + "&fps=" + encodeURIComponent(fps);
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
    vibrateTap();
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
    vibrateTap();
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
  byId("l-prev").onclick = function () { vibrateTap(); client.sendCommand("media.cmd", "Previous", {}); };
  byId("l-play").onclick = function () { vibrateTap(); client.sendCommand("media.cmd", "PlayPause", {}); };
  byId("l-next").onclick = function () { vibrateTap(); client.sendCommand("media.cmd", "Next", {}); };
  byId("l-mute").onclick = function () {
    vibrateTap();
    muted = !muted;
    client.sendCommand("audio.set", "master", { muted: muted });
    byId("l-mute").textContent = muted ? "MUTED" : "MUTE";
    byId("l-mute").className = muted ? "l-btn l-btn-accent" : "l-btn";
  };

  // Remote pointer, scroll, hotkeys & clipboard sync.
  byId("l-click-l").onclick = function () { vibrateTap(); client.sendCommand("input.pointer", "", { kind: "click", button: "left" }); };
  byId("l-click-m").onclick = function () { vibrateTap(); client.sendCommand("input.pointer", "", { kind: "click", button: "middle" }); };
  byId("l-click-r").onclick = function () { vibrateTap(); client.sendCommand("input.pointer", "", { kind: "click", button: "right" }); };
  byId("l-scr-up").onclick = function () { vibrateTap(); client.sendCommand("input.pointer", "", { kind: "scroll", dy: 3 }); };
  byId("l-scr-dn").onclick = function () { vibrateTap(); client.sendCommand("input.pointer", "", { kind: "scroll", dy: -3 }); };
  byId("l-key-esc").onclick = function () { vibrateTap(); client.sendCommand("input.keyboard", "", { kind: "key", key: "Escape" }); };
  byId("l-key-tab").onclick = function () { vibrateTap(); client.sendCommand("input.keyboard", "", { kind: "key", key: "Tab" }); };
  byId("l-key-ret").onclick = function () { vibrateTap(); client.sendCommand("input.keyboard", "", { kind: "key", key: "Return" }); };
  byId("l-kbd-send").onclick = function () {
    vibrateTap();
    var text = byId("l-kbd-input").value || "";
    if (!text) return;
    client.sendCommand("input.keyboard", "", { kind: "text", text: text }, function (err) {
      if (err) showNotify("INPUT", err.message, "alert");
      else showNotify("INPUT", "Text sent", "ok");
    });
  };
  byId("l-clip-pull").onclick = function () {
    vibrateTap();
    client.sendCommand("clipboard.read", "", {}, function (err, d) {
      if (err) { showNotify("CLIPBOARD", err.message, "alert"); return; }
      byId("l-kbd-input").value = (d && d.text) ? String(d.text) : "";
      showNotify("CLIPBOARD", d && d.truncated ? "Pulled (truncated)" : "Pulled", "ok");
    });
  };
  byId("l-clip-push").onclick = function () {
    vibrateTap();
    var text = byId("l-kbd-input").value || "";
    if (!text) return;
    client.sendCommand("clipboard.write", "", { text: text }, function (err) {
      if (err) showNotify("CLIPBOARD", err.message, "alert");
      else showNotify("CLIPBOARD", "Pushed", "ok");
    });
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
  byId("l-mirror-flip").onclick = function () {
    vibrateTap();
    mirrorFlipH = !mirrorFlipH;
    byId("l-mirror-flip").className = mirrorFlipH ? "l-btn l-btn-accent" : "l-btn";
    if (streaming) byId("l-mirror").className = mirrorFlipH ? "l-mirror l-mirror-flip" : "l-mirror";
  };
  byId("l-mirror-w").onchange = applyMirrorURL;
  byId("l-mirror-fps").onchange = applyMirrorURL;
  byId("l-mirror-btn").onclick = function () {
    vibrateTap();
    streaming = !streaming;
    if (streaming) {
      applyMirrorURL();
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
    vibrateTap();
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
      if (!sErr && s) {
        if (s.agentTiles && s.agentTiles["agent-1"]) updateAgent(s.agentTiles["agent-1"]);
        if (s.approvals && s.approvals.length) {
          approvalQueue = [];
          for (var i = 0; i < s.approvals.length; i++) {
            if (s.approvals[i].status === "pending") approvalQueue.push(s.approvals[i]);
          }
          renderApprovals();
        }
      }
    });
    client.sendCommand("media.state", "", {}, function (mErr, m) {
      if (!mErr && m && m.title) byId("l-media-title").textContent = String(m.title);
    });
  });
}

start();
