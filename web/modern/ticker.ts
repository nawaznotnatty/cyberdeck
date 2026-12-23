/**
 * Global 1-row mechanical split-flap event ticker.
 * Displays live git, build beacon, AI agent, interlock, and theme events
 * using stepped character clacks paired with the opt-in Web Audio soundpack.
 */
import { safeStorageGet, safeStorageSet } from "../runtime/format";
import { playSound } from "./soundpack";
import { getTheme } from "./store";
import { prefersReducedMotion } from "./view-transition";

export const TICKER_STORAGE_KEY = "cyberdeck_ticker_enabled";
const FLAP_CHARS = " ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789:-/.+[]#@";
const MAX_CELLS = 36;

export interface EventTickerController {
  isEnabled(): boolean;
  setEnabled(on: boolean): void;
  toggle(): boolean;
  push(source: string, message: string): void;
  init(): void;
}

export function createEventTickerController(): EventTickerController {
  let enabled = safeStorageGet(TICKER_STORAGE_KEY) !== "0";
  let lastText = "";
  let timers: number[] = [];

  const getHost = (): HTMLElement | null => document.getElementById("global-ticker");
  const getCells = (): HTMLElement | null => document.getElementById("ticker-cells");
  const getSource = (): HTMLElement | null => document.getElementById("ticker-source");
  const getSR = (): HTMLElement | null => document.getElementById("ticker-sr");
  const getTime = (): HTMLElement | null => document.getElementById("ticker-time");

  const clearTimers = (): void => {
    for (let i = 0; i < timers.length; i++) {
      window.clearTimeout(timers[i]);
    }
    timers = [];
  };

  const syncButton = (): void => {
    const btn = document.getElementById("btn-ticker-toggle");
    if (!btn) return;
    btn.setAttribute("aria-pressed", enabled ? "true" : "false");
    btn.classList.toggle("btn-inverted", enabled);
    btn.textContent = enabled ? "TICKER: ON" : "TICKER";
  };

  const syncVisibility = (): void => {
    const host = getHost();
    if (host) host.classList.toggle("hidden", !enabled);
    syncButton();
  };

  const computeCellCount = (): number => {
    const vw = typeof window !== "undefined" ? window.innerWidth : 1280;
    if (vw < 480) return 18;
    if (vw < 768) return 24;
    if (vw < 1100) return 30;
    return MAX_CELLS;
  };

  const formatLine = (raw: string, cols: number): string => {
    const clean = String(raw || "")
      .toUpperCase()
      .replace(/\s+/g, " ")
      .trim();
    return clean.slice(0, cols).padEnd(cols, " ");
  };

  const push = (source: string, message: string): void => {
    const cellsHost = getCells();
    if (!cellsHost) return;
    const cols = computeCellCount();
    const nextText = formatLine(message, cols);
    const srcEl = getSource();
    if (srcEl) srcEl.textContent = String(source || "SYS").toUpperCase().slice(0, 8);
    const srEl = getSR();
    if (srEl) srEl.textContent = `${source}: ${message}`;
    const timeEl = getTime();
    if (timeEl) {
      const now = new Date();
      const hh = String(now.getHours()).padStart(2, "0");
      const mm = String(now.getMinutes()).padStart(2, "0");
      timeEl.textContent = `${hh}:${mm}`;
    }

    clearTimers();
    const prevText = lastText.padEnd(cols, " ").slice(0, cols);
    lastText = nextText;

    const existing = cellsHost.children;
    if (existing.length !== cols) {
      cellsHost.innerHTML = "";
      const frag = document.createDocumentFragment();
      for (let i = 0; i < cols; i++) {
        const cell = document.createElement("span");
        cell.className = "split-flap-cell ticker-cell mono";
        cell.textContent = nextText.charAt(i);
        frag.appendChild(cell);
      }
      cellsHost.appendChild(frag);
      return;
    }

    const animate = enabled && getTheme() !== "eink" && !prefersReducedMotion();
    let clackCount = 0;
    for (let i = 0; i < cols; i++) {
      const cell = existing[i] as HTMLElement;
      const targetCh = nextText.charAt(i);
      const oldCh = prevText.charAt(i);
      if (!animate || oldCh === targetCh) {
        cell.textContent = targetCh;
        cell.classList.remove("is-flipping");
        continue;
      }
      const delay = Math.min(480, i * 16);
      const shouldClack = clackCount < 4;
      if (shouldClack) clackCount++;
      const t1 = window.setTimeout(() => {
        if (!document.body.contains(cell)) return;
        const idx = Math.max(0, FLAP_CHARS.indexOf(targetCh));
        cell.textContent = FLAP_CHARS[(idx + 5) % FLAP_CHARS.length];
        cell.classList.add("is-flipping");
        if (shouldClack) playSound("clack");
        const t2 = window.setTimeout(() => {
          if (!document.body.contains(cell)) return;
          cell.textContent = targetCh;
          cell.classList.remove("is-flipping");
        }, 65);
        timers.push(t2);
      }, delay);
      timers.push(t1);
    }
  };

  const setEnabled = (on: boolean): void => {
    enabled = Boolean(on);
    safeStorageSet(TICKER_STORAGE_KEY, enabled ? "1" : "0");
    syncVisibility();
    if (enabled && !lastText) {
      push("SYS", "CYBERDECK READY // UNIT CD-01");
    }
  };

  const toggle = (): boolean => {
    setEnabled(!enabled);
    return enabled;
  };

  const init = (): void => {
    syncVisibility();
    if (!lastText) {
      push("SYS", "CYBERDECK READY // UNIT CD-01");
    }
  };

  return {
    isEnabled: () => enabled,
    setEnabled,
    toggle,
    push,
    init,
  };
}
