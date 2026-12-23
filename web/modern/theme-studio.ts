import { CyberdeckClient } from "../runtime/client";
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
import { ThemePack } from "../runtime/types";
import { playSound } from "./soundpack";
import { AppStore, getTheme } from "./store";
import { showToast, syncBackgroundInert } from "./ui";

export const THEME_PACK_KEY = "cyberdeck_theme_pack";

export interface ThemeStudioController {
  open(): void;
  close(): void;
  applyPack(pack: ThemePack, persist?: boolean): void;
  loadSavedPack(): ThemePack;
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
  onRedraw: () => void
): ThemeStudioController {
  let resetConfirmArmed = false;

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
    initListeners,
  };
}
