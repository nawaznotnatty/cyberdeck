import { formatBytesPerSec } from "../../runtime/format";
import {
  drawDotClock,
  drawGlyphDialClock,
  drawRadialGauge,
  drawSegmentedBar,
  drawSparkline,
  formatShortDate,
  formatTime,
} from "../../runtime/dotmatrix";
import { MultiSpanWidget, TelemetrySnapshot } from "../../runtime/types";
import { AppStore, getActivePage, getDotShape, getPalette, getResolvedPageWidgets, getTheme } from "../store";
import { createEmptyState, el } from "../ui";
import { TileContext, TileContextMeta, TileRenderer } from "./context";

interface SensorCellDom {
  cell: HTMLElement;
  kEl: HTMLElement;
  vEl: HTMLElement;
}

interface SensorDomCache {
  grid: HTMLElement;
  cells: SensorCellDom[];
  hasBattery: boolean;
  hasLoad: boolean;
  coreWrap: HTMLElement | null;
  coreCols: Array<{ col: HTMLElement; fill: HTMLElement }>;
}

interface ProcRowDom {
  dot: HTMLElement;
  nameEl: HTMLElement;
  statusEl: HTMLElement;
}

interface ProcDomCache {
  meta: HTMLElement;
  list: HTMLElement;
  rows: ProcRowDom[];
}

const sensorsCache = new WeakMap<HTMLElement, SensorDomCache>();
const procsCache = new WeakMap<HTMLElement, ProcDomCache>();

let lastClockMinuteKey = "";

export function invalidateClockCache(): void {
  lastClockMinuteKey = "";
}

export function maxInArray(pts: number[], floor = 0): number {
  let peak = floor;
  for (let i = 0; i < pts.length; i++) {
    if (pts[i] > peak) peak = pts[i];
  }
  return peak;
}

export function formatUptime(sec: number): string {
  const s = Math.max(0, Math.floor(Number(sec) || 0));
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d}D ${h}H`;
  if (h > 0) return `${h}H ${m}M`;
  return `${m}M`;
}

export function metricRawValue(telemetry: TelemetrySnapshot, metric: string): number {
  switch (metric) {
    case "mem":
      return telemetry.memPercent || 0;
    case "disk":
      return telemetry.diskPercent || 0;
    case "gpu":
      return telemetry.gpuPercent || 0;
    case "net_rx":
      return telemetry.netRxBps || 0;
    case "net_tx":
      return telemetry.netTxBps || 0;
    case "cpu_temp":
      return telemetry.cpuTempC || 0;
    case "gpu_temp":
      return telemetry.gpuTempC || 0;
    case "battery":
      return telemetry.batteryPct || 0;
    default:
      return telemetry.cpuPercent || 0;
  }
}

export function formatMetricDisplay(metric: string, val: number): string {
  if (metric === "net_rx" || metric === "net_tx") return formatBytesPerSec(val);
  if (metric === "cpu_temp" || metric === "gpu_temp") return Math.round(val) + "°C";
  return Math.round(val) + "%";
}

export function normalizeSparkPoints(metric: string, pts: number[]): number[] {
  if (metric === "net_rx" || metric === "net_tx") {
    const peak = maxInArray(pts, 10240);
    return pts.map((v) => Math.max(0, Math.min(100, (v / peak) * 100)));
  }
  return pts.map((v) => Math.max(0, Math.min(100, v)));
}

export function shortGaugeLabel(metric: string): string {
  switch (metric) {
    case "mem":
      return "MEM";
    case "disk":
      return "DSK";
    case "gpu":
      return "GPU";
    case "cpu":
      return "CPU";
    case "net_rx":
      return "RX";
    case "net_tx":
      return "TX";
    case "cpu_temp":
      return "CTMP";
    case "gpu_temp":
      return "GTMP";
    case "battery":
      return "BAT";
    default:
      return metric.toUpperCase().slice(0, 4);
  }
}

export function buildSensorsBody(container: HTMLElement, telemetry: TelemetrySnapshot): void {
  const items: Array<[string, string, boolean]> = [
    ["CPU TEMP", telemetry.cpuTempC ? Math.round(telemetry.cpuTempC) + "°C" : "--", (telemetry.cpuTempC || 0) >= 85],
    ["GPU TEMP", telemetry.gpuTempC ? Math.round(telemetry.gpuTempC) + "°C" : "--", (telemetry.gpuTempC || 0) >= 85],
    ["FAN RPM", telemetry.fanRpm ? String(telemetry.fanRpm) : "--", false],
    ["NET RX", formatBytesPerSec(telemetry.netRxBps || 0), false],
    ["NET TX", formatBytesPerSec(telemetry.netTxBps || 0), false],
    ["UPTIME", telemetry.uptimeSec ? formatUptime(telemetry.uptimeSec) : "--", false],
  ];
  const hasBattery = Boolean(telemetry.hasBattery);
  if (hasBattery) {
    const batPct = Math.round(telemetry.batteryPct || 0);
    items.push(["BATTERY", batPct + "%" + (telemetry.batteryCharging ? " CHG" : ""), batPct <= 20]);
  }
  const hasLoad = typeof telemetry.load1 === "number" && telemetry.load1 > 0;
  if (hasLoad) {
    items.push(["LOAD 1M", telemetry.load1!.toFixed(2), false]);
  }

  const cores = telemetry.cpuCores || [];
  const coreCount = Math.min(cores.length, 32);

  const cached = sensorsCache.get(container);
  if (
    cached &&
    cached.hasBattery === hasBattery &&
    cached.hasLoad === hasLoad &&
    cached.cells.length === items.length &&
    cached.coreCols.length === coreCount
  ) {
    for (let i = 0; i < items.length; i++) {
      const [k, v, hot] = items[i];
      const c = cached.cells[i];
      c.cell.className = "sensor-cell" + (hot ? " hot" : "");
      if (c.kEl.textContent !== k) c.kEl.textContent = k;
      if (c.vEl.textContent !== v) c.vEl.textContent = v;
    }
    for (let i = 0; i < coreCount; i++) {
      const pct = Math.max(0, Math.min(100, Math.round(cores[i] || 0)));
      const cc = cached.coreCols[i];
      cc.col.title = `Core ${i}: ${pct}%`;
      cc.fill.className = "core-fill" + (pct >= 85 ? " hot" : "");
      cc.fill.style.height = Math.max(6, pct) + "%";
    }
    return;
  }

  container.innerHTML = "";
  const frag = document.createDocumentFragment();
  const grid = document.createElement("div");
  grid.className = "sensors-grid mono";
  const cells: SensorCellDom[] = [];

  for (let i = 0; i < items.length; i++) {
    const [k, v, hot] = items[i];
    const cell = document.createElement("div");
    cell.className = "sensor-cell" + (hot ? " hot" : "");
    const kEl = document.createElement("span");
    kEl.className = "sensor-k";
    kEl.textContent = k;
    const vEl = document.createElement("span");
    vEl.className = "sensor-v";
    vEl.textContent = v;
    cell.appendChild(kEl);
    cell.appendChild(vEl);
    grid.appendChild(cell);
    cells.push({ cell, kEl, vEl });
  }
  frag.appendChild(grid);

  let coreWrap: HTMLElement | null = null;
  const coreCols: Array<{ col: HTMLElement; fill: HTMLElement }> = [];
  if (coreCount > 0) {
    coreWrap = document.createElement("div");
    coreWrap.className = "cores-strip";
    for (let i = 0; i < coreCount; i++) {
      const pct = Math.max(0, Math.min(100, Math.round(cores[i] || 0)));
      const col = document.createElement("div");
      col.className = "core-col";
      col.title = `Core ${i}: ${pct}%`;
      const fill = document.createElement("div");
      fill.className = "core-fill" + (pct >= 85 ? " hot" : "");
      fill.style.height = Math.max(6, pct) + "%";
      col.appendChild(fill);
      coreWrap.appendChild(col);
      coreCols.push({ col, fill });
    }
    frag.appendChild(coreWrap);
  }
  container.appendChild(frag);
  sensorsCache.set(container, { grid, cells, hasBattery, hasLoad, coreWrap, coreCols });
}

export function buildProcessesBody(container: HTMLElement, telemetry: TelemetrySnapshot): void {
  const procs = telemetry.topProcs || [];
  if (!procs.length) {
    procsCache.delete(container);
    container.innerHTML = "";
    container.appendChild(createEmptyState("Awaiting process telemetry..."));
    return;
  }

  const metaText =
    (typeof telemetry.load1 === "number" ? `LOAD ${telemetry.load1.toFixed(2)}` : "LOAD --") +
    (typeof telemetry.containers === "number" ? ` // CTR ${telemetry.containers}` : "");
  const slice = procs.slice(0, 6);

  const cached = procsCache.get(container);
  if (cached && cached.rows.length === slice.length) {
    if (cached.meta.textContent !== metaText) cached.meta.textContent = metaText;
    for (let i = 0; i < slice.length; i++) {
      const p = slice[i];
      const rowDom = cached.rows[i];
      const hot = (p.cpuPct || 0) >= 80;
      rowDom.dot.className = "list-dot" + (hot ? " down" : " muted-dot");
      const nameStr = `${p.name} (${p.pid})`;
      if (rowDom.nameEl.textContent !== nameStr) rowDom.nameEl.textContent = nameStr;
      rowDom.statusEl.style.color = hot ? "var(--accent)" : "";
      rowDom.statusEl.textContent = `${(p.cpuPct || 0).toFixed(1)}% · ${Math.round(p.memMb || 0)}MB`;
    }
    return;
  }

  container.innerHTML = "";
  const frag = document.createDocumentFragment();
  const meta = document.createElement("div");
  meta.className = "proc-meta mono tiny muted";
  meta.textContent = metaText;
  frag.appendChild(meta);

  const list = document.createElement("div");
  list.className = "list-tight";
  const rows: ProcRowDom[] = [];
  for (let i = 0; i < slice.length; i++) {
    const p = slice[i];
    const row = document.createElement("div");
    row.className = "list-row";
    const left = document.createElement("span");
    left.className = "list-row-left";
    const dot = document.createElement("span");
    const hot = (p.cpuPct || 0) >= 80;
    dot.className = "list-dot" + (hot ? " down" : " muted-dot");
    dot.setAttribute("aria-hidden", "true");
    const nameEl = document.createElement("span");
    nameEl.className = "list-row-name";
    nameEl.textContent = `${p.name} (${p.pid})`;
    left.appendChild(dot);
    left.appendChild(nameEl);
    const statusEl = document.createElement("span");
    statusEl.className = "list-row-status";
    if (hot) statusEl.style.color = "var(--accent)";
    statusEl.textContent = `${(p.cpuPct || 0).toFixed(1)}% · ${Math.round(p.memMb || 0)}MB`;
    row.appendChild(left);
    row.appendChild(statusEl);
    list.appendChild(row);
    rows.push({ dot, nameEl, statusEl });
  }
  frag.appendChild(list);
  container.appendChild(frag);
  procsCache.set(container, { meta, list, rows });
}

function findTileElementById(grid: HTMLElement | null, widgetId: string): HTMLElement | null {
  if (!grid) return null;
  const children = grid.children;
  for (let i = 0; i < children.length; i++) {
    const child = children[i] as HTMLElement;
    if (child.dataset && child.dataset.id === widgetId) {
      return child;
    }
  }
  return null;
}

export function paintTelemetryTileCanvas(node: HTMLElement, w: MultiSpanWidget, ctx: TileContext): void {
  const pal = ctx.meta.palette;
  const shape = ctx.meta.dotShape;
  if (w.type === "clock") {
    const now = new Date();
    const timeStr = formatTime(now, false);
    const dateStr = formatShortDate(now);
    const colonCol = ctx.meta.theme === "eink" ? pal.fg : now.getSeconds() % 2 === 0 ? pal.accent : pal.fg;
    const cv = node.querySelector<HTMLCanvasElement>('canvas[data-role="clock-canvas"]');
    if (cv) {
      drawDotClock(cv, timeStr, pal.fg, "transparent", { shape, colonColor: colonCol });
    }
    const ds = node.querySelector<HTMLElement>('[data-role="clock-date"]');
    if (ds) ds.textContent = dateStr;
  } else if (w.type === "sparkline") {
    const metric = String(w.config?.metric || "cpu");
    const pts = ctx.state.metricHistories[metric] || ctx.state.metricHistories.cpu;
    const cv = node.querySelector<HTMLCanvasElement>("canvas.spark-canvas");
    if (cv) {
      drawSparkline(cv, normalizeSparkPoints(metric, pts), pal.fg, pal.accent, 80, pal.grid, shape);
    }
  } else if (w.type === "gauge") {
    const metric = String(w.config?.metric || "mem");
    const rawVal = metricRawValue(ctx.state.telemetry, metric);
    let pct = rawVal;
    if (metric === "net_rx" || metric === "net_tx") {
      const hist = ctx.state.metricHistories[metric];
      const peak = hist && hist.length ? maxInArray(hist, 102400) : 102400;
      pct = Math.min(100, (rawVal / peak) * 100);
    }
    const cv = node.querySelector<HTMLCanvasElement>("canvas.gauge-canvas");
    if (cv) {
      const isBatteryLow = metric === "battery" && ctx.state.telemetry.hasBattery && Math.round(rawVal) <= 20;
      const threshold = metric === "battery" ? 101 : 85;
      drawRadialGauge(
        cv,
        pct,
        pal.fg,
        isBatteryLow ? pal.accent : pal.dim,
        pal.accent,
        threshold,
        shape,
        shortGaugeLabel(metric)
      );
      cv.setAttribute("aria-valuenow", String(Math.round(pct)));
      node.classList.toggle("alert", metric === "battery" ? Boolean(isBatteryLow) : Math.round(pct) >= 85);
    }
  }
}

export function renderClocks(force = false): void {
  if (document.hidden === true) return;
  const now = new Date();
  const theme = getTheme();
  const pal = getPalette();
  const shape = getDotShape();
  const timeStr = formatTime(now, false);
  const dateStr = formatShortDate(now);
  const minuteKey = `${theme}|${timeStr}|${dateStr}`;

  if (!(theme === "eink" && !force && minuteKey === lastClockMinuteKey)) {
    lastClockMinuteKey = minuteKey;
    const colonCol = theme === "eink" ? pal.fg : now.getSeconds() % 2 === 0 ? pal.accent : pal.fg;
    const canvases = document.querySelectorAll<HTMLCanvasElement>('canvas[data-role="clock-canvas"]');
    for (let i = 0; i < canvases.length; i++) {
      drawDotClock(canvases[i], timeStr, pal.fg, "transparent", { shape, colonColor: colonCol });
    }
    const dates = document.querySelectorAll<HTMLElement>('[data-role="clock-date"]');
    for (let i = 0; i < dates.length; i++) {
      if (dates[i].textContent !== dateStr) dates[i].textContent = dateStr;
    }
  }

  const oled = document.getElementById("oled-clock") as HTMLCanvasElement | null;
  const oledScreen = document.getElementById("oled-screen");
  if (oled && oledScreen && !oledScreen.classList.contains("hidden")) {
    drawGlyphDialClock(oled, now, "#F4F4F4", "#1F1F1F", pal.accent);
  }
}

export function updateLiveMeters(store: AppStore, ctxMeta?: TileContextMeta): void {
  if (document.hidden === true) return;
  const state = store.state;
  const page = getActivePage(state);
  if (!state.deck || !page) return;
  const all = getResolvedPageWidgets(state);
  const pal = ctxMeta ? ctxMeta.palette : getPalette();
  const shape = ctxMeta ? ctxMeta.dotShape : getDotShape();
  const grid = el("deck-grid");

  for (let i = 0; i < all.length; i++) {
    const w = all[i];
    if (w.type === "sparkline") {
      const metric = String(w.config?.metric || "cpu");
      const val = metricRawValue(state.telemetry, metric);
      const pts = state.metricHistories[metric] || state.metricHistories.cpu;
      const peak = pts.length ? maxInArray(pts, -Infinity) : val;
      const ve = document.getElementById("val-" + w.id);
      if (ve) ve.textContent = formatMetricDisplay(metric, val);
      const pe = document.getElementById("peak-" + w.id);
      if (pe) pe.textContent = "PEAK " + formatMetricDisplay(metric, peak);
      const cv = document.getElementById("spark-" + w.id) as HTMLCanvasElement | null;
      if (cv) drawSparkline(cv, normalizeSparkPoints(metric, pts), pal.fg, pal.accent, 80, pal.grid, shape);
    } else if (w.type === "gauge") {
      const metric = String(w.config?.metric || "mem");
      const rawVal = metricRawValue(state.telemetry, metric);
      let pct = rawVal;
      if (metric === "net_rx" || metric === "net_tx") {
        const hist = state.metricHistories[metric];
        const peak = hist && hist.length ? maxInArray(hist, 102400) : 102400;
        pct = Math.min(100, (rawVal / peak) * 100);
      }
      const cv = document.getElementById("gauge-canvas-" + w.id) as HTMLCanvasElement | null;
      if (cv) {
        const isBatteryLow = metric === "battery" && state.telemetry.hasBattery && Math.round(rawVal) <= 20;
        const threshold = metric === "battery" ? 101 : 85;
        drawRadialGauge(
          cv,
          pct,
          pal.fg,
          isBatteryLow ? pal.accent : pal.dim,
          pal.accent,
          threshold,
          shape,
          shortGaugeLabel(metric)
        );
        cv.setAttribute("aria-valuenow", String(Math.round(pct)));
        const elCard = findTileElementById(grid, w.id);
        if (elCard) {
          elCard.classList.toggle("alert", metric === "battery" ? Boolean(isBatteryLow) : Math.round(pct) >= 85);
        }
      }
    } else if (w.type === "processes") {
      const pw = document.getElementById("procs-" + w.id);
      if (pw) buildProcessesBody(pw, state.telemetry);
    } else if (w.type === "sensors") {
      const sw = document.getElementById("sensors-" + w.id);
      if (sw) buildSensorsBody(sw, state.telemetry);
    }
  }

  const bars = document.querySelectorAll<HTMLCanvasElement>('canvas[data-role="agent-bar"]');
  for (let i = 0; i < bars.length; i++) {
    const b = bars[i];
    drawSegmentedBar(
      b,
      Number(b.dataset.progress) || 0,
      pal.fg,
      pal.dim,
      pal.accent,
      b.dataset.critical === "1",
      20,
      shape
    );
  }
}

export const telemetryTilesRenderer: TileRenderer = {
  types: ["clock", "sparkline", "gauge", "processes", "sensors"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    const topAnchored = w.type === "processes" || w.type === "sensors";
    body.className = "tile-body" + (topAnchored ? " tile-body-top" : "");

    switch (w.type) {
      case "clock": {
        const c = document.createElement("canvas");
        c.className = "clock-canvas";
        c.width = 300;
        c.height = 76;
        c.dataset.role = "clock-canvas";
        const meta = document.createElement("div");
        meta.className = "clock-meta";
        const dateSpan = document.createElement("span");
        dateSpan.dataset.role = "clock-date";
        dateSpan.textContent = formatShortDate(new Date());
        const fmtSpan = document.createElement("span");
        fmtSpan.textContent = "24H // N-DOT";
        meta.appendChild(dateSpan);
        meta.appendChild(fmtSpan);
        body.appendChild(c);
        body.appendChild(meta);
        break;
      }
      case "sparkline": {
        const metric = String(w.config?.metric || "cpu");
        const pts = ctx.state.metricHistories[metric] || ctx.state.metricHistories.cpu;
        const cur = metricRawValue(ctx.state.telemetry, metric);
        const peakVal = pts.length ? maxInArray(pts, -Infinity) : cur;
        const topRow = document.createElement("div");
        topRow.className = "spark-head-row";
        const val = document.createElement("div");
        val.className = "tile-val";
        val.id = "val-" + w.id;
        val.textContent = formatMetricDisplay(metric, cur);
        const pk = document.createElement("span");
        pk.className = "mono spark-peak";
        pk.id = "peak-" + w.id;
        pk.textContent = "PEAK " + formatMetricDisplay(metric, peakVal);
        topRow.appendChild(val);
        topRow.appendChild(pk);
        const c = document.createElement("canvas");
        c.className = "spark-canvas";
        c.width = 340;
        c.height = 68;
        c.id = "spark-" + w.id;
        body.appendChild(topRow);
        body.appendChild(c);
        break;
      }
      case "gauge": {
        const fb = ctx.state.feedbackResults[w.id];
        const wrap = document.createElement("div");
        wrap.className = "gauge-wrap";
        const c = document.createElement("canvas");
        c.className = "gauge-canvas";
        c.width = 180;
        c.height = 160;
        c.id = "gauge-canvas-" + w.id;
        c.setAttribute("role", "meter");
        c.setAttribute("aria-valuemin", "0");
        c.setAttribute("aria-valuemax", "100");
        c.setAttribute("aria-label", fb && fb.label ? fb.label : w.title);
        wrap.appendChild(c);
        body.appendChild(wrap);
        break;
      }
      case "processes": {
        const wrap = document.createElement("div");
        wrap.id = "procs-" + w.id;
        wrap.className = "procs-wrap";
        buildProcessesBody(wrap, ctx.state.telemetry);
        body.appendChild(wrap);
        break;
      }
      case "sensors": {
        const wrap = document.createElement("div");
        wrap.id = "sensors-" + w.id;
        wrap.className = "sensors-wrap";
        buildSensorsBody(wrap, ctx.state.telemetry);
        body.appendChild(wrap);
        break;
      }
    }
    return body;
  },
  patch(elNode: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean {
    if (w.type === "processes") {
      const pw = document.getElementById("procs-" + w.id);
      if (pw && elNode.contains(pw)) {
        buildProcessesBody(pw, ctx.state.telemetry);
        return true;
      }
    } else if (w.type === "sensors") {
      const sw = document.getElementById("sensors-" + w.id);
      if (sw && elNode.contains(sw)) {
        buildSensorsBody(sw, ctx.state.telemetry);
        return true;
      }
    }
    return false;
  },
};
