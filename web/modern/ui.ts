import type { CyberdeckClient } from "../runtime/client";
import type { NotificationSeverity } from "../runtime/types";
import type { AppStore } from "./store";

/**
 * Focused UI state helpers: DOM lookup, Nothing OS status toast, empty states,
 * notification sink hook, and Wave 1 -> Wave 2 runtime coordination hooks.
 */
let toastTimer: number | null = null;

export type OpsTabName = "doctor" | "logs" | "eink";
export interface AppRuntimeContext {
  store: AppStore;
  client: CyberdeckClient;
}

type NotificationSink = (entry: {
  severity: NotificationSeverity;
  title: string;
  detail?: string;
  source?: string;
}) => void;

let notificationSink: NotificationSink | null = null;
let opsTabOpener: ((tab: OpsTabName) => void) | null = null;
let pendingOpsTab: OpsTabName | null = null;
let readyRuntime: AppRuntimeContext | null = null;
const readyListeners: Array<(rt: AppRuntimeContext) => void> = [];

export function registerNotificationSink(fn: NotificationSink): void {
  notificationSink = fn;
}

export function registerOpsTabOpener(fn: (tab: OpsTabName) => void): void {
  opsTabOpener = fn;
  if (pendingOpsTab) {
    const t = pendingOpsTab;
    pendingOpsTab = null;
    fn(t);
  }
}

export function openOpsTab(tab: OpsTabName): void {
  if (opsTabOpener) {
    opsTabOpener(tab);
    return;
  }
  pendingOpsTab = tab;
}

export function onAppRuntimeReady(cb: (rt: AppRuntimeContext) => void): void {
  if (readyRuntime) {
    cb(readyRuntime);
    return;
  }
  readyListeners.push(cb);
}

export function notifyAppRuntimeReady(rt: AppRuntimeContext): void {
  readyRuntime = rt;
  while (readyListeners.length > 0) {
    const cb = readyListeners.shift();
    if (cb) cb(rt);
  }
}

export function el<T extends HTMLElement>(id: string): T {
  return document.getElementById(id) as T;
}

export function showToast(
  message: string,
  kind: "info" | "error" | "ok" = "info",
  opts?: { skipNotify?: boolean; source?: string; detail?: string }
): void {
  if (!opts?.skipNotify && notificationSink) {
    notificationSink({
      severity: kind,
      title: message,
      detail: opts?.detail,
      source: opts?.source || "hud",
    });
  }
  const host = document.getElementById("hud-toast");
  if (!host) return;
  host.innerHTML = "";
  const dot = document.createElement("span");
  dot.className = "live-dot" + (kind === "error" ? "" : " idle");
  if (kind === "ok") dot.classList.add("toast-dot-ok");
  dot.setAttribute("aria-hidden", "true");
  const txt = document.createElement("span");
  txt.textContent = message;
  host.appendChild(dot);
  host.appendChild(txt);
  host.className = "hud-toast mono tiny" + (kind === "error" ? " is-error" : "");
  host.setAttribute("role", kind === "error" ? "alert" : "status");
  if (toastTimer !== null) {
    window.clearTimeout(toastTimer);
  }
  toastTimer = window.setTimeout(() => {
    toastTimer = null;
    host.classList.add("hidden");
  }, kind === "error" ? 4200 : 2400);
}

export function createEmptyState(message: string): HTMLElement {
  const box = document.createElement("div");
  box.className = "empty-state mono tiny muted";
  box.setAttribute("role", "status");
  box.textContent = message;
  return box;
}

function fallbackCopyText(text: string): void {
  try {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    document.execCommand("copy");
    document.body.removeChild(ta);
  } catch (_e) {}
}

export function copyTextToClipboard(text: string): void {
  if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
    navigator.clipboard.writeText(text).catch(() => {
      fallbackCopyText(text);
    });
    return;
  }
  fallbackCopyText(text);
}

const MODAL_OVERLAY_IDS = [
  "theme-studio-modal",
  "qr-share-modal",
  "cmd-palette-modal",
  "notifications-drawer",
  "ops-modal",
  "oled-screen",
];

export function syncBackgroundInert(): void {
  let anyOpen = false;
  for (let i = 0; i < MODAL_OVERLAY_IDS.length; i++) {
    const node = document.getElementById(MODAL_OVERLAY_IDS[i]);
    if (node && !node.classList.contains("hidden")) {
      anyOpen = true;
      break;
    }
  }
  const targets = [document.getElementById("shell"), document.getElementById("approval-banner")];
  for (let i = 0; i < targets.length; i++) {
    const t = targets[i];
    if (!t) continue;
    if (anyOpen) {
      t.setAttribute("inert", "");
      t.setAttribute("aria-hidden", "true");
    } else {
      t.removeAttribute("inert");
      t.removeAttribute("aria-hidden");
    }
  }
}

export function formatUtcMillis(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (isNaN(d.getTime())) return String(iso);
  const hh = String(d.getUTCHours()).padStart(2, "0");
  const mm = String(d.getUTCMinutes()).padStart(2, "0");
  const ss = String(d.getUTCSeconds()).padStart(2, "0");
  const ms = String(d.getUTCMilliseconds()).padStart(3, "0");
  return `${hh}:${mm}:${ss}.${ms} UTC`;
}

export function maskLocalPaths(raw: string): string {
  if (!raw) return "";
  let s = raw;
  // Mask Linux/macOS home directories, temp scratch paths, and Windows user profiles.
  s = s.replace(/\/(?:home|Users)\/[^/\s"'`,;}]+/g, "<home>");
  s = s.replace(/\/tmp\/(?:cyberdeck|demo)[^\s"'`,;}]*/g, "<state-dir>");
  s = s.replace(/[A-Za-z]:\\Users\\[^\\\s"'`,;}]+/g, "<home>");
  // Mask common secret/recovery filenames inside full paths to basename tokens.
  s = s.replace(/(?:<home>|<state-dir>|\/[^\s"'`,;}]*)\/(launch\.secret|recovery\.key)/g, "<state-dir>/$1");
  return s;
}
