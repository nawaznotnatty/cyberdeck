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

const nodesById: Record<string, SatelliteNodeSnapshot> = {};

function formatSatelliteLabel(n: SatelliteNodeSnapshot): string {
  const rep = n.report || {};
  const parts: string[] = [String(n.name || n.deviceId).toUpperCase()];
  parts.push(n.connected ? "ONLINE" : "OFFLINE");
  if (typeof rep.batteryPct === "number" && rep.batteryPct >= 0) {
    parts.push("BAT " + String(rep.batteryPct) + "%");
  }
  if (typeof rep.tempC === "number" && rep.tempC > 0) {
    parts.push(String(Math.round(rep.tempC)) + "C");
  }
  if (rep.dnsSinkholeActive) {
    parts.push("DNS " + String(rep.dnsBlockedCount || 0));
  }
  if (n.recentEvents && n.recentEvents.length > 0) {
    const last = n.recentEvents[n.recentEvents.length - 1];
    parts.push(String(last.kind || "ev").toUpperCase() + ":" + String(last.control || ""));
  }
  return parts.join(" · ");
}

export function renderSatellitesStrip(): void {
  const host = document.getElementById("satellite-strip");
  if (!host) return;
  const ids = Object.keys(nodesById);
  if (!ids.length) {
    host.classList.add("hidden");
    host.textContent = "";
    return;
  }
  host.classList.remove("hidden");
  host.textContent = "";
  const label = document.createElement("span");
  label.className = "mono tiny muted";
  label.textContent = "SATELLITES //";
  host.appendChild(label);

  ids.sort();
  for (let i = 0; i < ids.length; i++) {
    const n = nodesById[ids[i]];
    if (!n) continue;
    const chip = document.createElement("span");
    chip.className = "satellite-chip mono tiny" + (n.connected ? " is-online" : " is-offline");
    const dot = document.createElement("span");
    dot.className = "satellite-dot";
    dot.setAttribute("aria-hidden", "true");
    chip.appendChild(dot);
    const txt = document.createElement("span");
    txt.textContent = formatSatelliteLabel(n);
    chip.appendChild(txt);
    host.appendChild(chip);
  }
}

export function setSatellitesSnapshot(list: SatelliteNodeSnapshot[]): void {
  for (const k of Object.keys(nodesById)) {
    delete nodesById[k];
  }
  for (let i = 0; i < list.length; i++) {
    const item = list[i];
    if (item && item.deviceId) {
      nodesById[item.deviceId] = item;
    }
  }
  renderSatellitesStrip();
}

export function upsertSatelliteSnapshot(snap: SatelliteNodeSnapshot): void {
  if (!snap || !snap.deviceId) return;
  nodesById[snap.deviceId] = snap;
  renderSatellitesStrip();
}
