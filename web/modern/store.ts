import {
  AgentTileStatus,
  ApprovalPrompt,
  AudioPeak,
  AudioRoutingProfile,
  BeaconStatus,
  CropRect,
  DailyAgentBudget,
  DeckDef,
  FleetDensity,
  FleetHostRef,
  FocusState,
  GitStatus,
  GlyphAnimation,
  MAX_CHART_POINTS,
  MQTTStateSnapshot,
  MacroDef,
  MirrorMode,
  MultiSpanWidget,
  NotificationItem,
  OBSStateSnapshot,
  PageDef,
  StarterTemplate,
  StreamDeckImportReport,
  TallyState,
  TelemetrySnapshot,
  ThemePack,
  WindowInfo,
  pushCappedPoint,
  sanitizeWidget,
} from "../runtime/types";
import { DotShape } from "../runtime/dotmatrix";
import { ThemePalette, getThemePalette } from "../runtime/theme";

export type ViewportProfile = "phone" | "tablet" | "desktop";

export interface DraftState {
  note: string;
  cmd: string;
  kb: string;
  clip: string;
}

export interface MirrorChunkAssembly {
  frameId: number;
  chunkCount: number;
  received: number;
  totalBytes: number;
  chunks: Array<Uint8Array | null>;
}

export const MAX_NOTIFICATIONS = 100;
export const FLEET_DENSITY_KEY = "cyberdeck_fleet_density";

export type SplitPaneMode = "touchpad" | "terminal" | "fleet" | "notes";
export type SplitPaneWidth = "compact" | "wide";

export interface MirrorViewState {
  error: string;
  streaming: boolean;
  mode: MirrorMode;
  activeTransport: "none" | "webrtc" | "mjpeg";
  flipH: boolean;
  zeroVideo: boolean;
  display: string;
  fps: number;
  quality: number;
  width: number;
  displays: string[];
  snapshotUrl: string;
  pc: RTCPeerConnection | null;
  dc: RTCDataChannel | null;
  objectUrl: string;
  connectTimer: number | null;
  chunkAssembly: MirrorChunkAssembly | null;
  sessionId: number;
  crop: CropRect | null;
}

export const DEFAULT_AUDIO_PROFILES: AudioRoutingProfile[] = [
  { id: "focus", name: "Focus", masterVolume: 0.35, masterMuted: false },
  { id: "call", name: "Call", masterVolume: 0.7, masterMuted: false },
  { id: "stream", name: "Stream", masterVolume: 0.85, masterMuted: false },
];

export interface AppState {
  canonicalDeck: DeckDef | null;
  deck: DeckDef | null;
  activePageId: string;
  currentProfile: ViewportProfile;
  telemetry: TelemetrySnapshot;
  metricHistories: Record<string, number[]>;
  agentTiles: Record<string, AgentTileStatus>;
  feedbackResults: Record<string, { style: string; label: string }>;
  toggleStates: Record<string, boolean>;
  capabilities: Record<string, any>;
  mediaState: any;
  audioState: any;
  audioProfiles: AudioRoutingProfile[];
  activeAudioProfile: string;
  templates: StarterTemplate[];
  importReport: StreamDeckImportReport | null;
  notes: Array<{ id: string; text: string; createdAt: string }>;
  files: Array<{ name: string; size: number }>;
  feedData: any;
  approvalQueue: ApprovalPrompt[];
  armToken: string;
  armTimer: number | null;
  editMode: boolean;
  ptyWS: WebSocket | null;
  ptyBuffer: string;
  vinylAngle: number;
  vinylRAF: number | null;
  drafts: DraftState;
  touchpadSens: number;
  uploadStatus: string;
  isUploading: boolean;
  mirror: MirrorViewState;
  lastFocusedBeforeAOD: HTMLElement | null;
  resizeTimer: number | null;
  hasMountedShell: boolean;
  glyphs: Record<string, GlyphAnimation>;
  beacons: Record<string, BeaconStatus>;
  tally: TallyState;
  focus: FocusState;
  audioPeak: AudioPeak;
  agentBudget: DailyAgentBudget | null;
  obs: OBSStateSnapshot;
  mqtt: MQTTStateSnapshot;
  gitStatus: GitStatus | null;
  activeWindow: WindowInfo;
  hostState: string;
  fleetHosts: FleetHostRef[];
  activeFleetHostId: string;
  activeThemePack: ThemePack | null;
  notifications: NotificationItem[];
  splitPaneOpen: boolean;
  splitPaneMode: SplitPaneMode;
  splitPaneWidth: SplitPaneWidth;
}

export interface AppStore {
  readonly state: AppState;
}

export function getViewportProfile(): ViewportProfile {
  const w = window.innerWidth || 1280;
  if (w <= 640) return "phone";
  if (w <= 1024) return "tablet";
  return "desktop";
}

export function createEmptyMetricHistories(): Record<string, number[]> {
  return {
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
}

export function saveFleetDensity(density: FleetDensity): void {
  try {
    localStorage.setItem(FLEET_DENSITY_KEY, density);
  } catch (_e) {}
}

export function createAppStore(): AppStore {
  const state: AppState = {
    canonicalDeck: null,
    deck: null,
    activePageId: "",
    currentProfile: getViewportProfile(),
    telemetry: { timestamp: "", cpuPercent: 0, memPercent: 0, diskPercent: 0 },
    metricHistories: createEmptyMetricHistories(),
    agentTiles: {},
    feedbackResults: {},
    toggleStates: {},
    capabilities: {},
    mediaState: { status: "Stopped", title: "", artist: "" },
    audioState: { masterVolume: 0.5, masterMuted: false, apps: [] },
    audioProfiles: DEFAULT_AUDIO_PROFILES.map((p) => ({ ...p })),
    activeAudioProfile: "",
    templates: [],
    importReport: null,
    notes: [],
    files: [],
    feedData: { services: [], hn: [] },
    approvalQueue: [],
    armToken: "",
    armTimer: null,
    editMode: false,
    ptyWS: null,
    ptyBuffer: "",
    vinylAngle: 0,
    vinylRAF: null,
    drafts: { note: "", cmd: "", kb: "", clip: "" },
    touchpadSens: 1,
    uploadStatus: "",
    isUploading: false,
    mirror: {
      error: "",
      streaming: false,
      mode: "auto",
      activeTransport: "none",
      flipH: false,
      zeroVideo: false,
      display: "",
      fps: 4,
      quality: 65,
      width: 800,
      displays: [],
      snapshotUrl: "",
      pc: null,
      dc: null,
      objectUrl: "",
      connectTimer: null,
      chunkAssembly: null,
      sessionId: 0,
      crop: null,
    },
    lastFocusedBeforeAOD: null,
    resizeTimer: null,
    hasMountedShell: false,
    glyphs: {},
    beacons: {},
    tally: { onAir: false, onCall: false, muted: false, micMuted: false, pendingApprovals: 0, agentsRunning: 0 },
    focus: { mode: "idle", workSec: 1500, breakSec: 300, remainingSec: 0, batchLowPriority: false, bufferedCount: 0, inMeeting: false, nextMeeting: null },
    audioPeak: { peak: 0, rms: 0, available: false },
    agentBudget: null,
    obs: { connected: false, currentScene: "", scenes: [], streaming: false, recording: false, inputs: [] },
    mqtt: { connected: false },
    gitStatus: null,
    activeWindow: {},
    hostState: "active",
    fleetHosts: [],
    activeFleetHostId: "",
    activeThemePack: null,
    notifications: [],
    splitPaneOpen: false,
    splitPaneMode: "touchpad",
    splitPaneWidth: "compact",
  };
  return { state };
}

export function cleanupMirrorResources(mirror: MirrorViewState): void {
  mirror.sessionId += 1;
  if (mirror.connectTimer !== null) {
    window.clearTimeout(mirror.connectTimer);
    mirror.connectTimer = null;
  }
  if (mirror.dc) {
    const dc = mirror.dc;
    mirror.dc = null;
    dc.onopen = null;
    dc.onmessage = null;
    dc.onerror = null;
    dc.onclose = null;
    try {
      dc.close();
    } catch (_e) {}
  }
  if (mirror.pc) {
    const pc = mirror.pc;
    mirror.pc = null;
    pc.onicegatheringstatechange = null;
    pc.oniceconnectionstatechange = null;
    pc.onconnectionstatechange = null;
    pc.ondatachannel = null;
    try {
      pc.close();
    } catch (_e) {}
  }
  if (mirror.objectUrl) {
    try {
      URL.revokeObjectURL(mirror.objectUrl);
    } catch (_e) {}
    mirror.objectUrl = "";
  }
  mirror.chunkAssembly = null;
}

let runtimeThemePack: ThemePack | null = null;

export function setRuntimeThemePack(pack: ThemePack | null): void {
  runtimeThemePack = pack;
}

export function getTheme(): string {
  return document.documentElement.getAttribute("data-theme") || "dark";
}

export function getPalette(pack?: ThemePack | null): ThemePalette {
  return getThemePalette(getTheme(), pack !== undefined ? pack : runtimeThemePack);
}

export function getDotShape(): DotShape {
  return getPalette().shape;
}

export function isMediaPlaying(state: AppState): boolean {
  return String(state.mediaState?.status || "").toLowerCase() === "playing";
}

function cloneWidgetShallow(raw: MultiSpanWidget): MultiSpanWidget {
  return {
    ...raw,
    config: raw.config ? { ...raw.config } : undefined,
    localVars: raw.localVars ? { ...raw.localVars } : undefined,
    feedbacks: raw.feedbacks ? raw.feedbacks.slice() : undefined,
    action: raw.action
      ? {
          ...raw.action,
          params: raw.action.params ? { ...raw.action.params } : undefined,
        }
      : undefined,
    profileOverrides: raw.profileOverrides ? { ...raw.profileOverrides } : undefined,
  };
}

export function projectWidgetList(widgets: MultiSpanWidget[], profile: string): MultiSpanWidget[] {
  const out: MultiSpanWidget[] = [];
  for (const raw of widgets || []) {
    const w = cloneWidgetShallow(raw);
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

export function projectDeckForProfile(src: DeckDef, profile: string): DeckDef {
  const pages = Array.isArray(src.pages)
    ? src.pages.map((p) => ({
        ...p,
        widgets: projectWidgetList(p.widgets || [], profile),
      }))
    : [];
  return {
    ...src,
    folders: Array.isArray(src.folders) ? src.folders.map((f) => ({ ...f })) : src.folders,
    stickyWidgets: projectWidgetList(src.stickyWidgets || [], profile),
    pages,
    serviceProbes: Array.isArray(src.serviceProbes) ? src.serviceProbes.slice() : src.serviceProbes,
    audioProfiles: Array.isArray(src.audioProfiles) ? src.audioProfiles.slice() : src.audioProfiles,
    collections: Array.isArray(src.collections) ? src.collections.slice() : src.collections,
    macros: Array.isArray(src.macros) ? src.macros.slice() : src.macros,
  };
}

let cachedPageDeck: DeckDef | null = null;
let cachedPageId = "";
let cachedPageCount = -1;
let cachedActivePage: PageDef | null = null;

export function getActivePage(state: AppState): PageDef | null {
  const d = state.deck;
  if (!d || !Array.isArray(d.pages) || d.pages.length === 0) {
    return null;
  }
  if (d === cachedPageDeck && state.activePageId === cachedPageId && d.pages.length === cachedPageCount) {
    return cachedActivePage;
  }
  const found = d.pages.find((p) => p.id === state.activePageId) || d.pages[0] || null;
  cachedPageDeck = d;
  cachedPageId = state.activePageId;
  cachedPageCount = d.pages.length;
  cachedActivePage = found;
  return found;
}

let cachedWidgetsDeck: DeckDef | null = null;
let cachedWidgetsPageId = "";
let cachedPageWidgetsRef: MultiSpanWidget[] | null = null;
let cachedStickyWidgetsRef: MultiSpanWidget[] | null = null;
let cachedResolvedWidgets: MultiSpanWidget[] = [];

export function getResolvedPageWidgets(state: AppState): MultiSpanWidget[] {
  const d = state.deck;
  const page = getActivePage(state);
  if (!d || !page) return [];
  const sticky = d.stickyWidgets || [];
  const pageWidgets = page.widgets || [];
  if (
    d === cachedWidgetsDeck &&
    state.activePageId === cachedWidgetsPageId &&
    pageWidgets === cachedPageWidgetsRef &&
    sticky === cachedStickyWidgetsRef
  ) {
    return cachedResolvedWidgets;
  }
  const resolved: MultiSpanWidget[] = [];
  for (let i = 0; i < sticky.length; i++) {
    resolved.push(sanitizeWidget(sticky[i]));
  }
  for (let i = 0; i < pageWidgets.length; i++) {
    resolved.push(sanitizeWidget(pageWidgets[i]));
  }
  cachedWidgetsDeck = d;
  cachedWidgetsPageId = state.activePageId;
  cachedPageWidgetsRef = pageWidgets;
  cachedStickyWidgetsRef = sticky;
  cachedResolvedWidgets = resolved;
  return resolved;
}

const macroMapCache = new WeakMap<MacroDef[], Map<string, MacroDef>>();

function getMacroMap(macros: MacroDef[]): Map<string, MacroDef> {
  let map = macroMapCache.get(macros);
  if (!map) {
    map = new Map<string, MacroDef>();
    for (let i = 0; i < macros.length; i++) {
      const m = macros[i];
      if (m && m.id) map.set(m.id, m);
    }
    macroMapCache.set(macros, map);
  }
  return map;
}

export function isHighRiskMacro(
  macros: MacroDef[] | undefined,
  macroId: string,
  visited: Record<string, boolean> = {},
  depth = 0
): boolean {
  if (!macroId || !macros || !macros.length || depth > 4 || visited[macroId]) return false;
  visited[macroId] = true;
  const m = getMacroMap(macros).get(macroId);
  if (!m) return false;
  if (m.highRisk) return true;
  if (Array.isArray(m.steps)) {
    for (let i = 0; i < m.steps.length; i++) {
      const s = m.steps[i];
      if (s && s.kind === "macro" && s.target && isHighRiskMacro(macros, s.target, visited, depth + 1)) {
        return true;
      }
    }
  }
  return false;
}

export function pushSnapshotHistories(state: AppState, t: TelemetrySnapshot): void {
  const h = state.metricHistories;
  h.cpu = pushCappedPoint(h.cpu, t.cpuPercent || 0, MAX_CHART_POINTS);
  h.mem = pushCappedPoint(h.mem, t.memPercent || 0, MAX_CHART_POINTS);
  h.disk = pushCappedPoint(h.disk, t.diskPercent || 0, MAX_CHART_POINTS);
  h.gpu = pushCappedPoint(h.gpu, t.gpuPercent || 0, MAX_CHART_POINTS);
  h.net_rx = pushCappedPoint(h.net_rx, t.netRxBps || 0, MAX_CHART_POINTS);
  h.net_tx = pushCappedPoint(h.net_tx, t.netTxBps || 0, MAX_CHART_POINTS);
  h.cpu_temp = pushCappedPoint(h.cpu_temp, t.cpuTempC || 0, MAX_CHART_POINTS);
  h.gpu_temp = pushCappedPoint(h.gpu_temp, t.gpuTempC || 0, MAX_CHART_POINTS);
  h.battery = pushCappedPoint(h.battery, t.batteryPct || 0, MAX_CHART_POINTS);
}

export function applyFeedbackMap(state: AppState, rawFeedbacks: Record<string, any>): string[] {
  const prev = state.feedbackResults;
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
  const changed: string[] = [];
  for (const wid in prev) {
    if (!Object.prototype.hasOwnProperty.call(prev, wid)) continue;
    const n = next[wid];
    const p = prev[wid];
    if (!n || n.style !== p.style || n.label !== p.label) {
      changed.push(wid);
    }
  }
  for (const wid in next) {
    if (!Object.prototype.hasOwnProperty.call(next, wid)) continue;
    if (!Object.prototype.hasOwnProperty.call(prev, wid)) {
      changed.push(wid);
    }
  }
  state.feedbackResults = next;
  return changed;
}

export function upsertPendingApproval(state: AppState, ap: ApprovalPrompt): void {
  if (!ap || !ap.id) return;
  state.approvalQueue = state.approvalQueue.filter((item) => item.id !== ap.id);
  if (ap.status === "pending") {
    state.approvalQueue.push(ap);
  }
}

export function appendNotification(state: AppState, item: NotificationItem): void {
  state.notifications.unshift(item);
  if (state.notifications.length > MAX_NOTIFICATIONS) {
    state.notifications.length = MAX_NOTIFICATIONS;
  }
}

export function markAllNotificationsRead(state: AppState): void {
  for (let i = 0; i < state.notifications.length; i++) {
    state.notifications[i].read = true;
  }
}

export function clearNotifications(state: AppState): void {
  state.notifications = [];
}
