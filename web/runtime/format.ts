export function formatBytesPerSec(bps: number, compact?: boolean): string {
  var v = Math.max(0, Number(bps) || 0);
  if (v >= 1024 * 1024) {
    return (v / (1024 * 1024)).toFixed(1) + (compact ? "M" : " MB/s");
  }
  if (compact) {
    return Math.round(v / 1024) + "K";
  }
  if (v >= 1024) {
    return Math.round(v / 1024) + " KB/s";
  }
  return Math.round(v) + " B/s";
}
