import { drawDotText5x7, pad2 } from "../../runtime/dotmatrix";
import { FocusState, MultiSpanWidget } from "../../runtime/types";
import { playSound } from "../soundpack";
import { TileContext, TileRenderer } from "./context";

function computeFocusBannerText(f: FocusState): string {
  if (f.inMeeting) {
    return "IN MEETING";
  }
  if (f.mode === "work" || f.mode === "break") {
    const rem = Math.max(0, Math.round(f.remainingSec || 0));
    const mm = pad2(Math.floor(rem / 60));
    const ss = pad2(rem % 60);
    return `${f.mode === "work" ? "WORK" : "BRK"} ${mm}:${ss}`;
  }
  if (f.nextMeeting && f.nextMeeting.start) {
    const ms = Date.parse(f.nextMeeting.start) - Date.now();
    if (!isNaN(ms) && ms > 0) {
      const mins = Math.min(99, Math.floor(ms / 60000));
      const secs = Math.floor((ms % 60000) / 1000);
      return `NEXT ${pad2(mins)}:${pad2(secs)}`;
    }
    return "NEXT NOW";
  }
  return "FOCUS IDLE";
}

const focusByTile = new WeakMap<HTMLElement, FocusState>();

export function paintMeetingBarCanvas(node: HTMLElement, ctx: TileContext): void {
  const cv = node.querySelector<HTMLCanvasElement>('canvas[data-role="meeting-dot-banner"]');
  if (!cv) return;
  const f = ctx.state.focus;
  const text = computeFocusBannerText(f);
  let isImminent = false;
  if (f.nextMeeting && f.nextMeeting.start) {
    const deltaMs = Date.parse(f.nextMeeting.start) - Date.now();
    if (!isNaN(deltaMs) && deltaMs <= 120000 && deltaMs > -300000) {
      isImminent = true;
    }
  }
  const fg = f.inMeeting || isImminent ? ctx.meta.palette.accent : ctx.meta.palette.fg;
  drawDotText5x7(cv, text, fg, "transparent", {
    shape: ctx.meta.dotShape,
    colonColor: ctx.meta.palette.accent,
  });
}

function syncMeetingBarControls(root: HTMLElement, f: FocusState): void {
  const summary = root.querySelector<HTMLElement>('[data-role="meeting-summary"]');
  if (summary) {
    if (f.inMeeting) {
      summary.textContent = f.nextMeeting?.summary
        ? `IN CALL // ${f.nextMeeting.summary}`
        : "IN MEETING // CALL MODE ACTIVE";
    } else if (f.nextMeeting?.summary) {
      summary.textContent = `NEXT: ${f.nextMeeting.summary}`;
    } else if (f.bufferedCount > 0) {
      summary.textContent = `${f.bufferedCount} LOW-PRI NOTIFS BUFFERED`;
    } else {
      summary.textContent = "CALENDAR CLEAR // POMODORO READY";
    }
  }

  const startBtn = root.querySelector<HTMLButtonElement>('[data-role="meeting-start"]');
  if (startBtn) {
    startBtn.className = "btn btn-pill" + (f.mode === "work" ? " btn-crimson" : "");
    startBtn.textContent = f.mode === "work" ? "PAUSE" : "WORK 25M";
  }

  const resetBtn = root.querySelector<HTMLButtonElement>('[data-role="meeting-reset"]');
  if (resetBtn) {
    resetBtn.className = "btn btn-pill";
    resetBtn.textContent = "RESET";
  }

  const callBtn = root.querySelector<HTMLButtonElement>('[data-role="meeting-call"]');
  if (callBtn) {
    callBtn.className = "btn btn-pill" + (f.inMeeting ? " btn-crimson" : "");
    callBtn.setAttribute("aria-pressed", f.inMeeting ? "true" : "false");
    callBtn.textContent = f.inMeeting ? "END CALL" : "CALL MODE";
  }

  const batchBtn = root.querySelector<HTMLButtonElement>('[data-role="meeting-batch"]');
  if (batchBtn) {
    batchBtn.className = "btn btn-pill" + (f.batchLowPriority ? " btn-inverted" : "");
    batchBtn.setAttribute("aria-pressed", f.batchLowPriority ? "true" : "false");
    batchBtn.textContent =
      f.batchLowPriority && f.bufferedCount > 0
        ? `BATCH (${f.bufferedCount})`
        : f.batchLowPriority
          ? "BATCH: ON"
          : "BATCH: OFF";
  }
}

export const meetingTileRenderer: TileRenderer = {
  types: ["meeting_bar"],
  build(_w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body meeting-body";

    const f = ctx.state.focus;
    focusByTile.set(body, f);

    const topRow = document.createElement("div");
    topRow.className = "meeting-top-row";

    const cv = document.createElement("canvas");
    cv.className = "meeting-dot-canvas";
    cv.width = 280;
    cv.height = 40;
    cv.dataset.role = "meeting-dot-banner";

    const summary = document.createElement("div");
    summary.className = "mono tiny muted meeting-summary";
    summary.dataset.role = "meeting-summary";

    topRow.appendChild(cv);
    topRow.appendChild(summary);

    const btns = document.createElement("div");
    btns.className = "meeting-actions";

    const sendFocus = (action: string, params: Record<string, unknown> | null = null) => {
      playSound("click");
      ctx.actions.vibrate(15);
      ctx.actions.focusPomodoro(action, params, (err, _st, next) => {
        if (err) {
          ctx.actions.showToast("Focus command failed: " + err.message, "error");
          return;
        }
        if (next) ctx.actions.setFocusState(next);
      });
    };

    const startBtn = document.createElement("button");
    startBtn.type = "button";
    startBtn.dataset.role = "meeting-start";
    startBtn.onclick = () => {
      const cur = focusByTile.get(body) || ctx.state.focus;
      sendFocus(cur.mode === "work" ? "pause" : "start");
    };

    const resetBtn = document.createElement("button");
    resetBtn.type = "button";
    resetBtn.dataset.role = "meeting-reset";
    resetBtn.onclick = () => sendFocus("reset");

    const callBtn = document.createElement("button");
    callBtn.type = "button";
    callBtn.dataset.role = "meeting-call";
    callBtn.onclick = () => {
      const cur = focusByTile.get(body) || ctx.state.focus;
      sendFocus("call_mode", { inMeeting: !cur.inMeeting });
    };

    const batchBtn = document.createElement("button");
    batchBtn.type = "button";
    batchBtn.dataset.role = "meeting-batch";
    batchBtn.onclick = () => sendFocus("toggle_batch");

    btns.appendChild(startBtn);
    btns.appendChild(resetBtn);
    btns.appendChild(callBtn);
    btns.appendChild(batchBtn);

    body.appendChild(topRow);
    body.appendChild(btns);
    syncMeetingBarControls(body, f);
    paintMeetingBarCanvas(body, ctx);
    return body;
  },
  patch(elNode: HTMLElement, _w: MultiSpanWidget, ctx: TileContext): boolean {
    const cv = elNode.querySelector<HTMLCanvasElement>('canvas[data-role="meeting-dot-banner"]');
    if (!cv) return false;
    const body = elNode.querySelector<HTMLElement>(".meeting-body") || elNode;
    focusByTile.set(body, ctx.state.focus);
    paintMeetingBarCanvas(elNode, ctx);
    syncMeetingBarControls(elNode, ctx.state.focus);
    return true;
  },
};
