/**
 * Compact 5x7 dot-matrix glyphs shared between modern and legacy canvas clocks.
 */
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
  ":": ["00000", "00100", "00100", "00000", "00100", "00100", "00000"],
  " ": ["00000", "00000", "00000", "00000", "00000", "00000", "00000"],
};

export function drawDotClock(canvas: HTMLCanvasElement, text: string, fg: string, dim: string): void {
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  const w = canvas.width;
  const h = canvas.height;
  ctx.clearRect(0, 0, w, h);
  const chars = text.split("");
  const colsPerChar = 6;
  const totalCols = chars.length * colsPerChar - 1;
  const dotSize = Math.max(2, Math.floor(Math.min(w / totalCols, h / 8) * 0.78));
  const step = Math.max(dotSize + 1, Math.floor(Math.min(w / totalCols, h / 7.5)));
  const startX = Math.floor((w - totalCols * step) / 2);
  const startY = Math.floor((h - 7 * step) / 2);

  for (let c = 0; c < chars.length; c++) {
    const g = DOT_FONT[chars[c]] || DOT_FONT[" "];
    for (let r = 0; r < 7; r++) {
      for (let x = 0; x < 5; x++) {
        ctx.fillStyle = g[r].charAt(x) === "1" ? fg : dim;
        ctx.fillRect(startX + (c * colsPerChar + x) * step, startY + r * step, dotSize, dotSize);
      }
    }
  }
}

export function drawSparkline(canvas: HTMLCanvasElement, pts: number[], fg: string, accent: string, threshold: number, gridColor?: string): void {
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  const w = canvas.width;
  const h = canvas.height;
  ctx.clearRect(0, 0, w, h);
  ctx.strokeStyle = gridColor || "#2A2A2A";
  ctx.lineWidth = 1;
  ctx.beginPath();
  ctx.moveTo(0, Math.floor(h / 2) + 0.5);
  ctx.lineTo(w, Math.floor(h / 2) + 0.5);
  ctx.stroke();

  if (!pts.length) return;
  const last = pts[pts.length - 1];
  ctx.strokeStyle = last >= threshold ? accent : fg;
  ctx.lineWidth = 2;
  ctx.beginPath();
  const count = pts.length;
  for (let i = 0; i < count; i++) {
    const x = count === 1 ? w : (i / (count - 1)) * w;
    const clamped = Math.max(0, Math.min(100, pts[i]));
    const y = h - 4 - (clamped / 100) * (h - 8);
    if (i === 0) ctx.moveTo(x, y);
    else ctx.lineTo(x, y);
  }
  ctx.stroke();
}

export function pad2(n: number): string {
  return n < 10 ? "0" + n : String(n);
}

export function formatTime(d: Date, showSec: boolean): string {
  return pad2(d.getHours()) + ":" + pad2(d.getMinutes()) + (showSec ? ":" + pad2(d.getSeconds()) : "");
}
