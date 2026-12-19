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

export interface TelemetrySnapshot {
  timestamp: string;
  cpuPercent: number;
  cpuTempC?: number;
  memPercent: number;
  memUsedBytes?: number;
  memTotalBytes?: number;
  diskPercent: number;
  gpuPercent?: number;
  gpuTempC?: number;
  batteryPct?: number;
  batteryCharging?: boolean;
  hasBattery?: boolean;
  uptimeSec?: number;
  load1?: number;
  source?: string;
}

export interface FeedbackDef {
  id: string;
  kind: string;
  metric?: string;
  expression: string;
  trueStyle?: string;
  falseStyle?: string;
}

export interface WidgetAction {
  kind: string;
  target: string;
  params?: Record<string, unknown>;
}

export interface MultiSpanWidget {
  id: string;
  type: string;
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
}

export interface PageDef {
  id: string;
  title: string;
  columns?: number;
  rows?: number;
  activeAppRule?: string;
  widgets: MultiSpanWidget[];
}

export interface TriggerCollection {
  id: string;
  name: string;
  enabled: boolean;
  triggers: Array<{ id: string; name: string; enabled: boolean; event: string; condition?: string }>;
}

export interface DeckDef {
  version: number;
  name: string;
  theme: string;
  clockMode: string;
  columns: number;
  rows: number;
  activePageId: string;
  stickyWidgets: MultiSpanWidget[];
  pages: PageDef[];
  collections: TriggerCollection[];
  macros: Array<{ id: string; label: string; command: string }>;
  allowlistedMcpActions?: string[];
}

export interface AgentTileStatus {
  tileId: string;
  state: string;
  progress: number;
  message: string;
  badge?: string;
}

export interface ApprovalPrompt {
  id: string;
  title: string;
  detail: string;
  source: string;
  status: string;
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
};

export const MAX_CHART_POINTS = 60;

/**
 * Defensive per-widget schema sanitizer: corrupt or unknown widgets never crash the grid.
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
  const type = typeof raw.type === "string" && KNOWN_WIDGET_TYPES[raw.type] ? raw.type : "unknown";
  const colSpan = Math.max(1, Math.min(12, Number(raw.colSpan) || 1));
  const rowSpan = Math.max(1, Math.min(8, Number(raw.rowSpan) || 1));
  const col = Math.max(0, Number(raw.col) || 0);
  const row = Math.max(0, Number(raw.row) || 0);
  return {
    id: typeof raw.id === "string" && raw.id ? raw.id : "w-" + col + "-" + row,
    type,
    title: typeof raw.title === "string" && raw.title ? raw.title : type.toUpperCase(),
    col,
    row,
    colSpan,
    rowSpan,
    sticky: Boolean(raw.sticky),
    scope: typeof raw.scope === "string" ? (raw.scope as Scope) : undefined,
    config: raw.config && typeof raw.config === "object" ? raw.config : {},
    feedbacks: Array.isArray(raw.feedbacks) ? raw.feedbacks : [],
    action: raw.action && typeof raw.action === "object" ? raw.action : undefined,
  };
}

/**
 * Hard upper-bound history capper preventing memory bloat on 2013 tablets.
 */
export function pushCappedPoint(arr: number[], value: number, maxPoints: number = MAX_CHART_POINTS): number[] {
  const cap = maxPoints > 0 && maxPoints <= MAX_CHART_POINTS ? maxPoints : MAX_CHART_POINTS;
  const num = typeof value === "number" && isFinite(value) ? value : 0;
  const next = arr.slice();
  next.push(num);
  if (next.length > cap) {
    return next.slice(next.length - cap);
  }
  return next;
}
