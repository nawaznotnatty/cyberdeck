export var BLANK_IMG_DATA_URI =
  "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==";

export function clearImageSrc(img: any): void {
  if (!img) return;
  img.src = BLANK_IMG_DATA_URI;
}

export function safeStorageGet(key: string): string {
  try {
    return window.localStorage.getItem(key) || "";
  } catch (_e) {
    return "";
  }
}

export function safeStorageSet(key: string, value: string): void {
  try {
    window.localStorage.setItem(key, value);
  } catch (_e) {}
}

export function parseISODateMs(str: string): number {
  var s = String(str || "").replace(/^\s+|\s+$/g, "");
  if (!s) return NaN;
  var m = /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d+))?)?(Z|([+-])(\d{2}):?(\d{2}))?)?$/i.exec(s);
  if (!m) {
    return Date.parse(s);
  }
  var year = parseInt(m[1], 10);
  var month = parseInt(m[2], 10);
  var day = parseInt(m[3], 10);
  var hour = m[4] ? parseInt(m[4], 10) : 0;
  var min = m[5] ? parseInt(m[5], 10) : 0;
  var sec = m[6] ? parseInt(m[6], 10) : 0;
  var ms = m[7] ? parseInt((m[7] + "000").slice(0, 3), 10) : 0;
  if (month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || min > 59 || sec > 59) {
    return NaN;
  }
  var utcMs = Date.UTC(year, month - 1, day, hour, min, sec, ms);
  var check = new Date(utcMs);
  if (check.getUTCFullYear() !== year || check.getUTCMonth() !== month - 1 || check.getUTCDate() !== day) {
    return NaN;
  }
  if (m[8]) {
    if (m[8] === "Z" || m[8] === "z") {
      return utcMs;
    }
    var sign = m[9] === "-" ? -1 : 1;
    var offH = parseInt(m[10], 10);
    var offM = parseInt(m[11], 10);
    if (offH > 23 || offM > 59) {
      return NaN;
    }
    return utcMs - sign * (offH * 60 + offM) * 60000;
  }
  if (!m[4]) {
    return utcMs;
  }
  return new Date(year, month - 1, day, hour, min, sec, ms).getTime();
}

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
