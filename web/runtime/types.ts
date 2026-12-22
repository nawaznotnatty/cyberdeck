export type Scope =
  | "hud:view"
  | "telemetry:read"
  | "macros:exec"
  | "audio:write"
  | "input:pointer"
  | "input:keyboard"
  | "mirror:view"
  | "terminal:pty"
  | "ops:admin";

export interface ProcessStat {
  pid: number;
  name: string;
  cpuPct: number;
  memMb: number;
}

export type AgentStepStatus = "running" | "done" | "error" | "info";
export type AgentState = "idle" | "running" | "blocked" | "done" | "error";
export type ApprovalStatus = "pending" | "approved" | "denied" | "timeout";
export type MacroStepKind = "macro" | "media" | "audio" | "note" | "delay" | "glyph";
export type FeedbackKind = "boolean" | "advanced";
export type WidgetActionKind = "macro" | "page" | "audio" | "media" | "command" | "plugin" | "none";
export type MirrorMode = "auto" | "webrtc" | "mjpeg";
export type WidgetType =
  | "button"
  | "toggle"
  | "fader"
  | "sparkline"
  | "gauge"
  | "media"
  | "mixer"
  | "touchpad"
  | "mirror"
  | "terminal"
  | "feed"
  | "agent_status"
  | "clock"
  | "files"
  | "notes"
  | "processes"
  | "sensors"
  | "dial"
  | "tally_vu"
  | "safety_switch"
  | "control_strip"
  | "fleet_swimlane"
  | "git_status"
  | "meeting_bar"
  | "snippet_vault"
  | "beacon"
  | "mirror_watch"
  | "split_flap"
  | "glyph_matrix"
  | "core_matrix"
  | "obs_scene"
  | "scene_bridge"
  | "wol"
  | "unknown";

export interface AgentStep {
  at: string;
  label: string;
  status: AgentStepStatus | string;
}

export interface ServiceProbe {
  id?: string;
  name: string;
  target: string;
}

export interface GridPlacement {
  col: number;
  row: number;
  colSpan: number;
  rowSpan: number;
  hidden?: boolean;
}

export interface MacroStep {
  kind: MacroStepKind | string;
  target?: string;
  args?: string[];
  delayMs?: number;
}

export interface MacroDef {
  id: string;
  label: string;
  command: string;
  args?: string[];
  highRisk?: boolean;
  steps?: MacroStep[];
}

export interface TelemetrySnapshot {
  timestamp: string;
  cpuPercent: number;
  cpuCores?: number[];
  cpuTempC?: number;
  memPercent: number;
  memUsedBytes?: number;
  memTotalBytes?: number;
  diskPercent: number;
  diskUsedBytes?: number;
  diskTotalBytes?: number;
  netRxBps?: number;
  netTxBps?: number;
  gpuPercent?: number;
  gpuTempC?: number;
  gpuName?: string;
  fanRpm?: number;
  batteryPct?: number;
  batteryCharging?: boolean;
  hasBattery?: boolean;
  uptimeSec?: number;
  load1?: number;
  topProcs?: ProcessStat[];
  containers?: number;
  source?: string;
}

export interface FeedbackDef {
  id: string;
  kind: FeedbackKind | string;
  metric?: string;
  expression: string;
  trueStyle?: string;
  falseStyle?: string;
  labelFormat?: string;
  pluginId?: string;
}

export interface FeedbackResult {
  widgetId: string;
  id: string;
  kind: string;
  active: boolean;
  style?: string;
  label?: string;
  error?: string;
}

export interface WidgetAction {
  kind: WidgetActionKind | string;
  target: string;
  params?: Record<string, unknown>;
}

export interface MultiSpanWidget {
  id: string;
  type: WidgetType | string;
  title: string;
  col: number;
  row: number;
  colSpan: number;
  rowSpan: number;
  sticky?: boolean;
  scope?: Scope;
  config?: Record<string, unknown>;
  localVars?: Record<string, unknown>;
  feedbacks?: FeedbackDef[];
  action?: WidgetAction;
  profileOverrides?: Record<string, GridPlacement>;
}

export type SparkTimeframe = "1M" | "5M" | "15M" | "1H";
export type FleetDensity = "detailed" | "compact";
export type NotificationSeverity = "info" | "ok" | "error" | "alert";

export interface PageFolder {
  id: string;
  title: string;
  parentId?: string;
  order?: number;
}

export interface NotificationItem {
  id: string;
  at: string;
  severity: NotificationSeverity;
  title: string;
  detail?: string;
  read: boolean;
  source?: string;
}

export interface PageDef {
  id: string;
  title: string;
  columns?: number;
  rows?: number;
  profile?: string;
  activeAppRule?: string;
  folderId?: string;
  order?: number;
  widgets: MultiSpanWidget[];
}

export interface TriggerCollection {
  id: string;
  name: string;
  enabled: boolean;
  triggers: Array<{ id: string; name: string; enabled: boolean; event: string; condition?: string }>;
}

export interface AudioAppRule {
  appId?: string;
  name: string;
  volume: number;
  muted: boolean;
}

export interface AudioRoutingProfile {
  id: string;
  name: string;
  clientId?: string;
  masterVolume: number;
  masterMuted: boolean;
  outputDevice?: string;
  apps?: AudioAppRule[];
  updatedAt?: string;
}

export interface StarterTemplate {
  id: string;
  name: string;
  category: string;
  description: string;
  pageCount: number;
  widgetCount: number;
  deck: DeckDef;
}

export interface StreamDeckModelSpec {
  pid: number;
  name: string;
  cols: number;
  rows: number;
  keyCount: number;
  keyWidth: number;
  keyHeight: number;
  imageFormat: string;
  gen: number;
  packetSize: number;
  headerSize: number;
  keyReportOffset: number;
  flipH: boolean;
  flipV: boolean;
  rotate90: boolean;
}

export interface StreamDeckDeviceInfo {
  path: string;
  vendorId: number;
  productId: number;
  serial?: string;
  productName?: string;
  manufacturer?: string;
  model: StreamDeckModelSpec;
}

export interface StreamDeckImportReport {
  kind: string;
  name: string;
  packSlug: string;
  pagesAdded: number;
  widgetsAdded: number;
  iconsImported: number;
  warnings: string[];
}

export interface WebRTCAnswerResponse {
  type: string;
  sdp: string;
  sessionId: string;
  transport: string;
  channel: string;
  iceServers: string[];
}

export interface ThemePack {
  schemaVersion: number;
  id: string;
  name: string;
  baseTheme: string;
  accentPreset: string;
  accentHex: string;
  dotDensity: string;
  cornerRadiusScale: number;
  fontScale: number;
}

export interface SnippetDef {
  id: string;
  title: string;
  body: string;
  category?: string;
  tags?: string[];
  shell?: boolean;
}

export interface CalendarConfig {
  icsPaths?: string[];
  caldavUrl?: string;
  caldavUser?: string;
  pollSec?: number;
}

export interface CalendarEvent {
  uid: string;
  summary: string;
  start: string;
  end: string;
  source?: string;
}

export interface OBSConfig {
  enabled: boolean;
  url: string;
  autoReconnect?: boolean;
}

export interface MQTTScene {
  id: string;
  label: string;
  topic: string;
  payload: string;
  qos?: number;
}

export interface MQTTConfig {
  enabled: boolean;
  broker: string;
  clientId?: string;
  username?: string;
  topicPrefix?: string;
  scenes?: MQTTScene[];
}

export interface IntegrationConfig {
  obs?: OBSConfig;
  mqtt?: MQTTConfig;
}

export interface FleetHostRef {
  id: string;
  name: string;
  origin: string;
  hostId?: string;
  certFp?: string;
  tls?: boolean;
  mac?: string;
  broadcast?: string;
  hasCredential?: boolean;
}

export interface GlyphFrame {
  pixels: string[];
  palette?: Record<string, string>;
  durationMs?: number;
}

export interface GlyphAnimation {
  tileId: string;
  name?: string;
  loop?: boolean;
  frames: GlyphFrame[];
  updatedAt?: string;
}

export interface BeaconStatus {
  tileId: string;
  state: "idle" | "running" | "pass" | "fail" | string;
  command: string;
  exitCode?: number;
  durationMs?: number;
  lastLine?: string;
  startedAt?: string;
  updatedAt?: string;
}

export interface TallyState {
  onAir: boolean;
  onCall: boolean;
  muted: boolean;
  micMuted?: boolean;
  pendingApprovals?: number;
  agentsRunning?: number;
  updatedAt?: string;
}

export interface FocusState {
  mode: "idle" | "work" | "break" | string;
  workSec: number;
  breakSec: number;
  remainingSec: number;
  endsAt?: string;
  batchLowPriority: boolean;
  bufferedCount: number;
  inMeeting: boolean;
  nextMeeting?: CalendarEvent | null;
}

export interface AgentBudgetBucket {
  tokens: number;
  costUsd: number;
}

export interface DailyAgentBudget {
  day: string;
  totalTokens: number;
  totalCostUsd: number;
  byModel?: Record<string, AgentBudgetBucket>;
  byAgent?: Record<string, AgentBudgetBucket>;
}

export interface AudioPeak {
  peak: number;
  rms: number;
  available: boolean;
  source?: string;
  updatedAt?: string;
}

export interface GitStatus {
  available: boolean;
  repo: string;
  branch: string;
  upstream?: string;
  ahead?: number;
  behind?: number;
  dirtyFiles: number;
  stagedFiles?: number;
  untracked?: number;
  insertions: number;
  deletions: number;
  lastCommit?: string;
  lastSubject?: string;
  updatedAt?: string;
  error?: string;
}

export interface CropRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface OBSStateSnapshot {
  connected: boolean;
  currentScene: string;
  scenes?: string[];
  streaming: boolean;
  recording: boolean;
  replayBufferActive?: boolean;
  inputs?: Array<{ name: string; muted: boolean }>;
  error?: string;
}

export interface MQTTStateSnapshot {
  connected: boolean;
  broker?: string;
  lastScene?: string;
  error?: string;
}

export interface ShareQRResponse {
  token: string;
  url: string;
  qrPngDataUri: string;
  expiresAt: string;
}

export interface WindowInfo {
  appId?: string;
  title?: string;
  class?: string;
}

export interface DeckDef {
  version: number;
  name: string;
  theme: string;
  clockMode: string;
  columns: number;
  rows: number;
  activePageId: string;
  folders?: PageFolder[];
  stickyWidgets: MultiSpanWidget[];
  pages: PageDef[];
  expressions?: Array<{ name: string; expression: string }>;
  collections: TriggerCollection[];
  macros: MacroDef[];
  serviceProbes?: ServiceProbe[];
  audioProfiles?: AudioRoutingProfile[];
  allowlistedMcpActions?: string[];
  themePack?: ThemePack;
  snippets?: SnippetDef[];
  calendar?: CalendarConfig;
  integrations?: IntegrationConfig;
  fleetHosts?: FleetHostRef[];
}

export interface AgentTileStatus {
  tileId: string;
  state: AgentState | string;
  progress: number;
  message: string;
  badge?: string;
  updatedAt?: string;
  agentName?: string;
  model?: string;
  repo?: string;
  branch?: string;
  currentTool?: string;
  tokensUsed?: number;
  tokenLimit?: number;
  costUsd?: number;
  steps?: AgentStep[];
}

export interface ApprovalPrompt {
  id: string;
  title: string;
  detail: string;
  source: string;
  createdAt?: string;
  expiresAt?: string;
  status: ApprovalStatus | string;
  deviceId?: string;
  reason?: string;
  toolName?: string;
  toolArgs?: unknown;
}

export interface WireEnvelope {
  type: string;
  id?: string;
  ts?: number;
  seq?: number;
  payload?: any;
}

export const KNOWN_WIDGET_TYPES: Record<string, boolean> = {
  button: true,
  toggle: true,
  fader: true,
  sparkline: true,
  gauge: true,
  media: true,
  mixer: true,
  touchpad: true,
  mirror: true,
  terminal: true,
  feed: true,
  agent_status: true,
  clock: true,
  files: true,
  notes: true,
  processes: true,
  sensors: true,
  dial: true,
  tally_vu: true,
  safety_switch: true,
  control_strip: true,
  fleet_swimlane: true,
  git_status: true,
  meeting_bar: true,
  snippet_vault: true,
  beacon: true,
  mirror_watch: true,
  split_flap: true,
  glyph_matrix: true,
  core_matrix: true,
  obs_scene: true,
  scene_bridge: true,
  wol: true,
};

export const MAX_CHART_POINTS = 60;

/**
 * Defensive per-widget schema sanitizer: corrupt or unknown widgets never crash the grid.
 * Strictly ES5-compatible (no Object.assign, Array.find, etc.).
 */
export function sanitizeWidget(raw: any): MultiSpanWidget {
  if (!raw || typeof raw !== "object") {
    return {
      id: "invalid-" + String(Math.floor(Math.random() * 100000)),
      type: "unknown",
      title: "UNKNOWN TILE",
      col: 0,
      row: 0,
      colSpan: 1,
      rowSpan: 1,
    };
  }
  var type = typeof raw.type === "string" && KNOWN_WIDGET_TYPES[raw.type] ? raw.type : "unknown";
  var colSpan = Math.max(1, Math.min(12, Number(raw.colSpan) || 1));
  var rowSpan = Math.max(1, Math.min(8, Number(raw.rowSpan) || 1));
  var col = Math.max(0, Number(raw.col) || 0);
  var row = Math.max(0, Number(raw.row) || 0);
  return {
    id: typeof raw.id === "string" && raw.id ? raw.id : "w-" + col + "-" + row,
    type: type,
    title: typeof raw.title === "string" && raw.title ? raw.title : type.toUpperCase(),
    col: col,
    row: row,
    colSpan: colSpan,
    rowSpan: rowSpan,
    sticky: Boolean(raw.sticky),
    scope: typeof raw.scope === "string" ? (raw.scope as Scope) : undefined,
    config: raw.config && typeof raw.config === "object" ? raw.config : {},
    localVars: raw.localVars && typeof raw.localVars === "object" ? raw.localVars : undefined,
    feedbacks: Array.isArray(raw.feedbacks) ? raw.feedbacks : [],
    action: raw.action && typeof raw.action === "object" ? raw.action : undefined,
    profileOverrides: raw.profileOverrides && typeof raw.profileOverrides === "object" ? raw.profileOverrides : undefined,
  };
}

/**
 * Hard upper-bound history capper preventing memory bloat on 2013 tablets.
 */
export function pushCappedPoint(arr: number[], value: number, maxPoints: number = MAX_CHART_POINTS): number[] {
  var cap = maxPoints > 0 && maxPoints <= MAX_CHART_POINTS ? maxPoints : MAX_CHART_POINTS;
  var num = typeof value === "number" && isFinite(value) ? value : 0;
  var next = arr.slice();
  next.push(num);
  if (next.length > cap) {
    return next.slice(next.length - cap);
  }
  return next;
}
