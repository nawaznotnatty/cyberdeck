/**
 * Focused UI state helpers: DOM lookup, Nothing OS status toast, and empty/error states.
 */
let toastTimer: number | null = null;

export function el<T extends HTMLElement>(id: string): T {
  return document.getElementById(id) as T;
}

export function showToast(message: string, kind: "info" | "error" | "ok" = "info"): void {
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
