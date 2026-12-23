import { CyberdeckClient } from "../runtime/client";
import { clearImageSrc, formatBytesPerSec, parseISODateMs } from "../runtime/format";
import { getThemePalette } from "../runtime/theme";
import {
  drawDotClock,
  drawRadialGauge,
  drawSegmentedBar,
  drawSparkline,
  formatShortDate,
  formatTime,
} from "../runtime/dotmatrix";
import { MAX_CHART_POINTS, pushCappedPoint } from "../runtime/types";
import {
  SatelliteNodeSnapshot,
  compareSatelliteNodes,
  formatSatelliteTooltip,
  formatSatelliteVitals,
  satelliteEventKey,
} from "../runtime/satellites";
import { LegacyExtController } from "./legacy_ext";

var TOKEN_KEY = "cyberdeck_token";
var THEME_KEY = "cyberdeck_theme";
var themeList = ["dark", "light", "braun", "field", "eink"];
var themeIdx = 0;
var cpuPts: number[] = [];
var cpuPtsVersion = 0;
var lastTelemetry: any = { cpuPercent: 0, memPercent: 0, diskPercent: 0, gpuPercent: 0 };
var lastAgentProgress = 0;
var lastAgentState = "idle";
var activeAgentTileId = "";
var agentTilesMap: Record<string, any> = {};
var pairInfoInFlight = false;
var armToken = "";
var approvalQueue: any[] = [];
var approvalRows: Array<{ id: string; badge: any; item: any }> = [];
var procRowCache: Array<{ name: any; val: any }> = [];
var elCache: Record<string, any> = {};
var notifyTimer: any = null;
var streaming = false;
var mirrorFlipH = false;
var muted = false;
var masterVolume = 0.5;
var activeAudioProfile = "";
var ext: LegacyExtController | null = null;

var lastClockKey = "";
var lastDateStr = "";
var lastCpuValKey = "";
var lastSparkKey = "";
var lastMemKey = "";
var lastDskKey = "";
var lastGpuKey = "";
var lastAgentBarKey = "";
var lastAgentStepsKey = "";
var lastSensorsText = "";
var lastProcsKey = "";

function byId(id: string): any {
  var el = elCache[id];
  if (!el) {
    el = document.getElementById(id);
    if (el) elCache[id] = el;
  }
  return el;
}

function isDocHidden(): boolean {
  return Boolean((document as any).hidden || (document as any).webkitHidden);
}

function invalidateRenderCaches(): void {
  lastClockKey = "";
  lastDateStr = "";
  lastCpuValKey = "";
  lastSparkKey = "";
  lastMemKey = "";
  lastDskKey = "";
  lastGpuKey = "";
  lastAgentBarKey = "";
  lastSensorsText = "";
  lastProcsKey = "";
}

function vibrateTap(): void {
  try {
    var nav: any = (window as any).CyberdeckNative;
    if (nav && typeof nav.vibrate === "function") nav.vibrate(15);
  } catch (_e) {}
}

function palette(): any {
  return getThemePalette(themeList[themeIdx], ext ? ext.getThemePack() : null);
}

function resetArmState(): void {
  armToken = "";
  var btn = byId("l-arm-btn");
  if (btn) {
    btn.textContent = "LOCKED";
    btn.className = "l-btn";
  }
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
  return formatBytesPerSec(bps, true);
}

function formatApprovalBadge(apr: any, nowMs: number): string {
  var expMs = apr && apr.expiresAt ? parseISODateMs(apr.expiresAt) : 0;
  var rem = expMs && !isNaN(expMs) ? Math.max(0, Math.round((expMs - nowMs) / 1000)) : 0;
  return rem > 0 ? "APPROVAL " + rem + "S" : "APPROVAL";
}

function updateApprovalCountdowns(): void {
  if (!approvalQueue.length || !approvalRows.length) return;
  var nowMs = new Date().getTime();
  for (var i = 0; i < approvalRows.length; i++) {
    var entry = approvalRows[i];
    var nextText = formatApprovalBadge(entry.item, nowMs);
    if (entry.badge.textContent !== nextText) {
      entry.badge.textContent = nextText;
    }
  }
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
  var removed = false;
  for (var i = 0; i < approvalQueue.length; i++) {
    if (approvalQueue[i].id !== id) {
      next.push(approvalQueue[i]);
    } else {
      removed = true;
    }
  }
  if (!removed) return;
  approvalQueue = next;
  renderApprovals();
}

function buildApprovalRow(apr: any, nowMs: number): HTMLElement {
  var row = document.createElement("div");
  row.className = "l-apr-item";
  var badge = document.createElement("span");
  badge.className = "l-badge";
  badge.textContent = formatApprovalBadge(apr, nowMs);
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
  approvalRows.push({ id: String(apr.id), badge: badge, item: apr });
  return row;
}

function syncLegacyOledAlerts(): void {
  var box = byId("l-oled-alerts");
  if (!box) return;
  var beaconEl = byId("l-beacon-state");
  var beaconFail = Boolean(beaconEl && String(beaconEl.textContent || "").toUpperCase().indexOf("FAIL") >= 0);
  if (!approvalQueue.length && !beaconFail) {
    box.className = "l-oled-alerts hidden";
    box.textContent = "";
    return;
  }
  box.className = "l-oled-alerts";
  box.innerHTML = "";
  if (approvalQueue.length) {
    var head = approvalQueue[0];
    var aprLine = document.createElement("div");
    aprLine.textContent = "URGENT APPROVAL: " + String(head.title || "MCP Action");
    box.appendChild(aprLine);
    var wakeHint = document.createElement("div");
    wakeHint.className = "l-muted";
    wakeHint.textContent = "Press WAKE to review and approve/deny.";
    box.appendChild(wakeHint);
  }
  if (beaconFail) {
    var bLine = document.createElement("div");
    bLine.textContent = "BUILD BEACON: FAIL";
    box.appendChild(bLine);
  }
}

function renderApprovals(): void {
  var wrap = byId("l-approval");
  var listEl = byId("l-approval-list");
  if (!wrap || !listEl) return;
  approvalRows = [];
  listEl.innerHTML = "";
  if (!approvalQueue.length) {
    wrap.className = "l-banner hidden";
    syncLegacyOledAlerts();
    return;
  }
  wrap.className = "l-banner";
  var nowMs = new Date().getTime();
  var frag = document.createDocumentFragment();
  for (var i = 0; i < approvalQueue.length; i++) {
    frag.appendChild(buildApprovalRow(approvalQueue[i], nowMs));
  }
  listEl.appendChild(frag);
  syncLegacyOledAlerts();
}

var legacySatellites: Record<string, SatelliteNodeSnapshot> = {};
var legacySatRowById: Record<string, any> = {};
var legacySatEventKeyById: Record<string, string> = {};
var legacySatTimer: any = null;
var legacySatLoadedOnce = false;
var legacySatErrMsg = "";
var lastLegacyTransport = "offline";

function stopLegacySatTimer(): void {
  if (legacySatTimer !== null) {
    window.clearInterval(legacySatTimer);
    legacySatTimer = null;
  }
}

function ensureLegacySatTimer(): void {
  if (legacySatTimer !== null) return;
  legacySatTimer = window.setInterval(function () {
    var hasAny = false;
    for (var k in legacySatellites) {
      if (Object.prototype.hasOwnProperty.call(legacySatellites, k) && legacySatellites[k]) {
        hasAny = true;
        break;
      }
    }
    if (!hasAny) {
      stopLegacySatTimer();
      return;
    }
    renderLegacySatellites();
  }, 15000);
}

function clearLegacySatellites(): void {
  stopLegacySatTimer();
  legacySatErrMsg = "";
  legacySatLoadedOnce = false;
  legacySatellites = {};
  legacySatRowById = {};
  legacySatEventKeyById = {};
  var rowWrap = byId("l-satellites-row");
  var listEl = byId("l-sat-list");
  var countEl = byId("l-sat-count");
  if (countEl) countEl.textContent = "0";
  if (listEl) listEl.textContent = "";
  if (rowWrap) rowWrap.className = "l-row hidden";
}

function updateLegacySatRow(row: any, n: SatelliteNodeSnapshot, nowMs: number): void {
  var info = formatSatelliteVitals(n, nowMs);
  var isMuted = !n.connected || info.isStale;
  row.className = "l-sat-row" + (isMuted ? " l-muted" : "") + (info.isAlert ? " l-sat-alert" : "");
  row.title = formatSatelliteTooltip(n, nowMs);

  var key =
    (n.connected && !info.isStale ? "1" : "0") +
    "|" +
    info.name +
    "|" +
    info.statusText +
    "|" +
    info.eventText +
    "|" +
    info.metrics.map(function (m) {
      return (m.hot ? "!" : "") + m.text;
    }).join(",");
  if (row.getAttribute("data-sat-key") === key) return;
  row.setAttribute("data-sat-key", key);
  row.textContent = "";

  var dot = document.createElement("span");
  dot.className = !isMuted ? "l-sat-dot l-sat-dot-on" : "l-sat-dot";
  dot.setAttribute("aria-hidden", "true");
  row.appendChild(dot);

  var nameEl = document.createElement("span");
  nameEl.className = "l-sat-name";
  nameEl.textContent = info.name;
  row.appendChild(nameEl);

  row.appendChild(document.createTextNode(" | "));
  var statusEl = document.createElement("span");
  statusEl.className = "l-sat-status";
  statusEl.textContent = info.statusText;
  row.appendChild(statusEl);

  for (var i = 0; i < info.metrics.length; i++) {
    row.appendChild(document.createTextNode(" | "));
    var m = info.metrics[i];
    var mEl = document.createElement("span");
    mEl.className = m.hot ? "l-sat-hot" : "l-sat-meta";
    mEl.textContent = m.text;
    row.appendChild(mEl);
  }

  if (info.eventText) {
    row.appendChild(document.createTextNode(" | "));
    var evEl = document.createElement("span");
    evEl.textContent = info.eventText;
    row.appendChild(evEl);
  }
}

function renderLegacySatellites(): void {
  var rowWrap = byId("l-satellites-row");
  var listEl = byId("l-sat-list");
  var countEl = byId("l-sat-count");
  if (!rowWrap || !listEl) return;
  var nodes: SatelliteNodeSnapshot[] = [];
  for (var k in legacySatellites) {
    if (Object.prototype.hasOwnProperty.call(legacySatellites, k) && legacySatellites[k]) {
      nodes.push(legacySatellites[k]);
    }
  }
  nodes.sort(compareSatelliteNodes);
  if (countEl) countEl.textContent = String(nodes.length);

  for (var ek in legacySatRowById) {
    if (Object.prototype.hasOwnProperty.call(legacySatRowById, ek) && !legacySatellites[ek]) {
      if (legacySatRowById[ek].parentNode) legacySatRowById[ek].parentNode.removeChild(legacySatRowById[ek]);
      delete legacySatRowById[ek];
    }
  }

  if (nodes.length === 0) {
    stopLegacySatTimer();
    rowWrap.className = "l-row";
    listEl.textContent = "";
    var emptyEl = document.createElement("div");
    emptyEl.className = "l-sat-row l-muted";
    emptyEl.textContent = legacySatErrMsg || "0 EDGE NODES CONNECTED";
    listEl.appendChild(emptyEl);
    return;
  }

  rowWrap.className = "l-row";
  ensureLegacySatTimer();
  var nowMs = Date.now();
  var cursor: any = listEl.firstChild;
  for (var i = 0; i < nodes.length; i++) {
    var n = nodes[i];
    var row = legacySatRowById[n.deviceId];
    if (!row) {
      row = document.createElement("div");
      legacySatRowById[n.deviceId] = row;
    }
    updateLegacySatRow(row, n, nowMs);
    if (row !== cursor) {
      listEl.insertBefore(row, cursor);
    } else {
      cursor = cursor ? cursor.nextSibling : null;
    }
  }
}

function refreshLegacySatellites(): void {
  legacySatLoadedOnce = true;
  client.requestJSON("GET", "/api/v1/satellites", null, function (sErr, sSt, sData) {
    if (sErr) {
      if (sSt !== 401) {
        legacySatErrMsg = "SYNC FAILED: " + sErr.message;
        renderLegacySatellites();
        showNotify("SATELLITES", "Failed to load satellite status: " + sErr.message, "warn");
      }
      return;
    }
    if (sData && Object.prototype.toString.call(sData.satellites) === "[object Array]") {
      legacySatErrMsg = "";
      legacySatellites = {};
      legacySatEventKeyById = {};
      for (var si = 0; si < sData.satellites.length; si++) {
        var sn = sData.satellites[si];
        if (sn && sn.deviceId) {
          var sid = String(sn.deviceId);
          legacySatellites[sid] = sn;
          var sLastEv = sn.recentEvents && sn.recentEvents.length > 0 ? sn.recentEvents[sn.recentEvents.length - 1] : null;
          legacySatEventKeyById[sid] = satelliteEventKey(sLastEv);
        }
      }
      renderLegacySatellites();
    }
  });
}

var client = new CyberdeckClient({
  token: getStoredToken(),
  onEnvelope: function (env) {
    if (!env) return;
    if (env.type === "telemetry.snapshot" && env.payload) {
      updateTelemetry(env.payload);
    } else if (env.type === "satellite.updated" && env.payload && env.payload.deviceId) {
      var updId = String(env.payload.deviceId);
      var prevUpdKey = legacySatEventKeyById[updId] || "";
      var updEv = env.payload.recentEvents && env.payload.recentEvents.length > 0 ? env.payload.recentEvents[env.payload.recentEvents.length - 1] : null;
      var nextUpdKey = satelliteEventKey(updEv);
      legacySatErrMsg = "";
      legacySatellites[updId] = env.payload;
      legacySatEventKeyById[updId] = nextUpdKey;
      renderLegacySatellites();
      if (updEv && nextUpdKey && nextUpdKey !== prevUpdKey && String(updEv.kind || "").toUpperCase() !== "HEARTBEAT" && updEv.macroId) {
        showNotify(String(env.payload.name || updId).toUpperCase(), "Triggered " + String(updEv.macroId), "info");
      }
    } else if (env.type === "agent.status" && env.payload) {
      if (env.payload.tileId) agentTilesMap[env.payload.tileId] = env.payload;
      updateAgent(env.payload);
      if (ext) {
        ext.renderFleetSwimlane();
        ext.renderSplitFlap();
        ext.syncTopbarStatus();
      }
    } else if (env.type === "agent.cleared") {
      var clearedId = env.payload && env.payload.tileId ? String(env.payload.tileId) : "";
      if (clearedId) delete agentTilesMap[clearedId];
      if (!clearedId || !activeAgentTileId || clearedId === activeAgentTileId) {
        var nextTile: any = null;
        for (var ak in agentTilesMap) {
          if (Object.prototype.hasOwnProperty.call(agentTilesMap, ak) && agentTilesMap[ak]) {
            nextTile = agentTilesMap[ak];
            var nst = String(nextTile.state || "").toLowerCase();
            if (nst === "running" || nst === "blocked" || nst === "error") break;
          }
        }
        if (nextTile) {
          updateAgent(nextTile);
        } else {
          activeAgentTileId = "";
          updateAgent({ state: "idle", progress: 0, message: "Cleared", steps: [] });
        }
      }
      if (ext) {
        ext.renderFleetSwimlane();
        ext.renderSplitFlap();
        ext.syncTopbarStatus();
      }
    } else if (env.type === "notify" && env.payload) {
      showNotify(String(env.payload.title || ""), String(env.payload.message || ""), String(env.payload.level || "info"));
    } else if (env.type === "approval.request" && env.payload) {
      upsertApproval(env.payload);
    } else if (env.type === "approval.resolved" && env.payload) {
      removeApproval(String(env.payload.id || ""));
    } else if (env.type === "audio.profile.applied" && env.payload) {
      if (env.payload.profileId) {
        updateAudioProfileUI(String(env.payload.profileId));
      }
      if (env.payload.audioState && typeof env.payload.audioState.masterMuted === "boolean") {
        muted = Boolean(env.payload.audioState.masterMuted);
        byId("l-mute").textContent = muted ? "MUTED" : "MUTE";
        byId("l-mute").className = muted ? "l-btn l-btn-accent" : "l-btn";
      }
      if (env.payload.audioState && typeof env.payload.audioState.masterVolume === "number") {
        masterVolume = env.payload.audioState.masterVolume;
      }
      if (ext) {
        ext.renderTallyAndVU();
        ext.syncTopbarStatus();
      }
    } else if (ext) {
      ext.handleEnvelope(env);
    }
  },
  onTransport: function (kind) {
    var wasOffline = lastLegacyTransport === "offline";
    lastLegacyTransport = kind;
    byId("l-conn").textContent = kind.toUpperCase();
    byId("l-dot").className = kind === "offline" ? "l-dot l-dot-off" : "l-dot";
    if (legacySatLoadedOnce && wasOffline && kind !== "offline") {
      refreshLegacySatellites();
    }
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
  client.stop();
  clearLegacySatellites();
  byId("l-app").className = "hidden";
  byId("l-pair").className = "l-pair";
  drawBrands();
  if (pairInfoInFlight) return;
  pairInfoInFlight = true;
  client.requestJSON("GET", "/api/v1/pair/info", null, function (err, _s, data) {
    pairInfoInFlight = false;
    if (!err && data) {
      byId("l-pair-info").textContent = "HOST " + String(data.hostId || "").slice(0, 12).toUpperCase() + " // " + (data.pairingOpen ? "PAIR OPEN" : "PAIR CLOSED");
    }
  });
}

function showApp(): void {
  byId("l-pair").className = "l-pair hidden";
  byId("l-app").className = "";
  invalidateRenderCaches();
  drawBrands();
  updateClock();
  renderRingsAndSpark();
}

function drawAgentBarIfNeeded(theme: string, p: any): void {
  if (isDocHidden()) return;
  var isHot = lastAgentState === "blocked" || lastAgentState === "error";
  var barKey = theme + "|" + lastAgentProgress + "|" + (isHot ? "1" : "0");
  if (barKey !== lastAgentBarKey) {
    lastAgentBarKey = barKey;
    drawSegmentedBar(byId("l-agent-bar"), lastAgentProgress, p.fg, p.dim, p.accent, isHot, 20, p.shape);
  }
}

function updateAgent(at: any): void {
  if (at && at.tileId) activeAgentTileId = String(at.tileId);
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
    var steps = at.steps || [];
    var stepTexts: string[] = [];
    for (var i = 0; i < steps.length; i++) {
      stepTexts.push("[" + String(steps[i].status || "done").toUpperCase() + "] " + String(steps[i].label || ""));
    }
    var stepsKey = stepTexts.join("\n");
    if (stepsKey !== lastAgentStepsKey) {
      lastAgentStepsKey = stepsKey;
      stepsEl.innerHTML = "";
      if (stepTexts.length) {
        var sFrag = document.createDocumentFragment();
        for (var j = 0; j < stepTexts.length; j++) {
          var sr = document.createElement("div");
          sr.className = "l-step-row";
          sr.textContent = stepTexts[j];
          sFrag.appendChild(sr);
        }
        stepsEl.appendChild(sFrag);
      }
    }
  }
  byId("l-agent-dot").className = isActive ? "l-dot" : "l-dot l-dot-off";
  drawAgentBarIfNeeded(themeList[themeIdx], palette());
}

function renderSensorsAndProcs(theme: string): void {
  var t = lastTelemetry;
  var sens = byId("l-sensors");
  if (sens) {
    var sensText =
      "CPU " + Math.round(Number(t.cpuTempC) || 0) + "C | GPU " + Math.round(Number(t.gpuTempC) || 0) +
      "C | FAN " + (Number(t.fanRpm) || 0) + " RPM | RX " + fmtRate(t.netRxBps) + " | TX " + fmtRate(t.netTxBps);
    if (sensText !== lastSensorsText) {
      lastSensorsText = sensText;
      sens.textContent = sensText;
    }
  }
  var procsEl = byId("l-procs");
  if (procsEl) {
    var list = t.topProcs || [];
    var maxN = list.length < 5 ? list.length : 5;
    var procNames: string[] = [];
    var procVals: string[] = [];
    var procParts: string[] = [];
    for (var i = 0; i < maxN; i++) {
      var pname = String(list[i].name || list[i].pid || "proc");
      var pval = (Number(list[i].cpuPct) || 0).toFixed(1) + "% / " + Math.round(Number(list[i].memMb) || 0) + "MB";
      procNames.push(pname);
      procVals.push(pval);
      procParts.push(pname + "=" + pval);
    }
    var procsKey = theme + "|" + (maxN === 0 ? "empty" : procParts.join(";"));
    if (procsKey !== lastProcsKey) {
      lastProcsKey = procsKey;
      if (!maxN) {
        procRowCache = [];
        if (procsEl.textContent !== "No process samples.") {
          procsEl.textContent = "No process samples.";
        }
      } else if (procRowCache.length === maxN) {
        for (var j = 0; j < maxN; j++) {
          if (procRowCache[j].name.textContent !== procNames[j]) {
            procRowCache[j].name.textContent = procNames[j];
          }
          if (procRowCache[j].val.textContent !== procVals[j]) {
            procRowCache[j].val.textContent = procVals[j];
          }
        }
      } else {
        procsEl.innerHTML = "";
        procRowCache = [];
        var frag = document.createDocumentFragment();
        for (var k = 0; k < maxN; k++) {
          var row = document.createElement("div");
          row.className = "l-proc-row";
          var nm = document.createElement("span");
          nm.className = "l-proc-name";
          nm.textContent = procNames[k];
          var val = document.createElement("span");
          val.className = "l-proc-val";
          val.textContent = procVals[k];
          row.appendChild(nm);
          row.appendChild(val);
          frag.appendChild(row);
          procRowCache.push({ name: nm, val: val });
        }
        procsEl.appendChild(frag);
      }
    }
  }
}

function renderRingsAndSpark(): void {
  if (isDocHidden()) return;
  var theme = themeList[themeIdx];
  var p = palette();
  var t = lastTelemetry;
  var cpu = Math.round(Number(t.cpuPercent) || 0);
  var mem = Math.round(Number(t.memPercent) || 0);
  var dsk = Math.round(Number(t.diskPercent) || 0);
  var gpu = Math.round(Number(t.gpuPercent) || 0);

  var cpuValKey = String(cpu);
  if (cpuValKey !== lastCpuValKey) {
    lastCpuValKey = cpuValKey;
    byId("l-cpu-val").textContent = cpuValKey + "%";
  }

  var sparkKey = theme + "|" + cpuPtsVersion;
  if (sparkKey !== lastSparkKey) {
    lastSparkKey = sparkKey;
    drawSparkline(byId("l-cpu-spark"), cpuPts, p.fg, p.accent, 80, p.grid, p.shape);
  }

  var memKey = theme + "|" + mem;
  if (memKey !== lastMemKey) {
    lastMemKey = memKey;
    drawRadialGauge(byId("l-mem-ring"), mem, p.fg, p.dim, p.accent, 85, p.shape, "MEM");
  }

  var dskKey = theme + "|" + dsk;
  if (dskKey !== lastDskKey) {
    lastDskKey = dskKey;
    drawRadialGauge(byId("l-disk-ring"), dsk, p.fg, p.dim, p.accent, 85, p.shape, "DSK");
  }

  var gpuKey = theme + "|" + gpu;
  if (gpuKey !== lastGpuKey) {
    lastGpuKey = gpuKey;
    drawRadialGauge(byId("l-gpu-ring"), gpu, p.fg, p.dim, p.accent, 85, p.shape, "GPU");
  }

  drawAgentBarIfNeeded(theme, p);
  renderSensorsAndProcs(theme);
  if (ext) {
    ext.renderCoreMatrix();
    ext.renderSplitFlap();
    ext.renderTallyAndVU();
    ext.renderGlyphMatrix(false);
  }
}

function updateTelemetry(t: any): void {
  lastTelemetry = t;
  var cpu = Math.round(Number(t.cpuPercent) || 0);
  cpuPts = pushCappedPoint(cpuPts, cpu, MAX_CHART_POINTS);
  cpuPtsVersion++;
  renderRingsAndSpark();
}

function updateClock(): void {
  if (isDocHidden()) return;
  var now = new Date();
  var p = palette();
  var theme = themeList[themeIdx];
  var timeStr = formatTime(now, false);
  var dateStr = formatShortDate(now);
  var isEink = theme === "eink";
  var clockKey = isEink
    ? theme + "|" + timeStr + "|" + dateStr
    : theme + "|" + timeStr + "|" + dateStr + "|" + (now.getSeconds() % 2);
  if (clockKey !== lastClockKey) {
    lastClockKey = clockKey;
    var colon = isEink ? p.fg : (now.getSeconds() % 2 === 0 ? p.accent : p.fg);
    drawDotClock(byId("l-clock"), timeStr, p.fg, "transparent", { shape: p.shape, colonColor: colon });
  }
  if (dateStr !== lastDateStr) {
    lastDateStr = dateStr;
    byId("l-date").textContent = dateStr;
  }
  if (approvalQueue.length) updateApprovalCountdowns();
  if (ext) ext.onTick();
}

function updateAudioProfileUI(profileId: string): void {
  activeAudioProfile = profileId ? String(profileId) : "";
  var low = activeAudioProfile.toLowerCase();
  var lbl = byId("l-audio-prof");
  if (lbl) {
    lbl.textContent = "PROFILE: " + (activeAudioProfile ? activeAudioProfile.toUpperCase() : "NONE");
  }
  var ids = ["focus", "call", "stream"];
  for (var i = 0; i < ids.length; i++) {
    var btn = byId("l-prof-" + ids[i]);
    if (btn) {
      btn.className = low === ids[i] ? "l-btn l-btn-accent" : "l-btn";
    }
  }
}

function applyAudioProfile(profileId: string): void {
  vibrateTap();
  client.sendCommand("audio.profile.apply", profileId, {}, function (err, res) {
    if (err) {
      showNotify("AUDIO", err.message, "alert");
      return;
    }
    var appliedId = res && res.profileId ? String(res.profileId) : profileId;
    updateAudioProfileUI(appliedId);
    if (res && res.audioState && typeof res.audioState.masterMuted === "boolean") {
      muted = Boolean(res.audioState.masterMuted);
      byId("l-mute").textContent = muted ? "MUTED" : "MUTE";
      byId("l-mute").className = muted ? "l-btn l-btn-accent" : "l-btn";
    }
    showNotify("AUDIO", "Profile " + appliedId.toUpperCase() + " active", "ok");
  });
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
      var ptb = byId("l-pair-theme-btn");
      if (ptb) ptb.textContent = themeList[themeIdx].toUpperCase();
    }
  } catch (_e) {}
  var cycleTheme = function () {
    vibrateTap();
    themeIdx = (themeIdx + 1) % themeList.length;
    var cls = "theme-" + themeList[themeIdx];
    try { window.localStorage.setItem(THEME_KEY, themeList[themeIdx]); } catch (_e) {}
    document.documentElement.className = cls;
    document.body.className = cls;
    byId("l-theme-btn").textContent = themeList[themeIdx].toUpperCase();
    var ptb2 = byId("l-pair-theme-btn");
    if (ptb2) ptb2.textContent = themeList[themeIdx].toUpperCase();
    invalidateRenderCaches();
    if (ext) {
      ext.syncAccentClass(themeList[themeIdx]);
      ext.invalidateCaches();
    }
    drawBrands();
    updateClock();
    renderRingsAndSpark();
    if (ext) ext.renderGlyphMatrix(true);
  };
  var pairThemeBtn = byId("l-pair-theme-btn");
  if (pairThemeBtn) pairThemeBtn.onclick = cycleTheme;
  byId("l-theme-btn").onclick = cycleTheme;
  byId("l-modern-btn").onclick = function () {
    window.location.href = "/app/";
  };
  byId("l-arm-btn").onclick = function () {
    vibrateTap();
    if (armToken) {
      client.requestJSON("POST", "/api/v1/interlock/lock", {}, function () {
        resetArmState();
        if (ext) ext.renderSafetyAndWoL();
      });
      return;
    }
    client.requestJSON("POST", "/api/v1/interlock/arm", { scope: "ops:admin" }, function (err, _s, d) {
      if (!err && d && d.armToken) {
        armToken = d.armToken;
        byId("l-arm-btn").textContent = "ARMED";
        byId("l-arm-btn").className = "l-btn l-btn-armed";
        if (ext) ext.renderSafetyAndWoL();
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
  byId("l-prof-focus").onclick = function () { applyAudioProfile("focus"); };
  byId("l-prof-call").onclick = function () { applyAudioProfile("call"); };
  byId("l-prof-stream").onclick = function () { applyAudioProfile("stream"); };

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
    clearImageSrc(byId("l-mirror"));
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
      clearImageSrc(byId("l-mirror"));
      byId("l-mirror").className = "l-mirror hidden";
      byId("l-mirror-idle").className = "l-muted";
      byId("l-mirror-idle").textContent = "Stream standby. Press START STREAM to begin MJPEG feed.";
      byId("l-mirror-btn").textContent = "START STREAM";
      byId("l-mirror-btn").className = "l-btn";
    }
  };
  byId("l-pair-btn").onclick = function () {
    vibrateTap();
    var pinEl = byId("l-pin");
    var tokEl = byId("l-token");
    var pin = (pinEl.value || "").replace(/^\s+|\s+$/g, "");
    var pairToken = (tokEl.value || "").replace(/^\s+|\s+$/g, "");
    pinEl.removeAttribute("aria-invalid");
    tokEl.removeAttribute("aria-invalid");
    if (!pin && !pairToken) {
      pinEl.setAttribute("aria-invalid", "true");
      tokEl.setAttribute("aria-invalid", "true");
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

  if (typeof document.addEventListener === "function") {
    var onVis = function () {
      if (isDocHidden()) return;
      updateClock();
      renderRingsAndSpark();
      if (ext) ext.renderGlyphMatrix(true);
    };
    document.addEventListener("visibilitychange", onVis, false);
    if (typeof (document as any).webkitHidden !== "undefined" && typeof document.hidden === "undefined") {
      document.addEventListener("webkitvisibilitychange", onVis, false);
    }
  }
  ext = new LegacyExtController({
    client: client,
    byId: byId,
    palette: palette,
    theme: function () { return themeList[themeIdx]; },
    isHidden: isDocHidden,
    vibrate: vibrateTap,
    notify: showNotify,
    getArmToken: function () { return armToken; },
    resetArm: resetArmState,
    getTelemetry: function () { return lastTelemetry; },
    getAgentTiles: function () { return agentTilesMap; },
    getAudioMuted: function () { return muted; },
    setAudioMuted: function (m: boolean) {
      muted = m;
      byId("l-mute").textContent = muted ? "MUTED" : "MUTE";
      byId("l-mute").className = muted ? "l-btn l-btn-accent" : "l-btn";
    },
    getAudioVolume: function () { return masterVolume; },
    setAudioVolume: function (v: number) { masterVolume = v; },
  });
  ext.initBindings();
  drawBrands();
  window.setInterval(updateClock, 1000);
  updateClock();
  renderRingsAndSpark();
  bootSession();
}

function bootSession(): void {
  client.requestJSON("GET", "/api/v1/deck", null, function (err, st, d) {
    if (err || !d) {
      if (st !== 401) showPair();
      return;
    }
    showApp();
    if (ext) ext.onDeckLoaded(d);
    client.start();
    client.requestJSON("GET", "/api/v1/telemetry/history?limit=60", null, function (hErr, _hs, h) {
      if (!hErr && h && h.points && h.points.length) {
        var startIdx = h.points.length > MAX_CHART_POINTS ? h.points.length - MAX_CHART_POINTS : 0;
        cpuPts = [];
        for (var i = startIdx; i < h.points.length; i++) {
          var ptVal = Number(h.points[i].cpuPercent);
          cpuPts.push(typeof ptVal === "number" && isFinite(ptVal) ? ptVal : 0);
        }
        cpuPtsVersion++;
        renderRingsAndSpark();
      }
    });
    client.requestJSON("GET", "/api/v1/telemetry", null, function (tErr, _ts, t) {
      if (!tErr && t) updateTelemetry(t);
    });
    client.sendCommand("state.sync", "", {}, function (sErr, s) {
      if (!sErr && s) {
        if (s.agentTiles) {
          agentTilesMap = s.agentTiles;
          if (s.agentTiles["agent-1"]) updateAgent(s.agentTiles["agent-1"]);
        }
        if (typeof s.activeAudioProfile === "string") updateAudioProfileUI(s.activeAudioProfile);
        if (s.approvals) {
          var nextApprovals: any[] = [];
          for (var i = 0; i < s.approvals.length; i++) {
            if (s.approvals[i].status === "pending") nextApprovals.push(s.approvals[i]);
          }
          if (nextApprovals.length > 0 || approvalQueue.length > 0) {
            approvalQueue = nextApprovals;
            renderApprovals();
          }
        }
        if (ext) ext.onStateSync(s);
      }
    });
    client.sendCommand("audio.state", "", {}, function (aErr, a) {
      if (!aErr && a) {
        if (typeof a.masterMuted === "boolean") {
          muted = Boolean(a.masterMuted);
          byId("l-mute").textContent = muted ? "MUTED" : "MUTE";
          byId("l-mute").className = muted ? "l-btn l-btn-accent" : "l-btn";
        }
        if (typeof a.masterVolume === "number") masterVolume = a.masterVolume;
        if (ext) ext.renderAll();
      }
    });
    if (ext) ext.onBootSession();
    client.sendCommand("media.state", "", {}, function (mErr, m) {
      if (!mErr && m && m.title) byId("l-media-title").textContent = String(m.title);
    });
    refreshLegacySatellites();
  });
}

start();
