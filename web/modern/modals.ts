import { CyberdeckClient } from "../runtime/client";
import { safeStorageGet, safeStorageSet } from "../runtime/format";
import { AmbientController } from "./ambient";
import { createIcon, setBtnContent } from "./icons";
import { nativeKeepScreenOn, nativeVibrate, refreshNativeBadges } from "./native-bridge";
import { playSound } from "./soundpack";
import { AppStore, getTheme, setRuntimeThemePack } from "./store";
import { applyThemePackVars, persistThemePack } from "./theme-studio";
import { syncVinylAnimation } from "./tiles/media-audio-tiles";
import { invalidateClockCache, renderClocks, updateLiveMeters } from "./tiles/telemetry-tiles";
import { el, showToast, syncBackgroundInert } from "./ui";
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
  const rawSaved = safeStorageGet(THEME_KEY) || "dark";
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
  setAmbient(amb: AmbientController): void;
  setOnArmChanged(fn: () => void): void;
  setOnOpenThemeStudio(fn: () => void): void;
  setOnEvent(fn: (source: string, message: string) => void): void;
  renderThemeMenu(): void;
  toggleThemeMenu(): void;
  closeThemeMenu(opts?: { immediate?: boolean }): void;
  applyTheme(next: string): void;
  openAOD(): void;
  closeAOD(): void;
  openQRShareModal(opts?: { text?: string; file?: string }): void;
  closeQRShareModal(): void;
  updateQRShareCountdown(): void;
  renderApproval(): void;
  updateApprovalCountdown(): void;
  respondApproval(approved: boolean): void;
  resetArmUI(): void;
  toggleArm(): void;
  initListeners(): void;
}

export function createModalsController(store: AppStore, client: CyberdeckClient): ModalsController {
  let ambientCtrl: AmbientController | null = null;
  let onArmChangedCb: (() => void) | null = null;
  let onOpenThemeStudioCb: (() => void) | null = null;
  let onEventCb: ((source: string, message: string) => void) | null = null;
  let armCountdownTimer: number | null = null;
  let armExpiresAtMs = 0;
  let lastPayloadApprovalId = "";
  let payloadExpanded = false;
  let approvalHoveredOrFocused = false;
  let approveConfirmArmedId = "";
  let approvalPausedAccumMs = 0;
  let lastApprovalTickMs = 0;
  let qrMode: "text" | "file" = "text";
  let qrExpiresAtMs = 0;

  const setAmbient = (amb: AmbientController): void => {
    ambientCtrl = amb;
  };
  const setOnArmChanged = (fn: () => void): void => {
    onArmChangedCb = fn;
  };
  const setOnOpenThemeStudio = (fn: () => void): void => {
    onOpenThemeStudioCb = fn;
  };
  const setOnEvent = (fn: (source: string, message: string) => void): void => {
    onEventCb = fn;
  };

  const triggerArmPulse = (): void => {
    const pulse = document.getElementById("edge-pulse");
    if (!pulse) return;
    pulse.classList.add("is-arm-burst");
    window.setTimeout(() => {
      pulse.classList.remove("is-arm-burst");
    }, 240);
  };

  const renderArmCountdown = (): void => {
    const btn = document.getElementById("btn-arm");
    if (!btn || !store.state.armToken || !armExpiresAtMs) return;
    const rem = Math.max(0, Math.ceil((armExpiresAtMs - Date.now()) / 1000));
    const ss = String(rem).padStart(2, "0");
    setBtnContent(btn, "unlock", `ARMED // 00:${ss}`, true);
  };

  const applyTheme = (next: string): void => {
    document.documentElement.setAttribute("data-theme", next);
    safeStorageSet(THEME_KEY, next);
    if (store.state.activeThemePack) {
      store.state.activeThemePack = { ...store.state.activeThemePack, baseTheme: next };
      setRuntimeThemePack(store.state.activeThemePack);
      applyThemePackVars(store.state.activeThemePack);
      persistThemePack(store.state.activeThemePack);
    }
    setBtnContent(el("btn-theme"), themeIconName(next), next.toUpperCase(), true);
    invalidateClockCache();
    renderClocks(true);
    updateLiveMeters(store);
    syncVinylAnimation(store);
    renderThemeMenu();
    const bezelTheme = document.getElementById("showcase-bezel-theme");
    if (bezelTheme) bezelTheme.textContent = next.toUpperCase();
    if (onEventCb) onEventCb("THEME", `SWITCHED TO ${next.toUpperCase()}`);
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
    const studioOpt = document.createElement("button");
    studioOpt.type = "button";
    studioOpt.className = "theme-opt theme-studio-launch";
    studioOpt.setAttribute("role", "menuitem");
    const stLeft = document.createElement("span");
    stLeft.className = "theme-opt-left";
    const stName = document.createElement("span");
    stName.className = "theme-opt-name";
    stName.textContent = "THEME STUDIO // ACCENTS";
    const stSub = document.createElement("span");
    stSub.className = "theme-opt-sub";
    stSub.textContent = "Export .cyberdeck-theme.json & Deck Card";
    stLeft.appendChild(stName);
    stLeft.appendChild(stSub);
    studioOpt.appendChild(stLeft);
    studioOpt.appendChild(createIcon("sliders", 16));
    studioOpt.onclick = () => {
      closeThemeMenu({ immediate: true });
      if (onOpenThemeStudioCb) onOpenThemeStudioCb();
    };
    frag.appendChild(studioOpt);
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
        syncBackgroundInert();
        screen.focus();
        renderClocks(true);
        if (ambientCtrl) ambientCtrl.onOpen();
      },
      { type: "aod-toggle" }
    );
  };

  const closeAOD = (): void => {
    const screen = el("oled-screen");
    if (!screen || screen.classList.contains("hidden")) return;
    nativeKeepScreenOn(false);
    if (ambientCtrl) ambientCtrl.onClose();
    runViewTransition(
      () => {
        screen.classList.add("hidden");
        document.documentElement.classList.remove("aod-open");
        document.body.classList.remove("aod-open");
        syncBackgroundInert();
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

  const setQRMode = (mode: "text" | "file"): void => {
    qrMode = mode;
    const tTab = document.getElementById("qr-mode-text");
    const fTab = document.getElementById("qr-mode-file");
    const tGrp = document.getElementById("qr-text-group");
    const fGrp = document.getElementById("qr-file-group");
    if (tTab) {
      tTab.setAttribute("aria-selected", mode === "text" ? "true" : "false");
      tTab.classList.toggle("btn-inverted", mode === "text");
    }
    if (fTab) {
      fTab.setAttribute("aria-selected", mode === "file" ? "true" : "false");
      fTab.classList.toggle("btn-inverted", mode === "file");
    }
    if (tGrp) tGrp.classList.toggle("hidden", mode !== "text");
    if (fGrp) fGrp.classList.toggle("hidden", mode !== "file");
  };

  const populateQRFileSelect = (): void => {
    const sel = document.getElementById("qr-share-file-select") as HTMLSelectElement | null;
    if (!sel) return;
    sel.innerHTML = "";
    const files = store.state.files || [];
    const placeholder = document.createElement("option");
    placeholder.value = "";
    placeholder.textContent = files.length ? "Select a filedrop file..." : "No uploaded files yet";
    sel.appendChild(placeholder);
    for (const f of files) {
      const opt = document.createElement("option");
      opt.value = f.name;
      opt.textContent = f.name;
      sel.appendChild(opt);
    }
  };

  const clearQRPreview = (): void => {
    qrExpiresAtMs = 0;
    const img = document.getElementById("qr-share-img") as HTMLImageElement | null;
    const urlOut = document.getElementById("qr-share-url");
    const statusOut = document.getElementById("qr-share-status");
    const cd = document.getElementById("qr-share-countdown");
    const copyBtn = document.getElementById("btn-qr-copy");
    const clrBtn = document.getElementById("btn-qr-clear");
    if (img) {
      img.removeAttribute("src");
      img.classList.add("hidden");
    }
    if (urlOut) urlOut.textContent = "";
    if (statusOut) statusOut.textContent = "Ephemeral 5-minute LAN share token.";
    if (cd) cd.classList.add("hidden");
    if (copyBtn) copyBtn.classList.add("hidden");
    if (clrBtn) clrBtn.classList.add("hidden");
  };

  const updateQRShareCountdown = (): void => {
    const cd = document.getElementById("qr-share-countdown");
    if (!cd || !qrExpiresAtMs) return;
    const remSec = Math.max(0, Math.ceil((qrExpiresAtMs - Date.now()) / 1000));
    if (remSec <= 0) {
      cd.textContent = "EXPIRED";
      cd.classList.add("tag-accent");
      const statusOut = document.getElementById("qr-share-status");
      if (statusOut) statusOut.textContent = "Share token expired. Generate a new QR code.";
      return;
    }
    const mm = String(Math.floor(remSec / 60)).padStart(2, "0");
    const ss = String(remSec % 60).padStart(2, "0");
    cd.textContent = `${mm}:${ss}`;
    cd.classList.toggle("tag-accent", remSec <= 30);
    cd.classList.remove("hidden");
  };

  const closeQRShareModal = (): void => {
    const modal = document.getElementById("qr-share-modal");
    if (modal) modal.classList.add("hidden");
    syncBackgroundInert();
  };

  const openQRShareModal = (opts?: { text?: string; file?: string }): void => {
    const modal = document.getElementById("qr-share-modal");
    if (!modal) return;
    const textInp = document.getElementById("qr-share-text") as HTMLTextAreaElement | null;
    const fileInp = document.getElementById("qr-share-file") as HTMLInputElement | null;
    if (textInp && typeof opts?.text === "string") textInp.value = opts.text;
    if (fileInp && typeof opts?.file === "string") fileInp.value = opts.file;
    populateQRFileSelect();
    setQRMode(opts?.file ? "file" : "text");
    clearQRPreview();
    modal.classList.remove("hidden");
    syncBackgroundInert();

    if (opts?.text || opts?.file) {
      const genBtn = document.getElementById("btn-qr-generate");
      if (genBtn) genBtn.click();
    }
  };

  const isDestructiveApproval = (head: { toolName?: string; toolArgs?: unknown; title?: string }): boolean => {
    const tn = String(head.toolName || "").toLowerCase();
    const title = String(head.title || "").toLowerCase();
    const argsStr = (() => {
      try {
        return JSON.stringify(head.toolArgs || "").toLowerCase();
      } catch (_e) {
        return "";
      }
    })();
    if (tn.includes("bash") || tn.includes("shell") || tn.includes("exec") || tn.includes("delete") || tn.includes("write")) {
      return true;
    }
    if (argsStr.includes("git push") || argsStr.includes("rm -") || argsStr.includes("\"dryrun\":false") || title.includes("push") || title.includes("deploy")) {
      return true;
    }
    return false;
  };

  const buildApprovalSummary = (head: { toolName?: string; toolArgs?: unknown; source?: string }): string => {
    const parts: string[] = [];
    if (head.toolName) parts.push(`TOOL ${head.toolName.toUpperCase()}`);
    if (head.toolArgs && typeof head.toolArgs === "object") {
      const obj = head.toolArgs as Record<string, unknown>;
      if (typeof obj.command === "string" && obj.command.trim()) {
        parts.push(`CMD: ${obj.command.trim().slice(0, 72)}`);
      }
      if (typeof obj.branch === "string" && obj.branch.trim()) parts.push(`BRANCH: ${obj.branch}`);
      if (typeof obj.remote === "string" && obj.remote.trim()) parts.push(`REMOTE: ${obj.remote}`);
      if (typeof obj.dryRun === "boolean") parts.push(`DRY-RUN: ${obj.dryRun ? "YES" : "NO"}`);
    }
    return parts.join(" // ");
  };

  const isApprovalPaused = (): boolean => payloadExpanded || approvalHoveredOrFocused;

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
    const now = Date.now();
    if (lastApprovalTickMs > 0 && isApprovalPaused()) {
      approvalPausedAccumMs += Math.max(0, now - lastApprovalTickMs);
    }
    lastApprovalTickMs = now;
    const rem = Math.max(0, Math.ceil((expMs + approvalPausedAccumMs - now) / 1000));
    cd.textContent = isApprovalPaused() ? `${rem}S PAUSED` : `${rem}S`;
    cd.classList.remove("hidden");
  };

  const formatApprovalPayloadText = (head: { toolName?: string; toolArgs?: unknown; detail?: string }): string => {
    const hasTool = Boolean(head.toolName) || head.toolArgs !== undefined;
    if (hasTool) {
      const obj: Record<string, unknown> = {};
      if (head.toolName) obj.toolName = head.toolName;
      if (head.toolArgs !== undefined) obj.toolArgs = head.toolArgs;
      try {
        return JSON.stringify(obj, null, 2);
      } catch (_e) {
        return String(head.toolName || "") + " " + String(head.toolArgs || "");
      }
    }
    return String(head.detail || "");
  };

  const syncPayloadVisibility = (hasPayload: boolean): void => {
    const wrap = document.getElementById("approval-payload-wrap");
    const toggleBtn = document.getElementById("approval-payload-toggle");
    if (toggleBtn) {
      toggleBtn.classList.toggle("hidden", !hasPayload);
      toggleBtn.setAttribute("aria-expanded", hasPayload && payloadExpanded ? "true" : "false");
      toggleBtn.classList.toggle("btn-inverted", hasPayload && payloadExpanded);
    }
    if (wrap) {
      wrap.classList.toggle("hidden", !hasPayload || !payloadExpanded);
    }
  };

  const renderApproval = (): void => {
    const banner = el("approval-banner");
    store.state.approvalQueue = store.state.approvalQueue.filter((a) => a && a.status === "pending");
    const wasHidden = banner.classList.contains("hidden");
    const shouldHide = store.state.approvalQueue.length === 0;

    const applyDom = () => {
      if (shouldHide) {
        lastPayloadApprovalId = "";
        approveConfirmArmedId = "";
        approvalPausedAccumMs = 0;
        lastApprovalTickMs = 0;
        payloadExpanded = false;
        syncPayloadVisibility(false);
        const sumEl = document.getElementById("approval-summary");
        if (sumEl) {
          sumEl.textContent = "";
          sumEl.classList.add("hidden");
        }
        const approveBtn = document.getElementById("btn-approve");
        if (approveBtn) {
          approveBtn.textContent = "APPROVE";
          approveBtn.className = "btn btn-pill";
        }
        banner.classList.add("hidden");
        return;
      }
      const head = store.state.approvalQueue[0];
      el("approval-count").textContent =
        store.state.approvalQueue.length > 1 ? `1 / ${store.state.approvalQueue.length} PENDING` : "MCP APPROVAL";
      el("approval-title").textContent = head.title;
      el("approval-detail").textContent = (head.source ? `[${head.source}] ` : "") + (head.detail || "");

      const summaryEl = document.getElementById("approval-summary");
      const summaryText = buildApprovalSummary(head);
      if (summaryEl) {
        summaryEl.textContent = summaryText;
        summaryEl.classList.toggle("hidden", !summaryText);
      }

      const toolBadge = document.getElementById("approval-tool-badge");
      if (toolBadge) {
        if (head.toolName) {
          toolBadge.textContent = head.toolName;
          toolBadge.classList.remove("hidden");
        } else {
          toolBadge.textContent = "";
          toolBadge.classList.add("hidden");
        }
      }

      const payloadPre = document.getElementById("approval-payload-pre");
      const hasTool = Boolean(head.toolName) || head.toolArgs !== undefined;
      const hasPayload = hasTool || Boolean(head.detail);
      if (head.id !== lastPayloadApprovalId) {
        lastPayloadApprovalId = head.id;
        approveConfirmArmedId = "";
        approvalPausedAccumMs = 0;
        lastApprovalTickMs = Date.now();
        payloadExpanded = hasTool && (window.innerWidth || 1280) > 640;
      }
      const approveBtn = document.getElementById("btn-approve");
      if (approveBtn) {
        const confirming = approveConfirmArmedId === head.id;
        const destructive = isDestructiveApproval(head);
        if (confirming) {
          approveBtn.textContent = "CONFIRM APPROVE";
          approveBtn.className = "btn btn-crimson btn-pill";
        } else if (destructive && !store.state.armToken) {
          approveBtn.textContent = "APPROVE (CONFIRM)";
          approveBtn.className = "btn btn-pill";
        } else {
          approveBtn.textContent = "APPROVE";
          approveBtn.className = destructive ? "btn btn-crimson btn-pill" : "btn btn-pill";
        }
      }
      if (payloadPre) {
        payloadPre.textContent = hasPayload ? formatApprovalPayloadText(head) : "";
      }
      syncPayloadVisibility(hasPayload);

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
    const head = store.state.approvalQueue[0];
    if (approved && isDestructiveApproval(head) && !store.state.armToken && approveConfirmArmedId !== head.id) {
      approveConfirmArmedId = head.id;
      nativeVibrate(15);
      renderApproval();
      showToast("Tap CONFIRM APPROVE to authorize destructive tool call", "info", { skipNotify: true });
      return;
    }
    nativeVibrate(15);
    approveConfirmArmedId = "";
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
    const wasArmed = Boolean(store.state.armToken);
    store.state.armToken = "";
    armExpiresAtMs = 0;
    if (store.state.armTimer !== null) {
      window.clearTimeout(store.state.armTimer);
      store.state.armTimer = null;
    }
    if (armCountdownTimer !== null) {
      window.clearInterval(armCountdownTimer);
      armCountdownTimer = null;
    }
    const btn = el("btn-arm");
    setBtnContent(btn, "lock", "LOCKED", true);
    btn.setAttribute("aria-pressed", "false");
    btn.classList.remove("armed");
    if (wasArmed && onEventCb) onEventCb("LOCK", "OPS INTERLOCK LOCKED");
    if (onArmChangedCb) onArmChangedCb();
  };

  const toggleArm = (): void => {
    nativeVibrate(15);
    const btn = el("btn-arm");
    if (store.state.armToken) {
      playSound("click");
      client.requestJSON("POST", "/api/v1/interlock/lock", {}, () => {
        resetArmUI();
      });
      return;
    }
    const applyArmed = (armToken: string): void => {
      playSound("arm");
      triggerArmPulse();
      store.state.armToken = armToken;
      armExpiresAtMs = Date.now() + 28000;
      renderArmCountdown();
      btn.setAttribute("aria-pressed", "true");
      btn.classList.add("armed");
      if (onEventCb) onEventCb("ARM", "OPS INTERLOCK ARMED // 28S");
      if (onArmChangedCb) onArmChangedCb();
      if (store.state.armTimer !== null) window.clearTimeout(store.state.armTimer);
      if (armCountdownTimer !== null) window.clearInterval(armCountdownTimer);
      armCountdownTimer = window.setInterval(() => {
        if (!store.state.armToken) {
          if (armCountdownTimer !== null) {
            window.clearInterval(armCountdownTimer);
            armCountdownTimer = null;
          }
          return;
        }
        renderArmCountdown();
      }, 1000);
      store.state.armTimer = window.setTimeout(() => {
        resetArmUI();
      }, 28000);
    };
    const showDenied = (): void => {
      playSound("alert");
      setBtnContent(btn, "lock", "DENIED", true);
      window.setTimeout(() => {
        if (!store.state.armToken) setBtnContent(btn, "lock", "LOCKED", true);
      }, 1200);
    };
    client.requestJSON("POST", "/api/v1/interlock/arm", { scope: "ops:admin" }, (err, st, data) => {
      if (!err && data && data.armToken) {
        applyArmed(data.armToken);
        return;
      }
      if (st === 403 && store.state.activePageId === "ops") {
        client.requestJSON("POST", "/api/v1/interlock/arm", { scope: "terminal:pty" }, (fbErr, _fbSt, fbData) => {
          if (!fbErr && fbData && fbData.armToken) {
            applyArmed(fbData.armToken);
            return;
          }
          showDenied();
        });
        return;
      }
      showDenied();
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
    el("oled-screen").onclick = (ev) => {
      const target = ev.target as HTMLElement;
      if (target && target.closest(".oled-controls, .oled-slide-dots, .oled-action-ring")) return;
      if (ambientCtrl) ambientCtrl.revealChrome();
    };
    const oledMuteBtn = document.getElementById("btn-oled-mute");
    if (oledMuteBtn) {
      oledMuteBtn.onclick = (ev) => {
        ev.stopPropagation();
        nativeVibrate(12);
        const nextMuted = !store.state.audioState.masterMuted;
        client.sendCommand("audio.set", "master", { muted: nextMuted }, (err) => {
          if (err) {
            showToast("Mute failed: " + err.message, "error");
            return;
          }
          store.state.audioState.masterMuted = nextMuted;
          if (ambientCtrl) {
            ambientCtrl.revealChrome();
            ambientCtrl.render(true);
          }
        });
      };
    }
    const oledNextBtn = document.getElementById("btn-oled-next-track");
    if (oledNextBtn) {
      oledNextBtn.onclick = (ev) => {
        ev.stopPropagation();
        nativeVibrate(12);
        client.sendCommand("media.cmd", "Next", {}, (err) => {
          if (err) showToast("Next track failed: " + err.message, "error");
          if (ambientCtrl) ambientCtrl.revealChrome();
        });
      };
    }
    const oledApproveBtn = document.getElementById("btn-oled-approve");
    if (oledApproveBtn) {
      oledApproveBtn.onclick = (ev) => {
        ev.stopPropagation();
        respondApproval(true);
        if (ambientCtrl) {
          ambientCtrl.revealChrome();
          ambientCtrl.render(true);
        }
      };
    }
    const oledDenyBtn = document.getElementById("btn-oled-deny");
    if (oledDenyBtn) {
      oledDenyBtn.onclick = (ev) => {
        ev.stopPropagation();
        respondApproval(false);
        if (ambientCtrl) {
          ambientCtrl.revealChrome();
          ambientCtrl.render(true);
        }
      };
    }
    const oledRingWake = document.getElementById("btn-oled-ring-wake");
    if (oledRingWake) {
      oledRingWake.onclick = (ev) => {
        ev.stopPropagation();
        closeAOD();
      };
    }
    el("oled-screen").onkeydown = (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        closeAOD();
      } else if (ev.key === "Enter" || ev.key === " ") {
        if (ambientCtrl) ambientCtrl.revealChrome();
      }
    };
    document.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape" && !el("oled-screen").classList.contains("hidden")) {
        closeAOD();
      }
      if (ev.key === "Escape") {
        closeQRShareModal();
        const tsModal = document.getElementById("theme-studio-modal");
        if (tsModal) tsModal.classList.add("hidden");
        syncBackgroundInert();
      }
    });

    const qrModal = document.getElementById("qr-share-modal");
    const qrClose = document.getElementById("btn-qr-close");
    const qrGen = document.getElementById("btn-qr-generate");
    const qrCopy = document.getElementById("btn-qr-copy");
    const qrClear = document.getElementById("btn-qr-clear");
    const qrModeText = document.getElementById("qr-mode-text");
    const qrModeFile = document.getElementById("qr-mode-file");
    const qrFileSel = document.getElementById("qr-share-file-select") as HTMLSelectElement | null;
    if (qrModeText) qrModeText.onclick = () => setQRMode("text");
    if (qrModeFile) qrModeFile.onclick = () => {
      populateQRFileSelect();
      setQRMode("file");
    };
    if (qrFileSel) {
      qrFileSel.onchange = () => {
        const fileInp = document.getElementById("qr-share-file") as HTMLInputElement | null;
        if (fileInp && qrFileSel.value) fileInp.value = qrFileSel.value;
      };
    }
    if (qrClose) qrClose.onclick = closeQRShareModal;
    if (qrClear) qrClear.onclick = clearQRPreview;
    if (qrCopy) {
      qrCopy.onclick = () => {
        const urlOut = document.getElementById("qr-share-url");
        const txt = urlOut ? urlOut.textContent || "" : "";
        if (!txt) return;
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(txt).catch(() => {});
        }
        showToast("Share URL copied", "ok");
      };
    }
    if (qrModal) {
      qrModal.addEventListener("click", (ev) => {
        if (ev.target === qrModal) closeQRShareModal();
      });
    }
    if (qrGen) {
      qrGen.onclick = () => {
        const textInp = document.getElementById("qr-share-text") as HTMLTextAreaElement | null;
        const fileInp = document.getElementById("qr-share-file") as HTMLInputElement | null;
        const img = document.getElementById("qr-share-img") as HTMLImageElement | null;
        const urlOut = document.getElementById("qr-share-url");
        const statusOut = document.getElementById("qr-share-status");
        const textVal = qrMode === "text" && textInp ? textInp.value.trim() : "";
        const fileVal = qrMode === "file" && fileInp ? fileInp.value.trim() : "";
        if (!textVal && !fileVal) {
          showToast(qrMode === "file" ? "Select or enter a filedrop filename" : "Enter text or a URL to share", "error");
          return;
        }
        client.createShareQR(
          qrMode === "file" ? { file: fileVal } : { text: textVal },
          (err, _st, res) => {
            if (err || !res) {
              if (statusOut) statusOut.textContent = "Share error: " + (err?.message || "failed");
              showToast("QR share failed: " + (err?.message || "failed"), "error");
              return;
            }
            if (
              img &&
              typeof res.qrPngDataUri === "string" &&
              res.qrPngDataUri.indexOf("data:image/png;base64,") === 0
            ) {
              img.src = res.qrPngDataUri;
              img.classList.remove("hidden");
            }
            if (urlOut) urlOut.textContent = res.url;
            const parsedExp = Date.parse(String(res.expiresAt || ""));
            qrExpiresAtMs = isNaN(parsedExp) ? Date.now() + 5 * 60 * 1000 : parsedExp;
            updateQRShareCountdown();
            if (qrCopy) qrCopy.classList.remove("hidden");
            if (qrClear) qrClear.classList.remove("hidden");
            if (statusOut) statusOut.textContent = `EXPIRES: ${res.expiresAt}`;
          }
        );
      };
    }

    const approvalBanner = document.getElementById("approval-banner");
    if (approvalBanner) {
      approvalBanner.addEventListener("mouseenter", () => {
        approvalHoveredOrFocused = true;
        updateApprovalCountdown();
      });
      approvalBanner.addEventListener("mouseleave", () => {
        approvalHoveredOrFocused = false;
        updateApprovalCountdown();
      });
      approvalBanner.addEventListener("focusin", () => {
        approvalHoveredOrFocused = true;
        updateApprovalCountdown();
      });
      approvalBanner.addEventListener("focusout", () => {
        approvalHoveredOrFocused = false;
        updateApprovalCountdown();
      });
    }

    el("btn-arm").onclick = toggleArm;
    el("btn-approve").onclick = () => respondApproval(true);
    el("btn-deny").onclick = () => respondApproval(false);
    const payloadToggle = document.getElementById("approval-payload-toggle");
    if (payloadToggle) {
      setBtnContent(payloadToggle, "terminal", "PAYLOAD", true);
      payloadToggle.onclick = () => {
        payloadExpanded = !payloadExpanded;
        syncPayloadVisibility(true);
        updateApprovalCountdown();
      };
    }
    const copyPayloadBtn = document.getElementById("approval-copy-payload");
    if (copyPayloadBtn) {
      setBtnContent(copyPayloadBtn, "copy", "COPY");
      copyPayloadBtn.onclick = () => {
        const pre = document.getElementById("approval-payload-pre");
        const txt = pre ? pre.textContent || "" : "";
        if (!txt) return;
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(txt).catch(() => {});
        } else {
          try {
            const ta = document.createElement("textarea");
            ta.value = txt;
            ta.style.position = "fixed";
            ta.style.opacity = "0";
            document.body.appendChild(ta);
            ta.select();
            document.execCommand("copy");
            document.body.removeChild(ta);
          } catch (_e) {}
        }
        showToast("Copied approval payload", "ok");
      };
    }
    el("btn-oled").innerHTML = "";
    el("btn-oled").appendChild(createIcon("clock", 18));
  };

  return {
    setAmbient,
    setOnArmChanged,
    setOnOpenThemeStudio,
    setOnEvent,
    renderThemeMenu,
    toggleThemeMenu,
    closeThemeMenu,
    applyTheme,
    openAOD,
    closeAOD,
    openQRShareModal,
    closeQRShareModal,
    updateQRShareCountdown,
    renderApproval,
    updateApprovalCountdown,
    respondApproval,
    resetArmUI,
    toggleArm,
    initListeners,
  };
}
