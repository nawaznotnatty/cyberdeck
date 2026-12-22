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
