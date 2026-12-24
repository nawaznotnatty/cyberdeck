import type { GlyphFrame } from "./types";

/**
 * Nothing OS dot-matrix typography, radial ring gauges, segmented dot bars,
 * dotted telemetry sparklines, Glyph dial AOD clock, and spinning dot-vinyl disc.
 * Shared across both modern (/app/) and strict ES5 legacy (/legacy/) builds.
 * Uses only Canvas 2D primitives supported since Chromium 30 / iOS 9 Safari.
 */
export type DotShape = "circle" | "square";

export interface DotClockOptions {
  shape?: DotShape;
  colonColor?: string;
}

export const DOT_FONT: Record<string, string[]> = {
  "0": ["01110", "10001", "10011", "10101", "11001", "10001", "01110"],
  "1": ["00100", "01100", "00100", "00100", "00100", "00100", "01110"],
  "2": ["01110", "10001", "00001", "00010", "00100", "01000", "11111"],
  "3": ["11111", "00010", "00100", "00010", "00001", "10001", "01110"],
  "4": ["00010", "00110", "01010", "10010", "11111", "00010", "00010"],
  "5": ["11111", "10000", "11110", "00001", "00001", "10001", "01110"],
  "6": ["00110", "01000", "10000", "11110", "10001", "10001", "01110"],
  "7": ["11111", "00001", "00010", "00100", "01000", "01000", "01000"],
  "8": ["01110", "10001", "10001", "01110", "10001", "10001", "01110"],
  "9": ["01110", "10001", "10001", "01111", "00001", "00010", "01100"],
  "A": ["01110", "10001", "10001", "11111", "10001", "10001", "10001"],
  "B": ["11110", "10001", "10001", "11110", "10001", "10001", "11110"],
  "C": ["01110", "10001", "10000", "10000", "10000", "10001", "01110"],
  "D": ["11100", "10010", "10001", "10001", "10001", "10010", "11100"],
  "E": ["11111", "10000", "10000", "11110", "10000", "10000", "11111"],
  "F": ["11111", "10000", "10000", "11110", "10000", "10000", "10000"],
  "G": ["01110", "10001", "10000", "10111", "10001", "10001", "01111"],
  "H": ["10001", "10001", "10001", "11111", "10001", "10001", "10001"],
  "I": ["01110", "00100", "00100", "00100", "00100", "00100", "01110"],
  "J": ["00111", "00010", "00010", "00010", "00010", "10010", "01100"],
  "K": ["10001", "10010", "10100", "11000", "10100", "10010", "10001"],
  "L": ["10000", "10000", "10000", "10000", "10000", "10000", "11111"],
  "M": ["10001", "11011", "10101", "10101", "10001", "10001", "10001"],
  "N": ["10001", "10001", "11001", "10101", "10011", "10001", "10001"],
  "O": ["01110", "10001", "10001", "10001", "10001", "10001", "01110"],
  "P": ["11110", "10001", "10001", "11110", "10000", "10000", "10000"],
  "Q": ["01110", "10001", "10001", "10001", "10101", "10010", "01101"],
  "R": ["11110", "10001", "10001", "11110", "10100", "10010", "10001"],
  "S": ["01111", "10000", "10000", "01110", "00001", "00001", "11110"],
  "T": ["11111", "00100", "00100", "00100", "00100", "00100", "00100"],
  "U": ["10001", "10001", "10001", "10001", "10001", "10001", "01110"],
  "V": ["10001", "10001", "10001", "10001", "10001", "01010", "00100"],
  "W": ["10001", "10001", "10001", "10101", "10101", "11011", "10001"],
  "X": ["10001", "10001", "01010", "00100", "01010", "10001", "10001"],
  "Y": ["10001", "10001", "01010", "00100", "00100", "00100", "00100"],
  "Z": ["11111", "00001", "00010", "00100", "01000", "10000", "11111"],
  ":": ["00000", "00100", "00100", "00000", "00100", "00100", "00000"],
  "%": ["11001", "11010", "00010", "00100", "01000", "01011", "10011"],
  "/": ["00001", "00001", "00010", "00100", "01000", "10000", "10000"],
  ".": ["00000", "00000", "00000", "00000", "00000", "00110", "00110"],
  "-": ["00000", "00000", "00000", "11111", "00000", "00000", "00000"],
  "+": ["00000", "00100", "00100", "11111", "00100", "00100", "00000"],
  " ": ["00000", "00000", "00000", "00000", "00000", "00000", "00000"],
};

const DAYS = ["SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"];
const MONTHS = ["JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"];

const VINYL_RINGS = [
  { ratio: 0.92, n: 24, sz: 2.9, activeCol: true },
  { ratio: 0.66, n: 16, sz: 2.7, activeCol: true },
  { ratio: 0.40, n: 10, sz: 2.4, activeCol: false },
];

function drawDot(
  ctx: CanvasRenderingContext2D,
  cx: number,
  cy: number,
  size: number,
  shape: DotShape
): void {
  if (shape === "square") {
    ctx.fillRect(cx - size / 2, cy - size / 2, size, size);
    return;
  }
  ctx.beginPath();
  ctx.arc(cx, cy, Math.max(0.75, size * 0.48), 0, Math.PI * 2, false);
  ctx.fill();
}

export function drawDotClock(
  canvas: HTMLCanvasElement,
  text: string,
  fg: string,
  dim: string,
  opts?: DotClockOptions
): void {
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var w = canvas.width;
  var h = canvas.height;
  var shape: DotShape = opts && opts.shape ? opts.shape : "circle";
  var colonColor = opts && opts.colonColor ? opts.colonColor : fg;

  ctx.clearRect(0, 0, w, h);
  var chars = String(text || "").toUpperCase().split("");
  if (!chars.length) return;

  var colsPerChar = 6;
  var totalCols = chars.length * colsPerChar - 1;
  var step = Math.max(2, Math.floor(Math.min(w / totalCols, h / 7.2)));
  var dotSize = Math.max(2, step * (shape === "circle" ? 0.72 : 0.78));
  var startX = Math.floor((w - totalCols * step) / 2) + step / 2;
  var startY = Math.floor((h - 7 * step) / 2) + step / 2;

  for (var c = 0; c < chars.length; c++) {
    var ch = chars[c];
    var g = DOT_FONT[ch] || DOT_FONT[" "];
    for (var r = 0; r < 7; r++) {
      for (var x = 0; x < 5; x++) {
        var on = g[r].charAt(x) === "1";
        if (on) {
          ctx.fillStyle = ch === ":" ? colonColor : fg;
        } else if (dim && dim !== "transparent") {
          ctx.fillStyle = dim;
        } else {
          continue;
        }
        drawDot(ctx, startX + (c * colsPerChar + x) * step, startY + r * step, dotSize, shape);
      }
    }
  }
}

/**
 * Nothing OS Glyph / AOD circular dial clock: 60 circumference second-dots
 * framing the circular-dot HH:MM:SS readout and compact date stamp.
 */
export function drawGlyphDialClock(
  canvas: HTMLCanvasElement,
  now: Date,
  fg: string,
  dim: string,
  accent: string
): void {
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var w = canvas.width;
  var h = canvas.height;
  ctx.clearRect(0, 0, w, h);

  var cx = w / 2;
  var cy = h / 2;
  var radius = Math.min(w, h) * 0.44;
  var sec = now.getSeconds();

  // 60-dot outer Glyph seconds ring.
  for (var i = 0; i < 60; i++) {
    var angle = (i / 60) * Math.PI * 2 - Math.PI / 2;
    var px = cx + Math.cos(angle) * radius;
    var py = cy + Math.sin(angle) * radius;
    var isMajor = i % 5 === 0;
    if (i === sec) {
      ctx.fillStyle = accent;
      drawDot(ctx, px, py, 9, "circle");
    } else if (i < sec) {
      ctx.fillStyle = fg;
      drawDot(ctx, px, py, isMajor ? 5.5 : 3.6, "circle");
    } else {
      ctx.fillStyle = dim;
      drawDot(ctx, px, py, isMajor ? 4.4 : 2.6, "circle");
    }
  }

  // Inner dot-matrix HH:MM:SS readout.
  var timeStr = formatTime(now, true);
  var chars = timeStr.split("");
  var colsPerChar = 6;
  var totalCols = chars.length * colsPerChar - 1;
  var maxW = radius * 1.56;
  var step = Math.max(2, Math.floor(maxW / totalCols));
  var dotSize = Math.max(2, step * 0.8);
  var startX = cx - (totalCols * step) / 2 + step / 2;
  var startY = cy - 7 * step * 0.55 + step / 2;

  for (var c = 0; c < chars.length; c++) {
    var ch = chars[c];
    var g = DOT_FONT[ch] || DOT_FONT[" "];
    for (var r = 0; r < 7; r++) {
      for (var x = 0; x < 5; x++) {
        var on = g[r].charAt(x) === "1";
        if (!on) continue;
        ctx.fillStyle = ch === ":" ? (sec % 2 === 0 ? accent : fg) : fg;
        drawDot(ctx, startX + (c * colsPerChar + x) * step, startY + r * step, dotSize, "circle");
      }
    }
  }

  // Tiny dot-matrix date line below time.
  var dateStr = DAYS[now.getDay()] + " " + pad2(now.getDate()) + " " + MONTHS[now.getMonth()];
  var dChars = dateStr.split("");
  var dCols = dChars.length * 6 - 1;
  var dStep = Math.max(1.5, Math.floor((radius * 1.15) / dCols));
  var dSize = Math.max(1.5, dStep * 0.82);
  var dX = cx - (dCols * dStep) / 2 + dStep / 2;
  var dY = startY + 7 * step + 18;
  ctx.fillStyle = dim === "#141414" ? "#8E8E8E" : "#969696";
  for (var dc = 0; dc < dChars.length; dc++) {
    var dg = DOT_FONT[dChars[dc]] || DOT_FONT[" "];
    for (var dr = 0; dr < 7; dr++) {
      for (var dx = 0; dx < 5; dx++) {
        if (dg[dr].charAt(dx) === "1") {
          drawDot(ctx, dX + (dc * 6 + dx) * dStep, dY + dr * dStep, dSize, "circle");
        }
      }
    }
  }
}

/**
 * Nothing OS 24-tick radial dot gauge (270-degree dial arc).
 */
export function drawRadialGauge(
  canvas: HTMLCanvasElement,
  percent: number,
  fg: string,
  dim: string,
  accent: string,
  threshold: number,
  shape?: DotShape,
  centerLabel?: string
): void {
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var w = canvas.width;
  var h = canvas.height;
  var dotShape: DotShape = shape || "circle";
  ctx.clearRect(0, 0, w, h);

  var pct = Math.max(0, Math.min(100, Number(percent) || 0));
  var rounded = Math.round(pct);
  var isHot = rounded >= threshold;
  var ticks = 24;
  var lit = Math.round((pct / 100) * ticks);
  var cx = w / 2;
  var cy = h / 2 + 2;
  var radius = Math.min(w, h) * 0.41;
  var startAngle = Math.PI * 0.75; // 135 deg
  var sweep = Math.PI * 1.5;       // 270 deg
  var dotSz = Math.max(4, Math.min(w, h) * 0.062);

  for (var i = 0; i < ticks; i++) {
    var a = startAngle + (i / (ticks - 1)) * sweep;
    var tx = cx + Math.cos(a) * radius;
    var ty = cy + Math.sin(a) * radius;
    ctx.fillStyle = i < lit ? (isHot ? accent : fg) : dim;
    drawDot(ctx, tx, ty, dotSz, dotShape);
  }

  // Centered crisp tabular numeral.
  ctx.fillStyle = isHot ? accent : fg;
  ctx.font = "700 " + String(Math.round(Math.min(w, h) * 0.25)) + "px ui-monospace, Menlo, Consolas, monospace";
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  ctx.fillText(String(rounded) + "%", cx, cy + (centerLabel ? -2 : 1));

  // Optional tucked label inside the 270-deg bottom opening (eliminates redundant card header/footer).
  if (centerLabel) {
    var subText = isHot ? "HIGH" : centerLabel.toUpperCase();
    ctx.fillStyle = isHot ? accent : (dim === "#262626" || dim === "#34342E" ? "#8E8E8E" : "#5E5E58");
    ctx.font = "700 " + String(Math.max(11, Math.round(Math.min(w, h) * 0.088))) + "px ui-monospace, Menlo, Consolas, monospace";
    ctx.fillText(subText, cx, cy + radius * 0.74);
  } else if (isHot) {
    ctx.fillStyle = accent;
    drawDot(ctx, cx, cy + radius * 0.62, 6, dotShape);
  }
}

/**
 * Nothing OS 20-segment dot progress strip (replaces flat rectangular progress bars).
 */
export function drawSegmentedBar(
  canvas: HTMLCanvasElement,
  percent: number,
  fg: string,
  dim: string,
  accent: string,
  critical: boolean,
  segments?: number,
  shape?: DotShape
): void {
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var w = canvas.width;
  var h = canvas.height;
  var count = segments || 20;
  var dotShape: DotShape = shape || "circle";
  ctx.clearRect(0, 0, w, h);

  var pct = Math.max(0, Math.min(100, Number(percent) || 0));
  var lit = Math.round((pct / 100) * count);
  var step = w / count;
  var sz = Math.min(h * 0.78, step * 0.7);
  var cy = h / 2;

  for (var i = 0; i < count; i++) {
    ctx.fillStyle = i < lit ? (critical ? accent : fg) : dim;
    drawDot(ctx, i * step + step / 2, cy, sz, dotShape);
  }
}

/**
 * Nothing OS dotted-grid telemetry sparkline with sparse dot markers and terminal beacon.
 */
export function drawSparkline(
  canvas: HTMLCanvasElement,
  pts: number[],
  fg: string,
  accent: string,
  threshold: number,
  gridColor?: string,
  shape?: DotShape
): void {
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var w = canvas.width;
  var h = canvas.height;
  var dotShape: DotShape = shape || "circle";
  ctx.clearRect(0, 0, w, h);

  // Dotted baseline rails (25%, 50%, 75%) — zero continuous harsh grid.
  var gc = gridColor || "#2A2A2A";
  ctx.fillStyle = gc;
  var levels = [0.25, 0.5, 0.75];
  var padY = 8;
  var usableH = h - padY * 2;
  for (var l = 0; l < levels.length; l++) {
    var ly = Math.round(padY + usableH * levels[l]);
    for (var gx = 4; gx < w - 2; gx += 12) {
      drawDot(ctx, gx, ly, l === 1 ? 2.4 : 1.6, dotShape);
    }
  }

  if (!pts.length) return;
  var count = pts.length;
  var last = pts[count - 1];
  var isHot = last >= threshold;
  var lineColor = isHot ? accent : fg;

  ctx.strokeStyle = lineColor;
  ctx.lineWidth = 2;
  ctx.lineJoin = "round";
  ctx.lineCap = "round";
  ctx.beginPath();
  var lastX = w - 6;
  var lastY = h - padY;
  for (var i = 0; i < count; i++) {
    var x = count === 1 ? w - 6 : 6 + (i / (count - 1)) * (w - 14);
    var clamped = Math.max(0, Math.min(100, pts[i]));
    var y = h - padY - (clamped / 100) * usableH;
    if (i === 0) ctx.moveTo(x, y);
    else ctx.lineTo(x, y);
    lastX = x;
    lastY = y;
  }
  ctx.stroke();

  // Sparse Nothing OS data nodes along curve.
  var stride = Math.max(1, Math.floor(count / 10));
  ctx.fillStyle = lineColor;
  for (var j = 0; j < count - 1; j += stride) {
    var nx = count === 1 ? w - 6 : 6 + (j / (count - 1)) * (w - 14);
    var nc = Math.max(0, Math.min(100, pts[j]));
    var ny = h - padY - (nc / 100) * usableH;
    drawDot(ctx, nx, ny, 4, dotShape);
  }

  // Terminal live dot beacon (crisp outer ring + crimson/primary core).
  ctx.fillStyle = isHot ? accent : fg;
  drawDot(ctx, lastX, lastY, 6.5, dotShape);
  ctx.strokeStyle = isHot ? accent : fg;
  ctx.lineWidth = 1.25;
  ctx.beginPath();
  ctx.arc(lastX, lastY, 6.2, 0, Math.PI * 2, false);
  ctx.stroke();
}

/**
 * Nothing OS dot-matrix vinyl disc for the MEDIA widget.
 */
export function drawDotVinyl(
  canvas: HTMLCanvasElement,
  angle: number,
  fg: string,
  dim: string,
  accent: string,
  playing: boolean
): void {
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var w = canvas.width;
  var h = canvas.height;
  ctx.clearRect(0, 0, w, h);

  var cx = w / 2;
  var cy = h / 2;
  var maxR = Math.min(w, h) * 0.44;

  // Outer fine disc rim so paused disc still reads sharply.
  ctx.strokeStyle = dim;
  ctx.lineWidth = 1.25;
  ctx.beginPath();
  ctx.arc(cx, cy, maxR + 2, 0, Math.PI * 2, false);
  ctx.stroke();

  // Concentric dotted groove rings.
  var activeCol = playing ? fg : dim;
  for (var ri = 0; ri < VINYL_RINGS.length; ri++) {
    var rg = VINYL_RINGS[ri];
    var r = maxR * rg.ratio;
    ctx.fillStyle = rg.activeCol ? activeCol : dim;
    for (var i = 0; i < rg.n; i++) {
      var a = angle + (i / rg.n) * Math.PI * 2;
      drawDot(ctx, cx + Math.cos(a) * r, cy + Math.sin(a) * r, rg.sz, "circle");
    }
  }

  // Index marker dot on outer ring.
  ctx.fillStyle = playing ? accent : fg;
  drawDot(ctx, cx + Math.cos(angle) * maxR * 0.92, cy + Math.sin(angle) * maxR * 0.92, 5.2, "circle");

  // Center spindle dot.
  ctx.fillStyle = playing ? accent : fg;
  drawDot(ctx, cx, cy, 9, "circle");
}

export function pad2(n: number): string {
  return n < 10 ? "0" + n : String(n);
}

export function formatTime(d: Date, showSec: boolean): string {
  return pad2(d.getHours()) + ":" + pad2(d.getMinutes()) + (showSec ? ":" + pad2(d.getSeconds()) : "");
}

export function formatShortDate(d: Date): string {
  return DAYS[d.getDay()] + " " + pad2(d.getDate()) + " " + MONTHS[d.getMonth()];
}

/**
 * Renders 5x7 dot-matrix text (e.g. "NEXT: 08:14" or "IN MEETING") onto a canvas.
 */
export function drawDotText5x7(
  canvas: HTMLCanvasElement,
  text: string,
  fg: string,
  dim: string,
  opts?: DotClockOptions
): void {
  drawDotClock(canvas, text, fg, dim, opts);
}

/**
 * Knurled Braun / Teenage Engineering-style rotary dial with 24 radial LED ticks,
 * tactile knurl notches, pointer pip, and centered numeric readout.
 */
export function drawRotaryDial(
  canvas: HTMLCanvasElement,
  value01: number,
  label: string,
  fg: string,
  dim: string,
  accent: string,
  shape?: DotShape,
  active?: boolean
): void {
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var w = canvas.width;
  var h = canvas.height;
  var dotShape: DotShape = shape || "circle";
  ctx.clearRect(0, 0, w, h);

  var v = Math.max(0, Math.min(1, Number(value01) || 0));
  var cx = w / 2;
  var cy = h / 2;
  var outerR = Math.min(w, h) * 0.41;
  var detentR = Math.min(w, h) * 0.48;
  var knobR = outerR * 0.66;
  var startA = Math.PI * 0.75;
  var sweep = Math.PI * 1.5;
  var ticks = 24;
  var lit = Math.round(v * ticks);
  var tickSz = Math.max(2.6, Math.min(w, h) * 0.044);

  // Outer machined detent tick marks (ignite in accent when scrubbing).
  ctx.lineWidth = 1.25;
  for (var d = 0; d < ticks; d++) {
    var da = startA + (d / (ticks - 1)) * sweep;
    var isLit = d < lit;
    ctx.strokeStyle = isLit ? (active ? accent : fg) : dim;
    ctx.beginPath();
    ctx.moveTo(cx + Math.cos(da) * (outerR + 3.5), cy + Math.sin(da) * (outerR + 3.5));
    ctx.lineTo(cx + Math.cos(da) * detentR, cy + Math.sin(da) * detentR);
    ctx.stroke();
  }

  for (var i = 0; i < ticks; i++) {
    var a = startA + (i / (ticks - 1)) * sweep;
    var tx = cx + Math.cos(a) * outerR;
    var ty = cy + Math.sin(a) * outerR;
    ctx.fillStyle = i < lit ? (active ? accent : fg) : dim;
    drawDot(ctx, tx, ty, tickSz, dotShape);
  }

  // Outer knob bezel ring.
  ctx.strokeStyle = active ? accent : fg;
  ctx.lineWidth = 1.6;
  ctx.beginPath();
  ctx.arc(cx, cy, knobR, 0, Math.PI * 2, false);
  ctx.stroke();

  // Knurled rim notches (16 radial ticks inside bezel).
  var knurls = 16;
  var angle = startA + v * sweep;
  ctx.strokeStyle = dim;
  ctx.lineWidth = 1.25;
  for (var k = 0; k < knurls; k++) {
    var ka = angle + (k / knurls) * Math.PI * 2;
    ctx.beginPath();
    ctx.moveTo(cx + Math.cos(ka) * (knobR - 5), cy + Math.sin(ka) * (knobR - 5));
    ctx.lineTo(cx + Math.cos(ka) * (knobR - 1.5), cy + Math.sin(ka) * (knobR - 1.5));
    ctx.stroke();
  }

  // Pointer pip on knob edge.
  var px = cx + Math.cos(angle) * (knobR - 10);
  var py = cy + Math.sin(angle) * (knobR - 10);
  ctx.fillStyle = accent;
  drawDot(ctx, px, py, Math.max(4.5, tickSz * 1.15), dotShape);

  // Center readout.
  ctx.fillStyle = active ? accent : fg;
  ctx.font = "700 " + String(Math.max(12, Math.round(Math.min(w, h) * 0.14))) + "px ui-monospace, Menlo, Consolas, monospace";
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  ctx.fillText(label || String(Math.round(v * 100)) + "%", cx, cy);
}

/**
 * Tidbyt-style 16x16 circular/square LED sprite matrix renderer.
 */
export function drawGlyphMatrix(
  canvas: HTMLCanvasElement,
  frame: GlyphFrame | null,
  fg: string,
  dim: string,
  accent: string,
  shape?: DotShape
): void {
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var w = canvas.width;
  var h = canvas.height;
  var dotShape: DotShape = shape || "circle";
  ctx.clearRect(0, 0, w, h);

  var size = 16;
  var cell = Math.min(w, h) / size;
  var dotSz = Math.max(2, cell * 0.72);
  var ox = (w - cell * size) / 2 + cell / 2;
  var oy = (h - cell * size) / 2 + cell / 2;
  var rows = frame && frame.pixels ? frame.pixels : [];
  var pal = frame && frame.palette ? frame.palette : null;

  for (var r = 0; r < size; r++) {
    var rowStr = r < rows.length && typeof rows[r] === "string" ? rows[r] : "";
    for (var c = 0; c < size; c++) {
      var ch = c < rowStr.length ? rowStr.charAt(c) : ".";
      var color = dim;
      if (pal && Object.prototype.hasOwnProperty.call(pal, ch)) {
        color = pal[ch];
      } else if (ch === "R" || ch === "!" || ch === "A" || ch === "2") {
        color = accent;
      } else if (ch === "#" || ch === "1" || ch === "*" || ch === "X" || ch === "W") {
        color = fg;
      } else if (ch === "." || ch === "0" || ch === " ") {
        color = dim;
      } else {
        color = fg;
      }
      ctx.fillStyle = color;
      drawDot(ctx, ox + c * cell, oy + r * cell, dotSz, dotShape);
    }
  }
}

/**
 * Per-core CPU LED Matrix Wall: calibrated monochrome dot-matrix grid rippling
 * in fg and snapping accent (#D71921) at >= 90%.
 */
export function drawCoreMatrix(
  canvas: HTMLCanvasElement,
  cores: number[],
  fg: string,
  dim: string,
  accent: string,
  shape?: DotShape
): void {
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var w = canvas.width;
  var h = canvas.height;
  var dotShape: DotShape = shape || "circle";
  ctx.clearRect(0, 0, w, h);

  var count = cores && cores.length ? Math.min(cores.length, 32) : 8;
  var rows = 6;
  var stepX = w / count;
  var stepY = h / rows;
  var dotSz = Math.max(2.5, Math.min(stepX, stepY) * 0.68);

  for (var c = 0; c < count; c++) {
    var pct = cores && c < cores.length ? Math.max(0, Math.min(100, Number(cores[c]) || 0)) : 0;
    var litRows = Math.round((pct / 100) * rows);
    if (pct > 0 && litRows === 0) litRows = 1;
    var isHot = pct >= 90;
    for (var r = 0; r < rows; r++) {
      var fromBottom = rows - 1 - r;
      var isLit = fromBottom < litRows;
      ctx.fillStyle = isLit ? (isHot ? accent : fg) : dim;
      drawDot(ctx, c * stepX + stepX / 2, r * stepY + stepY / 2, dotSz, dotShape);
    }
  }
}

/**
 * 20-dot real-time audio output VU / peak meter bar.
 */
export function drawVUMeter(
  canvas: HTMLCanvasElement,
  peak01: number,
  rms01: number,
  muted: boolean,
  fg: string,
  dim: string,
  accent: string,
  shape?: DotShape,
  dots?: number
): void {
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var w = canvas.width;
  var h = canvas.height;
  var count = dots || 20;
  var dotShape: DotShape = shape || "circle";
  ctx.clearRect(0, 0, w, h);

  var peak = muted ? 0 : Math.max(0, Math.min(1, Number(peak01) || 0));
  var rms = muted ? 0 : Math.max(0, Math.min(1, Number(rms01) || 0));
  var peakIdx = Math.round(peak * count) - 1;
  var rmsLit = Math.round(rms * count);
  if (peak > 0.01 && rmsLit === 0) rmsLit = Math.max(1, Math.round(peak * count));
  var step = w / count;
  var sz = Math.min(h * 0.78, step * 0.68);
  var cy = h / 2;

  for (var i = 0; i < count; i++) {
    var hotZone = i >= Math.floor(count * 0.8);
    if (i < rmsLit || i === peakIdx) {
      ctx.fillStyle = hotZone || i === peakIdx && peak >= 0.8 ? accent : fg;
    } else {
      ctx.fillStyle = dim;
    }
    drawDot(ctx, i * step + step / 2, cy, sz, dotShape);
  }
}
