import { CyberdeckClient, TransportKind } from "../runtime/client";
import {
  DotShape,
  drawDotClock,
  drawDotVinyl,
  drawGlyphDialClock,
  drawRadialGauge,
  drawSegmentedBar,
  drawSparkline,
  formatShortDate,
  formatTime,
} from "../runtime/dotmatrix";
import {
  AgentTileStatus,
  ApprovalPrompt,
  DeckDef,
  KNOWN_WIDGET_TYPES,
  MAX_CHART_POINTS,
  MultiSpanWidget,
  ServiceProbe,
  TelemetrySnapshot,
  WireEnvelope,
  pushCappedPoint,
  sanitizeWidget,
} from "../runtime/types";
import { createDotWordmark, createIcon } from "./icons";
import { createEmptyState, showToast } from "./ui";

interface CyberdeckNativeBridge {
  getDeviceInfo?: () => string;
  setBrightness?: (val: number) => boolean;
  keepScreenOn?: (on: boolean) => boolean;
  setImmersive?: (enabled: boolean) => boolean;
  vibrate?: (ms: number) => boolean;
  getAppVersion?: () => string;
}

declare global {
  interface Window {
    CyberdeckNative?: CyberdeckNativeBridge;
  }
}

const TOKEN_KEY = "cyberdeck_token";
const THEME_KEY = "cyberdeck_theme";
const themes = ["dark", "light", "braun", "field", "eink"];
const themeMeta: Array<{ id: string; label: string; desc: string; swatches: [string, string, string] }> = [
  { id: "dark", label: "DARK", desc: "Nothing OS obsidian dots", swatches: ["#0A0A0A", "#141414", "#D71921"] },
  { id: "light", label: "LIGHT", desc: "Nothing OS bone paper", swatches: ["#EFEFEC", "#FFFFFF", "#D71921"] },
  { id: "braun", label: "BRAUN", desc: "Dieter Rams sharp grid", swatches: ["#E3E4DF", "#F4F4F1", "#D71921"] },
  { id: "field", label: "FIELD", desc: "Instrument matte graphite", swatches: ["#161614", "#22221F", "#D71921"] },
  { id: "eink", label: "EINK", desc: "Zero-motion high contrast", swatches: ["#FFFFFF", "#000000", "#D71921"] },
];

const SPARK_METRICS = ["cpu", "mem", "disk", "gpu", "net_rx", "net_tx", "cpu_temp", "gpu_temp", "battery"];
const WIDGET_TYPES = Object.keys(KNOWN_WIDGET_TYPES);
const ACTION_KINDS = ["none", "macro", "page", "audio", "media", "command", "plugin"];

let canonicalDeck: DeckDef | null = null;
let deck: DeckDef | null = null;
let activePageId = "";
let currentProfile = getViewportProfile();
let telemetry: TelemetrySnapshot = { timestamp: "", cpuPercent: 0, memPercent: 0, diskPercent: 0 };
let metricHistories: Record<string, number[]> = {
  cpu: [],
  mem: [],
  disk: [],
  gpu: [],
  net_rx: [],
  net_tx: [],
  cpu_temp: [],
  gpu_temp: [],
  battery: [],
};
let agentTiles: Record<string, AgentTileStatus> = {};
let feedbackResults: Record<string, { style: string; label: string }> = {};
let toggleStates: Record<string, boolean> = {};
let capabilities: Record<string, any> = {};
let mediaState: any = { status: "Stopped", title: "", artist: "" };
let audioState: any = { masterVolume: 0.5, masterMuted: false, apps: [] };
let notes: Array<{ id: string; text: string; createdAt: string }> = [];
let files: Array<{ name: string; size: number }> = [];
let feedData: any = { services: [], hn: [] };
let approvalQueue: ApprovalPrompt[] = [];
let armToken = "";
let armTimer: number | null = null;
let editMode = false;
let ptyWS: WebSocket | null = null;
let ptyBuffer = "";
let vinylAngle = 0;
let vinylRAF: number | null = null;
let noteDraft = "";
let cmdDraft = "";
let kbDraft = "";
let clipDraft = "";
let touchpadSens = 1;
let uploadStatus = "";
let mirrorError = "";
let mirrorStreaming = false;
let mirrorFlipH = false;
let mirrorDisplay = "";
let mirrorFps = 4;
let mirrorQuality = 65;
let mirrorWidth = 800;
let mirrorDisplays: string[] = [];
let mirrorSnapshotUrl = "";
let lastFocusedBeforeAOD: HTMLElement | null = null;
let isUploading = false;
let resizeTimer: number | null = null;

function el<T extends HTMLElement>(id: string): T {
  return document.getElementById(id) as T;
}

function getViewportProfile(): "phone" | "tablet" | "desktop" {
  const w = window.innerWidth || 1280;
  if (w <= 640) return "phone";
  if (w <= 1024) return "tablet";
  return "desktop";
}

function nativeVibrate(ms = 15): void {
  try {
    if (window.CyberdeckNative && typeof window.CyberdeckNative.vibrate === "function") {
      window.CyberdeckNative.vibrate(ms);
    }
  } catch (_e) {}
}

function nativeKeepScreenOn(on: boolean): void {
  try {
    if (window.CyberdeckNative && typeof window.CyberdeckNative.keepScreenOn === "function") {
      window.CyberdeckNative.keepScreenOn(on);
    }
  } catch (_e) {}
}

function readNativeDeviceInfo(): { batteryPct?: number; charging?: boolean; model?: string } | null {
  try {
    if (window.CyberdeckNative && typeof window.CyberdeckNative.getDeviceInfo === "function") {
      const raw = window.CyberdeckNative.getDeviceInfo();
      if (raw) {
        const parsed = JSON.parse(raw);
        if (parsed && !parsed.error) return parsed;
      }
    }
  } catch (_e) {}
  return null;
}

function refreshNativeBadges(): void {
  const info = readNativeDeviceInfo();
  const topBadge = el("kiosk-bat-badge");
  const aodMeta = el("oled-kiosk-meta");
  if (!info || typeof info.batteryPct !== "number" || info.batteryPct < 0) {
    if (topBadge) topBadge.classList.add("hidden");
    if (aodMeta) aodMeta.classList.add("hidden");
    return;
  }
  const text = `KIOSK BAT ${Math.round(info.batteryPct)}%${info.charging ? " CHG" : ""}`;
  if (topBadge) {
    topBadge.textContent = text;
    topBadge.classList.remove("hidden");
  }
  if (aodMeta) {
    aodMeta.textContent = text + (info.model ? " // " + String(info.model).toUpperCase() : "");
    aodMeta.classList.remove("hidden");
  }
}

function getTheme(): string {
  return document.documentElement.getAttribute("data-theme") || "dark";
}

function getDotShape(): DotShape {
  const t = getTheme();
  return t === "eink" || t === "braun" || t === "field" ? "square" : "circle";
}

function getPalette() {
  const theme = getTheme();
  if (theme === "light") {
    return { fg: "#0A0A0A", dim: "#C8C8C0", grid: "#B8B8B0", accent: "#D71921", clockDim: "#E2E2DC" };
  }
  if (theme === "braun") {
    return { fg: "#111110", dim: "#D0D1CA", grid: "#B8B9B2", accent: "#D71921", clockDim: "#E5E6E0" };
  }
  if (theme === "field") {
    return { fg: "#F0EFEA", dim: "#34342E", grid: "#3D3D37", accent: "#D71921", clockDim: "#282824" };
  }
  if (theme === "eink") {
    return { fg: "#000000", dim: "#CFCFCF", grid: "#888888", accent: "#D71921", clockDim: "#EFEFEF" };
  }
  return { fg: "#F4F4F4", dim: "#262626", grid: "#2E2E2E", accent: "#D71921", clockDim: "#1D1D1D" };
}

function setBtnContent(btn: HTMLElement, iconName: string, label: string): void {
  btn.innerHTML = "";
  btn.appendChild(createIcon(iconName, 16));
  const txt = document.createElement("span");
  txt.textContent = label;
  btn.appendChild(txt);
}

function themeIconName(theme: string): string {
  if (theme === "light" || theme === "braun") return "sun";
  if (theme === "eink") return "eink";
  return "moon";
}

function isMediaPlaying(): boolean {
  return String(mediaState.status || "").toLowerCase() === "playing";
}

function prefersReducedMotion(): boolean {
  return Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
}

function projectWidgetList(widgets: MultiSpanWidget[], profile: string): MultiSpanWidget[] {
  const out: MultiSpanWidget[] = [];
  for (const raw of widgets || []) {
    const w: MultiSpanWidget = JSON.parse(JSON.stringify(raw));
    if (profile && profile !== "default" && w.profileOverrides && w.profileOverrides[profile]) {
      const ov = w.profileOverrides[profile];
      if (ov.hidden) continue;
      w.col = Math.max(0, Number(ov.col) || 0);
      w.row = Math.max(0, Number(ov.row) || 0);
      w.colSpan = Math.max(1, Number(ov.colSpan) || 1);
      w.rowSpan = Math.max(1, Number(ov.rowSpan) || 1);
    }
    out.push(w);
  }
  return out;
}

function projectDeckForProfile(src: DeckDef, profile: string): DeckDef {
  const cloned: DeckDef = JSON.parse(JSON.stringify(src));
  cloned.stickyWidgets = projectWidgetList(cloned.stickyWidgets || [], profile);
  for (const p of cloned.pages || []) {
    p.widgets = projectWidgetList(p.widgets || [], profile);
  }
  return cloned;
}

const storedToken = localStorage.getItem(TOKEN_KEY) || "";
const rawSavedTheme = localStorage.getItem(THEME_KEY) || "dark";
const savedTheme = themes.indexOf(rawSavedTheme) >= 0 ? rawSavedTheme : "dark";
document.documentElement.setAttribute("data-theme", savedTheme);

const client = new CyberdeckClient({
  token: storedToken,
  onEnvelope: handleEnvelope,
  onTransport: (kind: TransportKind) => {
    const badge = el("conn-badge");
    const dot = el("conn-dot");
    badge.textContent = kind.toUpperCase();
    dot.classList.toggle("offline", kind === "offline");
  },
  onUnauthorized: () => {
    showPairScreen();
  },
});

function showPairScreen(): void {
  el("shell").classList.add("hidden");
  el("pair-screen").classList.remove("hidden");
  client.requestJSON("GET", "/api/v1/pair/info", null, (err, _st, data) => {
    if (!err && data) {
      el("pair-host-fp").textContent =
        "HOST " + String(data.hostId || "").slice(0, 12).toUpperCase() +
        " // FP " + String(data.certFp || "").slice(0, 16).toUpperCase() +
        (data.pairingOpen ? " // PAIR OPEN" : " // PAIR CLOSED");
    }
  });
}

function showShell(): void {
  el("pair-screen").classList.add("hidden");
  el("shell").classList.remove("hidden");
}

function mountWordmarks(): void {
  const brand = el("brand-wordmark");
  brand.innerHTML = "";
  brand.appendChild(createDotWordmark("CYBERDECK", 1.35, 3.6));
  const pairBrand = el("pair-wordmark");
  pairBrand.innerHTML = "";
  pairBrand.appendChild(createDotWordmark("CYBERDECK", 1.4, 3.8));
}

function bootstrap(): void {
  mountWordmarks();
  refreshNativeBadges();
  const initialTheme = getTheme();
  setBtnContent(el("btn-theme"), themeIconName(initialTheme), initialTheme.toUpperCase());
  setBtnContent(el("btn-arm"), "lock", "LOCKED");
  el("btn-oled").innerHTML = "";
  el("btn-oled").appendChild(createIcon("clock", 18));
  el("btn-edit").innerHTML = "";
  el("btn-edit").appendChild(createIcon("edit", 18));
  el("btn-legacy").innerHTML = "";
  el("btn-legacy").appendChild(createIcon("legacy", 18));
  setBtnContent(el("btn-sync-host"), "sync", "SYNC HOST");
  setBtnContent(el("btn-add-widget"), "plus", "TILE");
  setBtnContent(el("btn-save-deck"), "save", "SAVE DECK");
  setBtnContent(el("btn-close-editor"), "close", "CLOSE");

  const applyTheme = (next: string) => {
    document.documentElement.setAttribute("data-theme", next);
    localStorage.setItem(THEME_KEY, next);
    setBtnContent(el("btn-theme"), themeIconName(next), next.toUpperCase());
    renderClocks();
    updateLiveMeters();
    renderVinylOnce();
    renderThemeMenu();
  };

  const closeThemeMenu = () => {
    el("theme-menu").classList.add("hidden");
    el("btn-theme").setAttribute("aria-expanded", "false");
  };

  const renderThemeMenu = () => {
    const menu = el("theme-menu");
    const cur = getTheme();
    menu.innerHTML = "";
    themeMeta.forEach((m, idx) => {
      const opt = document.createElement("button");
      opt.type = "button";
      opt.className = "theme-opt";
      opt.setAttribute("role", "menuitemradio");
      opt.setAttribute("aria-checked", m.id === cur ? "true" : "false");
      const left = document.createElement("span");
      left.className = "theme-opt-left";
      const nm = document.createElement("span");
      nm.className = "theme-opt-name";
      nm.textContent = m.label;
      const sb = document.createElement("span");
      sb.className = "theme-opt-sub";
      sb.textContent = m.desc;
      left.appendChild(nm);
      left.appendChild(sb);
      const sw = document.createElement("span");
      sw.className = "theme-swatches";
      sw.setAttribute("aria-hidden", "true");
      for (const col of m.swatches) {
        const s = document.createElement("span");
        s.className = "swatch";
        s.style.background = col;
        sw.appendChild(s);
      }
      opt.appendChild(left);
      opt.appendChild(sw);
      opt.onclick = () => {
        nativeVibrate(15);
        applyTheme(m.id);
        closeThemeMenu();
        el("btn-theme").focus();
      };
      opt.onkeydown = (ev) => {
        const items = menu.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]');
        if (ev.key === "ArrowDown") {
          ev.preventDefault();
          items[(idx + 1) % items.length].focus();
        } else if (ev.key === "ArrowUp") {
          ev.preventDefault();
          items[(idx - 1 + items.length) % items.length].focus();
        } else if (ev.key === "Escape") {
          ev.preventDefault();
          closeThemeMenu();
          el("btn-theme").focus();
        }
      };
      menu.appendChild(opt);
    });
  };
  renderThemeMenu();

  el("btn-theme").onclick = (ev) => {
    ev.stopPropagation();
    const menu = el("theme-menu");
    const open = menu.classList.contains("hidden");
    if (open) {
      renderThemeMenu();
      menu.classList.remove("hidden");
      el("btn-theme").setAttribute("aria-expanded", "true");
      const active = menu.querySelector<HTMLButtonElement>('[aria-checked="true"]') || menu.querySelector<HTMLButtonElement>("button");
      if (active) active.focus();
    } else {
      closeThemeMenu();
    }
  };
  document.addEventListener("click", (ev) => {
    const menu = el("theme-menu");
    if (!menu.classList.contains("hidden") && !menu.contains(ev.target as Node) && ev.target !== el("btn-theme")) {
      closeThemeMenu();
    }
  });

  el("btn-oled").onclick = () => {
    nativeVibrate(15);
    nativeKeepScreenOn(true);
    refreshNativeBadges();
    lastFocusedBeforeAOD = document.activeElement as HTMLElement | null;
    const screen = el("oled-screen");
    screen.classList.remove("hidden");
    document.documentElement.classList.add("aod-open");
    document.body.classList.add("aod-open");
    screen.focus();
    renderClocks();
  };
  const closeAOD = () => {
    nativeKeepScreenOn(false);
    el("oled-screen").classList.add("hidden");
    document.documentElement.classList.remove("aod-open");
    document.body.classList.remove("aod-open");
    if (lastFocusedBeforeAOD && typeof lastFocusedBeforeAOD.focus === "function") {
      lastFocusedBeforeAOD.focus();
    } else {
      el("btn-oled").focus();
    }
    lastFocusedBeforeAOD = null;
  };
  el("oled-screen").onclick = closeAOD;
  el("oled-screen").onkeydown = (ev) => {
    if (ev.key === "Escape" || ev.key === "Enter" || ev.key === " ") {
      ev.preventDefault();
      closeAOD();
    }
  };
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && !el("oled-screen").classList.contains("hidden")) {
      closeAOD();
    }
  });

  el("btn-legacy").onclick = () => {
    window.location.href = "/legacy/";
  };

  el("btn-sync-host").onclick = () => {
    nativeVibrate(15);
    if (!activePageId) return;
    if (!armToken) {
      showToast("Switch LOCKED -> ARMED (ops:admin) to sync host page", "error");
      return;
    }
    client.sendCommand("page.select", activePageId, {}, (err) => {
      if (err) {
        showToast("Sync host failed: " + err.message, "error");
        return;
      }
      showToast("Host synced to page " + activePageId.toUpperCase(), "ok");
    }, armToken);
  };

  el("btn-edit").onclick = () => {
    nativeVibrate(15);
    editMode = !editMode;
    el("btn-edit").setAttribute("aria-pressed", editMode ? "true" : "false");
    el("btn-edit").classList.toggle("btn-edit-active", editMode);
    el("editor-panel").classList.toggle("hidden", !editMode);
    if (editMode) {
      // Re-fetch unprojected canonical deck before editing so phone/tablet never strips hidden widgets.
      client.requestJSON("GET", "/api/v1/deck?profile=default", null, (err, _s, fresh) => {
        if (!err && fresh) {
          canonicalDeck = fresh as DeckDef;
          deck = projectDeckForProfile(canonicalDeck, currentProfile);
        }
        renderEditor();
      });
    }
  };
  el("btn-close-editor").onclick = () => {
    editMode = false;
    el("btn-edit").setAttribute("aria-pressed", "false");
    el("btn-edit").classList.remove("btn-edit-active");
    el("editor-panel").classList.add("hidden");
  };
  el("btn-add-widget").onclick = () => {
    if (!canonicalDeck) return;
    const page = canonicalDeck.pages.find((p) => p.id === activePageId) || canonicalDeck.pages[0];
    page.widgets.push({
      id: "tile-" + Date.now(),
      type: "button",
      title: "NEW MACRO",
      col: 0,
      row: Math.max(0, page.rows ? page.rows - 1 : 3),
      colSpan: 1,
      rowSpan: 1,
      scope: "macros:exec",
      action: { kind: "macro", target: "media_play_pause" },
    });
    syncRenderedDeckFromCanonical();
    renderEditor();
  };
  el("btn-add-probe").onclick = () => {
    if (!canonicalDeck) return;
    const nameInp = el<HTMLInputElement>("probe-name");
    const targetInp = el<HTMLInputElement>("probe-target");
    const name = (nameInp.value || "").trim();
    const target = (targetInp.value || "").trim();
    if (!name || (!target.startsWith("http://") && !target.startsWith("https://") && !target.startsWith("tcp://"))) {
      showToast("Probe needs a name and http://, https://, or tcp:// target", "error");
      return;
    }
    if (!Array.isArray(canonicalDeck.serviceProbes)) canonicalDeck.serviceProbes = [];
    canonicalDeck.serviceProbes.push({ id: "probe-" + Date.now(), name, target });
    nameInp.value = "";
    targetInp.value = "";
    renderEditor();
  };
  el("btn-save-deck").onclick = saveDeck;

  el("btn-arm").onclick = toggleArm;
  el("btn-approve").onclick = () => respondApproval(true);
  el("btn-deny").onclick = () => respondApproval(false);
  el("btn-pair-submit").onclick = submitPairing;

  window.addEventListener("resize", () => {
    if (resizeTimer !== null) window.clearTimeout(resizeTimer);
    resizeTimer = window.setTimeout(() => {
      resizeTimer = null;
      const nextProf = getViewportProfile();
      if (nextProf !== currentProfile) {
        currentProfile = nextProf;
        if (canonicalDeck) {
          deck = projectDeckForProfile(canonicalDeck, currentProfile);
          renderDeck();
        }
      }
    }, 150);
  });

  loadInitialState();
}

function syncRenderedDeckFromCanonical(): void {
  if (!canonicalDeck) return;
  deck = projectDeckForProfile(canonicalDeck, currentProfile);
  renderDeck();
}

function submitPairing(): void {
  const nameInput = el<HTMLInputElement>("pair-name");
  const pinInput = el<HTMLInputElement>("pair-pin");
  const tokInput = el<HTMLInputElement>("pair-token");
  const submitBtn = el<HTMLButtonElement>("btn-pair-submit");
  const name = (nameInput.value || "Deck").trim();
  const pin = (pinInput.value || "").trim();
  const pairToken = (tokInput.value || "").trim();
  pinInput.removeAttribute("aria-invalid");
  tokInput.removeAttribute("aria-invalid");
  if (!pin && !pairToken) {
    pinInput.setAttribute("aria-invalid", "true");
    tokInput.setAttribute("aria-invalid", "true");
    el("pair-status").textContent = "Enter a 6-digit PIN or paste a QR pair token.";
    pinInput.focus();
    return;
  }
  if (pin && !/^\d{6}$/.test(pin)) {
    pinInput.setAttribute("aria-invalid", "true");
    el("pair-status").textContent = "PIN must be exactly 6 digits.";
    pinInput.focus();
    return;
  }
  submitBtn.disabled = true;
  el("pair-status").textContent = "Pairing...";
  client.requestJSON("POST", "/api/v1/pair/request", { deviceName: name, deviceType: "desktop", pin, pairToken }, (err, status, data) => {
    submitBtn.disabled = false;
    if (err) {
      el("pair-status").textContent = "Error: " + err.message;
      pinInput.setAttribute("aria-invalid", "true");
      pinInput.focus();
      return;
    }
    if (status === 202) {
      el("pair-status").textContent = "Pending host approval (ID: " + data.requestId + "). Approve on Loopback Admin.";
      return;
    }
    if (data && (data.legacySessionToken || data.credential)) {
      const tok = data.credential || data.legacySessionToken;
      localStorage.setItem(TOKEN_KEY, tok);
      client.setToken(tok);
      loadInitialState();
    }
  });
}

function pushSnapshotHistories(t: TelemetrySnapshot): void {
  metricHistories.cpu = pushCappedPoint(metricHistories.cpu, t.cpuPercent || 0, MAX_CHART_POINTS);
  metricHistories.mem = pushCappedPoint(metricHistories.mem, t.memPercent || 0, MAX_CHART_POINTS);
  metricHistories.disk = pushCappedPoint(metricHistories.disk, t.diskPercent || 0, MAX_CHART_POINTS);
  metricHistories.gpu = pushCappedPoint(metricHistories.gpu, t.gpuPercent || 0, MAX_CHART_POINTS);
  metricHistories.net_rx = pushCappedPoint(metricHistories.net_rx, t.netRxBps || 0, MAX_CHART_POINTS);
  metricHistories.net_tx = pushCappedPoint(metricHistories.net_tx, t.netTxBps || 0, MAX_CHART_POINTS);
  metricHistories.cpu_temp = pushCappedPoint(metricHistories.cpu_temp, t.cpuTempC || 0, MAX_CHART_POINTS);
  metricHistories.gpu_temp = pushCappedPoint(metricHistories.gpu_temp, t.gpuTempC || 0, MAX_CHART_POINTS);
  metricHistories.battery = pushCappedPoint(metricHistories.battery, t.batteryPct || 0, MAX_CHART_POINTS);
}

function applyFeedbackMap(rawFeedbacks: Record<string, any>): void {
  const next: Record<string, { style: string; label: string }> = {};
  for (const wid in rawFeedbacks) {
    if (!Object.prototype.hasOwnProperty.call(rawFeedbacks, wid)) continue;
    const list = rawFeedbacks[wid];
    if (!Array.isArray(list) || !list.length) continue;
    let style = "";
    let label = "";
    for (const item of list) {
      if (!item) continue;
      if (item.style && (!style || item.active || item.style === "alert")) {
        style = String(item.style);
      }
      if (item.label && (!label || item.active)) {
        label = String(item.label);
      }
    }
    if (style || label) {
      next[wid] = { style, label };
    }
  }
  feedbackResults = next;
}

function upsertPendingApproval(ap: ApprovalPrompt): void {
  if (!ap || !ap.id) return;
  approvalQueue = approvalQueue.filter((item) => item.id !== ap.id);
  if (ap.status === "pending") {
    approvalQueue.push(ap);
  }
}

function loadInitialState(): void {
  currentProfile = getViewportProfile();
  client.requestJSON("GET", "/api/v1/deck?profile=default", null, (err, _st, d) => {
    if (err || !d) {
      showPairScreen();
      return;
    }
    canonicalDeck = d as DeckDef;
    deck = projectDeckForProfile(canonicalDeck, currentProfile);
    activePageId = canonicalDeck.activePageId || (canonicalDeck.pages[0] && canonicalDeck.pages[0].id) || "";
    showShell();
    client.start();
    // Fetch server-projected view (keeps canonicalDeck pristine).
    client.requestJSON("GET", "/api/v1/deck?profile=" + encodeURIComponent(currentProfile), null, (pErr, _ps, pd) => {
      if (!pErr && pd) {
        deck = pd as DeckDef;
        renderDeck();
      }
    });
    client.requestJSON("GET", "/api/v1/capabilities", null, (cErr, _cs, cap) => {
      if (!cErr && cap && cap.providers) capabilities = cap.providers;
      renderDeck();
    });
    client.requestJSON("GET", "/api/v1/telemetry", null, (tErr, _ts, t) => {
      if (!tErr && t) {
        telemetry = t;
        pushSnapshotHistories(t);
        updateLiveMeters();
      }
    });
    client.requestJSON("GET", "/api/v1/telemetry/history?limit=60", null, (hErr, _hs, h) => {
      if (!hErr && h && Array.isArray(h.points)) {
        const pts: TelemetrySnapshot[] = h.points.slice(-MAX_CHART_POINTS);
        metricHistories = { cpu: [], mem: [], disk: [], gpu: [], net_rx: [], net_tx: [], cpu_temp: [], gpu_temp: [], battery: [] };
        for (const p of pts) {
          pushSnapshotHistories(p);
        }
        updateLiveMeters();
      }
    });
    client.requestJSON("GET", "/api/v1/notes", null, (nErr, _ns, n) => {
      if (!nErr && n && Array.isArray(n.notes)) notes = n.notes;
    });
    client.requestJSON("GET", "/api/v1/files", null, (fErr, _fs, f) => {
      if (!fErr && f && Array.isArray(f.files)) files = f.files;
    });
    client.requestJSON("GET", "/api/v1/approvals", null, (aErr, _as, ap) => {
      if (!aErr && ap && Array.isArray(ap.approvals)) {
        for (const item of ap.approvals) upsertPendingApproval(item);
        renderApproval();
      }
    });
    client.requestJSON("GET", "/api/v1/mirror/displays", null, (dErr, _ds, ds) => {
      if (!dErr && ds && Array.isArray(ds.displays)) {
        mirrorDisplays = ds.displays;
        if (!mirrorDisplay && mirrorDisplays.length) mirrorDisplay = mirrorDisplays[0];
        renderDeck();
      }
    });
    client.sendCommand("state.sync", "", {}, (sErr, s) => {
      if (!sErr && s) {
        if (s.agentTiles) agentTiles = s.agentTiles;
        if (s.feedbacks) applyFeedbackMap(s.feedbacks);
        if (Array.isArray(s.approvals)) {
          for (const item of s.approvals) upsertPendingApproval(item);
          renderApproval();
        }
        if (Array.isArray(s.notes)) notes = s.notes;
      }
      renderDeck();
    });
    client.sendCommand("media.state", "", {}, (mErr, m) => {
      if (!mErr && m) {
        mediaState = m;
        renderDeck();
      }
    });
    client.sendCommand("audio.state", "", {}, (aErr, a) => {
      if (!aErr && a) {
        audioState = a;
        renderDeck();
      }
    });
    client.sendCommand("feeds.fetch", "", {}, (fdErr, fd) => {
      if (!fdErr && fd) {
        feedData = fd;
        renderDeck();
      }
    });
  });
}

function handleEnvelope(env: WireEnvelope): void {
  switch (env.type) {
    case "telemetry.snapshot":
      if (env.payload) {
        telemetry = env.payload;
        pushSnapshotHistories(telemetry);
        updateLiveMeters();
      }
      break;
    case "deck.updated":
      if (env.payload) {
        canonicalDeck = env.payload;
        deck = projectDeckForProfile(canonicalDeck!, currentProfile);
        activePageId = canonicalDeck!.activePageId || activePageId;
        renderDeck();
        if (editMode) renderEditor();
      }
      break;
    case "agent.status":
      if (env.payload && env.payload.tileId) {
        agentTiles[env.payload.tileId] = env.payload;
        renderDeck();
      }
      break;
    case "agent.cleared":
      if (env.payload && env.payload.tileId) {
        delete agentTiles[env.payload.tileId];
        renderDeck();
      }
      break;
    case "feedback.update":
      if (env.payload && env.payload.feedbacks) {
        applyFeedbackMap(env.payload.feedbacks);
        renderDeck();
      }
      break;
    case "approval.request":
      if (env.payload) {
        upsertPendingApproval(env.payload);
        renderApproval();
      }
      break;
    case "approval.resolved":
      if (env.payload && env.payload.id) {
        approvalQueue = approvalQueue.filter((item) => item.id !== env.payload.id);
        renderApproval();
      }
      break;
    case "notify":
      if (env.payload) {
        const title = env.payload.title ? String(env.payload.title) : "";
        const msg = env.payload.message ? String(env.payload.message) : "";
        const lvl = String(env.payload.level || "info").toLowerCase();
        const toastKind = lvl === "alert" || lvl === "warn" || lvl === "error" ? "error" : lvl === "ok" ? "ok" : "info";
        showToast((title ? title + ": " : "") + msg, toastKind);
      }
      break;
    case "note.added":
      if (env.payload) {
        notes.unshift(env.payload);
        renderDeck();
      }
      break;
  }
}

function updateApprovalCountdown(): void {
  const cd = document.getElementById("approval-countdown");
  if (!cd || !approvalQueue.length) return;
  const head = approvalQueue[0];
  if (!head.expiresAt) {
    cd.classList.add("hidden");
    return;
  }
  const expMs = Date.parse(head.expiresAt);
  if (isNaN(expMs)) {
    cd.classList.add("hidden");
    return;
  }
  const rem = Math.max(0, Math.ceil((expMs - Date.now()) / 1000));
  cd.textContent = rem + "S";
  cd.classList.remove("hidden");
}

function renderApproval(): void {
  const banner = el("approval-banner");
  approvalQueue = approvalQueue.filter((a) => a && a.status === "pending");
  if (!approvalQueue.length) {
    banner.classList.add("hidden");
    return;
  }
  const head = approvalQueue[0];
  el("approval-count").textContent = approvalQueue.length > 1 ? `1 / ${approvalQueue.length} PENDING` : "MCP APPROVAL";
  el("approval-title").textContent = head.title;
  el("approval-detail").textContent = (head.source ? `[${head.source}] ` : "") + (head.detail || "");
  updateApprovalCountdown();
  banner.classList.remove("hidden");
}

function respondApproval(approved: boolean): void {
  if (!approvalQueue.length) return;
  nativeVibrate(15);
  const head = approvalQueue[0];
  const reasonInp = document.getElementById("approval-reason") as HTMLInputElement | null;
  const reason = reasonInp ? reasonInp.value.trim() : "";
  client.sendCommand("approval.respond", head.id, { approved, reason }, (err) => {
    if (err) {
      showToast("Approval failed: " + err.message, "error");
      return;
    }
    approvalQueue = approvalQueue.filter((item) => item.id !== head.id);
    if (reasonInp) reasonInp.value = "";
    renderApproval();
  });
}

function resetArmUI(): void {
  armToken = "";
  if (armTimer !== null) {
    window.clearTimeout(armTimer);
    armTimer = null;
  }
  const btn = el("btn-arm");
  setBtnContent(btn, "lock", "LOCKED");
  btn.setAttribute("aria-pressed", "false");
  btn.classList.remove("armed");
}

function toggleArm(): void {
  nativeVibrate(15);
  const btn = el("btn-arm");
  if (armToken) {
    client.requestJSON("POST", "/api/v1/interlock/lock", {}, () => {
      resetArmUI();
    });
    return;
  }
  const scope = activePageId === "ops" ? "terminal:pty" : "ops:admin";
  client.requestJSON("POST", "/api/v1/interlock/arm", { scope }, (err, _st, data) => {
    if (err || !data || !data.armToken) {
      setBtnContent(btn, "lock", "DENIED");
      window.setTimeout(() => {
        if (!armToken) setBtnContent(btn, "lock", "LOCKED");
      }, 1200);
      return;
    }
    armToken = data.armToken;
    setBtnContent(btn, "unlock", "ARMED");
    btn.setAttribute("aria-pressed", "true");
    btn.classList.add("armed");
    if (armTimer !== null) window.clearTimeout(armTimer);
    armTimer = window.setTimeout(() => {
      resetArmUI();
    }, 28000);
  });
}

function isHighRiskMacro(macroId: string, visited: Record<string, boolean> = {}, depth = 0): boolean {
  if (!macroId || depth > 4 || visited[macroId]) return false;
  visited[macroId] = true;
  const macros = (canonicalDeck && canonicalDeck.macros) || (deck && deck.macros) || [];
  const m = macros.find((x) => x.id === macroId);
  if (!m) return false;
  if (m.highRisk) return true;
  if (Array.isArray(m.steps)) {
    for (const s of m.steps) {
      if (s && s.kind === "macro" && s.target && isHighRiskMacro(s.target, visited, depth + 1)) {
        return true;
      }
    }
  }
  return false;
}

function dispatchWidgetAction(w: MultiSpanWidget): void {
  if (!w.action || !w.action.kind || w.action.kind === "none") {
    if (w.type === "toggle") {
      toggleStates[w.id] = !toggleStates[w.id];
      renderDeck();
    }
    return;
  }
  const kind = w.action.kind;
  const target = w.action.target || "";
  const params: Record<string, unknown> = w.action.params ? { ...w.action.params } : {};

  if (kind === "macro") {
    const highRisk = isHighRiskMacro(target);
    const usedArm = armToken;
    client.sendCommand("macro.exec", target, params, (err) => {
      if (highRisk && usedArm) resetArmUI();
      if (err) {
        showToast("Action failed: " + err.message, "error");
        return;
      }
      if (w.type === "toggle") {
        toggleStates[w.id] = !toggleStates[w.id];
        if (target === "mute_toggle") {
          audioState.masterMuted = !audioState.masterMuted;
        }
        renderDeck();
      }
      showToast(w.title + " executed", "ok");
    }, usedArm || undefined);
    return;
  }

  if (kind === "page") {
    if (target) {
      activePageId = target;
      renderDeck();
      client.sendCommand("subscribe", target, { metrics: ["cpu", "mem", "disk", "gpu", "net_rx", "net_tx", "cpu_temp", "gpu_temp", "battery"] });
      if (params.syncHost && armToken) {
        client.sendCommand("page.select", target, {}, undefined, armToken);
      }
    }
    return;
  }

  if (kind === "audio") {
    const audioTarget = target === "mute_toggle" || target === "" ? "master" : target;
    if (params.muted === undefined && (w.type === "toggle" || target === "mute_toggle")) {
      params.muted = !audioState.masterMuted;
    }
    client.sendCommand("audio.set", audioTarget, params, (err, st) => {
      if (err) {
        showToast("Audio failed: " + err.message, "error");
        return;
      }
      if (st) audioState = st;
      else if (typeof params.muted === "boolean" && audioTarget === "master") audioState.masterMuted = params.muted;
      renderDeck();
    });
    return;
  }

  if (kind === "media") {
    client.sendCommand("media.cmd", target || "PlayPause", params, (err, st) => {
      if (err) {
        showToast("Media failed: " + err.message, "error");
        return;
      }
      if (st) mediaState = st;
      renderDeck();
    });
    return;
  }

  if (kind === "plugin") {
    client.sendCommand("plugin.invoke", target, { ...params, widgetId: w.id, page: activePageId }, (err) => {
      if (err) showToast("Plugin failed: " + err.message, "error");
      else showToast(w.title + " invoked", "ok");
    });
    return;
  }

  if (kind === "command") {
    const cmdTarget = typeof params.target === "string" ? params.target : "";
    client.sendCommand(target, cmdTarget, params, (err) => {
      if (err) showToast("Command failed: " + err.message, "error");
      else showToast(w.title + " sent", "ok");
    }, armToken || undefined);
  }
}

function renderDeck(): void {
  if (!deck) return;
  const activeEl = document.activeElement as HTMLElement | null;
  const focusId = activeEl && activeEl.id ? activeEl.id : "";
  const tabs = el("page-tabs");
  tabs.innerHTML = "";
  const pages = deck.pages;
  for (let i = 0; i < pages.length; i++) {
    const p = pages[i];
    const b = document.createElement("button");
    b.type = "button";
    b.id = "tab-" + p.id;
    b.setAttribute("role", "tab");
    const isActive = p.id === activePageId;
    b.setAttribute("aria-selected", isActive ? "true" : "false");
    b.setAttribute("tabindex", isActive ? "0" : "-1");
    b.className = "btn tab-btn" + (isActive ? " active" : "");
    b.textContent = p.title;
    b.onclick = () => {
      nativeVibrate(15);
      activePageId = p.id;
      renderDeck();
      client.sendCommand("subscribe", p.id, { metrics: ["cpu", "mem", "disk", "gpu", "net_rx", "net_tx", "cpu_temp", "gpu_temp", "battery"] });
      const nextTab = document.getElementById("tab-" + p.id);
      if (nextTab) nextTab.focus();
    };
    b.onkeydown = (ev) => {
      if (ev.key !== "ArrowRight" && ev.key !== "ArrowLeft" && ev.key !== "Home" && ev.key !== "End") return;
      ev.preventDefault();
      let nextIdx = i;
      if (ev.key === "ArrowRight") nextIdx = (i + 1) % pages.length;
      else if (ev.key === "ArrowLeft") nextIdx = (i - 1 + pages.length) % pages.length;
      else if (ev.key === "Home") nextIdx = 0;
      else if (ev.key === "End") nextIdx = pages.length - 1;
      const targetPage = pages[nextIdx];
      activePageId = targetPage.id;
      renderDeck();
      const nextTab = document.getElementById("tab-" + targetPage.id);
      if (nextTab) nextTab.focus();
    };
    tabs.appendChild(b);
  }

  const page = deck.pages.find((p) => p.id === activePageId) || deck.pages[0];
  const grid = el("deck-grid");
  grid.innerHTML = "";
  const rawWidgets: any[] = [...(deck.stickyWidgets || []), ...(page.widgets || [])];
  for (const raw of rawWidgets) {
    const w = sanitizeWidget(raw);
    grid.appendChild(buildTile(w));
  }
  renderClocks();
  updateLiveMeters();
  syncVinylAnimation();
  if (focusId) {
    const restore = document.getElementById(focusId);
    if (restore && typeof restore.focus === "function" && !restore.id.startsWith("tab-")) {
      restore.focus();
    }
  }
}

function formatBytesPerSec(bps: number): string {
  const v = Math.max(0, Number(bps) || 0);
  if (v >= 1024 * 1024) return (v / (1024 * 1024)).toFixed(1) + " MB/s";
  if (v >= 1024) return Math.round(v / 1024) + " KB/s";
  return Math.round(v) + " B/s";
}

function formatUptime(sec: number): string {
  const s = Math.max(0, Math.floor(Number(sec) || 0));
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d}D ${h}H`;
  if (h > 0) return `${h}H ${m}M`;
  return `${m}M`;
}

function formatTokens(n: number): string {
  if (n >= 1000000) return (n / 1000000).toFixed(1) + "M";
  if (n >= 1000) return (n / 1000).toFixed(1) + "K";
  return String(n);
}

function metricRawValue(metric: string): number {
  switch (metric) {
    case "mem": return telemetry.memPercent || 0;
    case "disk": return telemetry.diskPercent || 0;
    case "gpu": return telemetry.gpuPercent || 0;
    case "net_rx": return telemetry.netRxBps || 0;
    case "net_tx": return telemetry.netTxBps || 0;
    case "cpu_temp": return telemetry.cpuTempC || 0;
    case "gpu_temp": return telemetry.gpuTempC || 0;
    case "battery": return telemetry.batteryPct || 0;
    default: return telemetry.cpuPercent || 0;
  }
}

function formatMetricDisplay(metric: string, val: number): string {
  if (metric === "net_rx" || metric === "net_tx") return formatBytesPerSec(val);
  if (metric === "cpu_temp" || metric === "gpu_temp") return Math.round(val) + "°C";
  return Math.round(val) + "%";
}

function normalizeSparkPoints(metric: string, pts: number[]): number[] {
  if (metric === "net_rx" || metric === "net_tx") {
    const peak = Math.max(10240, ...pts);
    return pts.map((v) => Math.max(0, Math.min(100, (v / peak) * 100)));
  }
  return pts.map((v) => Math.max(0, Math.min(100, v)));
}

function shortGaugeLabel(metric: string): string {
  switch (metric) {
    case "mem": return "MEM";
    case "disk": return "DSK";
    case "gpu": return "GPU";
    case "cpu": return "CPU";
    case "net_rx": return "RX";
    case "net_tx": return "TX";
    case "cpu_temp": return "CTMP";
    case "gpu_temp": return "GTMP";
    case "battery": return "BAT";
    default: return metric.toUpperCase().slice(0, 4);
  }
}

function buildSensorsBody(container: HTMLElement): void {
  container.innerHTML = "";
  const grid = document.createElement("div");
  grid.className = "sensors-grid mono";

  const items: Array<[string, string, boolean]> = [
    ["CPU TEMP", telemetry.cpuTempC ? Math.round(telemetry.cpuTempC) + "°C" : "--", (telemetry.cpuTempC || 0) >= 85],
    ["GPU TEMP", telemetry.gpuTempC ? Math.round(telemetry.gpuTempC) + "°C" : "--", (telemetry.gpuTempC || 0) >= 85],
    ["FAN RPM", telemetry.fanRpm ? String(telemetry.fanRpm) : "--", false],
    ["NET RX", formatBytesPerSec(telemetry.netRxBps || 0), false],
    ["NET TX", formatBytesPerSec(telemetry.netTxBps || 0), false],
    ["UPTIME", telemetry.uptimeSec ? formatUptime(telemetry.uptimeSec) : "--", false],
  ];
  if (telemetry.hasBattery) {
    const batPct = Math.round(telemetry.batteryPct || 0);
    items.push(["BATTERY", batPct + "%" + (telemetry.batteryCharging ? " CHG" : ""), batPct <= 20]);
  }
  if (typeof telemetry.load1 === "number" && telemetry.load1 > 0) {
    items.push(["LOAD 1M", telemetry.load1.toFixed(2), false]);
  }

  for (const [k, v, hot] of items) {
    const cell = document.createElement("div");
    cell.className = "sensor-cell" + (hot ? " hot" : "");
    const kl = document.createElement("span");
    kl.className = "sensor-k";
    kl.textContent = k;
    const vl = document.createElement("span");
    vl.className = "sensor-v";
    vl.textContent = v;
    cell.appendChild(kl);
    cell.appendChild(vl);
    grid.appendChild(cell);
  }
  container.appendChild(grid);

  const cores = telemetry.cpuCores || [];
  if (cores.length) {
    const coreWrap = document.createElement("div");
    coreWrap.className = "cores-strip";
    for (let i = 0; i < cores.length && i < 32; i++) {
      const pct = Math.max(0, Math.min(100, Math.round(cores[i] || 0)));
      const col = document.createElement("div");
      col.className = "core-col";
      col.title = `Core ${i}: ${pct}%`;
      const fill = document.createElement("div");
      fill.className = "core-fill" + (pct >= 85 ? " hot" : "");
      fill.style.height = Math.max(6, pct) + "%";
      col.appendChild(fill);
      coreWrap.appendChild(col);
    }
    container.appendChild(coreWrap);
  }
}

function buildProcessesBody(container: HTMLElement): void {
  container.innerHTML = "";
  const procs = telemetry.topProcs || [];
  if (!procs.length) {
    container.appendChild(createEmptyState("Awaiting process telemetry..."));
    return;
  }
  const meta = document.createElement("div");
  meta.className = "proc-meta mono tiny muted";
  meta.textContent =
    (typeof telemetry.load1 === "number" ? `LOAD ${telemetry.load1.toFixed(2)}` : "LOAD --") +
    (typeof telemetry.containers === "number" ? ` // CTR ${telemetry.containers}` : "");
  container.appendChild(meta);

  const list = document.createElement("div");
  list.className = "list-tight";
  for (const p of procs.slice(0, 6)) {
    const row = document.createElement("div");
    row.className = "list-row";
    const left = document.createElement("span");
    left.className = "list-row-left";
    const d = document.createElement("span");
    const hot = (p.cpuPct || 0) >= 80;
    d.className = "list-dot" + (hot ? " down" : " muted-dot");
    d.setAttribute("aria-hidden", "true");
    const nm = document.createElement("span");
    nm.className = "list-row-name";
    nm.textContent = `${p.name} (${p.pid})`;
    left.appendChild(d);
    left.appendChild(nm);
    const st = document.createElement("span");
    st.className = "list-row-status";
    if (hot) st.style.color = "var(--accent)";
    st.textContent = `${(p.cpuPct || 0).toFixed(1)}% · ${Math.round(p.memMb || 0)}MB`;
    row.appendChild(left);
    row.appendChild(st);
    list.appendChild(row);
  }
  container.appendChild(list);
}

function applyProfilePlacementAttrs(elTile: HTMLElement, w: MultiSpanWidget): void {
  elTile.style.gridColumn = `${w.col + 1} / span ${w.colSpan}`;
  elTile.style.gridRow = `${w.row + 1} / span ${w.rowSpan}`;
  if (w.profileOverrides && w.profileOverrides[currentProfile] && !w.profileOverrides[currentProfile].hidden) {
    elTile.dataset.profileOverride = "1";
  }
}

function buildTile(w: MultiSpanWidget): HTMLElement {
  const fb = feedbackResults[w.id];

  // Single-surface Nothing OS Quick-Setting Action Tiles (zero double-box nesting).
  if (w.type === "button" || w.type === "toggle") {
    const isMuteToggle = w.type === "toggle" && (!w.action || w.action.target === "mute_toggle" || w.action.kind === "audio");
    const latched = isMuteToggle ? Boolean(audioState.masterMuted) : Boolean(toggleStates[w.id]);
    const isPlayAction = w.action && w.action.target === "media_play_pause";
    const isPlayingNow = Boolean(isPlayAction && isMediaPlaying());
    const iconName = isMuteToggle
      ? (audioState.masterMuted ? "mute" : "volume")
      : isPlayAction
        ? (isMediaPlaying() ? "pause" : "play")
        : "play";
    let qsStyleClass = "";
    if (fb && fb.style === "alert") qsStyleClass = " qs-danger";
    else if (fb && fb.style === "active") qsStyleClass = " qs-active";
    else if (fb && fb.style === "ok") qsStyleClass = " qs-ok";
    else if (fb && fb.style === "muted") qsStyleClass = " qs-muted";
    else if (latched) qsStyleClass = isMuteToggle ? " qs-danger" : " qs-active";
    else if (isPlayingNow) qsStyleClass = " qs-active";

    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "tile-qs" + qsStyleClass;
    btn.dataset.id = w.id;
    btn.dataset.type = w.type;
    applyProfilePlacementAttrs(btn, w);
    if (w.type === "toggle") btn.setAttribute("aria-pressed", latched ? "true" : "false");
    const statusDot = document.createElement("span");
    statusDot.className = "tile-qs-dot";
    statusDot.setAttribute("aria-hidden", "true");
    btn.appendChild(statusDot);
    btn.appendChild(createIcon(iconName, 26));
    const lbl = document.createElement("span");
    lbl.textContent = (fb && fb.label) ? fb.label : (isMuteToggle && audioState.masterMuted ? "MUTED" : w.title);
    btn.appendChild(lbl);
    btn.onclick = () => {
      nativeVibrate(15);
      dispatchWidgetAction(w);
    };
    return btn;
  }

  const card = document.createElement("section");
  const fbStyle = fb ? fb.style : "";
  const isAlert = fbStyle === "alert";
  card.className =
    "tile" +
    (w.sticky ? " sticky" : "") +
    (isAlert ? " alert" : fbStyle === "active" ? " fb-active" : fbStyle === "ok" ? " fb-ok" : fbStyle === "muted" ? " fb-muted" : "");
  card.dataset.id = w.id;
  card.dataset.type = w.type;
  applyProfilePlacementAttrs(card, w);

  // Radial gauge tiles carry their own tucked label inside the 270-deg arc opening.
  if (w.type !== "gauge") {
    const head = document.createElement("div");
    head.className = "tile-head";
    const title = document.createElement("span");
    title.textContent = (fb && fb.label) ? fb.label : w.title;
    head.appendChild(title);

    const badges = document.createElement("span");
    badges.className = "tile-head-badges";
    if (isAlert) {
      const at = document.createElement("span");
      at.className = "tile-alert-tag";
      at.textContent = "ALERT";
      badges.appendChild(at);
    } else if (fbStyle === "ok") {
      const ok = document.createElement("span");
      ok.className = "tile-pin";
      ok.textContent = "OK";
      badges.appendChild(ok);
    }
    if (w.sticky) {
      const pin = document.createElement("span");
      pin.className = "tile-pin";
      pin.textContent = "PIN";
      badges.appendChild(pin);
    }
    if (badges.childNodes.length) head.appendChild(badges);
    card.appendChild(head);
  }

  const body = document.createElement("div");
  const topAnchored =
    w.type === "feed" ||
    w.type === "notes" ||
    w.type === "files" ||
    w.type === "mixer" ||
    w.type === "processes" ||
    w.type === "sensors" ||
    w.type === "agent_status";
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
      const pts = metricHistories[metric] || metricHistories.cpu;
      const cur = metricRawValue(metric);
      const peakVal = pts.length ? Math.max(...pts) : cur;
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
      const metric = String(w.config?.metric || "mem");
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
      c.setAttribute("aria-label", (fb && fb.label) ? fb.label : w.title);
      wrap.appendChild(c);
      body.appendChild(wrap);
      card.dataset.metric = metric;
      break;
    }
    case "processes": {
      const wrap = document.createElement("div");
      wrap.id = "procs-" + w.id;
      wrap.className = "procs-wrap";
      buildProcessesBody(wrap);
      body.appendChild(wrap);
      break;
    }
    case "sensors": {
      const wrap = document.createElement("div");
      wrap.id = "sensors-" + w.id;
      wrap.className = "sensors-wrap";
      buildSensorsBody(wrap);
      body.appendChild(wrap);
      break;
    }
    case "agent_status": {
      const st: AgentTileStatus = agentTiles[w.id] || {
        tileId: w.id,
        state: String(w.config?.state || "idle"),
        progress: 0,
        message: String(w.config?.message || "Ready"),
        badge: "",
      };
      const isHot = st.state === "blocked" || st.state === "error";
      const isRun = st.state === "running";
      if (isHot) card.classList.add("alert");
      const sRow = document.createElement("div");
      sRow.className = "agent-state-row";
      const dot = document.createElement("span");
      dot.className = "live-dot" + (isHot ? " pulse" : isRun ? " pulse" : " idle");
      dot.setAttribute("aria-hidden", "true");
      const sLine = document.createElement("div");
      sLine.className = "tile-val tile-val-sm";
      sLine.textContent = st.state.toUpperCase();
      sRow.appendChild(dot);
      sRow.appendChild(sLine);
      if (st.badge) {
        const bg = document.createElement("span");
        bg.className = "mono agent-badge-text" + (isHot ? " hot" : "");
        bg.textContent = "// " + st.badge;
        sRow.appendChild(bg);
      }
      body.appendChild(sRow);

      const metaParts: string[] = [];
      if (st.agentName) metaParts.push(st.agentName);
      if (st.model) metaParts.push(st.model);
      if (st.branch) metaParts.push(st.repo ? `${st.repo}@${st.branch}` : st.branch);
      if (st.currentTool) metaParts.push(`TOOL:${st.currentTool}`);
      if (metaParts.length) {
        const mRow = document.createElement("div");
        mRow.className = "mono tiny agent-meta-row";
        mRow.textContent = metaParts.join(" · ");
        body.appendChild(mRow);
      }

      if (st.tokensUsed || st.costUsd) {
        const tokStr = st.tokensUsed
          ? `${formatTokens(st.tokensUsed)}${st.tokenLimit ? "/" + formatTokens(st.tokenLimit) : ""} TOK`
          : "";
        const costStr = st.costUsd ? `$${st.costUsd.toFixed(2)}` : "";
        const tRow = document.createElement("div");
        tRow.className = "mono tiny muted";
        tRow.textContent = [tokStr, costStr].filter(Boolean).join(" // ");
        body.appendChild(tRow);
      }

      const msg = document.createElement("div");
      msg.className = "mono tiny muted agent-msg";
      msg.textContent = st.message || "";
      const bar = document.createElement("canvas");
      bar.className = "agent-seg-canvas";
      bar.width = 360;
      bar.height = 18;
      bar.dataset.role = "agent-bar";
      bar.dataset.progress = String(Math.max(0, Math.min(100, st.progress || 0)));
      bar.dataset.critical = isHot ? "1" : "0";
      body.appendChild(msg);
      body.appendChild(bar);

      if (Array.isArray(st.steps) && st.steps.length) {
        const stepsBox = document.createElement("div");
        stepsBox.className = "agent-steps";
        for (const step of st.steps.slice(-5)) {
          const sr = document.createElement("div");
          sr.className = "agent-step-row mono tiny";
          const sd = document.createElement("span");
          const sLow = String(step.status || "info").toLowerCase();
          sd.className = "list-dot" + (sLow === "error" ? " down" : sLow === "running" ? "" : " muted-dot");
          const sl = document.createElement("span");
          sl.className = "list-row-name";
          sl.textContent = step.label;
          const ss = document.createElement("span");
          ss.className = "agent-step-st" + (sLow === "error" ? " hot" : "");
          ss.textContent = sLow.toUpperCase();
          sr.appendChild(sd);
          sr.appendChild(sl);
          sr.appendChild(ss);
          stepsBox.appendChild(sr);
        }
        body.appendChild(stepsBox);
      }
      break;
    }
    case "media": {
      const playing = isMediaPlaying();
      const top = document.createElement("div");
      top.className = "media-top";
      const vinyl = document.createElement("canvas");
      vinyl.className = "vinyl-canvas";
      vinyl.width = 104;
      vinyl.height = 104;
      vinyl.dataset.role = "vinyl-canvas";
      const meta = document.createElement("div");
      meta.className = "media-meta";
      const t = document.createElement("div");
      t.className = "media-title";
      t.textContent = mediaState.title || "No Active Media";
      const a = document.createElement("div");
      a.className = "mono tiny muted";
      a.textContent = mediaState.artist || mediaState.status || "Stopped";
      meta.appendChild(t);
      meta.appendChild(a);
      top.appendChild(vinyl);
      top.appendChild(meta);

      const row = document.createElement("div");
      row.className = "media-controls";
      const ctrls: Array<[string, string, string]> = [
        ["prev", "Previous", "Previous track"],
        [playing ? "pause" : "play", "PlayPause", playing ? "Pause" : "Play"],
        ["next", "Next", "Next track"],
      ];
      for (const [icon, cmd, aria] of ctrls) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn btn-circle" + (cmd === "PlayPause" ? " btn-crimson" : "");
        b.setAttribute("aria-label", aria);
        b.appendChild(createIcon(icon, 18));
        b.onclick = () => {
          nativeVibrate(15);
          client.sendCommand("media.cmd", cmd, {}, (err, st) => {
            if (err) {
              showToast("Media failed: " + err.message, "error");
              return;
            }
            if (st) {
              mediaState = st;
              renderDeck();
            }
          });
        };
        row.appendChild(b);
      }
      body.appendChild(top);
      body.appendChild(row);
      break;
    }
    case "fader": {
      const row = document.createElement("div");
      row.className = "fader-row";
      const slider = document.createElement("input");
      slider.type = "range";
      slider.min = "0";
      slider.max = "100";
      slider.setAttribute("aria-label", "Master volume");
      slider.value = String(Math.round((audioState.masterVolume || 0) * 100));
      const read = document.createElement("span");
      read.className = "mono fader-read";
      read.textContent = slider.value + "%";
      slider.oninput = () => {
        read.textContent = slider.value + "%";
      };
      slider.onchange = () => {
        client.sendCommand("audio.set", "master", { volume: Number(slider.value) / 100 }, (err) => {
          if (err) showToast("Volume failed: " + err.message, "error");
        });
      };
      const muteBtn = document.createElement("button");
      muteBtn.type = "button";
      muteBtn.className = "btn btn-pill" + (audioState.masterMuted ? " btn-crimson" : "");
      muteBtn.setAttribute("aria-pressed", audioState.masterMuted ? "true" : "false");
      setBtnContent(muteBtn, audioState.masterMuted ? "mute" : "volume", audioState.masterMuted ? "MUTED" : "MUTE");
      muteBtn.onclick = () => {
        nativeVibrate(15);
        const next = !audioState.masterMuted;
        client.sendCommand("audio.set", "master", { muted: next }, (err) => {
          if (err) {
            showToast("Mute failed: " + err.message, "error");
            return;
          }
          audioState.masterMuted = next;
          renderDeck();
        });
      };
      row.appendChild(slider);
      row.appendChild(read);
      row.appendChild(muteBtn);
      body.appendChild(row);
      break;
    }
    case "mixer": {
      const list = document.createElement("div");
      list.className = "list-tight";
      const apps: any[] = audioState.apps || [];
      if (!apps.length) {
        list.appendChild(createEmptyState(capabilities.audio?.available ? "No active per-app audio streams." : "Audio backend offline (check --doctor)."));
      } else {
        for (const app of apps) {
          const row = document.createElement("div");
          row.className = "fader-row";
          const lbl = document.createElement("span");
          lbl.className = "mono tiny mixer-label";
          lbl.textContent = String(app.name || app.id).slice(0, 18);
          const sl = document.createElement("input");
          sl.type = "range";
          sl.min = "0";
          sl.max = "100";
          sl.setAttribute("aria-label", String(app.name || app.id) + " volume");
          sl.value = String(Math.round((app.volume || 0) * 100));
          const read = document.createElement("span");
          read.className = "mono fader-read tiny";
          read.textContent = sl.value + "%";
          sl.oninput = () => { read.textContent = sl.value + "%"; };
          sl.onchange = () => client.sendCommand("audio.set", String(app.id), { volume: Number(sl.value) / 100 });
          row.appendChild(lbl);
          row.appendChild(sl);
          row.appendChild(read);
          list.appendChild(row);
        }
      }
      body.appendChild(list);
      break;
    }
    case "touchpad": {
      const padWrap = document.createElement("div");
      padWrap.className = "touchpad-surface-row";
      const pad = document.createElement("div");
      pad.className = "touchpad-box";
      const cross = document.createElement("div");
      cross.className = "crimson-dot";
      cross.setAttribute("aria-hidden", "true");
      const hint = document.createElement("span");
      hint.textContent = capabilities.input?.available ? `DRAG // TAP CLICK (${touchpadSens}x)` : "INPUT OFFLINE (SEE --doctor)";
      pad.appendChild(cross);
      pad.appendChild(hint);

      let lx = 0;
      let ly = 0;
      let down = false;
      let downAt = 0;
      let totalMove = 0;
      pad.onpointerdown = (ev) => {
        down = true;
        lx = ev.clientX;
        ly = ev.clientY;
        downAt = Date.now();
        totalMove = 0;
        try { pad.setPointerCapture(ev.pointerId); } catch (_e) {}
      };
      pad.onpointermove = (ev) => {
        if (!down) return;
        const rawDx = ev.clientX - lx;
        const rawDy = ev.clientY - ly;
        totalMove += Math.abs(rawDx) + Math.abs(rawDy);
        const dx = Math.round(rawDx * touchpadSens);
        const dy = Math.round(rawDy * touchpadSens);
        lx = ev.clientX;
        ly = ev.clientY;
        if (dx || dy) client.sendCommand("input.pointer", "", { kind: "move", dx, dy });
      };
      const release = () => {
        if (down && totalMove < 6 && Date.now() - downAt < 260) {
          client.sendCommand("input.pointer", "", { kind: "click", button: "left" });
        }
        down = false;
      };
      pad.onpointerup = release;
      pad.onpointercancel = () => { down = false; };

      const scrollStrip = document.createElement("div");
      scrollStrip.className = "scroll-strip mono tiny";
      scrollStrip.textContent = "SCR";
      scrollStrip.title = "Drag vertically to scroll";
      let sy = 0;
      let sDown = false;
      scrollStrip.onpointerdown = (ev) => {
        sDown = true;
        sy = ev.clientY;
        try { scrollStrip.setPointerCapture(ev.pointerId); } catch (_e) {}
      };
      scrollStrip.onpointermove = (ev) => {
        if (!sDown) return;
        const dy = Math.round((ev.clientY - sy) / 8);
        if (dy !== 0) {
          sy = ev.clientY;
          client.sendCommand("input.pointer", "", { kind: "scroll", dx: 0, dy });
        }
      };
      scrollStrip.onpointerup = () => { sDown = false; };
      scrollStrip.onpointercancel = () => { sDown = false; };
      scrollStrip.onwheel = (ev) => {
        ev.preventDefault();
        const dy = ev.deltaY > 0 ? -3 : 3;
        client.sendCommand("input.pointer", "", { kind: "scroll", dx: 0, dy });
      };

      padWrap.appendChild(pad);
      padWrap.appendChild(scrollStrip);
      body.appendChild(padWrap);

      const clicks = document.createElement("div");
      clicks.className = "media-controls";
      for (const [btnName, lblText] of [["left", "LEFT"], ["middle", "MID"], ["right", "RIGHT"]] as Array<[string, string]>) {
        const cb = document.createElement("button");
        cb.type = "button";
        cb.className = "btn btn-pill btn-rect";
        cb.textContent = lblText;
        cb.onclick = () => {
          nativeVibrate(10);
          client.sendCommand("input.pointer", "", { kind: "click", button: btnName });
        };
        clicks.appendChild(cb);
      }
      const sensBtn = document.createElement("button");
      sensBtn.type = "button";
      sensBtn.className = "btn btn-pill";
      sensBtn.textContent = `${touchpadSens}X`;
      sensBtn.title = "Cycle pointer sensitivity";
      sensBtn.onclick = () => {
        const opts = [1, 1.5, 2.5];
        const idx = (opts.indexOf(touchpadSens) + 1) % opts.length;
        touchpadSens = opts[idx];
        sensBtn.textContent = `${touchpadSens}X`;
        hint.textContent = capabilities.input?.available ? `DRAG // TAP CLICK (${touchpadSens}x)` : "INPUT OFFLINE (SEE --doctor)";
      };
      clicks.appendChild(sensBtn);
      body.appendChild(clicks);

      // Virtual keyboard / hotkeys + text entry
      const hotkeysRow = document.createElement("div");
      hotkeysRow.className = "hotkey-row";
      for (const [keyCode, label] of [
        ["Escape", "ESC"],
        ["Tab", "TAB"],
        ["Return", "ENTER"],
        ["BackSpace", "BKSP"],
        ["Ctrl+c", "C-C"],
        ["Ctrl+v", "C-V"],
        ["Alt+Tab", "A-TAB"],
        ["Super_L", "SUPER"],
      ] as Array<[string, string]>) {
        const hb = document.createElement("button");
        hb.type = "button";
        hb.className = "btn btn-hotkey";
        hb.textContent = label;
        hb.onclick = () => {
          nativeVibrate(10);
          client.sendCommand("input.keyboard", "", { key: keyCode }, (err) => {
            if (err) showToast("Key failed: " + err.message, "error");
          });
        };
        hotkeysRow.appendChild(hb);
      }
      body.appendChild(hotkeysRow);

      const kbRow = document.createElement("div");
      kbRow.className = "fader-row";
      const kbInp = document.createElement("input");
      kbInp.id = "kb-draft-input";
      kbInp.className = "input mono";
      kbInp.placeholder = "Type text to host...";
      kbInp.value = kbDraft;
      kbInp.setAttribute("aria-label", "Remote keyboard text");
      kbInp.oninput = () => { kbDraft = kbInp.value; };
      const kbSend = document.createElement("button");
      kbSend.type = "button";
      kbSend.className = "btn btn-pill";
      kbSend.textContent = "TYPE";
      const submitKb = () => {
        if (!kbInp.value) return;
        client.sendCommand("input.keyboard", "", { text: kbInp.value }, (err) => {
          if (err) {
            showToast("Type failed: " + err.message, "error");
            return;
          }
          kbDraft = "";
          kbInp.value = "";
        });
      };
      kbSend.onclick = submitKb;
      kbInp.onkeydown = (ev) => { if (ev.key === "Enter") submitKb(); };
      kbRow.appendChild(kbInp);
      kbRow.appendChild(kbSend);
      body.appendChild(kbRow);

      // Bidirectional Clipboard Sync
      const clipBox = document.createElement("div");
      clipBox.className = "clip-sync-box";
      const clipInp = document.createElement("input");
      clipInp.id = "clip-draft-input";
      clipInp.className = "input mono";
      clipInp.placeholder = "Clipboard sync buffer...";
      clipInp.value = clipDraft;
      clipInp.setAttribute("aria-label", "Clipboard sync buffer");
      clipInp.oninput = () => { clipDraft = clipInp.value; };
      const clipBtns = document.createElement("div");
      clipBtns.className = "media-controls";
      const readClipBtn = document.createElement("button");
      readClipBtn.type = "button";
      readClipBtn.className = "btn btn-pill btn-rect";
      readClipBtn.textContent = "PULL CLIP";
      readClipBtn.onclick = () => {
        client.sendCommand("clipboard.read", "", {}, (err, res) => {
          if (err) {
            showToast("Clipboard read failed: " + err.message, "error");
            return;
          }
          const txt = res && typeof res.text === "string" ? res.text : "";
          clipDraft = txt;
          clipInp.value = txt;
          if (navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(txt).catch(() => {});
          }
          showToast(res && res.truncated ? "Host clipboard pulled (truncated 64KB)" : "Host clipboard pulled", "ok");
        });
      };
      const writeClipBtn = document.createElement("button");
      writeClipBtn.type = "button";
      writeClipBtn.className = "btn btn-pill btn-rect";
      writeClipBtn.textContent = "PUSH CLIP";
      writeClipBtn.onclick = () => {
        const textToPush = clipInp.value;
        if (!textToPush) {
          showToast("Enter text to push to host clipboard", "error");
          return;
        }
        client.sendCommand("clipboard.write", "", { text: textToPush }, (err) => {
          if (err) {
            showToast("Clipboard write failed: " + err.message, "error");
            return;
          }
          showToast("Pushed to host clipboard", "ok");
        });
      };
      clipBtns.appendChild(readClipBtn);
      clipBtns.appendChild(writeClipBtn);
      clipBox.appendChild(clipInp);
      clipBox.appendChild(clipBtns);
      body.appendChild(clipBox);
      break;
    }
    case "mirror": {
      const mirrorStreamURL = () => {
        const q = client.authQuery();
        const sep = q ? "&" : "?";
        const disp = mirrorDisplay ? `&display=${encodeURIComponent(mirrorDisplay)}` : "";
        return `/api/v1/mirror/stream${q}${sep}w=${mirrorWidth}&fps=${mirrorFps}&q=${mirrorQuality}${disp}`;
      };
      const mirrorFrameURL = () => {
        const q = client.authQuery();
        const sep = q ? "&" : "?";
        const disp = mirrorDisplay ? `&display=${encodeURIComponent(mirrorDisplay)}` : "";
        return `/api/v1/mirror/frame.jpg${q}${sep}w=${mirrorWidth}&q=${mirrorQuality}${disp}&ts=${Date.now()}`;
      };

      const placeholder = document.createElement("div");
      placeholder.className = "touchpad-box" + (mirrorStreaming || mirrorSnapshotUrl ? " hidden" : "");
      placeholder.style.minHeight = "128px";
      placeholder.appendChild(createIcon("mirror", 28));
      const pTxt = document.createElement("span");
      pTxt.textContent = mirrorError || "MIRROR STANDBY // PRESS START OR SNAPSHOT";
      placeholder.appendChild(pTxt);

      const img = document.createElement("img");
      img.className = "mirror-img" + (mirrorFlipH ? " is-flipped" : "") + (mirrorStreaming || mirrorSnapshotUrl ? "" : " hidden");
      img.alt = "Desktop mirror";
      if (mirrorStreaming) {
        img.src = mirrorStreamURL();
      } else if (mirrorSnapshotUrl) {
        img.src = mirrorSnapshotUrl;
      }

      img.onerror = () => {
        if (!mirrorStreaming && !mirrorSnapshotUrl) return;
        mirrorStreaming = false;
        mirrorSnapshotUrl = "";
        mirrorError = "STREAM UNAVAILABLE // CHECK mirror:view SCOPE OR --doctor";
        img.removeAttribute("src");
        img.classList.add("hidden");
        placeholder.classList.remove("hidden");
        pTxt.textContent = mirrorError;
        ctrl.className = "btn btn-pill";
        ctrl.textContent = "START STREAM";
        showToast("Mirror stream unavailable", "error");
      };

      const optBar = document.createElement("div");
      optBar.className = "mirror-opts-bar";

      if (mirrorDisplays.length > 0) {
        const dispSel = document.createElement("select");
        dispSel.className = "select-ctrl mono";
        dispSel.setAttribute("aria-label", "Display selector");
        for (const d of mirrorDisplays) {
          const opt = document.createElement("option");
          opt.value = d;
          opt.textContent = d;
          if (d === mirrorDisplay) opt.selected = true;
          dispSel.appendChild(opt);
        }
        dispSel.onchange = () => {
          mirrorDisplay = dispSel.value;
          if (mirrorStreaming) img.src = mirrorStreamURL();
        };
        optBar.appendChild(dispSel);
      }

      const mkSel = (aria: string, choices: Array<[number, string]>, cur: number, onPick: (v: number) => void) => {
        const sel = document.createElement("select");
        sel.className = "select-ctrl mono";
        sel.setAttribute("aria-label", aria);
        for (const [val, label] of choices) {
          const opt = document.createElement("option");
          opt.value = String(val);
          opt.textContent = label;
          if (val === cur) opt.selected = true;
          sel.appendChild(opt);
        }
        sel.onchange = () => {
          onPick(Number(sel.value));
          if (mirrorStreaming) img.src = mirrorStreamURL();
        };
        return sel;
      };
      optBar.appendChild(mkSel("Mirror width", [[640, "640W"], [800, "800W"], [1280, "1280W"]], mirrorWidth, (v) => { mirrorWidth = v; }));
      optBar.appendChild(mkSel("Mirror FPS", [[2, "2 FPS"], [4, "4 FPS"], [8, "8 FPS"], [15, "15 FPS"]], mirrorFps, (v) => { mirrorFps = v; }));
      optBar.appendChild(mkSel("Mirror quality", [[50, "Q50"], [65, "Q65"], [80, "Q80"]], mirrorQuality, (v) => { mirrorQuality = v; }));

      const ctrlBar = document.createElement("div");
      ctrlBar.className = "media-controls";

      const ctrl = document.createElement("button");
      ctrl.type = "button";
      ctrl.className = "btn btn-pill btn-rect" + (mirrorStreaming ? " btn-crimson" : "");
      ctrl.textContent = mirrorStreaming ? "STOP STREAM" : "START STREAM";
      ctrl.onclick = () => {
        nativeVibrate(15);
        if (!mirrorStreaming) {
          mirrorStreaming = true;
          mirrorSnapshotUrl = "";
          mirrorError = "";
          placeholder.classList.add("hidden");
          img.classList.remove("hidden");
          img.src = mirrorStreamURL();
          ctrl.className = "btn btn-pill btn-rect btn-crimson";
          ctrl.textContent = "STOP STREAM";
        } else {
          mirrorStreaming = false;
          img.removeAttribute("src");
          img.classList.add("hidden");
          placeholder.classList.remove("hidden");
          pTxt.textContent = "MIRROR STANDBY // PRESS START OR SNAPSHOT";
          ctrl.className = "btn btn-pill btn-rect";
          ctrl.textContent = "START STREAM";
        }
      };

      const snapBtn = document.createElement("button");
      snapBtn.type = "button";
      snapBtn.className = "btn btn-pill";
      setBtnContent(snapBtn, "camera", "SNAP");
      snapBtn.onclick = () => {
        nativeVibrate(15);
        mirrorStreaming = false;
        mirrorError = "";
        mirrorSnapshotUrl = mirrorFrameURL();
        placeholder.classList.add("hidden");
        img.classList.remove("hidden");
        img.src = mirrorSnapshotUrl;
        ctrl.className = "btn btn-pill btn-rect";
        ctrl.textContent = "START STREAM";
      };

      const flipBtn = document.createElement("button");
      flipBtn.type = "button";
      flipBtn.className = "btn btn-pill" + (mirrorFlipH ? " btn-inverted" : "");
      flipBtn.setAttribute("aria-pressed", mirrorFlipH ? "true" : "false");
      setBtnContent(flipBtn, "flip", "FLIP-H");
      flipBtn.onclick = () => {
        mirrorFlipH = !mirrorFlipH;
        img.classList.toggle("is-flipped", mirrorFlipH);
        flipBtn.classList.toggle("btn-inverted", mirrorFlipH);
        flipBtn.setAttribute("aria-pressed", mirrorFlipH ? "true" : "false");
      };

      ctrlBar.appendChild(ctrl);
      ctrlBar.appendChild(snapBtn);
      ctrlBar.appendChild(flipBtn);

      body.appendChild(placeholder);
      body.appendChild(img);
      body.appendChild(optBar);
      body.appendChild(ctrlBar);
      break;
    }
    case "terminal": {
      const wrap = document.createElement("div");
      wrap.className = "pty-shell-wrap";
      const chrome = document.createElement("div");
      chrome.className = "pty-chrome";
      const cLeft = document.createElement("span");
      cLeft.className = "pty-chrome-left";
      const cDot = document.createElement("span");
      cDot.className = "live-dot" + (ptyWS ? " pulse" : " idle");
      cLeft.appendChild(cDot);
      const cTxt = document.createElement("span");
      cTxt.textContent = ptyWS ? "PTY // CONNECTED" : "PTY // STANDBY";
      cLeft.appendChild(cTxt);
      chrome.appendChild(cLeft);
      chrome.appendChild(createIcon("terminal", 14));
      const out = document.createElement("pre");
      out.className = "pty-out";
      out.textContent = ptyBuffer || "Switch LOCKED -> ARMED (top bar), then CONNECT PTY.\n";
      wrap.appendChild(chrome);
      wrap.appendChild(out);

      const row = document.createElement("div");
      row.className = "fader-row";
      const inp = document.createElement("input");
      inp.id = "pty-cmd-input";
      inp.className = "input mono";
      inp.placeholder = "command...";
      inp.value = cmdDraft;
      inp.setAttribute("aria-label", "Terminal command");
      inp.oninput = () => { cmdDraft = inp.value; };
      inp.onkeydown = (ev) => {
        if (ev.key === "Enter" && ptyWS && ptyWS.readyState === 1) {
          ptyWS.send(JSON.stringify({ type: "pty.data", data: inp.value + "\n" }));
          cmdDraft = "";
          inp.value = "";
        }
      };
      const conn = document.createElement("button");
      conn.type = "button";
      conn.className = "btn btn-crimson btn-pill";
      conn.textContent = ptyWS ? "DISCONNECT" : "CONNECT PTY";
      conn.onclick = () => {
        nativeVibrate(15);
        if (ptyWS) {
          ptyWS.close();
          ptyWS = null;
          renderDeck();
          return;
        }
        if (!armToken) {
          out.textContent += "[ERROR] Switch LOCKED -> ARMED first.\n";
          return;
        }
        const proto = window.location.protocol === "https:" ? "wss://" : "ws://";
        const url = proto + window.location.host + "/api/v1/pty/ws?token=" + encodeURIComponent(client.getToken()) + "&armToken=" + encodeURIComponent(armToken);
        resetArmUI();
        ptyWS = new WebSocket(url);
        ptyWS.onmessage = (ev) => {
          try {
            const msg = JSON.parse(String(ev.data));
            if (msg.type === "pty.data") {
              ptyBuffer = (ptyBuffer + String(msg.payload)).slice(-8000);
              out.textContent = ptyBuffer;
              out.scrollTop = out.scrollHeight;
            }
          } catch (_e) {}
        };
        ptyWS.onclose = () => { ptyWS = null; renderDeck(); };
        conn.textContent = "DISCONNECT";
      };
      row.appendChild(inp);
      row.appendChild(conn);
      body.appendChild(wrap);
      body.appendChild(row);
      break;
    }
    case "feed": {
      const list = document.createElement("div");
      list.className = "list-tight";
      const svcs: any[] = feedData.services || [];
      for (const s of svcs) {
        const row = document.createElement("div");
        row.className = "list-row";
        const left = document.createElement("span");
        left.className = "list-row-left";
        const d = document.createElement("span");
        d.className = "list-dot" + (s.up ? "" : " down");
        d.setAttribute("aria-hidden", "true");
        const nameSpan = document.createElement("span");
        nameSpan.className = "list-row-name";
        nameSpan.textContent = String(s.name || "");
        left.appendChild(d);
        left.appendChild(nameSpan);
        const stSpan = document.createElement("span");
        stSpan.className = "list-row-status";
        stSpan.style.color = s.up ? "var(--fg)" : "var(--accent)";
        stSpan.textContent = (s.up ? "UP" : "DOWN") + " " + String(Number(s.latencyMs) || 0) + "ms";
        row.appendChild(left);
        row.appendChild(stSpan);
        list.appendChild(row);
      }
      const hn: any[] = feedData.hn || [];
      for (const item of hn.slice(0, 4)) {
        const row = document.createElement("div");
        row.className = "list-row";
        const left = document.createElement("span");
        left.className = "list-row-left";
        const d = document.createElement("span");
        d.className = "list-dot muted-dot";
        d.setAttribute("aria-hidden", "true");
        const t = document.createElement("span");
        t.className = "list-row-name";
        t.textContent = String(item.title || "");
        left.appendChild(d);
        left.appendChild(t);
        row.appendChild(left);
        list.appendChild(row);
      }
      if (!svcs.length && !hn.length) {
        list.appendChild(createEmptyState("Awaiting radar probes & feed sync..."));
      }
      body.appendChild(list);
      break;
    }
    case "notes": {
      const form = document.createElement("div");
      form.className = "fader-row";
      const inp = document.createElement("input");
      inp.id = "note-draft-input";
      inp.className = "input mono";
      inp.placeholder = "Quick note...";
      inp.value = noteDraft;
      inp.setAttribute("aria-label", "Quick note");
      inp.oninput = () => { noteDraft = inp.value; };
      const save = document.createElement("button");
      save.type = "button";
      save.className = "btn btn-pill";
      setBtnContent(save, "plus", "ADD");
      const submitNote = () => {
        const text = inp.value.trim();
        if (!text) {
          inp.setAttribute("aria-invalid", "true");
          inp.focus();
          return;
        }
        inp.removeAttribute("aria-invalid");
        save.disabled = true;
        client.sendCommand("note.create", "", { text }, (err) => {
          save.disabled = false;
          if (err) {
            showToast("Note failed: " + err.message, "error");
            return;
          }
          noteDraft = "";
          inp.value = "";
          showToast("Note saved", "ok");
        });
      };
      save.onclick = submitNote;
      inp.onkeydown = (ev) => { if (ev.key === "Enter") submitNote(); };
      form.appendChild(inp);
      form.appendChild(save);
      const list = document.createElement("div");
      list.className = "list-tight";
      if (!notes.length) {
        list.appendChild(createEmptyState("No notes yet — add one above."));
      } else {
        for (const n of notes.slice(0, 5)) {
          const r = document.createElement("div");
          r.className = "list-row";
          const left = document.createElement("span");
          left.className = "list-row-left";
          const d = document.createElement("span");
          d.className = "list-dot muted-dot";
          d.setAttribute("aria-hidden", "true");
          const txt = document.createElement("span");
          txt.className = "list-row-name";
          txt.textContent = n.text;
          left.appendChild(d);
          left.appendChild(txt);
          r.appendChild(left);
          list.appendChild(r);
        }
      }
      body.appendChild(form);
      body.appendChild(list);
      break;
    }
    case "files": {
      const upLabel = document.createElement("label");
      upLabel.className = "btn btn-pill file-upload-btn";
      upLabel.appendChild(createIcon("upload", 15));
      const uTxt = document.createElement("span");
      uTxt.textContent = isUploading ? "UPLOADING..." : "UPLOAD FILE";
      upLabel.appendChild(uTxt);
      const up = document.createElement("input");
      up.type = "file";
      up.className = "file-overlay";
      up.disabled = isUploading;
      up.setAttribute("aria-label", "Upload file to Cyberdeck drop folder");
      up.onchange = () => {
        if (!up.files || !up.files[0]) return;
        const chosen = up.files[0];
        isUploading = true;
        uploadStatus = "Uploading " + chosen.name + "...";
        renderDeck();
        const fd = new FormData();
        fd.append("file", chosen);
        fetch("/api/v1/files/upload", {
          method: "POST",
          headers: client.getToken() ? { Authorization: "Bearer " + client.getToken() } : {},
          body: fd,
        })
          .then(async (res) => {
            if (!res.ok) {
              let detail = "HTTP " + res.status;
              try {
                const j = await res.json();
                if (j && j.error) detail = String(j.error);
              } catch (_e) {}
              throw new Error(detail);
            }
            isUploading = false;
            uploadStatus = "";
            showToast("Uploaded " + chosen.name, "ok");
            client.requestJSON("GET", "/api/v1/files", null, (_e, _s, d) => {
              if (d && Array.isArray(d.files)) files = d.files;
              renderDeck();
            });
          })
          .catch((err) => {
            isUploading = false;
            uploadStatus = "Upload failed: " + String(err && err.message ? err.message : "network error");
            showToast(uploadStatus, "error");
            renderDeck();
          });
      };
      upLabel.appendChild(up);
      const list = document.createElement("div");
      list.className = "list-tight";
      if (uploadStatus) {
        const st = document.createElement("div");
        st.className = "mono tiny muted";
        st.setAttribute("role", "status");
        st.textContent = uploadStatus;
        list.appendChild(st);
      }
      if (!files.length) {
        list.appendChild(createEmptyState("No dropped files yet."));
      } else {
        for (const f of files.slice(0, 4)) {
          const a = document.createElement("a");
          a.href = "/api/v1/files/download/" + encodeURIComponent(f.name) + client.authQuery();
          a.className = "mono tiny list-link";
          a.appendChild(createIcon("file", 13));
          const fn = document.createElement("span");
          fn.className = "list-row-name";
          fn.textContent = f.name + " (" + Math.ceil(f.size / 1024) + "KB)";
          a.appendChild(fn);
          list.appendChild(a);
        }
      }
      body.appendChild(upLabel);
      body.appendChild(list);
      break;
    }
    default: {
      const fbBox = document.createElement("div");
      fbBox.className = "mono tiny muted";
      fbBox.textContent = "Unsupported tile type (" + w.type + ")";
      body.appendChild(fbBox);
    }
  }

  card.appendChild(body);
  return card;
}

function updateLiveMeters(): void {
  if (!deck) return;
  const page = deck.pages.find((p) => p.id === activePageId) || deck.pages[0];
  const all = [...(deck.stickyWidgets || []), ...(page.widgets || [])];
  const pal = getPalette();
  const shape = getDotShape();

  for (const raw of all) {
    const w = sanitizeWidget(raw);
    if (w.type === "sparkline") {
      const metric = String(w.config?.metric || "cpu");
      const val = metricRawValue(metric);
      const pts = metricHistories[metric] || metricHistories.cpu;
      const peak = pts.length ? Math.max(...pts) : val;
      const ve = document.getElementById("val-" + w.id);
      if (ve) ve.textContent = formatMetricDisplay(metric, val);
      const pe = document.getElementById("peak-" + w.id);
      if (pe) pe.textContent = "PEAK " + formatMetricDisplay(metric, peak);
      const cv = document.getElementById("spark-" + w.id) as HTMLCanvasElement | null;
      if (cv) drawSparkline(cv, normalizeSparkPoints(metric, pts), pal.fg, pal.accent, 80, pal.grid, shape);
    } else if (w.type === "gauge") {
      const metric = String(w.config?.metric || "mem");
      const rawVal = metricRawValue(metric);
      let pct = rawVal;
      if (metric === "net_rx" || metric === "net_tx") {
        const peak = Math.max(102400, ...(metricHistories[metric] || [102400]));
        pct = Math.min(100, (rawVal / peak) * 100);
      }
      const cv = document.getElementById("gauge-canvas-" + w.id) as HTMLCanvasElement | null;
      if (cv) {
        const isBatteryLow = metric === "battery" && telemetry.hasBattery && Math.round(rawVal) <= 20;
        const threshold = metric === "battery" ? 101 : 85;
        drawRadialGauge(cv, pct, pal.fg, isBatteryLow ? pal.accent : pal.dim, pal.accent, threshold, shape, shortGaugeLabel(metric));
        cv.setAttribute("aria-valuenow", String(Math.round(pct)));
        cardAlertSync(w.id, metric === "battery" ? Boolean(isBatteryLow) : Math.round(pct) >= 85);
      }
    } else if (w.type === "processes") {
      const pw = document.getElementById("procs-" + w.id);
      if (pw) buildProcessesBody(pw);
    } else if (w.type === "sensors") {
      const sw = document.getElementById("sensors-" + w.id);
      if (sw) buildSensorsBody(sw);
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

function cardAlertSync(widgetId: string, hot: boolean): void {
  const elCard = document.querySelector(`.tile[data-id="${widgetId}"]`);
  if (elCard) elCard.classList.toggle("alert", hot);
}

function renderClocks(): void {
  const now = new Date();
  const pal = getPalette();
  const shape = getDotShape();
  const timeStr = formatTime(now, false);
  const dateStr = formatShortDate(now);
  const colonCol = getTheme() === "eink" ? pal.fg : (now.getSeconds() % 2 === 0 ? pal.accent : pal.fg);

  const canvases = document.querySelectorAll<HTMLCanvasElement>('canvas[data-role="clock-canvas"]');
  for (let i = 0; i < canvases.length; i++) {
    drawDotClock(canvases[i], timeStr, pal.fg, "transparent", { shape, colonColor: colonCol });
  }
  const dates = document.querySelectorAll<HTMLElement>('[data-role="clock-date"]');
  for (let i = 0; i < dates.length; i++) {
    dates[i].textContent = dateStr;
  }

  const oled = document.getElementById("oled-clock") as HTMLCanvasElement | null;
  if (oled && !el("oled-screen").classList.contains("hidden")) {
    drawGlyphDialClock(oled, now, "#F4F4F4", "#1F1F1F", "#D71921");
  }
}

function renderVinylOnce(): void {
  const pal = getPalette();
  const playing = isMediaPlaying();
  const discs = document.querySelectorAll<HTMLCanvasElement>('canvas[data-role="vinyl-canvas"]');
  for (let i = 0; i < discs.length; i++) {
    drawDotVinyl(discs[i], vinylAngle, pal.fg, pal.dim, pal.accent, playing);
  }
}

function syncVinylAnimation(): void {
  renderVinylOnce();
  const shouldSpin = isMediaPlaying() && getTheme() !== "eink" && !prefersReducedMotion();
  if (!shouldSpin) {
    if (vinylRAF !== null) {
      window.cancelAnimationFrame(vinylRAF);
      vinylRAF = null;
    }
    return;
  }
  if (vinylRAF !== null) return;
  let last = performance.now();
  const tick = (now: number) => {
    if (!isMediaPlaying() || getTheme() === "eink" || prefersReducedMotion() || document.hidden) {
      vinylRAF = null;
      return;
    }
    const dt = (now - last) / 1000;
    last = now;
    vinylAngle = (vinylAngle + dt * 0.9) % (Math.PI * 2);
    renderVinylOnce();
    vinylRAF = window.requestAnimationFrame(tick);
  };
  vinylRAF = window.requestAnimationFrame(tick);
}

function renderEditor(): void {
  if (!canonicalDeck) return;
  const page = canonicalDeck.pages.find((p) => p.id === activePageId) || canonicalDeck.pages[0];
  const list = el("editor-list");
  list.innerHTML = "";
  for (let i = 0; i < page.widgets.length; i++) {
    const w = page.widgets[i];
    const row = document.createElement("div");
    row.className = "editor-row";

    const lbl = document.createElement("div");
    lbl.className = "editor-label mono tiny";
    const titleInp = document.createElement("input");
    titleInp.type = "text";
    titleInp.className = "input mono editor-text-inp";
    titleInp.value = w.title || "";
    titleInp.placeholder = "Tile Title";
    titleInp.setAttribute("aria-label", `${w.id} title`);
    titleInp.onchange = () => {
      w.title = titleInp.value.trim() || w.id;
      syncRenderedDeckFromCanonical();
    };
    const lblMeta = document.createElement("span");
    lblMeta.className = "muted";
    lblMeta.textContent = `ID: ${w.id}`;
    lbl.appendChild(titleInp);
    lbl.appendChild(lblMeta);

    const coords = document.createElement("div");
    coords.className = "editor-coords";

    const makeSelect = (label: string, options: string[], cur: string, onPick: (v: string) => void) => {
      const wrap = document.createElement("label");
      wrap.className = "editor-field";
      const cap = document.createElement("span");
      cap.className = "editor-field-lbl";
      cap.textContent = label;
      const sel = document.createElement("select");
      sel.className = "select-ctrl mono";
      sel.setAttribute("aria-label", `${w.id} ${label}`);
      for (const optVal of options) {
        const opt = document.createElement("option");
        opt.value = optVal;
        opt.textContent = optVal;
        if (optVal === cur) opt.selected = true;
        sel.appendChild(opt);
      }
      sel.onchange = () => onPick(sel.value);
      wrap.appendChild(cap);
      wrap.appendChild(sel);
      return wrap;
    };

    const makeText = (label: string, val: string, onChange: (v: string) => void) => {
      const wrap = document.createElement("label");
      wrap.className = "editor-field";
      const cap = document.createElement("span");
      cap.className = "editor-field-lbl";
      cap.textContent = label;
      const inp = document.createElement("input");
      inp.type = "text";
      inp.className = "input mono editor-target-inp";
      inp.value = val;
      inp.setAttribute("aria-label", `${w.id} ${label}`);
      inp.onchange = () => onChange(inp.value.trim());
      wrap.appendChild(cap);
      wrap.appendChild(inp);
      return wrap;
    };

    const makeNum = (val: number, label: string, minVal: number, maxVal: number, onChange: (n: number) => void) => {
      const wrap = document.createElement("label");
      wrap.className = "editor-field";
      const cap = document.createElement("span");
      cap.className = "editor-field-lbl";
      cap.textContent = label;
      const n = document.createElement("input");
      n.type = "number";
      n.setAttribute("aria-label", `${w.id} ${label}`);
      n.value = String(val);
      n.min = String(minVal);
      n.max = String(maxVal);
      n.onchange = () => {
        onChange(Number(n.value));
        syncRenderedDeckFromCanonical();
      };
      wrap.appendChild(cap);
      wrap.appendChild(n);
      return wrap;
    };

    coords.appendChild(makeSelect("TYPE", WIDGET_TYPES, w.type, (v) => {
      w.type = v;
      syncRenderedDeckFromCanonical();
      renderEditor();
    }));

    if (w.type === "sparkline" || w.type === "gauge") {
      const curMetric = String(w.config?.metric || (w.type === "gauge" ? "mem" : "cpu"));
      coords.appendChild(makeSelect("METRIC", SPARK_METRICS, curMetric, (v) => {
        if (!w.config) w.config = {};
        w.config.metric = v;
        syncRenderedDeckFromCanonical();
      }));
    }

    const actKind = (w.action && w.action.kind) || "none";
    const actTarget = (w.action && w.action.target) || "";
    coords.appendChild(makeSelect("ACTION", ACTION_KINDS, actKind, (v) => {
      if (v === "none") {
        w.action = undefined;
      } else {
        w.action = { kind: v, target: (w.action && w.action.target) || "", params: w.action?.params };
      }
      syncRenderedDeckFromCanonical();
      renderEditor();
    }));
    if (actKind !== "none") {
      coords.appendChild(makeText("TARGET", actTarget, (v) => {
        if (!w.action) w.action = { kind: actKind, target: v };
        else w.action.target = v;
        syncRenderedDeckFromCanonical();
      }));
    }

    coords.appendChild(makeNum(w.col, "COL", 0, 23, (v) => (w.col = Math.max(0, v))));
    coords.appendChild(makeNum(w.row, "ROW", 0, 23, (v) => (w.row = Math.max(0, v))));
    coords.appendChild(makeNum(w.colSpan, "W", 1, 12, (v) => (w.colSpan = Math.max(1, v))));
    coords.appendChild(makeNum(w.rowSpan, "H", 1, 8, (v) => (w.rowSpan = Math.max(1, v))));

    const del = document.createElement("button");
    del.type = "button";
    del.className = "btn btn-pill";
    setBtnContent(del, "trash", "DEL");
    del.setAttribute("aria-label", `Delete ${w.id}`);
    del.onclick = () => {
      page.widgets.splice(i, 1);
      syncRenderedDeckFromCanonical();
      renderEditor();
    };
    coords.appendChild(del);

    row.appendChild(lbl);
    row.appendChild(coords);
    list.appendChild(row);
  }

  // Service Radar Probes editor
  const probesList = el("probes-list");
  probesList.innerHTML = "";
  const probes: ServiceProbe[] = canonicalDeck.serviceProbes || [];
  if (!probes.length) {
    probesList.appendChild(createEmptyState("No custom service probes configured (using default DNS probe)."));
  } else {
    probes.forEach((pr, idx) => {
      const prRow = document.createElement("div");
      prRow.className = "probe-row mono tiny";
      const txt = document.createElement("span");
      txt.textContent = `${pr.name} -> ${pr.target}`;
      const rm = document.createElement("button");
      rm.type = "button";
      rm.className = "btn btn-pill";
      rm.textContent = "REMOVE";
      rm.onclick = () => {
        canonicalDeck!.serviceProbes!.splice(idx, 1);
        renderEditor();
      };
      prRow.appendChild(txt);
      prRow.appendChild(rm);
      probesList.appendChild(prRow);
    });
  }

  const cols = el("collections-list");
  cols.innerHTML = "";
  for (const col of canonicalDeck.collections || []) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn btn-pill" + (col.enabled ? " btn-crimson" : "");
    b.textContent = `TRIGGER: ${col.name} (${col.enabled ? "ON" : "OFF"})`;
    b.onclick = () => {
      const next = !col.enabled;
      client.sendCommand("trigger.toggle", col.id, { enabled: next }, (err) => {
        if (err) {
          showToast("Toggle failed: " + err.message, "error");
          return;
        }
        col.enabled = next;
        renderEditor();
      });
    };
    cols.appendChild(b);
  }
}

function saveDeck(): void {
  if (!canonicalDeck) return;
  const msg = el("editor-msg");
  const headers: Record<string, string> = {};
  const hadArm = Boolean(armToken);
  if (armToken) headers["X-Cyberdeck-Arm-Token"] = armToken;
  client.requestJSON("PUT", "/api/v1/deck", canonicalDeck, (err, _st, saved) => {
    if (hadArm) resetArmUI();
    if (err) {
      msg.textContent = "Save failed: " + err.message;
      showToast("Save failed: " + err.message, "error");
      return;
    }
    if (saved) {
      canonicalDeck = saved as DeckDef;
      deck = projectDeckForProfile(canonicalDeck, currentProfile);
      renderDeck();
    }
    msg.textContent = "Canonical deck saved atomically. Interlock reset to LOCKED.";
    showToast("Deck saved", "ok");
  }, headers);
}

window.setInterval(() => {
  renderClocks();
  updateApprovalCountdown();
}, 1000);
document.addEventListener("visibilitychange", syncVinylAnimation);
bootstrap();
