import { drawCoreMatrix, drawGlyphMatrix } from "../../runtime/dotmatrix";
import { clearImageSrc } from "../../runtime/format";
import { CropRect, GlyphFrame, MultiSpanWidget } from "../../runtime/types";
import { setBtnContent } from "../icons";
import { playSound } from "../soundpack";
import { prefersReducedMotion } from "../view-transition";
import { TileContext, TileRenderer } from "./context";

const DEFAULT_GLYPH_FRAME: GlyphFrame = {
  pixels: [
    "................",
    "......####......",
    "....##....##....",
    "...#........#...",
    "..#...RRRR...#..",
    "..#..R....R..#..",
    ".#..R..##..R..#.",
    ".#..R.####.R..#.",
    ".#..R.####.R..#.",
    ".#..R..##..R..#.",
    "..#..R....R..#..",
    "..#...RRRR...#..",
    "...#........#...",
    "....##....##....",
    "......####......",
    "................",
  ],
  durationMs: 500,
};

const glyphTimers = new Map<string, number>();
const glyphFramesIdx = new Map<string, number>();
const glyphLastAnim = new Map<string, unknown>();
const splitFlapPrevRows = new Map<string, string[]>();
const splitFlapTimers = new Map<string, number[]>();
const watchCropState = new Map<string, { crop: CropRect; streaming: boolean; snapshotUrl: string }>();

function syncGlyphMatrixAnimation(root: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean {
  const cv = root.querySelector<HTMLCanvasElement>('canvas[data-role="glyph-matrix"]');
  if (!cv) return false;

  const prevTimer = glyphTimers.get(w.id);
  if (prevTimer !== undefined) {
    window.clearTimeout(prevTimer);
    glyphTimers.delete(w.id);
  }

  const anim = ctx.state.glyphs[w.id] || ctx.state.glyphs["default"];
  if (glyphLastAnim.get(w.id) !== anim) {
    glyphLastAnim.set(w.id, anim);
    glyphFramesIdx.set(w.id, 0);
  }

  const metaEl = root.querySelector<HTMLElement>('[data-role="glyph-meta"]') || root.querySelector<HTMLElement>(".glyph-meta");
  if (metaEl) {
    metaEl.textContent = anim?.name ? anim.name.toUpperCase() : "16X16 GLYPH";
  }

  paintVisualMatrixCanvas(root, w, ctx);

  const frames = anim && anim.frames && anim.frames.length ? anim.frames : [];
  if (frames.length > 1 && ctx.meta.theme !== "eink" && !prefersReducedMotion()) {
    const scheduleNext = () => {
      const curIdx = (glyphFramesIdx.get(w.id) || 0) % frames.length;
      const dur = Math.max(50, Math.min(5000, Number(frames[curIdx].durationMs) || 250));
      const t = window.setTimeout(() => {
        if (!document.body.contains(cv)) {
          glyphTimers.delete(w.id);
          return;
        }
        const nextIdx = curIdx + 1;
        if (nextIdx >= frames.length && anim && anim.loop === false) {
          glyphTimers.delete(w.id);
          return;
        }
        glyphFramesIdx.set(w.id, nextIdx % frames.length);
        drawGlyphMatrix(
          cv,
          frames[nextIdx % frames.length],
          ctx.meta.palette.fg,
          ctx.meta.palette.dim,
          ctx.meta.palette.accent,
          ctx.meta.dotShape
        );
        scheduleNext();
      }, dur);
      glyphTimers.set(w.id, t);
    };
    scheduleNext();
  }
  return true;
}

const SPLIT_FLAP_CHARS = " ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789:-/.+";

function parseCropString(raw: string): CropRect | null {
  const parts = raw.split(",").map((s) => Number(s.trim()));
  if (parts.length !== 4 || parts.some((n) => !Number.isInteger(n))) return null;
  const [x, y, w, h] = parts;
  if (x < 0 || y < 0 || w < 16 || h < 16 || w > 3840 || h > 2160) return null;
  return { x, y, w, h };
}

function getWatchState(w: MultiSpanWidget): { crop: CropRect; streaming: boolean; snapshotUrl: string } {
  let st = watchCropState.get(w.id);
  if (!st) {
    const rawCrop = typeof w.config?.crop === "string" ? parseCropString(w.config.crop) : null;
    st = {
      crop: rawCrop || { x: 0, y: 0, w: 480, h: 320 },
      streaming: false,
      snapshotUrl: "",
    };
    watchCropState.set(w.id, st);
  }
  return st;
}

function buildSplitFlapRows(w: MultiSpanWidget, ctx: TileContext): string[] {
  if (Array.isArray(w.config?.rows) && w.config.rows.length > 0) {
    return (w.config.rows as unknown[]).slice(0, 4).map((r) => String(r || "").toUpperCase().padEnd(18, " ").slice(0, 18));
  }
  const t = ctx.state.telemetry;
  const tiles = Object.values(ctx.state.agentTiles || {});
  const activeAgent = tiles.find((a) => a.state === "running" || a.state === "blocked") || tiles[0];
  const row1 = `CPU ${Math.round(t.cpuPercent || 0)}% MEM ${Math.round(t.memPercent || 0)}%`.padEnd(18, " ").slice(0, 18);
  const row2 = activeAgent
    ? `${String(activeAgent.agentName || activeAgent.tileId).slice(0, 9)} ${String(activeAgent.state).toUpperCase()}`.padEnd(18, " ").slice(0, 18)
    : "FLEET: STANDBY    ";
  const row3 = ctx.state.focus.inMeeting
    ? "STATUS: IN MEETING"
    : ctx.state.tally.onAir
      ? "STATUS: ON AIR    "
      : "STATUS: NOMINAL   ";
  const row4 = ctx.state.gitStatus?.available
    ? `${ctx.state.gitStatus.branch.slice(0, 10)} +${ctx.state.gitStatus.insertions}/-${ctx.state.gitStatus.deletions}`.padEnd(18, " ").slice(0, 18)
    : `TALLY: ${ctx.state.tally.agentsRunning || 0} RUN     `;
  return [row1, row2, row3, row4];
}

export function paintVisualMatrixCanvas(node: HTMLElement, w: MultiSpanWidget, ctx: TileContext): void {
  if (w.type === "core_matrix") {
    const cv = node.querySelector<HTMLCanvasElement>('canvas[data-role="core-matrix"]');
    if (!cv) return;
    const cores = ctx.state.telemetry.cpuCores || [];
    drawCoreMatrix(cv, cores, ctx.meta.palette.fg, ctx.meta.palette.dim, ctx.meta.palette.accent, ctx.meta.dotShape);
    return;
  }
  if (w.type === "glyph_matrix") {
    const cv = node.querySelector<HTMLCanvasElement>('canvas[data-role="glyph-matrix"]');
    if (!cv) return;
    const anim = ctx.state.glyphs[w.id] || ctx.state.glyphs["default"];
    const frames = anim && anim.frames && anim.frames.length ? anim.frames : [DEFAULT_GLYPH_FRAME];
    const idx = (glyphFramesIdx.get(w.id) || 0) % frames.length;
    drawGlyphMatrix(cv, frames[idx], ctx.meta.palette.fg, ctx.meta.palette.dim, ctx.meta.palette.accent, ctx.meta.dotShape);
  }
}

export const visualMatrixTilesRenderer: TileRenderer = {
  types: ["mirror_watch", "split_flap", "glyph_matrix", "core_matrix"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body";

    if (w.type === "core_matrix") {
      const cores = ctx.state.telemetry.cpuCores || [];
      const peak = cores.length ? Math.round(Math.max(...cores)) : Math.round(ctx.state.telemetry.cpuPercent || 0);
      const top = document.createElement("div");
      top.className = "core-matrix-head mono tiny";
      const countLbl = document.createElement("span");
      countLbl.dataset.role = "core-count";
      countLbl.textContent = `${cores.length || 8} CORES`;
      const peakLbl = document.createElement("span");
      peakLbl.dataset.role = "core-peak";
      peakLbl.className = peak >= 90 ? "core-hot" : "muted";
      peakLbl.textContent = `PEAK ${peak}%${peak >= 90 ? " HIGH" : ""}`;
      top.appendChild(countLbl);
      top.appendChild(peakLbl);

      const cv = document.createElement("canvas");
      cv.className = "core-matrix-canvas";
      cv.width = 280;
      cv.height = 84;
      cv.dataset.role = "core-matrix";
      body.appendChild(top);
      body.appendChild(cv);
      paintVisualMatrixCanvas(body, w, ctx);
      return body;
    }

    if (w.type === "glyph_matrix") {
      const cv = document.createElement("canvas");
      cv.className = "glyph-matrix-canvas";
      cv.width = 144;
      cv.height = 144;
      cv.dataset.role = "glyph-matrix";

      const meta = document.createElement("div");
      meta.className = "mono tiny muted glyph-meta";
      meta.dataset.role = "glyph-meta";

      body.appendChild(cv);
      body.appendChild(meta);
      syncGlyphMatrixAnimation(body, w, ctx);
      return body;
    }

    if (w.type === "split_flap") {
      body.classList.add("tile-body-top");
      const rows = buildSplitFlapRows(w, ctx);
      const prevRows = splitFlapPrevRows.get(w.id) || [];
      splitFlapPrevRows.set(w.id, rows);

      const board = document.createElement("div");
      board.className = "split-flap-board";

      const prevTimers = splitFlapTimers.get(w.id);
      if (prevTimers) {
        for (let i = 0; i < prevTimers.length; i++) {
          window.clearTimeout(prevTimers[i]);
        }
      }
      const pendingTimers: number[] = [];
      splitFlapTimers.set(w.id, pendingTimers);

      const staggerStep = ctx.meta.theme === "eink" || prefersReducedMotion() ? 0 : 28;
      for (let r = 0; r < rows.length; r++) {
        const rowEl = document.createElement("div");
        rowEl.className = "split-flap-row";
        const text = rows[r];
        const prevText = prevRows[r] || "";
        for (let c = 0; c < text.length; c++) {
          const targetCh = text.charAt(c);
          const oldCh = prevText.charAt(c) || " ";
          const cell = document.createElement("span");
          cell.className = "split-flap-cell mono";
          cell.textContent = targetCh;
          if (staggerStep > 0 && prevText && oldCh !== targetCh) {
            cell.textContent = oldCh;
            const delay = (r * 4 + c) * staggerStep;
            const outerTimer = window.setTimeout(() => {
              if (!document.body.contains(cell)) return;
              const midChar = SPLIT_FLAP_CHARS[(SPLIT_FLAP_CHARS.indexOf(targetCh) + 7) % SPLIT_FLAP_CHARS.length];
              cell.textContent = midChar;
              cell.classList.add("is-flipping");
              playSound("clack");
              const innerTimer = window.setTimeout(() => {
                if (!document.body.contains(cell)) return;
                cell.textContent = targetCh;
                cell.classList.remove("is-flipping");
              }, 70);
              pendingTimers.push(innerTimer);
            }, delay);
            pendingTimers.push(outerTimer);
          }
          rowEl.appendChild(cell);
        }
        board.appendChild(rowEl);
      }
      body.appendChild(board);
      return body;
    }

    // mirror_watch
    const ws = getWatchState(w);
    const cropQuery = `${ws.crop.x},${ws.crop.y},${ws.crop.w},${ws.crop.h}`;
    const q = ctx.actions.authQuery();
    const sep = q ? "&" : "?";
    const buildStreamUrl = () =>
      `/api/v1/mirror/stream${q}${sep}w=640&fps=4&q=65&crop=${encodeURIComponent(
        `${ws.crop.x},${ws.crop.y},${ws.crop.w},${ws.crop.h}`
      )}`;
    const buildSnapUrl = () =>
      `/api/v1/mirror/frame.jpg${q}${sep}w=640&q=70&crop=${encodeURIComponent(
        `${ws.crop.x},${ws.crop.y},${ws.crop.w},${ws.crop.h}`
      )}&ts=${Date.now()}`;

    const frameStage = document.createElement("div");
    frameStage.className = "watch-stage";

    const img = document.createElement("img");
    img.className = "mirror-img watch-img" + (ws.streaming || ws.snapshotUrl ? "" : " hidden");
    img.alt = "Cropped watch zone";

    const placeholder = document.createElement("div");
    placeholder.className = "touchpad-box watch-placeholder" + (ws.streaming || ws.snapshotUrl ? " hidden" : "");
    placeholder.textContent = `CROP ${cropQuery} // DRAG OR STREAM`;

    const cropBox = document.createElement("div");
    cropBox.className = "watch-crop-overlay hidden";

    frameStage.appendChild(placeholder);
    frameStage.appendChild(img);
    frameStage.appendChild(cropBox);

    const cropInp = document.createElement("input");
    cropInp.type = "text";
    cropInp.className = "input mono";
    cropInp.value = cropQuery;
    cropInp.setAttribute("aria-label", "Watch crop rectangle x,y,w,h");
    cropInp.placeholder = "x,y,w,h (e.g. 0,0,480,320)";

    const ctrls = document.createElement("div");
    ctrls.className = "watch-controls";

    const streamBtn = document.createElement("button");
    streamBtn.type = "button";
    streamBtn.className = "btn btn-pill" + (ws.streaming ? " btn-crimson" : "");
    streamBtn.textContent = ws.streaming ? "STOP" : "WATCH";

    img.onerror = () => {
      if (!ws.streaming && !ws.snapshotUrl) return;
      ws.streaming = false;
      ws.snapshotUrl = "";
      clearImageSrc(img);
      img.classList.add("hidden");
      placeholder.textContent = "WATCH ZONE UNAVAILABLE // CHECK CROP OR mirror:view";
      placeholder.classList.remove("hidden");
      streamBtn.className = "btn btn-pill";
      streamBtn.textContent = "WATCH";
      ctx.actions.showToast("Watch zone unavailable (check crop bounds or mirror:view scope)", "error");
    };

    if (ws.streaming) img.src = buildStreamUrl();
    else if (ws.snapshotUrl) img.src = ws.snapshotUrl;

    let dragStart: { x: number; y: number } | null = null;
    let dragPointerId: number | null = null;
    const cancelCropDrag = () => {
      if (dragPointerId !== null) {
        try {
          if (typeof frameStage.hasPointerCapture === "function" && frameStage.hasPointerCapture(dragPointerId)) {
            frameStage.releasePointerCapture(dragPointerId);
          }
        } catch (_e) {}
        dragPointerId = null;
      }
      dragStart = null;
      cropBox.classList.add("hidden");
    };
    frameStage.onpointerdown = (ev) => {
      const rect = frameStage.getBoundingClientRect();
      if (!rect.width || !rect.height) return;
      dragStart = { x: ev.clientX - rect.left, y: ev.clientY - rect.top };
      dragPointerId = ev.pointerId;
      try {
        frameStage.setPointerCapture(ev.pointerId);
      } catch (_e) {}
      cropBox.classList.remove("hidden");
      cropBox.style.left = `${dragStart.x}px`;
      cropBox.style.top = `${dragStart.y}px`;
      cropBox.style.width = "0px";
      cropBox.style.height = "0px";
    };
    frameStage.onpointermove = (ev) => {
      if (!dragStart) return;
      const rect = frameStage.getBoundingClientRect();
      const cx = Math.max(0, Math.min(rect.width, ev.clientX - rect.left));
      const cy = Math.max(0, Math.min(rect.height, ev.clientY - rect.top));
      const left = Math.min(dragStart.x, cx);
      const top = Math.min(dragStart.y, cy);
      const width = Math.abs(cx - dragStart.x);
      const height = Math.abs(cy - dragStart.y);
      cropBox.style.left = `${left}px`;
      cropBox.style.top = `${top}px`;
      cropBox.style.width = `${width}px`;
      cropBox.style.height = `${height}px`;
    };
    frameStage.onpointerup = (ev) => {
      if (!dragStart) return;
      const rect = frameStage.getBoundingClientRect();
      const cx = Math.max(0, Math.min(rect.width, ev.clientX - rect.left));
      const cy = Math.max(0, Math.min(rect.height, ev.clientY - rect.top));
      const left = Math.min(dragStart.x, cx);
      const top = Math.min(dragStart.y, cy);
      const width = Math.abs(cx - dragStart.x);
      const height = Math.abs(cy - dragStart.y);
      cancelCropDrag();
      if (width > 12 && height > 12 && rect.width > 0 && rect.height > 0) {
        const scaleX = 1280 / rect.width;
        const scaleY = 720 / rect.height;
        ws.crop = {
          x: Math.round(left * scaleX),
          y: Math.round(top * scaleY),
          w: Math.max(16, Math.round(width * scaleX)),
          h: Math.max(16, Math.round(height * scaleY)),
        };
        const nextCropStr = `${ws.crop.x},${ws.crop.y},${ws.crop.w},${ws.crop.h}`;
        cropInp.value = nextCropStr;
        if (ws.streaming) {
          img.src = buildStreamUrl();
        } else if (!ws.snapshotUrl) {
          placeholder.textContent = `CROP ${nextCropStr} // DRAG OR STREAM`;
        }
      }
    };
    frameStage.onpointercancel = () => {
      cancelCropDrag();
    };

    streamBtn.onclick = () => {
      playSound("click");
      const parsed = parseCropString(cropInp.value);
      if (!parsed) {
        ctx.actions.showToast("Crop must be x,y,w,h with w>=16, h>=16", "error");
        return;
      }
      ws.crop = parsed;
      ws.streaming = !ws.streaming;
      if (ws.streaming) {
        ws.snapshotUrl = "";
        placeholder.classList.add("hidden");
        img.classList.remove("hidden");
        img.src = buildStreamUrl();
        streamBtn.className = "btn btn-pill btn-crimson";
        streamBtn.textContent = "STOP";
      } else {
        clearImageSrc(img);
        img.classList.add("hidden");
        placeholder.textContent = `CROP ${ws.crop.x},${ws.crop.y},${ws.crop.w},${ws.crop.h} // DRAG OR STREAM`;
        placeholder.classList.remove("hidden");
        streamBtn.className = "btn btn-pill";
        streamBtn.textContent = "WATCH";
      }
    };

    const snapBtn = document.createElement("button");
    snapBtn.type = "button";
    snapBtn.className = "btn btn-pill";
    setBtnContent(snapBtn, "camera", "SNAP");
    snapBtn.onclick = () => {
      playSound("click");
      const parsed = parseCropString(cropInp.value);
      if (!parsed) {
        ctx.actions.showToast("Crop must be x,y,w,h with w>=16, h>=16", "error");
        return;
      }
      ws.crop = parsed;
      ws.streaming = false;
      ws.snapshotUrl = buildSnapUrl();
      placeholder.classList.add("hidden");
      img.classList.remove("hidden");
      img.src = ws.snapshotUrl;
      streamBtn.className = "btn btn-pill";
      streamBtn.textContent = "WATCH";
    };

    ctrls.appendChild(cropInp);
    ctrls.appendChild(streamBtn);
    ctrls.appendChild(snapBtn);

    body.appendChild(frameStage);
    body.appendChild(ctrls);
    return body;
  },
  patch(elNode: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean {
    if (w.type === "core_matrix") {
      const cv = elNode.querySelector<HTMLCanvasElement>('canvas[data-role="core-matrix"]');
      if (!cv) return false;
      const cores = ctx.state.telemetry.cpuCores || [];
      const peak = cores.length ? Math.round(Math.max(...cores)) : Math.round(ctx.state.telemetry.cpuPercent || 0);
      const countLbl = elNode.querySelector<HTMLElement>('[data-role="core-count"]');
      const peakLbl = elNode.querySelector<HTMLElement>('[data-role="core-peak"]');
      if (countLbl) countLbl.textContent = `${cores.length || 8} CORES`;
      if (peakLbl) {
        peakLbl.className = peak >= 90 ? "core-hot" : "muted";
        peakLbl.textContent = `PEAK ${peak}%${peak >= 90 ? " HIGH" : ""}`;
      }
      paintVisualMatrixCanvas(elNode, w, ctx);
      return true;
    }
    if (w.type === "glyph_matrix") {
      return syncGlyphMatrixAnimation(elNode, w, ctx);
    }
    return false;
  },
};
