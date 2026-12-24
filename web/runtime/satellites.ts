import { parseISODateMs } from "./format";

export interface SatelliteReport {
  nodeId?: string;
  name?: string;
  arch?: string;
  batteryPct?: number;
  tempC?: number;
  chargeGuard?: string;
  dnsSinkholeActive?: boolean;
  dnsBlockedCount?: number;
  buttons?: string[];
  encoders?: string[];
}

export interface SatelliteEvent {
  kind: string;
  control: string;
  value?: number;
  macroId?: string;
  timestamp?: string;
}

export interface SatelliteNodeSnapshot {
  deviceId: string;
  name: string;
  connected: boolean;
  report?: SatelliteReport;
  recentEvents?: SatelliteEvent[];
  lastSeenAt?: string;
}

export interface SatelliteMetricItem {
  text: string;
  hot: boolean;
}

export interface SatelliteDisplayInfo {
  name: string;
  statusText: string;
  isStale: boolean;
  isAlert: boolean;
  isLowBat: boolean;
  isHotTemp: boolean;
  metrics: SatelliteMetricItem[];
  eventText: string;
  lastEvent: SatelliteEvent | null;
}

export var SATELLITE_STALE_MS = 45000;

export function compareSatelliteNodes(a: SatelliteNodeSnapshot, b: SatelliteNodeSnapshot): number {
  var an = String(a.name || a.deviceId || "").toLowerCase();
  var bn = String(b.name || b.deviceId || "").toLowerCase();
  if (an < bn) return -1;
  if (an > bn) return 1;
  var ad = String(a.deviceId || "");
  var bd = String(b.deviceId || "");
  if (ad < bd) return -1;
  if (ad > bd) return 1;
  return 0;
}

export function isSatelliteStale(n: SatelliteNodeSnapshot, nowMs?: number): boolean {
  if (!n || !n.connected || !n.lastSeenAt) return false;
  var seenMs = parseISODateMs(n.lastSeenAt);
  if (isNaN(seenMs)) return false;
  var refNow = typeof nowMs === "number" ? nowMs : Date.now();
  return refNow - seenMs > SATELLITE_STALE_MS;
}

export function formatRelativeAge(iso?: string, nowMs?: number): string {
  if (!iso) return "";
  var seenMs = parseISODateMs(iso);
  if (isNaN(seenMs)) return "";
  var refNow = typeof nowMs === "number" ? nowMs : Date.now();
  var sec = Math.floor((refNow - seenMs) / 1000);
  if (sec < 0) sec = 0;
  if (sec < 10) return "<10s";
  if (sec < 60) return String(sec) + "s";
  var min = Math.floor(sec / 60);
  if (min < 60) return String(min) + "m";
  var hr = Math.floor(min / 60);
  if (hr < 24) return String(hr) + "h";
  return String(Math.floor(hr / 24)) + "d";
}

function normalizeKindLabel(rawKind: string): string {
  var k = String(rawKind || "ev").replace(/^\s+|\s+$/g, "").toUpperCase();
  if (k === "BUTTON") return "BTN";
  if (k === "ENCODER") return "ENC";
  return k || "EV";
}

function normalizeControlLabel(rawKind: string, rawControl: string): string {
  var ctrl = String(rawControl || "").replace(/^\s+|\s+$/g, "");
  if (!ctrl) return "";
  var kindUpper = String(rawKind || "").replace(/^\s+|\s+$/g, "").toUpperCase();
  var ctrlUpper = ctrl.toUpperCase();
  if (kindUpper && ctrlUpper.indexOf(kindUpper + ":") === 0) {
    ctrl = ctrl.slice(kindUpper.length + 1);
  }
  ctrl = ctrl.replace(/[:_]+/g, " ").replace(/\s+/g, " ").replace(/^\s+|\s+$/g, "");
  return ctrl.toUpperCase();
}

export function formatSatelliteEvent(ev?: SatelliteEvent | null): string {
  if (!ev) return "";
  var kind = normalizeKindLabel(ev.kind);
  var ctrl = normalizeControlLabel(ev.kind, ev.control);
  var out = kind;
  if (ctrl) out += " " + ctrl;
  if (typeof ev.value === "number" && isFinite(ev.value) && ev.value !== 0) {
    var sign = kind === "ENC" && ev.value > 0 ? "+" : "";
    out += " " + sign + String(ev.value);
  }
  return out;
}

export function satelliteEventKey(ev?: SatelliteEvent | null): string {
  if (!ev) return "";
  return (
    String(ev.kind || "") +
    "|" +
    String(ev.control || "") +
    "|" +
    String(typeof ev.value === "number" ? ev.value : "") +
    "|" +
    String(ev.macroId || "") +
    "|" +
    String(ev.timestamp || "")
  );
}

export function isSatelliteAlert(n: SatelliteNodeSnapshot): boolean {
  var rep = n && n.report ? n.report : {};
  var lowBat = typeof rep.batteryPct === "number" && isFinite(rep.batteryPct) && rep.batteryPct >= 0 && rep.batteryPct <= 20;
  var hotTemp = typeof rep.tempC === "number" && isFinite(rep.tempC) && rep.tempC >= 80;
  return lowBat || hotTemp;
}

export function formatSatelliteVitals(n: SatelliteNodeSnapshot, nowMs?: number): SatelliteDisplayInfo {
  var rep = n && n.report ? n.report : {};
  var stale = isSatelliteStale(n, nowMs);
  var statusText = !n.connected ? "OFFLINE" : stale ? "STALE" : "ONLINE";
  var lowBat = typeof rep.batteryPct === "number" && isFinite(rep.batteryPct) && rep.batteryPct >= 0 && rep.batteryPct <= 20;
  var hotTemp = typeof rep.tempC === "number" && isFinite(rep.tempC) && rep.tempC >= 80;
  var metrics: SatelliteMetricItem[] = [];

  if (typeof rep.batteryPct === "number" && isFinite(rep.batteryPct) && rep.batteryPct >= 0) {
    metrics.push({
      text: "BAT " + String(Math.round(rep.batteryPct)) + "%" + (lowBat ? " LOW" : ""),
      hot: lowBat,
    });
  }
  if (rep.chargeGuard) {
    metrics.push({ text: "CG " + String(rep.chargeGuard).toUpperCase(), hot: false });
  }
  if (typeof rep.tempC === "number" && isFinite(rep.tempC) && rep.tempC > 0) {
    metrics.push({
      text: "TEMP " + String(Math.round(rep.tempC)) + "C" + (hotTemp ? " HOT" : ""),
      hot: hotTemp,
    });
  }
  if (rep.dnsSinkholeActive) {
    metrics.push({ text: "DNS BLK " + String(rep.dnsBlockedCount || 0), hot: false });
  }
  var age = formatRelativeAge(n.lastSeenAt, nowMs);
  if ((stale || !n.connected) && age) {
    metrics.push({ text: age.toUpperCase() + " AGO", hot: false });
  }

  var lastEv: SatelliteEvent | null = null;
  if (n.recentEvents && n.recentEvents.length > 0) {
    lastEv = n.recentEvents[n.recentEvents.length - 1] || null;
  }

  return {
    name: String(n.name || n.deviceId || "NODE").toUpperCase(),
    statusText: statusText,
    isStale: stale,
    isAlert: lowBat || hotTemp,
    isLowBat: lowBat,
    isHotTemp: hotTemp,
    metrics: metrics,
    eventText: formatSatelliteEvent(lastEv),
    lastEvent: lastEv,
  };
}

export function formatSatelliteTooltip(n: SatelliteNodeSnapshot, nowMs?: number): string {
  var rep = n && n.report ? n.report : {};
  var info = formatSatelliteVitals(n, nowMs);
  var lines: string[] = [];
  var header = info.name + " (" + String(n.deviceId || "") + ")";
  if (rep.arch) header += " [" + String(rep.arch) + "]";
  lines.push(header);

  var age = formatRelativeAge(n.lastSeenAt, nowMs);
  lines.push("Status: " + info.statusText + (age ? " (seen " + age + " ago)" : ""));

  if (typeof rep.batteryPct === "number" && isFinite(rep.batteryPct) && rep.batteryPct >= 0) {
    lines.push(
      "Battery: " +
        String(Math.round(rep.batteryPct)) +
        "%" +
        (info.isLowBat ? " LOW" : "") +
        (rep.chargeGuard ? " · Charge guard: " + String(rep.chargeGuard) : "")
    );
  } else if (rep.chargeGuard) {
    lines.push("Charge guard: " + String(rep.chargeGuard));
  }

  if (typeof rep.tempC === "number" && isFinite(rep.tempC) && rep.tempC > 0) {
    lines.push("Temp: " + String(Math.round(rep.tempC)) + "C" + (info.isHotTemp ? " HOT" : ""));
  }

  if (rep.dnsSinkholeActive) {
    lines.push("DNS sinkhole: active (" + String(rep.dnsBlockedCount || 0) + " blocked)");
  }

  if (rep.buttons && rep.buttons.length > 0) {
    lines.push("Buttons (" + String(rep.buttons.length) + "): " + rep.buttons.join(", "));
  }
  if (rep.encoders && rep.encoders.length > 0) {
    lines.push("Encoders (" + String(rep.encoders.length) + "): " + rep.encoders.join(", "));
  }

  if (n.recentEvents && n.recentEvents.length > 0) {
    lines.push("Recent events:");
    var start = n.recentEvents.length > 12 ? n.recentEvents.length - 12 : 0;
    for (var i = n.recentEvents.length - 1; i >= start; i--) {
      var ev = n.recentEvents[i];
      if (!ev) continue;
      var evLine = "- " + formatSatelliteEvent(ev);
      if (ev.macroId) evLine += " -> " + String(ev.macroId);
      var evAge = formatRelativeAge(ev.timestamp, nowMs);
      if (evAge) evLine += " (" + evAge + " ago)";
      lines.push(evLine);
    }
  }
  return lines.join("\n");
}
