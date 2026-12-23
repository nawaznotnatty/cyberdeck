import { CyberdeckClient } from "../runtime/client";
import { drawDotText5x7 } from "../runtime/dotmatrix";
import { safeStorageGet, safeStorageSet } from "../runtime/format";
import {
  ACCENT_PRESETS,
  computeAccentFg,
  contrastRatio,
  darkenHex,
  defaultThemePack,
  isValidHexColor,
  resolveAccentHex,
  validateThemePackLocal,
} from "../runtime/theme";
import { DeckDef, MultiSpanWidget, ThemePack } from "../runtime/types";
import { playSound } from "./soundpack";
import { AppStore, getActivePage, getTheme } from "./store";
import { showToast, syncBackgroundInert } from "./ui";

export const THEME_PACK_KEY = "cyberdeck_theme_pack";
export const FX_MODE_KEY = "cyberdeck_fx_mode";
export const SHOWCASE_KEY = "cyberdeck_showcase_frame";
export type HardwareFxMode = "none" | "scanlines" | "grain" | "phosphor";

interface ShowcasePresetDef {
  id: string;
  label: string;
  title: string;
  widgets: MultiSpanWidget[];
}

const SHOWCASE_PRESETS: ShowcasePresetDef[] = [
  {
    id: "ai_command",
    label: "AI COMMAND",
    title: "AI",
    widgets: [
      { id: "sc-clock", type: "clock", title: "CLOCK", col: 0, row: 0, colSpan: 2, rowSpan: 1 },
      { id: "sc-glyph", type: "glyph_matrix", title: "GLYPH MATRIX", col: 2, row: 0, colSpan: 1, rowSpan: 1 },
      { id: "sc-beacon", type: "beacon", title: "BUILD BEACON", col: 3, row: 0, colSpan: 3, rowSpan: 1 },
      { id: "sc-agent", type: "agent_status", title: "AGENT COMMAND", col: 0, row: 1, colSpan: 4, rowSpan: 2 },
      { id: "sc-flap", type: "split_flap", title: "FLIGHT BOARD", col: 4, row: 1, colSpan: 2, rowSpan: 1 },
      { id: "sc-safe", type: "safety_switch", title: "DEPLOY GUARD", col: 4, row: 2, colSpan: 2, rowSpan: 1 },
    ],
  },
  {
    id: "streamer_tally",
    label: "STREAMER TALLY",
    title: "LIVE",
    widgets: [
      { id: "sc-clock", type: "clock", title: "STUDIO CLOCK", col: 0, row: 0, colSpan: 2, rowSpan: 1 },
      { id: "sc-tally", type: "tally_vu", title: "STUDIO TALLY + VU", col: 2, row: 0, colSpan: 4, rowSpan: 1 },
      { id: "sc-media", type: "media", title: "NOW PLAYING", col: 0, row: 1, colSpan: 3, rowSpan: 1 },
      { id: "sc-dial", type: "dial", title: "ROTARY ENCODER", col: 3, row: 1, colSpan: 1, rowSpan: 2 },
      { id: "sc-fader", type: "fader", title: "MASTER GAIN", col: 4, row: 1, colSpan: 2, rowSpan: 1 },
      { id: "sc-glyph", type: "glyph_matrix", title: "AUDIO GLYPH", col: 0, row: 2, colSpan: 2, rowSpan: 1 },
      { id: "sc-beacon", type: "beacon", title: "STREAM HEALTH", col: 4, row: 2, colSpan: 2, rowSpan: 1 },
    ],
  },
  {
    id: "homelab_wall",
    label: "HOMELAB WALL",
    title: "LAB",
    widgets: [
      { id: "sc-cpu", type: "sparkline", title: "CPU LOAD", col: 0, row: 0, colSpan: 3, rowSpan: 1, config: { metric: "cpu" } },
      { id: "sc-mem", type: "gauge", title: "MEMORY", col: 3, row: 0, colSpan: 1, rowSpan: 1, config: { metric: "mem" } },
      { id: "sc-dsk", type: "gauge", title: "DISK", col: 4, row: 0, colSpan: 1, rowSpan: 1, config: { metric: "disk" } },
      { id: "sc-gpu", type: "gauge", title: "GPU", col: 5, row: 0, colSpan: 1, rowSpan: 1, config: { metric: "gpu" } },
      { id: "sc-cores", type: "core_matrix", title: "CORE MATRIX", col: 0, row: 1, colSpan: 3, rowSpan: 1 },
      { id: "sc-sens", type: "sensors", title: "THERMALS & NET", col: 3, row: 1, colSpan: 3, rowSpan: 1 },
      { id: "sc-procs", type: "processes", title: "TOP PROCESSES", col: 0, row: 2, colSpan: 4, rowSpan: 1 },
      { id: "sc-beacon", type: "beacon", title: "CI WATCH", col: 4, row: 2, colSpan: 2, rowSpan: 1 },
    ],
  },
  {
    id: "desk_clock",
    label: "DESK CLOCK",
    title: "DESK",
    widgets: [
      { id: "sc-clock", type: "clock", title: "CHRONOGRAPH", col: 0, row: 0, colSpan: 4, rowSpan: 1 },
      { id: "sc-glyph", type: "glyph_matrix", title: "AMBIENT GLYPH", col: 4, row: 0, colSpan: 2, rowSpan: 2 },
      { id: "sc-media", type: "media", title: "MEDIA DECK", col: 0, row: 1, colSpan: 4, rowSpan: 1 },
      { id: "sc-dial", type: "dial", title: "VOLUME", col: 0, row: 2, colSpan: 2, rowSpan: 1 },
      { id: "sc-flap", type: "split_flap", title: "STATUS BOARD", col: 2, row: 2, colSpan: 4, rowSpan: 1 },
    ],
  },
];

export interface ThemeStudioController {
  open(): void;
  close(): void;
  applyPack(pack: ThemePack, persist?: boolean): void;
  loadSavedPack(): ThemePack;
  setShowcaseFrame(on: boolean): void;
  toggleShowcaseFrame(): boolean;
  setFxMode(mode: HardwareFxMode): void;
  initListeners(): void;
}

function buildWallpaperURI(theme: string, density: string): string {
  if (theme === "braun" || theme === "eink") return "none";
  const step = density === "dense" ? 14 : density === "sparse" ? 34 : 22;
  const r = density === "dense" ? "1.1" : "0.9";
  if (theme === "field") {
    const mid = Math.floor(step / 2);
    return `url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='${step}' height='${step}'%3E%3Cpath d='M${mid} ${mid - 3}v6M${mid - 3} ${mid}h6' stroke='%2323231F' stroke-width='1'/%3E%3C/svg%3E")`;
  }
  const fill = theme === "light" ? "%23DCDCD6" : "%23161616";
  return `url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='${step}' height='${step}'%3E%3Ccircle cx='2' cy='2' r='${r}' fill='${fill}'/%3E%3C/svg%3E")`;
}

function baseRadii(theme: string): { card: number; ctrl: number } {
  if (theme === "braun") return { card: 2, ctrl: 2 };
  if (theme === "field") return { card: 6, ctrl: 4 };
  if (theme === "eink") return { card: 12, ctrl: 8 };
  return { card: 26, ctrl: 16 };
}

export function persistThemePack(pack: ThemePack): void {
  try {
    localStorage.setItem(THEME_PACK_KEY, JSON.stringify(pack));
  } catch (_e) {}
}

export function applyThemePackVars(pack: ThemePack): void {
  const root = document.documentElement;
  const theme = pack.baseTheme || getTheme();
  const hex = resolveAccentHex(pack.accentPreset, pack.accentHex, theme);
  const fgHex = computeAccentFg(hex);
  const hoverHex = darkenHex(hex, fgHex === "#000000" ? 0.88 : 0.82);
  root.style.setProperty("--accent", hex);
  root.style.setProperty("--accent-fg", fgHex);
  root.style.setProperty("--accent-hover", hoverHex);

  const radii = baseRadii(theme);
  const scale = Math.max(0, Math.min(1.5, Number(pack.cornerRadiusScale) || 0));
  root.style.setProperty("--radius-card", `${Math.round(radii.card * scale)}px`);
  root.style.setProperty("--radius-ctrl", `${Math.round(radii.ctrl * scale)}px`);

  const fontScale = Math.max(0.85, Math.min(1.25, Number(pack.fontScale) || 1));
  root.style.setProperty("--font-scale", String(fontScale));
  root.style.fontSize = `${Math.round(16 * fontScale)}px`;

  root.style.setProperty("--wallpaper", buildWallpaperURI(theme, pack.dotDensity || "normal"));
}

export function createThemeStudioController(
  store: AppStore,
  client: CyberdeckClient,
  onThemeBaseChange: (baseTheme: string) => void,
  onRedraw: () => void,
  onDeckPreview?: (deck: DeckDef, activePageId?: string) => void
): ThemeStudioController {
  let resetConfirmArmed = false;
  let backupDeck: DeckDef | null = null;
  let backupPageId = "";
  let activePresetId = "";

  const loadFxMode = (): HardwareFxMode => {
    const raw = safeStorageGet(FX_MODE_KEY) || "none";
    return raw === "scanlines" || raw === "grain" || raw === "phosphor" ? raw : "none";
  };

  const applyFxToDOM = (mode: HardwareFxMode): void => {
    const theme = getTheme();
    const effective = theme === "eink" ? "none" : mode;
    document.documentElement.setAttribute("data-fx", effective);
    const btns = document.querySelectorAll<HTMLButtonElement>(".ts-fx-btn");
    for (let i = 0; i < btns.length; i++) {
      const b = btns[i];
      const active = b.dataset.fx === mode;
      b.classList.toggle("btn-inverted", active);
      b.setAttribute("aria-pressed", active ? "true" : "false");
      b.disabled = theme === "eink" && b.dataset.fx !== "none";
    }
  };

  const setFxMode = (mode: HardwareFxMode): void => {
    safeStorageSet(FX_MODE_KEY, mode);
    applyFxToDOM(mode);
    setStatus(
      mode === "none"
        ? "Hardware FX disabled (pure flat matte default)."
        : getTheme() === "eink"
          ? `FX "${mode.toUpperCase()}" saved (suppressed in E-Ink mode).`
          : `Opt-in FX active: ${mode.toUpperCase()}.`
    );
  };

  const setShowcaseFrame = (on: boolean): void => {
    const flag = Boolean(on);
    safeStorageSet(SHOWCASE_KEY, flag ? "1" : "0");
    document.documentElement.toggleAttribute("data-showcase", flag);
    const bezel = document.getElementById("showcase-bezel-meta");
    if (bezel) bezel.classList.toggle("hidden", !flag);
    const bezelTheme = document.getElementById("showcase-bezel-theme");
    if (bezelTheme) bezelTheme.textContent = getTheme().toUpperCase();
    for (const id of ["btn-showcase-toggle", "btn-ts-showcase-frame"]) {
      const btn = document.getElementById(id);
      if (btn) {
        btn.setAttribute("aria-pressed", flag ? "true" : "false");
        btn.classList.toggle("btn-inverted", flag);
        btn.textContent = id === "btn-showcase-toggle" ? (flag ? "FRAME: ON" : "FRAME") : flag ? "EXIT FRAME" : "SHOWCASE FRAME";
      }
    }
  };

  const toggleShowcaseFrame = (): boolean => {
    const next = !document.documentElement.hasAttribute("data-showcase");
    setShowcaseFrame(next);
    return next;
  };

  const renderPassportPreview = (pack: ThemePack): void => {
    const host = document.getElementById("ts-passport-preview");
    if (!host) return;
    const base = pack.baseTheme || getTheme();
    const hex = resolveAccentHex(pack.accentPreset, pack.accentHex, base);
    const fg = computeAccentFg(hex);
    const ratio = contrastRatio(hex, fg);
    const isLight = base === "light" || base === "braun" || base === "eink";
    const bg = base === "braun" ? "#F4F4F1" : base === "light" ? "#FFFFFF" : base === "field" ? "#22221F" : base === "eink" ? "#FFFFFF" : "#0A0A0A";
    const ink = isLight ? "#111110" : "#F4F4F4";
    const border = base === "eink" ? "#000000" : isLight ? "#CFCFC9" : "#2E2E2E";
    const radiusPx = Math.round((base === "braun" ? 2 : base === "field" ? 6 : base === "eink" ? 10 : 18) * pack.cornerRadiusScale);

    host.style.background = bg;
    host.style.color = ink;
    host.style.borderColor = border;
    host.style.borderRadius = `${radiusPx}px`;
    host.innerHTML = "";

    const top = document.createElement("div");
    top.className = "ts-passport-top mono tiny";
    const serial = document.createElement("span");
    serial.textContent = `UNIT // CD-01 · ${base.toUpperCase()}`;
    serial.style.opacity = "0.7";
    const badge = document.createElement("span");
    badge.className = "ts-passport-badge";
    badge.style.background = hex;
    badge.style.color = fg;
    badge.textContent = `${ratio.toFixed(1)}:1`;
    top.appendChild(serial);
    top.appendChild(badge);

    const mid = document.createElement("div");
    mid.className = "ts-passport-mid";
    const left = document.createElement("div");
    left.className = "ts-passport-id";
    const cv = document.createElement("canvas");
    cv.width = 210;
    cv.height = 30;
    cv.className = "ts-passport-wordmark";
    const deckName = (store.state.deck?.name || "CYBERDECK").toUpperCase().replace(/[^A-Z0-9 :\-/+]/g, "").slice(0, 10) || "CYBERDECK";
    drawDotText5x7(cv, deckName, ink, "transparent", { shape: base === "braun" || base === "field" || base === "eink" ? "square" : "circle" });
    const sub = document.createElement("div");
    sub.className = "ts-passport-sub mono tiny";
    const pageCount = store.state.deck?.pages?.length || 0;
    const widgetCount = (getActivePage(store.state)?.widgets || []).length;
    sub.style.opacity = "0.72";
    sub.textContent = `${pageCount}P · ${widgetCount}T · ${(pack.dotDensity || "normal").toUpperCase()} · ${pack.cornerRadiusScale.toFixed(2)}X`;
    left.appendChild(cv);
    left.appendChild(sub);

    // Mini 6-column grid silhouette reflecting actual active page layout
    const sil = document.createElement("div");
    sil.className = "ts-passport-sil";
    sil.style.borderColor = border;
    const activeWidgets = getActivePage(store.state)?.widgets || [];
    for (const w of activeWidgets.slice(0, 10)) {
      const blk = document.createElement("span");
      blk.className = "ts-passport-cell";
      blk.style.gridColumn = `${Math.max(1, (w.col || 0) + 1)} / span ${Math.max(1, Math.min(6, w.colSpan || 1))}`;
      blk.style.gridRow = `${Math.max(1, (w.row || 0) + 1)} / span ${Math.max(1, Math.min(3, w.rowSpan || 1))}`;
      blk.style.background = w.type === "beacon" || w.type === "safety_switch" ? hex : ink;
      blk.style.opacity = w.type === "beacon" || w.type === "safety_switch" ? "0.95" : "0.28";
      blk.style.borderRadius = `${Math.max(1, Math.round(radiusPx * 0.25))}px`;
      sil.appendChild(blk);
    }

    mid.appendChild(left);
    mid.appendChild(sil);

    const bot = document.createElement("div");
    bot.className = "ts-passport-bot mono tiny";
    const swRow = document.createElement("div");
    swRow.className = "theme-swatches";
    for (const col of [bg, ink, hex]) {
      const s = document.createElement("span");
      s.className = "swatch";
      s.style.background = col;
      s.style.borderColor = border;
      swRow.appendChild(s);
    }
    const hexLbl = document.createElement("span");
    hexLbl.textContent = `${pack.name.toUpperCase()} // ${hex}`;
    hexLbl.style.opacity = "0.78";
    bot.appendChild(swRow);
    bot.appendChild(hexLbl);

    host.appendChild(top);
    host.appendChild(mid);
    host.appendChild(bot);
  };

  const renderShowcasePresets = (): void => {
    const host = document.getElementById("ts-showcase-presets");
    if (!host) return;
    host.innerHTML = "";
    for (const p of SHOWCASE_PRESETS) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "btn btn-pill" + (activePresetId === p.id ? " btn-inverted" : "");
      btn.textContent = p.label;
      btn.onclick = () => {
        playSound("click");
        if (!backupDeck && store.state.deck) {
          backupDeck = JSON.parse(JSON.stringify(store.state.deck)) as DeckDef;
          backupPageId = store.state.activePageId;
        }
        activePresetId = p.id;
        const baseDeck: DeckDef = store.state.deck
          ? (JSON.parse(JSON.stringify(store.state.deck)) as DeckDef)
          : {
              version: 2,
              name: "Cyberdeck Showcase",
              theme: getTheme(),
              clockMode: "24h",
              columns: 6,
              rows: 3,
              activePageId: "showcase",
              stickyWidgets: [],
              pages: [],
              collections: [],
              macros: [],
            };
        const existingIdx = baseDeck.pages.findIndex((pg) => pg.id === "showcase");
        const showcasePage = { id: "showcase", title: p.title, widgets: p.widgets };
        if (existingIdx >= 0) baseDeck.pages[existingIdx] = showcasePage;
        else baseDeck.pages.unshift(showcasePage);
        if (onDeckPreview) onDeckPreview(baseDeck, "showcase");
        const cur = store.state.activeThemePack || loadSavedPack();
        renderPassportPreview(cur);
        renderShowcasePresets();
        setStatus(`Previewing "${p.label}" layout (non-destructive). Click RESTORE to revert.`);
      };
      host.appendChild(btn);
    }
    if (backupDeck) {
      const restoreBtn = document.createElement("button");
      restoreBtn.type = "button";
      restoreBtn.className = "btn btn-crimson btn-pill";
      restoreBtn.textContent = "RESTORE DECK";
      restoreBtn.onclick = () => {
        if (!backupDeck) return;
        const restored = backupDeck;
        const pageId = backupPageId;
        backupDeck = null;
        backupPageId = "";
        activePresetId = "";
        if (onDeckPreview) onDeckPreview(restored, pageId);
        const cur = store.state.activeThemePack || loadSavedPack();
        renderPassportPreview(cur);
        renderShowcasePresets();
        setStatus("Original deck layout restored.");
      };
      host.appendChild(restoreBtn);
    }
  };

  const setStatus = (msg: string, isError = false): void => {
    const st = document.getElementById("ts-status");
    if (!st) return;
    st.textContent = msg;
    st.classList.toggle("is-error", isError);
  };

  const syncContrastWarning = (pack: ThemePack): void => {
    const warn = document.getElementById("ts-contrast-warn");
    if (!warn) return;
    const hex = resolveAccentHex(pack.accentPreset, pack.accentHex, pack.baseTheme || getTheme());
    const fg = computeAccentFg(hex);
    const ratio = contrastRatio(hex, fg);
    if (ratio < 4.5) {
      warn.textContent = `CONTRAST WARNING: ${hex} vs ${fg} is ${ratio.toFixed(2)}:1 (below 4.5:1 WCAG AA).`;
      warn.classList.remove("hidden");
    } else {
      warn.textContent = "";
      warn.classList.add("hidden");
    }
  };

  const loadSavedPack = (): ThemePack => {
    try {
      const raw = localStorage.getItem(THEME_PACK_KEY);
      if (raw) {
        const parsed = JSON.parse(raw);
        const res = validateThemePackLocal(parsed);
        if (res.ok && res.pack) {
          return res.pack;
        }
      }
    } catch (_e) {}
    return defaultThemePack(getTheme());
  };

  const persistPack = persistThemePack;

  const syncFormFromPack = (pack: ThemePack): void => {
    const baseSel = document.getElementById("ts-base-theme") as HTMLSelectElement | null;
    const densSel = document.getElementById("ts-dot-density") as HTMLSelectElement | null;
    const radInp = document.getElementById("ts-radius-scale") as HTMLInputElement | null;
    const radVal = document.getElementById("ts-radius-val");
    const fontInp = document.getElementById("ts-font-scale") as HTMLInputElement | null;
    const fontVal = document.getElementById("ts-font-val");
    const hexInp = document.getElementById("ts-accent-hex") as HTMLInputElement | null;

    if (baseSel) baseSel.value = pack.baseTheme;
    if (densSel) densSel.value = pack.dotDensity;
    if (radInp) radInp.value = String(pack.cornerRadiusScale);
    if (radVal) radVal.textContent = pack.cornerRadiusScale.toFixed(2) + "X";
    if (fontInp) fontInp.value = String(pack.fontScale);
    if (fontVal) fontVal.textContent = Math.round(pack.fontScale * 100) + "%";
    if (hexInp) hexInp.value = pack.accentHex;
    syncContrastWarning(pack);
    renderPassportPreview(pack);
    applyFxToDOM(loadFxMode());

    const presetsHost = document.getElementById("ts-accent-presets");
    if (presetsHost) {
      presetsHost.innerHTML = "";
      for (const p of ACCENT_PRESETS) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn btn-pill ts-preset-btn" + (pack.accentPreset === p.id ? " btn-crimson" : "");
        b.dataset.preset = p.id;
        b.setAttribute("aria-pressed", pack.accentPreset === p.id ? "true" : "false");
        const sw = document.createElement("span");
        sw.className = "swatch";
        sw.style.background = p.hex;
        const lbl = document.createElement("span");
        lbl.textContent = p.label.toUpperCase();
        b.appendChild(sw);
        b.appendChild(lbl);
        b.onclick = () => {
          playSound("click");
          const cur = store.state.activeThemePack || loadSavedPack();
          applyPack({
            ...cur,
            id: p.id.replace(/_/g, "-"),
            name: p.label,
            accentPreset: p.id,
            accentHex: p.hex,
          });
        };
        presetsHost.appendChild(b);
      }
    }
  };

  const applyPack = (pack: ThemePack, persist = true): void => {
    const res = validateThemePackLocal(pack);
    if (!res.ok || !res.pack) {
      showToast("Invalid theme pack: " + (res.error || "schema error"), "error");
      return;
    }
    const valid = res.pack;
    store.state.activeThemePack = valid;
    if (getTheme() !== valid.baseTheme) {
      onThemeBaseChange(valid.baseTheme);
    }
    applyThemePackVars(valid);
    if (persist) persistPack(valid);
    syncFormFromPack(valid);
    onRedraw();
  };

  const open = (): void => {
    const modal = document.getElementById("theme-studio-modal");
    if (!modal) return;
    resetConfirmArmed = false;
    const rb = document.getElementById("btn-ts-reset");
    if (rb) rb.textContent = "RESET";
    setStatus("");
    const cur = store.state.activeThemePack || loadSavedPack();
    store.state.activeThemePack = cur;
    syncFormFromPack(cur);
    renderShowcasePresets();
    modal.classList.remove("hidden");
    syncBackgroundInert();
  };

  const close = (): void => {
    const modal = document.getElementById("theme-studio-modal");
    resetConfirmArmed = false;
    if (modal) modal.classList.add("hidden");
    syncBackgroundInert();
  };

  const downloadAuthenticatedAsset = (urlPath: string, filename: string): void => {
    const headers: Record<string, string> = {};
    const tok = client.getToken();
    if (tok) headers["Authorization"] = "Bearer " + tok;
    fetch(urlPath, { headers })
      .then((resp) => {
        if (!resp.ok) throw new Error("HTTP " + resp.status);
        return resp.blob();
      })
      .then((blob) => {
        const objUrl = URL.createObjectURL(blob);
        const a = document.createElement("a");
        a.href = objUrl;
        a.download = filename;
        document.body.appendChild(a);
        a.click();
        document.body.removeChild(a);
        window.setTimeout(() => URL.revokeObjectURL(objUrl), 2000);
        showToast("Exported " + filename, "ok");
      })
      .catch((err) => {
        showToast("Export failed: " + String(err.message || err), "error");
      });
  };

  const initListeners = (): void => {
    const saved = loadSavedPack();
    store.state.activeThemePack = saved;
    applyThemePackVars(saved);
    applyFxToDOM(loadFxMode());
    setShowcaseFrame(safeStorageGet(SHOWCASE_KEY) === "1");

    const fxBtns = document.querySelectorAll<HTMLButtonElement>(".ts-fx-btn");
    for (let i = 0; i < fxBtns.length; i++) {
      fxBtns[i].onclick = () => {
        const mode = (fxBtns[i].dataset.fx || "none") as HardwareFxMode;
        playSound("tick");
        setFxMode(mode);
      };
    }
    const tsFrameBtn = document.getElementById("btn-ts-showcase-frame");
    if (tsFrameBtn) {
      tsFrameBtn.onclick = () => {
        playSound("click");
        toggleShowcaseFrame();
      };
    }

    const closeBtn = document.getElementById("btn-ts-close");
    if (closeBtn) closeBtn.onclick = close;

    const modal = document.getElementById("theme-studio-modal");
    if (modal) {
      modal.addEventListener("click", (ev) => {
        if (ev.target === modal) close();
      });
    }

    const baseSel = document.getElementById("ts-base-theme") as HTMLSelectElement | null;
    if (baseSel) {
      baseSel.onchange = () => {
        const cur = store.state.activeThemePack || loadSavedPack();
        applyPack({ ...cur, baseTheme: baseSel.value });
      };
    }

    const densSel = document.getElementById("ts-dot-density") as HTMLSelectElement | null;
    if (densSel) {
      densSel.onchange = () => {
        const cur = store.state.activeThemePack || loadSavedPack();
        applyPack({ ...cur, dotDensity: densSel.value });
      };
    }

    const radInp = document.getElementById("ts-radius-scale") as HTMLInputElement | null;
    if (radInp) {
      radInp.oninput = () => {
        const cur = store.state.activeThemePack || loadSavedPack();
        applyPack({ ...cur, cornerRadiusScale: Number(radInp.value) });
      };
    }

    const fontInp = document.getElementById("ts-font-scale") as HTMLInputElement | null;
    if (fontInp) {
      fontInp.oninput = () => {
        const cur = store.state.activeThemePack || loadSavedPack();
        applyPack({ ...cur, fontScale: Number(fontInp.value) });
      };
    }

    const hexInp = document.getElementById("ts-accent-hex") as HTMLInputElement | null;
    const hexApplyBtn = document.getElementById("btn-ts-apply-hex");
    if (hexApplyBtn && hexInp) {
      hexApplyBtn.onclick = () => {
        const hex = hexInp.value.trim();
        if (!isValidHexColor(hex)) {
          showToast("Hex color must match #RRGGBB", "error");
          return;
        }
        const cur = store.state.activeThemePack || loadSavedPack();
        applyPack({ ...cur, accentPreset: "custom", accentHex: hex.toUpperCase() });
      };
    }

    const exportBtn = document.getElementById("btn-ts-export");
    if (exportBtn) {
      exportBtn.onclick = () => {
        const cur = store.state.activeThemePack || loadSavedPack();
        const blob = new Blob([JSON.stringify(cur, null, 2)], { type: "application/json" });
        const url = URL.createObjectURL(blob);
        const a = document.createElement("a");
        a.href = url;
        a.download = `${cur.id || "cyberdeck"}.cyberdeck-theme.json`;
        document.body.appendChild(a);
        a.click();
        document.body.removeChild(a);
        window.setTimeout(() => URL.revokeObjectURL(url), 2000);
        showToast("Theme pack exported", "ok");
      };
    }

    const importInp = document.getElementById("ts-import-file") as HTMLInputElement | null;
    if (importInp) {
      importInp.onchange = () => {
        const f = importInp.files && importInp.files[0];
        if (!f) return;
        if (f.size > 32 * 1024) {
          showToast("Theme file exceeds 32 KiB limit", "error");
          return;
        }
        const reader = new FileReader();
        reader.onload = () => {
          try {
            const parsed = JSON.parse(String(reader.result || "{}"));
            const local = validateThemePackLocal(parsed);
            if (!local.ok || !local.pack) {
              showToast("Invalid theme file: " + (local.error || "schema error"), "error");
              return;
            }
            const candidate = local.pack;
            client.validateThemePack(candidate, (err) => {
              if (err) {
                showToast("Server rejected theme: " + err.message, "error");
                return;
              }
              applyPack(candidate);
              showToast("Imported theme: " + candidate.name, "ok");
            });
          } catch (_e) {
            showToast("Malformed JSON theme file", "error");
          }
        };
        reader.readAsText(f);
        importInp.value = "";
      };
    }

    const resetBtn = document.getElementById("btn-ts-reset");
    if (resetBtn) {
      resetBtn.onclick = () => {
        if (!resetConfirmArmed) {
          resetConfirmArmed = true;
          resetBtn.textContent = "CONFIRM RESET";
          resetBtn.classList.add("btn-crimson");
          setStatus("Click CONFIRM RESET to restore Signal Red defaults.");
          return;
        }
        resetConfirmArmed = false;
        resetBtn.textContent = "RESET";
        resetBtn.classList.remove("btn-crimson");
        const def = defaultThemePack("dark");
        applyPack(def);
        setStatus("Theme reset to Signal Red defaults.");
        showToast("Theme reset to Signal Red", "ok");
      };
    }

    const cardSvgBtn = document.getElementById("btn-export-card-svg");
    if (cardSvgBtn) {
      cardSvgBtn.onclick = () => downloadAuthenticatedAsset("/api/v1/deck/card.svg", "cyberdeck-card.svg");
    }

    const cardPngBtn = document.getElementById("btn-export-card-png");
    if (cardPngBtn) {
      cardPngBtn.onclick = () => downloadAuthenticatedAsset("/api/v1/deck/card.png", "cyberdeck-card.png");
    }

    const openBtn = document.getElementById("btn-theme-studio");
    if (openBtn) {
      openBtn.onclick = () => {
        playSound("click");
        open();
      };
    }
    const openFromMenu = document.getElementById("btn-open-theme-studio");
    if (openFromMenu) {
      openFromMenu.onclick = () => {
        playSound("click");
        open();
      };
    }
  };

  return {
    open,
    close,
    applyPack,
    loadSavedPack,
    setShowcaseFrame,
    toggleShowcaseFrame,
    setFxMode,
    initListeners,
  };
}
