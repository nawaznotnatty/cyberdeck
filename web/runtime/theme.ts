import type { DotShape } from "./dotmatrix";
import type { ThemePack } from "./types";

export interface ThemePalette {
  fg: string;
  dim: string;
  grid: string;
  accent: string;
  clockDim: string;
  shape: DotShape;
}

export interface AccentPresetInfo {
  id: string;
  label: string;
  hex: string;
}

export const ACCENT_PRESETS: AccentPresetInfo[] = [
  { id: "signal_red", label: "Signal Red", hex: "#D71921" },
  { id: "braun_orange", label: "Braun Orange", hex: "#FF5500" },
  { id: "amber_crt", label: "Amber CRT", hex: "#FFB000" },
  { id: "phosphor_green", label: "Phosphor Green", hex: "#33FF66" },
  { id: "pure_mono", label: "Pure Mono", hex: "#F4F4F4" },
];

export function defaultThemePack(baseTheme?: string): ThemePack {
  var base =
    baseTheme === "light" || baseTheme === "braun" || baseTheme === "field" || baseTheme === "eink"
      ? baseTheme
      : "dark";
  return {
    schemaVersion: 1,
    id: "signal-red-default",
    name: "Signal Red",
    baseTheme: base,
    accentPreset: "signal_red",
    accentHex: "#D71921",
    dotDensity: "normal",
    cornerRadiusScale: 1.0,
    fontScale: 1.0,
  };
}

export function isValidHexColor(hex: string): boolean {
  return typeof hex === "string" && /^#[0-9A-Fa-f]{6}$/.test(hex);
}

function srgbChannelToLinear(c: number): number {
  var v = c / 255;
  return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
}

export function hexLuminance(hex: string): number {
  if (!isValidHexColor(hex)) return 0;
  var r = parseInt(hex.slice(1, 3), 16);
  var g = parseInt(hex.slice(3, 5), 16);
  var b = parseInt(hex.slice(5, 7), 16);
  return 0.2126 * srgbChannelToLinear(r) + 0.7152 * srgbChannelToLinear(g) + 0.0722 * srgbChannelToLinear(b);
}

export function contrastRatio(hexA: string, hexB: string): number {
  var la = hexLuminance(hexA);
  var lb = hexLuminance(hexB);
  var hi = Math.max(la, lb);
  var lo = Math.min(la, lb);
  return (hi + 0.05) / (lo + 0.05);
}

export function computeAccentFg(accentHex: string): string {
  var norm = isValidHexColor(accentHex) ? accentHex : "#D71921";
  var cWhite = contrastRatio(norm, "#FFFFFF");
  var cBlack = contrastRatio(norm, "#000000");
  return cBlack >= cWhite ? "#000000" : "#FFFFFF";
}

export function darkenHex(hex: string, factor = 0.84): string {
  if (!isValidHexColor(hex)) return "#B01219";
  var clamp = function (n: number): string {
    var v = Math.max(0, Math.min(255, Math.round(n * factor)));
    var s = v.toString(16);
    return s.length === 1 ? "0" + s : s;
  };
  return (
    "#" +
    clamp(parseInt(hex.slice(1, 3), 16)) +
    clamp(parseInt(hex.slice(3, 5), 16)) +
    clamp(parseInt(hex.slice(5, 7), 16))
  ).toUpperCase();
}

export function resolveAccentHex(preset: string, accentHex: string, theme: string): string {
  if (preset === "pure_mono") {
    return theme === "light" || theme === "braun" || theme === "eink" ? "#111110" : "#F4F4F4";
  }
  for (var i = 0; i < ACCENT_PRESETS.length; i++) {
    if (ACCENT_PRESETS[i].id === preset) {
      return ACCENT_PRESETS[i].hex;
    }
  }
  if (isValidHexColor(accentHex)) {
    return accentHex.toUpperCase();
  }
  return "#D71921";
}

export function validateThemePackLocal(raw: any): { ok: boolean; error?: string; pack?: ThemePack } {
  if (!raw || typeof raw !== "object") {
    return { ok: false, error: "Theme pack must be a JSON object" };
  }
  if (Number(raw.schemaVersion) !== 1) {
    return { ok: false, error: "schemaVersion must equal 1" };
  }
  var id = typeof raw.id === "string" ? raw.id : "";
  if (!/^[a-z0-9-]{1,64}$/.test(id)) {
    return { ok: false, error: "id must match ^[a-z0-9-]{1,64}$" };
  }
  var name = typeof raw.name === "string" ? raw.name.replace(/^\s+|\s+$/g, "") : "";
  if (!name || name.length > 64) {
    return { ok: false, error: "name must be 1..64 characters" };
  }
  var base = typeof raw.baseTheme === "string" ? raw.baseTheme : "";
  if (base !== "dark" && base !== "light" && base !== "braun" && base !== "field" && base !== "eink") {
    return { ok: false, error: "baseTheme must be dark|light|braun|field|eink" };
  }
  var preset = typeof raw.accentPreset === "string" ? raw.accentPreset : "signal_red";
  if (
    preset !== "signal_red" &&
    preset !== "braun_orange" &&
    preset !== "amber_crt" &&
    preset !== "phosphor_green" &&
    preset !== "pure_mono" &&
    preset !== "custom"
  ) {
    return { ok: false, error: "invalid accentPreset" };
  }
  var hex = typeof raw.accentHex === "string" ? raw.accentHex : resolveAccentHex(preset, "#D71921", base);
  if (!isValidHexColor(hex)) {
    return { ok: false, error: "accentHex must match ^#[0-9A-Fa-f]{6}$" };
  }
  var density = typeof raw.dotDensity === "string" ? raw.dotDensity : "normal";
  if (density !== "sparse" && density !== "normal" && density !== "dense") {
    return { ok: false, error: "dotDensity must be sparse|normal|dense" };
  }
  var rad = typeof raw.cornerRadiusScale === "number" ? raw.cornerRadiusScale : 1.0;
  if (!isFinite(rad) || rad < 0 || rad > 1.5) {
    return { ok: false, error: "cornerRadiusScale must be in [0.0..1.5]" };
  }
  var fsc = typeof raw.fontScale === "number" ? raw.fontScale : 1.0;
  if (!isFinite(fsc) || fsc < 0.85 || fsc > 1.25) {
    return { ok: false, error: "fontScale must be in [0.85..1.25]" };
  }
  return {
    ok: true,
    pack: {
      schemaVersion: 1,
      id: id,
      name: name,
      baseTheme: base,
      accentPreset: preset,
      accentHex: hex.toUpperCase(),
      dotDensity: density,
      cornerRadiusScale: rad,
      fontScale: fsc,
    },
  };
}

export function getThemePalette(theme: string, pack?: ThemePack | null): ThemePalette {
  var accent = "#D71921";
  if (pack) {
    accent = resolveAccentHex(pack.accentPreset, pack.accentHex, theme);
  }
  if (theme === "light") {
    return { fg: "#0A0A0A", dim: "#C8C8C0", grid: "#B8B8B0", accent: accent, clockDim: "#E2E2DC", shape: "circle" };
  }
  if (theme === "braun") {
    return { fg: "#111110", dim: "#D0D1CA", grid: "#B8B9B2", accent: accent, clockDim: "#E5E6E0", shape: "square" };
  }
  if (theme === "field") {
    return { fg: "#F4F3EE", dim: "#34342E", grid: "#3D3D37", accent: accent, clockDim: "#282824", shape: "square" };
  }
  if (theme === "eink") {
    return { fg: "#000000", dim: "#CFCFCF", grid: "#888888", accent: accent, clockDim: "#EFEFEF", shape: "square" };
  }
  return { fg: "#F4F4F4", dim: "#262626", grid: "#2E2E2E", accent: accent, clockDim: "#1D1D1D", shape: "circle" };
}
