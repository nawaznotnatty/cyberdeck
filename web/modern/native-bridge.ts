import { el } from "./ui";

export interface CyberdeckNativeBridge {
  getDeviceInfo?: () => string;
  setBrightness?: (val: number) => boolean;
  keepScreenOn?: (on: boolean) => boolean;
  setImmersive?: (enabled: boolean) => boolean;
  vibrate?: (ms: number) => boolean;
  getAppVersion?: () => string;
}

declare global {
  interface Window {
    CyberdeckNative?: CyberdeckNativeBridge;
  }
}

export function nativeVibrate(ms = 15): void {
  try {
    if (window.CyberdeckNative && typeof window.CyberdeckNative.vibrate === "function") {
      window.CyberdeckNative.vibrate(ms);
    }
  } catch (_e) {}
}

export function nativeKeepScreenOn(on: boolean): void {
  try {
    if (window.CyberdeckNative && typeof window.CyberdeckNative.keepScreenOn === "function") {
      window.CyberdeckNative.keepScreenOn(on);
    }
  } catch (_e) {}
}

export function readNativeDeviceInfo(): { batteryPct?: number; charging?: boolean; model?: string } | null {
  try {
    if (window.CyberdeckNative && typeof window.CyberdeckNative.getDeviceInfo === "function") {
      const raw = window.CyberdeckNative.getDeviceInfo();
      if (raw) {
        const parsed = JSON.parse(raw);
        if (parsed && !parsed.error) return parsed;
      }
    }
  } catch (_e) {}
  return null;
}

export function refreshNativeBadges(): void {
  const info = readNativeDeviceInfo();
  const topBadge = el("kiosk-bat-badge");
  const aodMeta = el("oled-kiosk-meta");
  if (!info || typeof info.batteryPct !== "number" || info.batteryPct < 0) {
    if (topBadge) topBadge.classList.add("hidden");
    if (aodMeta) aodMeta.classList.add("hidden");
    return;
  }
  const text = `KIOSK BAT ${Math.round(info.batteryPct)}%${info.charging ? " CHG" : ""}`;
  if (topBadge) {
    topBadge.textContent = text;
    topBadge.classList.remove("hidden");
  }
  if (aodMeta) {
    aodMeta.textContent = text + (info.model ? " // " + String(info.model).toUpperCase() : "");
    aodMeta.classList.remove("hidden");
  }
}
