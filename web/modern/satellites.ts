import {
  SatelliteEvent,
  SatelliteNodeSnapshot,
  compareSatelliteNodes,
  formatSatelliteEvent,
  formatSatelliteTooltip,
  formatSatelliteVitals,
  satelliteEventKey,
} from "../runtime/satellites";

export type { SatelliteEvent, SatelliteNodeSnapshot, SatelliteReport } from "../runtime/satellites";

const nodesById: Record<string, SatelliteNodeSnapshot> = {};
const chipById: Record<string, HTMLElement> = {};
const lastConnById: Record<string, boolean> = {};
const lastEventKeyById: Record<string, string> = {};
let stalenessTimer: number | null = null;
let lastErrorMsg = "";
let labelEl: HTMLElement | null = null;
let macroEventHandler: ((nodeName: string, ev: SatelliteEvent) => void) | null = null;

function announceLive(message: string): void {
  const live = document.getElementById("satellite-live");
  if (!live || !message) return;
  live.textContent = message;
}

function stopStalenessTimer(): void {
  if (stalenessTimer !== null) {
    window.clearInterval(stalenessTimer);
    stalenessTimer = null;
  }
}

function ensureStalenessTimer(): void {
  if (stalenessTimer !== null) return;
  stalenessTimer = window.setInterval(() => {
    if (!Object.keys(nodesById).length) {
      stopStalenessTimer();
      return;
    }
    renderSatellitesStrip();
  }, 15000);
}

function updateChipNode(chip: HTMLElement, n: SatelliteNodeSnapshot, nowMs: number): void {
  const info = formatSatelliteVitals(n, nowMs);
  const stateCls = !n.connected ? " is-offline" : info.isStale ? " is-stale" : " is-online";
  chip.className = "satellite-chip mono" + stateCls + (info.isAlert ? " is-alert" : "");
  chip.setAttribute("data-device-id", n.deviceId);
  chip.title = formatSatelliteTooltip(n, nowMs);

  let dot = chip.querySelector<HTMLElement>(".satellite-dot");
  if (!dot) {
    dot = document.createElement("span");
    dot.className = "satellite-dot";
    dot.setAttribute("aria-hidden", "true");
    chip.appendChild(dot);
  }

  let nameEl = chip.querySelector<HTMLElement>(".satellite-name");
  if (!nameEl) {
    nameEl = document.createElement("span");
    nameEl.className = "satellite-name";
    chip.appendChild(nameEl);
  }
  if (nameEl.textContent !== info.name) nameEl.textContent = info.name;

  let statusEl = chip.querySelector<HTMLElement>(".satellite-status");
  if (!statusEl) {
    statusEl = document.createElement("span");
    statusEl.className = "satellite-status";
    chip.appendChild(statusEl);
  }
  if (statusEl.textContent !== info.statusText) statusEl.textContent = info.statusText;

  let metaEl = chip.querySelector<HTMLElement>(".satellite-meta");
  if (info.metrics.length > 0) {
    if (!metaEl) {
      metaEl = document.createElement("span");
      metaEl.className = "satellite-meta";
      chip.appendChild(metaEl);
    }
    const metaKey = info.metrics.map((m) => (m.hot ? "!" : "") + m.text).join("|");
    if (metaEl.getAttribute("data-key") !== metaKey) {
      metaEl.setAttribute("data-key", metaKey);
      metaEl.textContent = "";
      for (let i = 0; i < info.metrics.length; i++) {
        if (i > 0) {
          metaEl.appendChild(document.createTextNode(" · "));
        }
        const m = info.metrics[i];
        const span = document.createElement("span");
        if (m.hot) span.className = "is-hot";
        span.textContent = m.text;
        metaEl.appendChild(span);
      }
    }
  } else if (metaEl) {
    metaEl.remove();
  }

  let eventEl = chip.querySelector<HTMLElement>(".satellite-event");
  if (info.eventText) {
    if (!eventEl) {
      eventEl = document.createElement("span");
      eventEl.className = "satellite-event";
      chip.appendChild(eventEl);
    }
    if (eventEl.textContent !== info.eventText) eventEl.textContent = info.eventText;
  } else if (eventEl) {
    eventEl.remove();
  }
}

export function setSatelliteMacroEventHandler(handler: ((nodeName: string, ev: SatelliteEvent) => void) | null): void {
  macroEventHandler = handler;
}

export function renderSatellitesStrip(): void {
  const host = document.getElementById("satellite-strip");
  const inner = document.getElementById("satellite-strip-inner") || host;
  if (!host || !inner) return;
  const ids = Object.keys(nodesById);
  if (!ids.length) {
    stopStalenessTimer();
    for (const k of Object.keys(chipById)) {
      chipById[k].remove();
      delete chipById[k];
    }
    if (lastErrorMsg) {
      host.classList.remove("hidden");
      if (!labelEl) {
        labelEl = document.createElement("span");
        labelEl.className = "satellite-label mono";
      }
      labelEl.textContent = "SATELLITES // " + lastErrorMsg;
      if (labelEl.parentElement !== inner) inner.appendChild(labelEl);
      return;
    }
    host.classList.add("hidden");
    if (labelEl && labelEl.parentElement) labelEl.remove();
    return;
  }

  host.classList.remove("hidden");
  ensureStalenessTimer();

  const headerText = lastErrorMsg ? "SATELLITES // " + lastErrorMsg : "SATELLITES // EDGE NODES";
  if (!labelEl) {
    labelEl = document.createElement("span");
    labelEl.className = "satellite-label mono";
  }
  if (labelEl.textContent !== headerText) labelEl.textContent = headerText;
  if (inner.firstChild !== labelEl) inner.insertBefore(labelEl, inner.firstChild);

  const nodes: SatelliteNodeSnapshot[] = [];
  for (let i = 0; i < ids.length; i++) {
    const item = nodesById[ids[i]];
    if (item) nodes.push(item);
  }
  nodes.sort(compareSatelliteNodes);

  // Remove chips for nodes no longer present.
  for (const existingId of Object.keys(chipById)) {
    if (!nodesById[existingId]) {
      chipById[existingId].remove();
      delete chipById[existingId];
    }
  }

  const nowMs = Date.now();
  let cursor: Node | null = labelEl.nextSibling;
  for (let i = 0; i < nodes.length; i++) {
    const n = nodes[i];
    let chip = chipById[n.deviceId];
    if (!chip) {
      chip = document.createElement("span");
      chipById[n.deviceId] = chip;
    }
    updateChipNode(chip, n, nowMs);
    if (chip !== cursor) {
      inner.insertBefore(chip, cursor);
    } else {
      cursor = cursor ? cursor.nextSibling : null;
    }
  }
}

export function setSatelliteFetchError(msg: string): void {
  lastErrorMsg = msg ? msg.toUpperCase() : "";
  if (msg) announceLive("Satellite status unavailable: " + msg);
  renderSatellitesStrip();
}

export function setSatellitesSnapshot(list: SatelliteNodeSnapshot[]): void {
  lastErrorMsg = "";
  for (const k of Object.keys(nodesById)) {
    delete nodesById[k];
  }
  for (const k of Object.keys(lastConnById)) {
    delete lastConnById[k];
  }
  for (const k of Object.keys(lastEventKeyById)) {
    delete lastEventKeyById[k];
  }
  for (let i = 0; i < list.length; i++) {
    const item = list[i];
    if (item && item.deviceId) {
      nodesById[item.deviceId] = item;
      lastConnById[item.deviceId] = Boolean(item.connected);
      const lastEv =
        item.recentEvents && item.recentEvents.length > 0 ? item.recentEvents[item.recentEvents.length - 1] : null;
      lastEventKeyById[item.deviceId] = satelliteEventKey(lastEv);
    }
  }
  renderSatellitesStrip();
}

export function upsertSatelliteSnapshot(snap: SatelliteNodeSnapshot): void {
  if (!snap || !snap.deviceId) return;
  lastErrorMsg = "";
  const id = snap.deviceId;
  const hadPrev = Object.prototype.hasOwnProperty.call(lastConnById, id);
  const prevConn = lastConnById[id];
  const prevEvKey = lastEventKeyById[id] || "";
  const lastEv =
    snap.recentEvents && snap.recentEvents.length > 0 ? snap.recentEvents[snap.recentEvents.length - 1] : null;
  const nextEvKey = satelliteEventKey(lastEv);
  const nodeName = String(snap.name || snap.deviceId).toUpperCase();

  nodesById[id] = snap;
  lastConnById[id] = Boolean(snap.connected);
  lastEventKeyById[id] = nextEvKey;
  renderSatellitesStrip();

  if (!hadPrev || prevConn !== Boolean(snap.connected)) {
    announceLive(nodeName + (snap.connected ? " online" : " offline"));
  }
  if (lastEv && nextEvKey && nextEvKey !== prevEvKey) {
    const kindUpper = String(lastEv.kind || "").toUpperCase();
    if (kindUpper !== "HEARTBEAT") {
      const evLabel = formatSatelliteEvent(lastEv);
      announceLive(nodeName + " " + evLabel + (lastEv.macroId ? " triggered " + lastEv.macroId : ""));
      if (lastEv.macroId && macroEventHandler) {
        macroEventHandler(nodeName, lastEv);
      }
    }
  }
}

export function clearSatellites(): void {
  lastErrorMsg = "";
  stopStalenessTimer();
  for (const k of Object.keys(nodesById)) delete nodesById[k];
  for (const k of Object.keys(lastConnById)) delete lastConnById[k];
  for (const k of Object.keys(lastEventKeyById)) delete lastEventKeyById[k];
  renderSatellitesStrip();
  const live = document.getElementById("satellite-live");
  if (live) live.textContent = "";
}
