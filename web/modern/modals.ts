import { CyberdeckClient } from "../runtime/client";
import { createIcon, setBtnContent } from "./icons";
import { nativeKeepScreenOn, nativeVibrate, refreshNativeBadges } from "./native-bridge";
import { AppStore, getTheme } from "./store";
import { syncVinylAnimation } from "./tiles/media-audio-tiles";
import { invalidateClockCache, renderClocks, updateLiveMeters } from "./tiles/telemetry-tiles";
import { el, showToast } from "./ui";
import { runViewTransition } from "./view-transition";

export const THEME_KEY = "cyberdeck_theme";
export const THEMES = ["dark", "light", "braun", "field", "eink"];

export const THEME_META: Array<{ id: string; label: string; desc: string; swatches: [string, string, string] }> = [
  { id: "dark", label: "DARK", desc: "Nothing OS obsidian dots", swatches: ["#0A0A0A", "#141414", "#D71921"] },
  { id: "light", label: "LIGHT", desc: "Nothing OS bone paper", swatches: ["#EFEFEC", "#FFFFFF", "#D71921"] },
  { id: "braun", label: "BRAUN", desc: "Dieter Rams sharp grid", swatches: ["#E3E4DF", "#F4F4F1", "#D71921"] },
  { id: "field", label: "FIELD", desc: "Instrument matte graphite", swatches: ["#161614", "#22221F", "#D71921"] },
  { id: "eink", label: "EINK", desc: "Zero-motion high contrast", swatches: ["#FFFFFF", "#000000", "#D71921"] },
];

export function initSavedTheme(): string {
  const rawSaved = localStorage.getItem(THEME_KEY) || "dark";
  const saved = THEMES.indexOf(rawSaved) >= 0 ? rawSaved : "dark";
  document.documentElement.setAttribute("data-theme", saved);
  return saved;
}

export function themeIconName(theme: string): string {
  if (theme === "light" || theme === "braun") return "sun";
  if (theme === "eink") return "eink";
  return "moon";
}

export interface ModalsController {
  renderThemeMenu(): void;
  toggleThemeMenu(): void;
  closeThemeMenu(opts?: { immediate?: boolean }): void;
  applyTheme(next: string): void;
  openAOD(): void;
  closeAOD(): void;
  renderApproval(): void;
  updateApprovalCountdown(): void;
  respondApproval(approved: boolean): void;
  resetArmUI(): void;
  toggleArm(): void;
  initListeners(): void;
}

export function createModalsController(store: AppStore, client: CyberdeckClient): ModalsController {
  const applyTheme = (next: string): void => {
    document.documentElement.setAttribute("data-theme", next);
    localStorage.setItem(THEME_KEY, next);
    setBtnContent(el("btn-theme"), themeIconName(next), next.toUpperCase());
    invalidateClockCache();
    renderClocks(true);
    updateLiveMeters(store);
    syncVinylAnimation(store);
    renderThemeMenu();
  };

  const closeThemeMenu = (opts?: { immediate?: boolean }): void => {
    const menu = el("theme-menu");
    if (!menu || menu.classList.contains("hidden")) return;
    runViewTransition(
      () => {
        menu.classList.add("hidden");
        el("btn-theme").setAttribute("aria-expanded", "false");
      },
      { type: "theme-menu", immediate: opts?.immediate }
    );
  };

  const renderThemeMenu = (): void => {
    const menu = el("theme-menu");
    const cur = getTheme();
    menu.innerHTML = "";
    const frag = document.createDocumentFragment();
    for (let idx = 0; idx < THEME_META.length; idx++) {
      const m = THEME_META[idx];
      const opt = document.createElement("button");
      opt.type = "button";
      opt.className = "theme-opt";
      opt.dataset.themeId = m.id;
      opt.dataset.idx = String(idx);
      opt.setAttribute("role", "menuitemradio");
      opt.setAttribute("aria-checked", m.id === cur ? "true" : "false");

      const left = document.createElement("span");
      left.className = "theme-opt-left";
      const nm = document.createElement("span");
      nm.className = "theme-opt-name";
      nm.textContent = m.label;
      const sb = document.createElement("span");
      sb.className = "theme-opt-sub";
      sb.textContent = m.desc;
      left.appendChild(nm);
      left.appendChild(sb);

      const sw = document.createElement("span");
      sw.className = "theme-swatches";
      sw.setAttribute("aria-hidden", "true");
      for (const col of m.swatches) {
        const s = document.createElement("span");
        s.className = "swatch";
        s.style.background = col;
        sw.appendChild(s);
      }

      opt.appendChild(left);
      opt.appendChild(sw);
      frag.appendChild(opt);
    }
    menu.appendChild(frag);
  };

  const toggleThemeMenu = (): void => {
    const menu = el("theme-menu");
    const open = menu.classList.contains("hidden");
    runViewTransition(
      () => {
        if (open) {
          renderThemeMenu();
          menu.classList.remove("hidden");
          el("btn-theme").setAttribute("aria-expanded", "true");
          const active =
            menu.querySelector<HTMLButtonElement>('[aria-checked="true"]') ||
            menu.querySelector<HTMLButtonElement>("button");
          if (active) active.focus();
        } else {
          menu.classList.add("hidden");
          el("btn-theme").setAttribute("aria-expanded", "false");
        }
      },
      { type: "theme-menu" }
    );
  };

  const openAOD = (): void => {
    nativeVibrate(15);
    nativeKeepScreenOn(true);
    refreshNativeBadges();
    store.state.lastFocusedBeforeAOD = document.activeElement as HTMLElement | null;
    const screen = el("oled-screen");
    runViewTransition(
      () => {
        screen.classList.remove("hidden");
        document.documentElement.classList.add("aod-open");
        document.body.classList.add("aod-open");
        screen.focus();
        renderClocks(true);
      },
      { type: "aod-toggle" }
    );
  };

  const closeAOD = (): void => {
    const screen = el("oled-screen");
    if (!screen || screen.classList.contains("hidden")) return;
    nativeKeepScreenOn(false);
    runViewTransition(
      () => {
        screen.classList.add("hidden");
        document.documentElement.classList.remove("aod-open");
        document.body.classList.remove("aod-open");
        const prev = store.state.lastFocusedBeforeAOD;
        if (prev && typeof prev.focus === "function") {
          prev.focus();
        } else {
          el("btn-oled").focus();
        }
        store.state.lastFocusedBeforeAOD = null;
      },
      { type: "aod-toggle" }
    );
  };

  const updateApprovalCountdown = (): void => {
    const cd = document.getElementById("approval-countdown");
    if (!cd || !store.state.approvalQueue.length) return;
    const head = store.state.approvalQueue[0];
    if (!head.expiresAt) {
      cd.classList.add("hidden");
      return;
    }
    const expMs = Date.parse(head.expiresAt);
    if (isNaN(expMs)) {
      cd.classList.add("hidden");
      return;
    }
    const rem = Math.max(0, Math.ceil((expMs - Date.now()) / 1000));
    cd.textContent = rem + "S";
    cd.classList.remove("hidden");
  };

  const renderApproval = (): void => {
    const banner = el("approval-banner");
    store.state.approvalQueue = store.state.approvalQueue.filter((a) => a && a.status === "pending");
    const wasHidden = banner.classList.contains("hidden");
    const shouldHide = store.state.approvalQueue.length === 0;

    const applyDom = () => {
      if (shouldHide) {
        banner.classList.add("hidden");
        return;
      }
      const head = store.state.approvalQueue[0];
      el("approval-count").textContent =
        store.state.approvalQueue.length > 1 ? `1 / ${store.state.approvalQueue.length} PENDING` : "MCP APPROVAL";
      el("approval-title").textContent = head.title;
      el("approval-detail").textContent = (head.source ? `[${head.source}] ` : "") + (head.detail || "");
      updateApprovalCountdown();
      banner.classList.remove("hidden");
    };

    if (wasHidden !== shouldHide) {
      runViewTransition(applyDom, { type: "approval-toggle" });
    } else {
      applyDom();
    }
  };

  const respondApproval = (approved: boolean): void => {
    if (!store.state.approvalQueue.length) return;
    nativeVibrate(15);
    const head = store.state.approvalQueue[0];
    const reasonInp = document.getElementById("approval-reason") as HTMLInputElement | null;
    const reason = reasonInp ? reasonInp.value.trim() : "";
    client.sendCommand("approval.respond", head.id, { approved, reason }, (err) => {
      if (err) {
        showToast("Approval failed: " + err.message, "error");
        return;
      }
      store.state.approvalQueue = store.state.approvalQueue.filter((item) => item.id !== head.id);
      if (reasonInp) reasonInp.value = "";
      renderApproval();
    });
  };

  const resetArmUI = (): void => {
    store.state.armToken = "";
    if (store.state.armTimer !== null) {
      window.clearTimeout(store.state.armTimer);
      store.state.armTimer = null;
    }
    const btn = el("btn-arm");
    setBtnContent(btn, "lock", "LOCKED");
    btn.setAttribute("aria-pressed", "false");
    btn.classList.remove("armed");
  };

  const toggleArm = (): void => {
    nativeVibrate(15);
    const btn = el("btn-arm");
    if (store.state.armToken) {
      client.requestJSON("POST", "/api/v1/interlock/lock", {}, () => {
        resetArmUI();
      });
      return;
    }
    const scope = store.state.activePageId === "ops" ? "terminal:pty" : "ops:admin";
    client.requestJSON("POST", "/api/v1/interlock/arm", { scope }, (err, _st, data) => {
      if (err || !data || !data.armToken) {
        setBtnContent(btn, "lock", "DENIED");
        window.setTimeout(() => {
          if (!store.state.armToken) setBtnContent(btn, "lock", "LOCKED");
        }, 1200);
        return;
      }
      store.state.armToken = data.armToken;
      setBtnContent(btn, "unlock", "ARMED");
      btn.setAttribute("aria-pressed", "true");
      btn.classList.add("armed");
      if (store.state.armTimer !== null) window.clearTimeout(store.state.armTimer);
      store.state.armTimer = window.setTimeout(() => {
        resetArmUI();
      }, 28000);
    });
  };

  const initListeners = (): void => {
    const menu = el("theme-menu");
    menu.addEventListener("click", (ev) => {
      const opt = (ev.target as HTMLElement).closest<HTMLButtonElement>(".theme-opt");
      if (!opt) return;
      const nextId = opt.dataset.themeId;
      if (!nextId) return;
      nativeVibrate(15);
      runViewTransition(
        () => {
          applyTheme(nextId);
          menu.classList.add("hidden");
          el("btn-theme").setAttribute("aria-expanded", "false");
          el("btn-theme").focus();
        },
        { type: "theme-switch", nextTheme: nextId }
      );
    });
    menu.addEventListener("keydown", (ev) => {
      const opt = (ev.target as HTMLElement).closest<HTMLButtonElement>('[role="menuitemradio"]');
      if (!opt) return;
      const items = menu.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]');
      if (!items.length) return;
      const idx = Number(opt.dataset.idx) || 0;
      if (ev.key === "ArrowDown") {
        ev.preventDefault();
        items[(idx + 1) % items.length].focus();
      } else if (ev.key === "ArrowUp") {
        ev.preventDefault();
        items[(idx - 1 + items.length) % items.length].focus();
      } else if (ev.key === "Escape") {
        ev.preventDefault();
        runViewTransition(
          () => {
            menu.classList.add("hidden");
            el("btn-theme").setAttribute("aria-expanded", "false");
            el("btn-theme").focus();
          },
          { type: "theme-menu" }
        );
      }
    });

    el("btn-theme").onclick = (ev) => {
      ev.stopPropagation();
      toggleThemeMenu();
    };
    document.addEventListener("click", (ev) => {
      if (!menu.classList.contains("hidden") && !menu.contains(ev.target as Node) && ev.target !== el("btn-theme")) {
        closeThemeMenu({ immediate: true });
      }
    });

    el("btn-oled").onclick = openAOD;
    el("oled-screen").onclick = closeAOD;
    el("oled-screen").onkeydown = (ev) => {
      if (ev.key === "Escape" || ev.key === "Enter" || ev.key === " ") {
        ev.preventDefault();
        closeAOD();
      }
    };
    document.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape" && !el("oled-screen").classList.contains("hidden")) {
        closeAOD();
      }
    });

    el("btn-arm").onclick = toggleArm;
    el("btn-approve").onclick = () => respondApproval(true);
    el("btn-deny").onclick = () => respondApproval(false);
    el("btn-oled").innerHTML = "";
    el("btn-oled").appendChild(createIcon("clock", 18));
  };

  return {
    renderThemeMenu,
    toggleThemeMenu,
    closeThemeMenu,
    applyTheme,
    openAOD,
    closeAOD,
    renderApproval,
    updateApprovalCountdown,
    respondApproval,
    resetArmUI,
    toggleArm,
    initListeners,
  };
}
