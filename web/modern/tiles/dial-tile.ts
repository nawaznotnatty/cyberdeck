import { drawRotaryDial } from "../../runtime/dotmatrix";
import { MultiSpanWidget } from "../../runtime/types";
import { playSound } from "../soundpack";
import { TileContext, TileRenderer } from "./context";

export type DialMode = "volume" | "timeline" | "zoom" | "brightness" | "windows";

const DIAL_MODES: DialMode[] = ["volume", "timeline", "zoom", "brightness", "windows"];
const dialValues = new Map<string, number>();
const dialModes = new Map<string, DialMode>();

function resolveInitialMode(w: MultiSpanWidget): DialMode {
  const cached = dialModes.get(w.id);
  if (cached) return cached;
  const raw = String(w.config?.mode || "volume").toLowerCase();
  if (raw === "timeline" || raw === "zoom" || raw === "brightness" || raw === "windows") {
    return raw;
  }
  return "volume";
}

function resolveCurrentValue01(w: MultiSpanWidget, mode: DialMode, ctx: TileContext): number {
  if (mode === "volume") {
    const v = Number(ctx.state.audioState?.masterVolume);
    return isFinite(v) ? Math.max(0, Math.min(1, v)) : 0.5;
  }
  const cached = dialValues.get(w.id);
  if (typeof cached === "number") return cached;
  const cfgVal = Number(w.config?.value);
  return isFinite(cfgVal) ? Math.max(0, Math.min(1, cfgVal)) : 0.5;
}

function formatDialLabel(mode: DialMode, v01: number): string {
  if (mode === "volume" || mode === "brightness") {
    return `${Math.round(v01 * 100)}%`;
  }
  if (mode === "timeline") {
    const sec = Math.round((v01 - 0.5) * 60);
    return (sec >= 0 ? "+" : "") + String(sec) + "S";
  }
  if (mode === "zoom") {
    const z = Math.round(50 + v01 * 150);
    return `${z}%`;
  }
  return `WIN ${Math.round(v01 * 9) + 1}`;
}

function dispatchDialDelta(w: MultiSpanWidget, mode: DialMode, next01: number, deltaSteps: number, ctx: TileContext): void {
  const target = String(w.config?.target || w.action?.target || "master");
  if (mode === "volume") {
    ctx.actions.sendCommand("audio.set", target, { volume: Number(next01.toFixed(2)) }, (err, st) => {
      if (err) {
        ctx.actions.showToast("Dial volume failed: " + err.message, "error");
        return;
      }
      if (st) ctx.actions.setAudioState(st);
    });
    return;
  }
  if (mode === "timeline") {
    const deltaSec = deltaSteps === 0 ? 0 : deltaSteps > 0 ? 5 : -5;
    if (deltaSec !== 0) {
      ctx.actions.sendCommand("media.cmd", "Seek", { value: deltaSec }, (err) => {
        if (err) ctx.actions.showToast("Timeline seek failed: " + err.message, "error");
      });
    }
    return;
  }
  if (mode === "zoom") {
    if (deltaSteps !== 0) {
      ctx.actions.sendCommand("input.keyboard", "", { key: deltaSteps > 0 ? "Ctrl+plus" : "Ctrl+minus" }, (err) => {
        if (err) ctx.actions.showToast("Zoom failed: " + err.message, "error");
      });
    }
    return;
  }
  if (mode === "brightness") {
    const brightness = Math.round(next01 * 100);
    ctx.actions.requestJSON("POST", "/api/v1/streamdeck/brightness", { brightness }, (err) => {
      if (err) ctx.actions.showToast("Brightness failed: " + err.message, "error");
    });
    return;
  }
  if (mode === "windows" && deltaSteps !== 0) {
    ctx.actions.sendCommand("window.cmd", "cycle", { direction: deltaSteps > 0 ? 1 : -1 }, (err) => {
      if (err) {
        ctx.actions.sendCommand("input.keyboard", "", { key: "Alt+Tab" });
      }
    });
  }
}

export function paintDialTileCanvas(node: HTMLElement, w: MultiSpanWidget, ctx: TileContext): void {
  const cv = node.querySelector<HTMLCanvasElement>('canvas[data-role="dial-canvas"]');
  if (!cv) return;
  const mode = resolveInitialMode(w);
  const v01 = resolveCurrentValue01(w, mode, ctx);
  const active = Boolean(cv.dataset.active === "1");
  drawRotaryDial(
    cv,
    v01,
    formatDialLabel(mode, v01),
    ctx.meta.palette.fg,
    ctx.meta.palette.dim,
    ctx.meta.palette.accent,
    ctx.meta.dotShape,
    active
  );
}

export const dialTileRenderer: TileRenderer = {
  types: ["dial"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body dial-body";

    let mode = resolveInitialMode(w);
    let val01 = resolveCurrentValue01(w, mode, ctx);
    dialValues.set(w.id, val01);

    const top = document.createElement("div");
    top.className = "dial-top-row";
    const modeBtn = document.createElement("button");
    modeBtn.type = "button";
    modeBtn.className = "btn btn-pill dial-mode-btn";
    modeBtn.dataset.role = "dial-mode";
    modeBtn.textContent = mode.toUpperCase();
    modeBtn.title = "Cycle dial mode";
    top.appendChild(modeBtn);

    const canvasWrap = document.createElement("div");
    canvasWrap.className = "dial-canvas-wrap";

    const cv = document.createElement("canvas");
    cv.className = "dial-canvas";
    cv.width = 136;
    cv.height = 126;
    cv.dataset.role = "dial-canvas";
    cv.tabIndex = 0;
    cv.setAttribute("role", "slider");
    cv.setAttribute("aria-label", `${w.title} rotary dial`);
    cv.setAttribute("aria-valuemin", "0");
    cv.setAttribute("aria-valuemax", "100");
    cv.setAttribute("aria-valuenow", String(Math.round(val01 * 100)));
    canvasWrap.appendChild(cv);

    const ctrlRow = document.createElement("div");
    ctrlRow.className = "dial-step-row";
    const decBtn = document.createElement("button");
    decBtn.type = "button";
    decBtn.className = "btn btn-circle";
    decBtn.textContent = "-";
    decBtn.setAttribute("aria-label", "Decrease dial");

    const incBtn = document.createElement("button");
    incBtn.type = "button";
    incBtn.className = "btn btn-circle";
    incBtn.textContent = "+";
    incBtn.setAttribute("aria-label", "Increase dial");

    const repaint = (active: boolean): void => {
      cv.dataset.active = active ? "1" : "0";
      cv.setAttribute("aria-valuenow", String(Math.round(val01 * 100)));
      drawRotaryDial(
        cv,
        val01,
        formatDialLabel(mode, val01),
        ctx.meta.palette.fg,
        ctx.meta.palette.dim,
        ctx.meta.palette.accent,
        ctx.meta.dotShape,
        active
      );
    };

    const stepVal = (delta: number, commit: boolean): void => {
      const next = Math.max(0, Math.min(1, val01 + delta * 0.05));
      if (Math.round(next * 20) !== Math.round(val01 * 20)) {
        playSound("tick");
        ctx.actions.vibrate(8);
      }
      val01 = next;
      dialValues.set(w.id, val01);
      repaint(true);
      if (commit) {
        dispatchDialDelta(w, mode, val01, delta, ctx);
        window.setTimeout(() => repaint(false), 180);
      }
    };

    modeBtn.onclick = () => {
      playSound("click");
      ctx.actions.vibrate(12);
      const nextIdx = (DIAL_MODES.indexOf(mode) + 1) % DIAL_MODES.length;
      mode = DIAL_MODES[nextIdx];
      dialModes.set(w.id, mode);
      modeBtn.textContent = mode.toUpperCase();
      val01 = resolveCurrentValue01(w, mode, ctx);
      repaint(false);
    };

    decBtn.onclick = () => stepVal(-1, true);
    incBtn.onclick = () => stepVal(1, true);

    let dragging = false;
    let startY = 0;
    let startVal = val01;
    let lastTickStep = Math.round(val01 * 20);
    let commitTimer: number | null = null;

    cv.onpointerdown = (ev) => {
      dragging = true;
      startY = ev.clientY;
      startVal = val01;
      lastTickStep = Math.round(val01 * 20);
      repaint(true);
      try {
        cv.setPointerCapture(ev.pointerId);
      } catch (_e) {}
    };
    cv.onpointermove = (ev) => {
      if (!dragging) return;
      const dy = startY - ev.clientY;
      const next = Math.max(0, Math.min(1, startVal + dy / 140));
      const tickStep = Math.round(next * 20);
      if (tickStep !== lastTickStep) {
        const dir = tickStep > lastTickStep ? 1 : -1;
        lastTickStep = tickStep;
        playSound("tick");
        ctx.actions.vibrate(6);
        if (mode === "timeline" || mode === "zoom" || mode === "windows") {
          dispatchDialDelta(w, mode, next, dir, ctx);
        } else if (commitTimer === null) {
          commitTimer = window.setTimeout(() => {
            commitTimer = null;
            dispatchDialDelta(w, mode, val01, 0, ctx);
          }, 120);
        }
      }
      val01 = next;
      dialValues.set(w.id, val01);
      repaint(true);
    };
    const endDrag = () => {
      if (!dragging) return;
      dragging = false;
      if (commitTimer !== null) {
        window.clearTimeout(commitTimer);
        commitTimer = null;
      }
      dispatchDialDelta(w, mode, val01, 0, ctx);
      repaint(false);
    };
    cv.onpointerup = endDrag;
    cv.onpointercancel = endDrag;

    cv.onwheel = (ev) => {
      ev.preventDefault();
      stepVal(ev.deltaY < 0 ? 1 : -1, true);
    };
    cv.onkeydown = (ev) => {
      if (ev.key === "ArrowUp" || ev.key === "ArrowRight") {
        ev.preventDefault();
        stepVal(1, true);
      } else if (ev.key === "ArrowDown" || ev.key === "ArrowLeft") {
        ev.preventDefault();
        stepVal(-1, true);
      }
    };

    ctrlRow.appendChild(decBtn);
    ctrlRow.appendChild(incBtn);

    body.appendChild(top);
    body.appendChild(canvasWrap);
    body.appendChild(ctrlRow);
    repaint(false);
    return body;
  },
  patch(elNode: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean {
    const cv = elNode.querySelector<HTMLCanvasElement>('canvas[data-role="dial-canvas"]');
    if (!cv) return false;
    if (cv.dataset.active === "1") return true;
    const mode = resolveInitialMode(w);
    const val01 = resolveCurrentValue01(w, mode, ctx);
    dialValues.set(w.id, val01);
    drawRotaryDial(
      cv,
      val01,
      formatDialLabel(mode, val01),
      ctx.meta.palette.fg,
      ctx.meta.palette.dim,
      ctx.meta.palette.accent,
      ctx.meta.dotShape,
      false
    );
    return true;
  },
};
