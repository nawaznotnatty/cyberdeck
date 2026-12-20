import { CyberdeckClient, TransportKind } from "../runtime/client";
import {
  DotShape,
  drawDotClock,
  drawDotVinyl,
  drawGlyphDialClock,
  drawRadialGauge,
  drawSegmentedBar,
  drawSparkline,
  formatShortDate,
  formatTime,
} from "../runtime/dotmatrix";
import {
  AgentTileStatus,
  ApprovalPrompt,
  DeckDef,
  MAX_CHART_POINTS,
  MultiSpanWidget,
  TelemetrySnapshot,
  WireEnvelope,
  pushCappedPoint,
  sanitizeWidget,
} from "../runtime/types";
import { createDotWordmark, createIcon } from "./icons";
import { createEmptyState, showToast } from "./ui";

const TOKEN_KEY = "cyberdeck_token";
const THEME_KEY = "cyberdeck_theme";
const themes = ["dark", "light", "braun", "field", "eink"];
const themeMeta: Array<{ id: string; label: string; desc: string; swatches: [string, string, string] }> = [
  { id: "dark", label: "DARK", desc: "Nothing OS obsidian dots", swatches: ["#0A0A0A", "#141414", "#D71921"] },
  { id: "light", label: "LIGHT", desc: "Nothing OS bone paper", swatches: ["#EFEFEC", "#FFFFFF", "#D71921"] },
  { id: "braun", label: "BRAUN", desc: "Dieter Rams sharp grid", swatches: ["#E3E4DF", "#F4F4F1", "#D71921"] },
  { id: "field", label: "FIELD", desc: "Instrument matte graphite", swatches: ["#161614", "#22221F", "#D71921"] },
  { id: "eink", label: "EINK", desc: "Zero-motion high contrast", swatches: ["#FFFFFF", "#000000", "#D71921"] },
];

let deck: DeckDef | null = null;
let activePageId = "";
let telemetry: TelemetrySnapshot = { timestamp: "", cpuPercent: 0, memPercent: 0, diskPercent: 0 };
let cpuHistory: number[] = [];
let gpuHistory: number[] = [];
let agentTiles: Record<string, AgentTileStatus> = {};
let feedbackStyles: Record<string, string> = {};
let capabilities: Record<string, any> = {};
let mediaState: any = { status: "Stopped", title: "", artist: "" };
let audioState: any = { masterVolume: 0.5, masterMuted: false, apps: [] };
let notes: Array<{ id: string; text: string; createdAt: string }> = [];
let files: Array<{ name: string; size: number }> = [];
let feedData: any = { services: [], hn: [] };
let pendingApproval: ApprovalPrompt | null = null;
let armToken = "";
let armTimer: number | null = null;
let editMode = false;
let ptyWS: WebSocket | null = null;
let ptyBuffer = "";
let vinylAngle = 0;
let vinylRAF: number | null = null;
let noteDraft = "";
let cmdDraft = "";
let uploadStatus = "";
let mirrorError = "";
let lastFocusedBeforeAOD: HTMLElement | null = null;
let isUploading = false;

function el<T extends HTMLElement>(id: string): T {
  return document.getElementById(id) as T;
}

function getTheme(): string {
  return document.documentElement.getAttribute("data-theme") || "dark";
}

function getDotShape(): DotShape {
  const t = getTheme();
  return t === "eink" || t === "braun" || t === "field" ? "square" : "circle";
}

function getPalette() {
  const theme = getTheme();
  if (theme === "light") {
    return { fg: "#0A0A0A", dim: "#C8C8C0", grid: "#B8B8B0", accent: "#D71921", clockDim: "#E2E2DC" };
  }
  if (theme === "braun") {
    return { fg: "#111110", dim: "#D0D1CA", grid: "#B8B9B2", accent: "#D71921", clockDim: "#E5E6E0" };
  }
  if (theme === "field") {
    return { fg: "#F0EFEA", dim: "#34342E", grid: "#3D3D37", accent: "#D71921", clockDim: "#282824" };
  }
  if (theme === "eink") {
    return { fg: "#000000", dim: "#CFCFCF", grid: "#888888", accent: "#D71921", clockDim: "#EFEFEF" };
  }
  return { fg: "#F4F4F4", dim: "#262626", grid: "#2E2E2E", accent: "#D71921", clockDim: "#1D1D1D" };
}

function setBtnContent(btn: HTMLElement, iconName: string, label: string): void {
  btn.innerHTML = "";
  btn.appendChild(createIcon(iconName, 16));
  const txt = document.createElement("span");
  txt.textContent = label;
  btn.appendChild(txt);
}

function themeIconName(theme: string): string {
  if (theme === "light" || theme === "braun") return "sun";
  if (theme === "eink") return "eink";
  return "moon";
}

function isMediaPlaying(): boolean {
  return String(mediaState.status || "").toLowerCase() === "playing";
}

function prefersReducedMotion(): boolean {
  return Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
}

const storedToken = localStorage.getItem(TOKEN_KEY) || "";
const rawSavedTheme = localStorage.getItem(THEME_KEY) || "dark";
const savedTheme = themes.indexOf(rawSavedTheme) >= 0 ? rawSavedTheme : "dark";
document.documentElement.setAttribute("data-theme", savedTheme);

const client = new CyberdeckClient({
  token: storedToken,
  onEnvelope: handleEnvelope,
  onTransport: (kind: TransportKind) => {
    const badge = el("conn-badge");
    const dot = el("conn-dot");
    badge.textContent = kind.toUpperCase();
    dot.classList.toggle("offline", kind === "offline");
  },
  onUnauthorized: () => {
    showPairScreen();
  },
});

function showPairScreen(): void {
  el("shell").classList.add("hidden");
  el("pair-screen").classList.remove("hidden");
  client.requestJSON("GET", "/api/v1/pair/info", null, (err, _st, data) => {
    if (!err && data) {
      el("pair-host-fp").textContent =
        "HOST " + String(data.hostId || "").slice(0, 12).toUpperCase() +
        " // FP " + String(data.certFp || "").slice(0, 16).toUpperCase() +
        (data.pairingOpen ? " // PAIR OPEN" : " // PAIR CLOSED");
    }
  });
}

function showShell(): void {
  el("pair-screen").classList.add("hidden");
  el("shell").classList.remove("hidden");
}

function mountWordmarks(): void {
  const brand = el("brand-wordmark");
  brand.innerHTML = "";
  brand.appendChild(createDotWordmark("CYBERDECK", 1.35, 3.6));
  const pairBrand = el("pair-wordmark");
  pairBrand.innerHTML = "";
  pairBrand.appendChild(createDotWordmark("CYBERDECK", 1.4, 3.8));
}

function bootstrap(): void {
  mountWordmarks();
  const initialTheme = getTheme();
  setBtnContent(el("btn-theme"), themeIconName(initialTheme), initialTheme.toUpperCase());
  setBtnContent(el("btn-arm"), "lock", "LOCKED");
  el("btn-oled").innerHTML = "";
  el("btn-oled").appendChild(createIcon("clock", 18));
  el("btn-edit").innerHTML = "";
  el("btn-edit").appendChild(createIcon("edit", 18));
  el("btn-legacy").innerHTML = "";
  el("btn-legacy").appendChild(createIcon("legacy", 18));
  setBtnContent(el("btn-add-widget"), "plus", "TILE");
  setBtnContent(el("btn-save-deck"), "save", "SAVE DECK");
  setBtnContent(el("btn-close-editor"), "close", "CLOSE");

  const applyTheme = (next: string) => {
    document.documentElement.setAttribute("data-theme", next);
    localStorage.setItem(THEME_KEY, next);
    setBtnContent(el("btn-theme"), themeIconName(next), next.toUpperCase());
    renderClocks();
    updateLiveMeters();
    renderVinylOnce();
    renderThemeMenu();
  };

  const closeThemeMenu = () => {
    el("theme-menu").classList.add("hidden");
    el("btn-theme").setAttribute("aria-expanded", "false");
  };

  const renderThemeMenu = () => {
    const menu = el("theme-menu");
    const cur = getTheme();
    menu.innerHTML = "";
    themeMeta.forEach((m, idx) => {
      const opt = document.createElement("button");
      opt.type = "button";
      opt.className = "theme-opt";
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
      opt.onclick = () => {
        applyTheme(m.id);
        closeThemeMenu();
        el("btn-theme").focus();
      };
      opt.onkeydown = (ev) => {
        const items = menu.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]');
        if (ev.key === "ArrowDown") {
          ev.preventDefault();
          items[(idx + 1) % items.length].focus();
        } else if (ev.key === "ArrowUp") {
          ev.preventDefault();
          items[(idx - 1 + items.length) % items.length].focus();
        } else if (ev.key === "Escape") {
          ev.preventDefault();
          closeThemeMenu();
          el("btn-theme").focus();
        }
      };
      menu.appendChild(opt);
    });
  };
  renderThemeMenu();

  el("btn-theme").onclick = (ev) => {
    ev.stopPropagation();
    const menu = el("theme-menu");
    const open = menu.classList.contains("hidden");
    if (open) {
      renderThemeMenu();
      menu.classList.remove("hidden");
      el("btn-theme").setAttribute("aria-expanded", "true");
      const active = menu.querySelector<HTMLButtonElement>('[aria-checked="true"]') || menu.querySelector<HTMLButtonElement>("button");
      if (active) active.focus();
    } else {
      closeThemeMenu();
    }
  };
  document.addEventListener("click", (ev) => {
    const menu = el("theme-menu");
    if (!menu.classList.contains("hidden") && !menu.contains(ev.target as Node) && ev.target !== el("btn-theme")) {
      closeThemeMenu();
    }
  });

  el("btn-oled").onclick = () => {
    lastFocusedBeforeAOD = document.activeElement as HTMLElement | null;
    const screen = el("oled-screen");
    screen.classList.remove("hidden");
    document.documentElement.classList.add("aod-open");
    document.body.classList.add("aod-open");
    screen.focus();
    renderClocks();
  };
  const closeAOD = () => {
    el("oled-screen").classList.add("hidden");
    document.documentElement.classList.remove("aod-open");
    document.body.classList.remove("aod-open");
    if (lastFocusedBeforeAOD && typeof lastFocusedBeforeAOD.focus === "function") {
      lastFocusedBeforeAOD.focus();
    } else {
      el("btn-oled").focus();
    }
    lastFocusedBeforeAOD = null;
  };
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

  el("btn-legacy").onclick = () => {
    window.location.href = "/legacy/";
  };

  el("btn-edit").onclick = () => {
    editMode = !editMode;
    el("btn-edit").setAttribute("aria-pressed", editMode ? "true" : "false");
    el("btn-edit").classList.toggle("btn-edit-active", editMode);
    el("editor-panel").classList.toggle("hidden", !editMode);
    if (editMode) renderEditor();
  };
  el("btn-close-editor").onclick = () => {
    editMode = false;
    el("btn-edit").setAttribute("aria-pressed", "false");
    el("btn-edit").classList.remove("btn-edit-active");
    el("editor-panel").classList.add("hidden");
  };
  el("btn-add-widget").onclick = () => {
    if (!deck) return;
    const page = deck.pages.find((p) => p.id === activePageId) || deck.pages[0];
    page.widgets.push({
      id: "tile-" + Date.now(),
      type: "button",
      title: "NEW MACRO",
      col: 0,
      row: Math.max(0, page.rows ? page.rows - 1 : 3),
      colSpan: 1,
      rowSpan: 1,
      scope: "macros:exec",
      action: { kind: "macro", target: "media_play_pause" },
    });
    renderDeck();
    renderEditor();
  };
  el("btn-save-deck").onclick = saveDeck;

  el("btn-arm").onclick = toggleArm;
  el("btn-approve").onclick = () => respondApproval(true);
  el("btn-deny").onclick = () => respondApproval(false);
  el("btn-pair-submit").onclick = submitPairing;

  loadInitialState();
}

function submitPairing(): void {
  const nameInput = el<HTMLInputElement>("pair-name");
  const pinInput = el<HTMLInputElement>("pair-pin");
  const tokInput = el<HTMLInputElement>("pair-token");
  const submitBtn = el<HTMLButtonElement>("btn-pair-submit");
  const name = (nameInput.value || "Deck").trim();
  const pin = (pinInput.value || "").trim();
  const pairToken = (tokInput.value || "").trim();
  pinInput.removeAttribute("aria-invalid");
  tokInput.removeAttribute("aria-invalid");
  if (!pin && !pairToken) {
    pinInput.setAttribute("aria-invalid", "true");
    tokInput.setAttribute("aria-invalid", "true");
    el("pair-status").textContent = "Enter a 6-digit PIN or paste a QR pair token.";
    pinInput.focus();
    return;
  }
  if (pin && !/^\d{6}$/.test(pin)) {
    pinInput.setAttribute("aria-invalid", "true");
    el("pair-status").textContent = "PIN must be exactly 6 digits.";
    pinInput.focus();
    return;
  }
  submitBtn.disabled = true;
  el("pair-status").textContent = "Pairing...";
  client.requestJSON("POST", "/api/v1/pair/request", { deviceName: name, deviceType: "desktop", pin, pairToken }, (err, status, data) => {
    submitBtn.disabled = false;
    if (err) {
      el("pair-status").textContent = "Error: " + err.message;
      pinInput.setAttribute("aria-invalid", "true");
      pinInput.focus();
      return;
    }
    if (status === 202) {
      el("pair-status").textContent = "Pending host approval (ID: " + data.requestId + "). Approve on Loopback Admin.";
      return;
    }
    if (data && (data.legacySessionToken || data.credential)) {
      const tok = data.credential || data.legacySessionToken;
      localStorage.setItem(TOKEN_KEY, tok);
      client.setToken(tok);
      loadInitialState();
    }
  });
}

function loadInitialState(): void {
  client.requestJSON("GET", "/api/v1/deck", null, (err, _st, d) => {
    if (err || !d) {
      showPairScreen();
      return;
    }
    deck = d as DeckDef;
    activePageId = deck.activePageId || (deck.pages[0] && deck.pages[0].id) || "";
    showShell();
    client.start();
    client.requestJSON("GET", "/api/v1/capabilities", null, (cErr, _cs, cap) => {
      if (!cErr && cap && cap.providers) capabilities = cap.providers;
      renderDeck();
    });
    client.requestJSON("GET", "/api/v1/telemetry", null, (tErr, _ts, t) => {
      if (!tErr && t) {
        telemetry = t;
        cpuHistory = pushCappedPoint(cpuHistory, t.cpuPercent || 0, MAX_CHART_POINTS);
        gpuHistory = pushCappedPoint(gpuHistory, t.gpuPercent || 0, MAX_CHART_POINTS);
        updateLiveMeters();
      }
    });
    client.requestJSON("GET", "/api/v1/telemetry/history?limit=60", null, (hErr, _hs, h) => {
      if (!hErr && h && Array.isArray(h.points)) {
        cpuHistory = h.points.slice(-MAX_CHART_POINTS).map((p: any) => Number(p.cpuPercent) || 0);
        gpuHistory = h.points.slice(-MAX_CHART_POINTS).map((p: any) => Number(p.gpuPercent) || 0);
        updateLiveMeters();
      }
    });
    client.requestJSON("GET", "/api/v1/notes", null, (nErr, _ns, n) => {
      if (!nErr && n && Array.isArray(n.notes)) notes = n.notes;
    });
    client.requestJSON("GET", "/api/v1/files", null, (fErr, _fs, f) => {
      if (!fErr && f && Array.isArray(f.files)) files = f.files;
    });
    client.sendCommand("state.sync", "", {}, (sErr, s) => {
      if (!sErr && s && s.agentTiles) agentTiles = s.agentTiles;
      renderDeck();
    });
    client.sendCommand("media.state", "", {}, (mErr, m) => {
      if (!mErr && m) {
        mediaState = m;
        renderDeck();
      }
    });
    client.sendCommand("audio.state", "", {}, (aErr, a) => {
      if (!aErr && a) {
        audioState = a;
        renderDeck();
      }
    });
    client.sendCommand("feeds.fetch", "", {}, (fdErr, fd) => {
      if (!fdErr && fd) {
        feedData = fd;
        renderDeck();
      }
    });
  });
}

function handleEnvelope(env: WireEnvelope): void {
  switch (env.type) {
    case "telemetry.snapshot":
      if (env.payload) {
        telemetry = env.payload;
        cpuHistory = pushCappedPoint(cpuHistory, telemetry.cpuPercent || 0, MAX_CHART_POINTS);
        gpuHistory = pushCappedPoint(gpuHistory, telemetry.gpuPercent || 0, MAX_CHART_POINTS);
        updateLiveMeters();
      }
      break;
    case "deck.updated":
      if (env.payload) {
        deck = env.payload;
        activePageId = deck!.activePageId || activePageId;
        renderDeck();
      }
      break;
    case "agent.status":
      if (env.payload && env.payload.tileId) {
        agentTiles[env.payload.tileId] = env.payload;
        renderDeck();
      }
      break;
    case "feedback.update":
      if (env.payload && env.payload.feedbacks) {
        const map: Record<string, string> = {};
        for (const wid in env.payload.feedbacks) {
          const list = env.payload.feedbacks[wid];
          if (Array.isArray(list) && list.length > 0 && list[0].style) {
            map[wid] = String(list[0].style);
          }
        }
        feedbackStyles = map;
        renderDeck();
      }
      break;
    case "approval.request":
      if (env.payload) {
        pendingApproval = env.payload;
        renderApproval();
      }
      break;
    case "approval.resolved":
      if (pendingApproval && env.payload && env.payload.id === pendingApproval.id) {
        pendingApproval = null;
        renderApproval();
      }
      break;
    case "note.added":
      if (env.payload) {
        notes.unshift(env.payload);
        renderDeck();
      }
      break;
  }
}

function renderApproval(): void {
  const banner = el("approval-banner");
  if (!pendingApproval || pendingApproval.status !== "pending") {
    banner.classList.add("hidden");
    return;
  }
  el("approval-title").textContent = pendingApproval.title;
  el("approval-detail").textContent = pendingApproval.detail || "";
  banner.classList.remove("hidden");
}

function respondApproval(approved: boolean): void {
  if (!pendingApproval) return;
  client.sendCommand("approval.respond", pendingApproval.id, { approved }, () => {
    pendingApproval = null;
    renderApproval();
  });
}

function resetArmUI(): void {
  armToken = "";
  if (armTimer !== null) {
    window.clearTimeout(armTimer);
    armTimer = null;
  }
  const btn = el("btn-arm");
  setBtnContent(btn, "lock", "LOCKED");
  btn.setAttribute("aria-pressed", "false");
  btn.classList.remove("armed");
}

function toggleArm(): void {
  const btn = el("btn-arm");
  if (armToken) {
    client.requestJSON("POST", "/api/v1/interlock/lock", {}, () => {
      resetArmUI();
    });
    return;
  }
  const scope = activePageId === "ops" ? "terminal:pty" : "ops:admin";
  client.requestJSON("POST", "/api/v1/interlock/arm", { scope }, (err, _st, data) => {
    if (err || !data || !data.armToken) {
      setBtnContent(btn, "lock", "DENIED");
      window.setTimeout(() => {
        if (!armToken) setBtnContent(btn, "lock", "LOCKED");
      }, 1200);
      return;
    }
    armToken = data.armToken;
    setBtnContent(btn, "unlock", "ARMED");
    btn.setAttribute("aria-pressed", "true");
    btn.classList.add("armed");
    if (armTimer !== null) window.clearTimeout(armTimer);
    armTimer = window.setTimeout(() => {
      resetArmUI();
    }, 28000);
  });
}

function renderDeck(): void {
  if (!deck) return;
  const activeEl = document.activeElement as HTMLElement | null;
  const focusId = activeEl && activeEl.id ? activeEl.id : "";
  const tabs = el("page-tabs");
  tabs.innerHTML = "";
  const pages = deck.pages;
  for (let i = 0; i < pages.length; i++) {
    const p = pages[i];
    const b = document.createElement("button");
    b.type = "button";
    b.id = "tab-" + p.id;
    b.setAttribute("role", "tab");
    const isActive = p.id === activePageId;
    b.setAttribute("aria-selected", isActive ? "true" : "false");
    b.setAttribute("tabindex", isActive ? "0" : "-1");
    b.className = "btn tab-btn" + (isActive ? " active" : "");
    b.textContent = p.title;
    b.onclick = () => {
      activePageId = p.id;
      renderDeck();
      client.sendCommand("subscribe", p.id, { metrics: ["cpu", "mem", "disk", "gpu"] });
      const nextTab = document.getElementById("tab-" + p.id);
      if (nextTab) nextTab.focus();
    };
    b.onkeydown = (ev) => {
      if (ev.key !== "ArrowRight" && ev.key !== "ArrowLeft" && ev.key !== "Home" && ev.key !== "End") return;
      ev.preventDefault();
      let nextIdx = i;
      if (ev.key === "ArrowRight") nextIdx = (i + 1) % pages.length;
      else if (ev.key === "ArrowLeft") nextIdx = (i - 1 + pages.length) % pages.length;
      else if (ev.key === "Home") nextIdx = 0;
      else if (ev.key === "End") nextIdx = pages.length - 1;
      const targetPage = pages[nextIdx];
      activePageId = targetPage.id;
      renderDeck();
      const nextTab = document.getElementById("tab-" + targetPage.id);
      if (nextTab) nextTab.focus();
    };
    tabs.appendChild(b);
  }

  const page = deck.pages.find((p) => p.id === activePageId) || deck.pages[0];
  const grid = el("deck-grid");
  grid.innerHTML = "";
  const rawWidgets: any[] = [...(deck.stickyWidgets || []), ...(page.widgets || [])];
  for (const raw of rawWidgets) {
    const w = sanitizeWidget(raw);
    grid.appendChild(buildTile(w));
  }
  renderClocks();
  updateLiveMeters();
  syncVinylAnimation();
  if (focusId) {
    const restore = document.getElementById(focusId);
    if (restore && typeof restore.focus === "function" && !restore.id.startsWith("tab-")) {
      restore.focus();
    }
  }
}

function buildTile(w: MultiSpanWidget): HTMLElement {
  // Single-surface Nothing OS Quick-Setting Action Tiles (zero double-box nesting).
  if (w.type === "button" || w.type === "toggle") {
    const isMuteToggle = w.type === "toggle";
    const isActiveDanger = isMuteToggle && Boolean(audioState.masterMuted);
    const isPlayAction = w.action && w.action.target === "media_play_pause";
    const isPlayingNow = Boolean(isPlayAction && isMediaPlaying());
    const iconName = isMuteToggle
      ? (audioState.masterMuted ? "mute" : "volume")
      : isPlayAction
        ? (isMediaPlaying() ? "pause" : "play")
        : "play";
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "tile-qs" + (isActiveDanger ? " qs-danger" : isPlayingNow ? " qs-active" : "");
    btn.dataset.id = w.id;
    btn.dataset.type = w.type;
    btn.style.gridColumn = `${w.col + 1} / span ${w.colSpan}`;
    btn.style.gridRow = `${w.row + 1} / span ${w.rowSpan}`;
    if (isMuteToggle) btn.setAttribute("aria-pressed", audioState.masterMuted ? "true" : "false");
    const statusDot = document.createElement("span");
    statusDot.className = "tile-qs-dot";
    statusDot.setAttribute("aria-hidden", "true");
    btn.appendChild(statusDot);
    btn.appendChild(createIcon(iconName, 26));
    const lbl = document.createElement("span");
    lbl.textContent = isMuteToggle && audioState.masterMuted ? "MUTED" : w.title;
    btn.appendChild(lbl);
    btn.onclick = () => {
      if (w.action && w.action.kind === "macro") {
        client.sendCommand("macro.exec", w.action.target, {}, (err) => {
          if (err) showToast("Action failed: " + err.message, "error");
          else showToast(w.title + " sent", "ok");
        });
      }
    };
    return btn;
  }

  const card = document.createElement("section");
  const fb = feedbackStyles[w.id] || "";
  const isAlert = fb === "alert";
  card.className = "tile" + (w.sticky ? " sticky" : "") + (isAlert ? " alert" : "");
  card.dataset.id = w.id;
  card.dataset.type = w.type;
  card.style.gridColumn = `${w.col + 1} / span ${w.colSpan}`;
  card.style.gridRow = `${w.row + 1} / span ${w.rowSpan}`;

  // Radial gauge tiles carry their own tucked label inside the 270-deg arc opening.
  if (w.type !== "gauge") {
    const head = document.createElement("div");
    head.className = "tile-head";
    const title = document.createElement("span");
    title.textContent = w.title;
    head.appendChild(title);

    const badges = document.createElement("span");
    badges.className = "tile-head-badges";
    if (isAlert) {
      const at = document.createElement("span");
      at.className = "tile-alert-tag";
      at.textContent = "ALERT";
      badges.appendChild(at);
    }
    if (w.sticky) {
      const pin = document.createElement("span");
      pin.className = "tile-pin";
      pin.textContent = "PIN";
      badges.appendChild(pin);
    }
    if (badges.childNodes.length) head.appendChild(badges);
    card.appendChild(head);
  }

  const body = document.createElement("div");
  const topAnchored = w.type === "feed" || w.type === "notes" || w.type === "files" || w.type === "mixer";
  body.className = "tile-body" + (topAnchored ? " tile-body-top" : "");

  switch (w.type) {
    case "clock": {
      const c = document.createElement("canvas");
      c.className = "clock-canvas";
      c.width = 300;
      c.height = 76;
      c.dataset.role = "clock-canvas";
      const meta = document.createElement("div");
      meta.className = "clock-meta";
      const dateSpan = document.createElement("span");
      dateSpan.dataset.role = "clock-date";
      dateSpan.textContent = formatShortDate(new Date());
      const fmtSpan = document.createElement("span");
      fmtSpan.textContent = "24H // N-DOT";
      meta.appendChild(dateSpan);
      meta.appendChild(fmtSpan);
      body.appendChild(c);
      body.appendChild(meta);
      break;
    }
    case "sparkline": {
      const metric = String(w.config?.metric || "cpu");
      const pts = metric === "gpu" ? gpuHistory : cpuHistory;
      const cur = metric === "gpu" ? telemetry.gpuPercent || 0 : telemetry.cpuPercent || 0;
      const peak = pts.length ? Math.round(Math.max(...pts)) : Math.round(cur);
      const topRow = document.createElement("div");
      topRow.className = "spark-head-row";
      const val = document.createElement("div");
      val.className = "tile-val";
      val.id = "val-" + w.id;
      val.textContent = Math.round(cur) + "%";
      const pk = document.createElement("span");
      pk.className = "mono spark-peak";
      pk.id = "peak-" + w.id;
      pk.textContent = "PEAK " + peak + "%";
      topRow.appendChild(val);
      topRow.appendChild(pk);
      const c = document.createElement("canvas");
      c.className = "spark-canvas";
      c.width = 340;
      c.height = 68;
      c.id = "spark-" + w.id;
      body.appendChild(topRow);
      body.appendChild(c);
      break;
    }
    case "gauge": {
      const metric = String(w.config?.metric || "mem");
      const wrap = document.createElement("div");
      wrap.className = "gauge-wrap";
      const c = document.createElement("canvas");
      c.className = "gauge-canvas";
      c.width = 180;
      c.height = 160;
      c.id = "gauge-canvas-" + w.id;
      c.setAttribute("role", "meter");
      c.setAttribute("aria-valuemin", "0");
      c.setAttribute("aria-valuemax", "100");
      c.setAttribute("aria-label", w.title);
      wrap.appendChild(c);
      body.appendChild(wrap);
      card.dataset.metric = metric;
      break;
    }
    case "agent_status": {
      const st = agentTiles[w.id] || {
        state: String(w.config?.state || "idle"),
        progress: 0,
        message: String(w.config?.message || "Ready"),
        badge: "",
      };
      const isHot = st.state === "blocked" || st.state === "error";
      const isRun = st.state === "running";
      if (isHot) card.classList.add("alert");
      const sRow = document.createElement("div");
      sRow.className = "agent-state-row";
      const dot = document.createElement("span");
      dot.className = "live-dot" + (isHot ? " pulse" : isRun ? " pulse" : " idle");
      dot.setAttribute("aria-hidden", "true");
      const sLine = document.createElement("div");
      sLine.className = "tile-val tile-val-sm";
      sLine.textContent = st.state.toUpperCase();
      sRow.appendChild(dot);
      sRow.appendChild(sLine);
      if (st.badge) {
        const bg = document.createElement("span");
        bg.className = "mono agent-badge-text" + (isHot ? " hot" : "");
        bg.textContent = "// " + st.badge;
        sRow.appendChild(bg);
      }
      const msg = document.createElement("div");
      msg.className = "mono tiny muted agent-msg";
      msg.textContent = st.message || "";
      const bar = document.createElement("canvas");
      bar.className = "agent-seg-canvas";
      bar.width = 360;
      bar.height = 18;
      bar.dataset.role = "agent-bar";
      bar.dataset.progress = String(Math.max(0, Math.min(100, st.progress || 0)));
      bar.dataset.critical = isHot ? "1" : "0";
      body.appendChild(sRow);
      body.appendChild(msg);
      body.appendChild(bar);
      break;
    }
    case "media": {
      const playing = isMediaPlaying();
      const top = document.createElement("div");
      top.className = "media-top";
      const vinyl = document.createElement("canvas");
      vinyl.className = "vinyl-canvas";
      vinyl.width = 104;
      vinyl.height = 104;
      vinyl.dataset.role = "vinyl-canvas";
      const meta = document.createElement("div");
      meta.className = "media-meta";
      const t = document.createElement("div");
      t.className = "media-title";
      t.textContent = mediaState.title || "No Active Media";
      const a = document.createElement("div");
      a.className = "mono tiny muted";
      a.textContent = mediaState.artist || mediaState.status || "Stopped";
      meta.appendChild(t);
      meta.appendChild(a);
      top.appendChild(vinyl);
      top.appendChild(meta);

      const row = document.createElement("div");
      row.className = "media-controls";
      const ctrls: Array<[string, string, string]> = [
        ["prev", "Previous", "Previous track"],
        [playing ? "pause" : "play", "PlayPause", playing ? "Pause" : "Play"],
        ["next", "Next", "Next track"],
      ];
      for (const [icon, cmd, aria] of ctrls) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn btn-circle" + (cmd === "PlayPause" ? " btn-crimson" : "");
        b.setAttribute("aria-label", aria);
        b.appendChild(createIcon(icon, 18));
        b.onclick = () => client.sendCommand("media.cmd", cmd, {}, (err, st) => {
          if (err) {
            showToast("Media failed: " + err.message, "error");
            return;
          }
          if (st) {
            mediaState = st;
            renderDeck();
          }
        });
        row.appendChild(b);
      }
      body.appendChild(top);
      body.appendChild(row);
      break;
    }
    case "fader": {
      const row = document.createElement("div");
      row.className = "fader-row";
      const slider = document.createElement("input");
      slider.type = "range";
      slider.min = "0";
      slider.max = "100";
      slider.setAttribute("aria-label", "Master volume");
      slider.value = String(Math.round((audioState.masterVolume || 0) * 100));
      const read = document.createElement("span");
      read.className = "mono fader-read";
      read.textContent = slider.value + "%";
      slider.oninput = () => {
        read.textContent = slider.value + "%";
      };
      slider.onchange = () => {
        client.sendCommand("audio.set", "master", { volume: Number(slider.value) / 100 }, (err) => {
          if (err) showToast("Volume failed: " + err.message, "error");
        });
      };
      const muteBtn = document.createElement("button");
      muteBtn.type = "button";
      muteBtn.className = "btn btn-pill" + (audioState.masterMuted ? " btn-crimson" : "");
      muteBtn.setAttribute("aria-pressed", audioState.masterMuted ? "true" : "false");
      setBtnContent(muteBtn, audioState.masterMuted ? "mute" : "volume", audioState.masterMuted ? "MUTED" : "MUTE");
      muteBtn.onclick = () => {
        const next = !audioState.masterMuted;
        client.sendCommand("audio.set", "master", { muted: next }, (err) => {
          if (err) {
            showToast("Mute failed: " + err.message, "error");
            return;
          }
          audioState.masterMuted = next;
          renderDeck();
        });
      };
      row.appendChild(slider);
      row.appendChild(read);
      row.appendChild(muteBtn);
      body.appendChild(row);
      break;
    }
    case "mixer": {
      const list = document.createElement("div");
      list.className = "list-tight";
      const apps: any[] = audioState.apps || [];
      if (!apps.length) {
        list.appendChild(createEmptyState(capabilities.audio?.available ? "No active per-app audio streams." : "Audio backend offline (check --doctor)."));
      } else {
        for (const app of apps) {
          const row = document.createElement("div");
          row.className = "fader-row";
          const lbl = document.createElement("span");
          lbl.className = "mono tiny mixer-label";
          lbl.textContent = String(app.name || app.id).slice(0, 18);
          const sl = document.createElement("input");
          sl.type = "range";
          sl.min = "0";
          sl.max = "100";
          sl.setAttribute("aria-label", String(app.name || app.id) + " volume");
          sl.value = String(Math.round((app.volume || 0) * 100));
          const read = document.createElement("span");
          read.className = "mono fader-read tiny";
          read.textContent = sl.value + "%";
          sl.oninput = () => { read.textContent = sl.value + "%"; };
          sl.onchange = () => client.sendCommand("audio.set", String(app.id), { volume: Number(sl.value) / 100 });
          row.appendChild(lbl);
          row.appendChild(sl);
          row.appendChild(read);
          list.appendChild(row);
        }
      }
      body.appendChild(list);
      break;
    }
    case "touchpad": {
      const pad = document.createElement("div");
      pad.className = "touchpad-box";
      const cross = document.createElement("div");
      cross.className = "crimson-dot";
      cross.setAttribute("aria-hidden", "true");
      const hint = document.createElement("span");
      hint.textContent = capabilities.input?.available ? "DRAG POINTER // TAP CLICK" : "INPUT OFFLINE (SEE --doctor)";
      pad.appendChild(cross);
      pad.appendChild(hint);
      let lx = 0;
      let ly = 0;
      let down = false;
      pad.onpointerdown = (ev) => {
        down = true;
        lx = ev.clientX;
        ly = ev.clientY;
        try { pad.setPointerCapture(ev.pointerId); } catch (_e) {}
      };
      pad.onpointermove = (ev) => {
        if (!down) return;
        const dx = Math.round(ev.clientX - lx);
        const dy = Math.round(ev.clientY - ly);
        lx = ev.clientX;
        ly = ev.clientY;
        if (dx || dy) client.sendCommand("input.pointer", "", { kind: "move", dx, dy });
      };
      const release = () => { down = false; };
      pad.onpointerup = release;
      pad.onpointercancel = release;
      const clicks = document.createElement("div");
      clicks.className = "media-controls";
      for (const btn of ["left", "right"]) {
        const cb = document.createElement("button");
        cb.type = "button";
        cb.className = "btn btn-pill btn-rect";
        cb.textContent = btn.toUpperCase() + " CLICK";
        cb.onclick = () => client.sendCommand("input.pointer", "", { kind: "click", button: btn });
        clicks.appendChild(cb);
      }
      body.appendChild(pad);
      body.appendChild(clicks);
      break;
    }
    case "mirror": {
      const placeholder = document.createElement("div");
      placeholder.className = "touchpad-box";
      placeholder.style.minHeight = "128px";
      placeholder.appendChild(createIcon("mirror", 28));
      const pTxt = document.createElement("span");
      pTxt.textContent = mirrorError || "MIRROR STANDBY // PRESS START";
      placeholder.appendChild(pTxt);
      const img = document.createElement("img");
      img.className = "mirror-img hidden";
      img.alt = "Desktop mirror";
      const ctrl = document.createElement("button");
      ctrl.type = "button";
      ctrl.className = "btn btn-pill";
      ctrl.textContent = "START MJPEG STREAM";
      let streaming = false;
      const stopMirror = (errMsg?: string) => {
        streaming = false;
        img.removeAttribute("src");
        img.classList.add("hidden");
        placeholder.classList.remove("hidden");
        pTxt.textContent = errMsg || "MIRROR STANDBY // PRESS START";
        ctrl.className = "btn btn-pill";
        ctrl.textContent = "START MJPEG STREAM";
      };
      img.onerror = () => {
        if (!streaming) return;
        mirrorError = "STREAM UNAVAILABLE // CHECK mirror:view SCOPE OR --doctor";
        stopMirror(mirrorError);
        showToast("Mirror stream unavailable", "error");
      };
      ctrl.onclick = () => {
        if (!streaming) {
          streaming = true;
          mirrorError = "";
          placeholder.classList.add("hidden");
          img.classList.remove("hidden");
          img.src = "/api/v1/mirror/stream" + client.authQuery() + (client.authQuery() ? "&" : "?") + "w=800&fps=4";
          ctrl.className = "btn btn-pill btn-crimson";
          ctrl.textContent = "STOP STREAM";
        } else {
          stopMirror();
        }
      };
      body.appendChild(placeholder);
      body.appendChild(img);
      body.appendChild(ctrl);
      break;
    }
    case "terminal": {
      const wrap = document.createElement("div");
      wrap.className = "pty-shell-wrap";
      const chrome = document.createElement("div");
      chrome.className = "pty-chrome";
      const cLeft = document.createElement("span");
      cLeft.className = "pty-chrome-left";
      const cDot = document.createElement("span");
      cDot.className = "live-dot" + (ptyWS ? " pulse" : " idle");
      cLeft.appendChild(cDot);
      const cTxt = document.createElement("span");
      cTxt.textContent = ptyWS ? "PTY // CONNECTED" : "PTY // STANDBY";
      cLeft.appendChild(cTxt);
      chrome.appendChild(cLeft);
      chrome.appendChild(createIcon("terminal", 14));
      const out = document.createElement("pre");
      out.className = "pty-out";
      out.textContent = ptyBuffer || "Switch LOCKED -> ARMED (top bar), then CONNECT PTY.\n";
      wrap.appendChild(chrome);
      wrap.appendChild(out);

      const row = document.createElement("div");
      row.className = "fader-row";
      const inp = document.createElement("input");
      inp.id = "pty-cmd-input";
      inp.className = "input mono";
      inp.placeholder = "command...";
      inp.value = cmdDraft;
      inp.setAttribute("aria-label", "Terminal command");
      inp.oninput = () => { cmdDraft = inp.value; };
      inp.onkeydown = (ev) => {
        if (ev.key === "Enter" && ptyWS && ptyWS.readyState === 1) {
          ptyWS.send(JSON.stringify({ type: "pty.data", data: inp.value + "\n" }));
          cmdDraft = "";
          inp.value = "";
        }
      };
      const conn = document.createElement("button");
      conn.type = "button";
      conn.className = "btn btn-crimson btn-pill";
      conn.textContent = ptyWS ? "DISCONNECT" : "CONNECT PTY";
      conn.onclick = () => {
        if (ptyWS) {
          ptyWS.close();
          ptyWS = null;
          renderDeck();
          return;
        }
        if (!armToken) {
          out.textContent += "[ERROR] Switch LOCKED -> ARMED first.\n";
          return;
        }
        const proto = window.location.protocol === "https:" ? "wss://" : "ws://";
        const url = proto + window.location.host + "/api/v1/pty/ws?token=" + encodeURIComponent(client.getToken()) + "&armToken=" + encodeURIComponent(armToken);
        resetArmUI();
        ptyWS = new WebSocket(url);
        ptyWS.onmessage = (ev) => {
          try {
            const msg = JSON.parse(String(ev.data));
            if (msg.type === "pty.data") {
              ptyBuffer = (ptyBuffer + String(msg.payload)).slice(-8000);
              out.textContent = ptyBuffer;
              out.scrollTop = out.scrollHeight;
            }
          } catch (_e) {}
        };
        ptyWS.onclose = () => { ptyWS = null; renderDeck(); };
        conn.textContent = "DISCONNECT";
      };
      row.appendChild(inp);
      row.appendChild(conn);
      body.appendChild(wrap);
      body.appendChild(row);
      break;
    }
    case "feed": {
      const list = document.createElement("div");
      list.className = "list-tight";
      const svcs: any[] = feedData.services || [];
      for (const s of svcs) {
        const row = document.createElement("div");
        row.className = "list-row";
        const left = document.createElement("span");
        left.className = "list-row-left";
        const d = document.createElement("span");
        d.className = "list-dot" + (s.up ? "" : " down");
        d.setAttribute("aria-hidden", "true");
        const nameSpan = document.createElement("span");
        nameSpan.className = "list-row-name";
        nameSpan.textContent = String(s.name || "");
        left.appendChild(d);
        left.appendChild(nameSpan);
        const stSpan = document.createElement("span");
        stSpan.className = "list-row-status";
        stSpan.style.color = s.up ? "var(--fg)" : "var(--accent)";
        stSpan.textContent = (s.up ? "UP" : "DOWN") + " " + String(Number(s.latencyMs) || 0) + "ms";
        row.appendChild(left);
        row.appendChild(stSpan);
        list.appendChild(row);
      }
      const hn: any[] = feedData.hn || [];
      for (const item of hn.slice(0, 4)) {
        const row = document.createElement("div");
        row.className = "list-row";
        const left = document.createElement("span");
        left.className = "list-row-left";
        const d = document.createElement("span");
        d.className = "list-dot muted-dot";
        d.setAttribute("aria-hidden", "true");
        const t = document.createElement("span");
        t.className = "list-row-name";
        t.textContent = String(item.title || "");
        left.appendChild(d);
        left.appendChild(t);
        row.appendChild(left);
        list.appendChild(row);
      }
      if (!svcs.length && !hn.length) {
        list.appendChild(createEmptyState("Awaiting radar probes & feed sync..."));
      }
      body.appendChild(list);
      break;
    }
    case "notes": {
      const form = document.createElement("div");
      form.className = "fader-row";
      const inp = document.createElement("input");
      inp.id = "note-draft-input";
      inp.className = "input mono";
      inp.placeholder = "Quick note...";
      inp.value = noteDraft;
      inp.setAttribute("aria-label", "Quick note");
      inp.oninput = () => { noteDraft = inp.value; };
      const save = document.createElement("button");
      save.type = "button";
      save.className = "btn btn-pill";
      setBtnContent(save, "plus", "ADD");
      const submitNote = () => {
        const text = inp.value.trim();
        if (!text) {
          inp.setAttribute("aria-invalid", "true");
          inp.focus();
          return;
        }
        inp.removeAttribute("aria-invalid");
        save.disabled = true;
        client.sendCommand("note.create", "", { text }, (err) => {
          save.disabled = false;
          if (err) {
            showToast("Note failed: " + err.message, "error");
            return;
          }
          noteDraft = "";
          inp.value = "";
          showToast("Note saved", "ok");
        });
      };
      save.onclick = submitNote;
      inp.onkeydown = (ev) => { if (ev.key === "Enter") submitNote(); };
      form.appendChild(inp);
      form.appendChild(save);
      const list = document.createElement("div");
      list.className = "list-tight";
      if (!notes.length) {
        list.appendChild(createEmptyState("No notes yet — add one above."));
      } else {
        for (const n of notes.slice(0, 5)) {
          const r = document.createElement("div");
          r.className = "list-row";
          const left = document.createElement("span");
          left.className = "list-row-left";
          const d = document.createElement("span");
          d.className = "list-dot muted-dot";
          d.setAttribute("aria-hidden", "true");
          const txt = document.createElement("span");
          txt.className = "list-row-name";
          txt.textContent = n.text;
          left.appendChild(d);
          left.appendChild(txt);
          r.appendChild(left);
          list.appendChild(r);
        }
      }
      body.appendChild(form);
      body.appendChild(list);
      break;
    }
    case "files": {
      const upLabel = document.createElement("label");
      upLabel.className = "btn btn-pill file-upload-btn";
      upLabel.appendChild(createIcon("upload", 15));
      const uTxt = document.createElement("span");
      uTxt.textContent = isUploading ? "UPLOADING..." : "UPLOAD FILE";
      upLabel.appendChild(uTxt);
      const up = document.createElement("input");
      up.type = "file";
      up.className = "file-overlay";
      up.disabled = isUploading;
      up.setAttribute("aria-label", "Upload file to Cyberdeck drop folder");
      up.onchange = () => {
        if (!up.files || !up.files[0]) return;
        const chosen = up.files[0];
        isUploading = true;
        uploadStatus = "Uploading " + chosen.name + "...";
        renderDeck();
        const fd = new FormData();
        fd.append("file", chosen);
        fetch("/api/v1/files/upload", {
          method: "POST",
          headers: client.getToken() ? { Authorization: "Bearer " + client.getToken() } : {},
          body: fd,
        })
          .then(async (res) => {
            if (!res.ok) {
              let detail = "HTTP " + res.status;
              try {
                const j = await res.json();
                if (j && j.error) detail = String(j.error);
              } catch (_e) {}
              throw new Error(detail);
            }
            isUploading = false;
            uploadStatus = "";
            showToast("Uploaded " + chosen.name, "ok");
            client.requestJSON("GET", "/api/v1/files", null, (_e, _s, d) => {
              if (d && Array.isArray(d.files)) files = d.files;
              renderDeck();
            });
          })
          .catch((err) => {
            isUploading = false;
            uploadStatus = "Upload failed: " + String(err && err.message ? err.message : "network error");
            showToast(uploadStatus, "error");
            renderDeck();
          });
      };
      upLabel.appendChild(up);
      const list = document.createElement("div");
      list.className = "list-tight";
      if (uploadStatus) {
        const st = document.createElement("div");
        st.className = "mono tiny muted";
        st.setAttribute("role", "status");
        st.textContent = uploadStatus;
        list.appendChild(st);
      }
      if (!files.length) {
        list.appendChild(createEmptyState("No dropped files yet."));
      } else {
        for (const f of files.slice(0, 4)) {
          const a = document.createElement("a");
          a.href = "/api/v1/files/download/" + encodeURIComponent(f.name) + client.authQuery();
          a.className = "mono tiny list-link";
          a.appendChild(createIcon("file", 13));
          const fn = document.createElement("span");
          fn.className = "list-row-name";
          fn.textContent = f.name + " (" + Math.ceil(f.size / 1024) + "KB)";
          a.appendChild(fn);
          list.appendChild(a);
        }
      }
      body.appendChild(upLabel);
      body.appendChild(list);
      break;
    }
    default: {
      const fbBox = document.createElement("div");
      fbBox.className = "mono tiny muted";
      fbBox.textContent = "Unsupported tile type (" + w.type + ")";
      body.appendChild(fbBox);
    }
  }

  card.appendChild(body);
  return card;
}

function updateLiveMeters(): void {
  if (!deck) return;
  const page = deck.pages.find((p) => p.id === activePageId) || deck.pages[0];
  const all = [...(deck.stickyWidgets || []), ...(page.widgets || [])];
  const pal = getPalette();
  const shape = getDotShape();

  for (const raw of all) {
    const w = sanitizeWidget(raw);
    if (w.type === "sparkline") {
      const metric = String(w.config?.metric || "cpu");
      const val = metric === "gpu" ? telemetry.gpuPercent || 0 : telemetry.cpuPercent || 0;
      const pts = metric === "gpu" ? gpuHistory : cpuHistory;
      const peak = pts.length ? Math.round(Math.max(...pts)) : Math.round(val);
      const ve = document.getElementById("val-" + w.id);
      if (ve) ve.textContent = Math.round(val) + "%";
      const pe = document.getElementById("peak-" + w.id);
      if (pe) pe.textContent = "PEAK " + peak + "%";
      const cv = document.getElementById("spark-" + w.id) as HTMLCanvasElement | null;
      if (cv) drawSparkline(cv, pts, pal.fg, pal.accent, 80, pal.grid, shape);
    } else if (w.type === "gauge") {
      const metric = String(w.config?.metric || "mem");
      let val = 0;
      if (metric === "mem") val = telemetry.memPercent || 0;
      else if (metric === "disk") val = telemetry.diskPercent || 0;
      else if (metric === "gpu") val = telemetry.gpuPercent || 0;
      else val = telemetry.cpuPercent || 0;
      const cv = document.getElementById("gauge-canvas-" + w.id) as HTMLCanvasElement | null;
      if (cv) {
        const shortLabel = metric === "mem" ? "MEM" : metric === "disk" ? "DSK" : metric.toUpperCase();
        drawRadialGauge(cv, val, pal.fg, pal.dim, pal.accent, 85, shape, shortLabel);
        cv.setAttribute("aria-valuenow", String(Math.round(val)));
        cardAlertSync(w.id, Math.round(val) >= 85);
      }
    }
  }

  const bars = document.querySelectorAll<HTMLCanvasElement>('canvas[data-role="agent-bar"]');
  for (let i = 0; i < bars.length; i++) {
    const b = bars[i];
    drawSegmentedBar(
      b,
      Number(b.dataset.progress) || 0,
      pal.fg,
      pal.dim,
      pal.accent,
      b.dataset.critical === "1",
      20,
      shape
    );
  }
}

function cardAlertSync(widgetId: string, hot: boolean): void {
  const elCard = document.querySelector(`.tile[data-id="${widgetId}"]`);
  if (elCard) elCard.classList.toggle("alert", hot);
}

function renderClocks(): void {
  const now = new Date();
  const pal = getPalette();
  const shape = getDotShape();
  const timeStr = formatTime(now, false);
  const dateStr = formatShortDate(now);
  const colonCol = getTheme() === "eink" ? pal.fg : (now.getSeconds() % 2 === 0 ? pal.accent : pal.fg);

  const canvases = document.querySelectorAll<HTMLCanvasElement>('canvas[data-role="clock-canvas"]');
  for (let i = 0; i < canvases.length; i++) {
    drawDotClock(canvases[i], timeStr, pal.fg, "transparent", { shape, colonColor: colonCol });
  }
  const dates = document.querySelectorAll<HTMLElement>('[data-role="clock-date"]');
  for (let i = 0; i < dates.length; i++) {
    dates[i].textContent = dateStr;
  }

  const oled = document.getElementById("oled-clock") as HTMLCanvasElement | null;
  if (oled && !el("oled-screen").classList.contains("hidden")) {
    drawGlyphDialClock(oled, now, "#F4F4F4", "#1F1F1F", "#D71921");
  }
}

function renderVinylOnce(): void {
  const pal = getPalette();
  const playing = isMediaPlaying();
  const discs = document.querySelectorAll<HTMLCanvasElement>('canvas[data-role="vinyl-canvas"]');
  for (let i = 0; i < discs.length; i++) {
    drawDotVinyl(discs[i], vinylAngle, pal.fg, pal.dim, pal.accent, playing);
  }
}

function syncVinylAnimation(): void {
  renderVinylOnce();
  const shouldSpin = isMediaPlaying() && getTheme() !== "eink" && !prefersReducedMotion();
  if (!shouldSpin) {
    if (vinylRAF !== null) {
      window.cancelAnimationFrame(vinylRAF);
      vinylRAF = null;
    }
    return;
  }
  if (vinylRAF !== null) return;
  let last = performance.now();
  const tick = (now: number) => {
    if (!isMediaPlaying() || getTheme() === "eink" || prefersReducedMotion() || document.hidden) {
      vinylRAF = null;
      return;
    }
    const dt = (now - last) / 1000;
    last = now;
    vinylAngle = (vinylAngle + dt * 0.9) % (Math.PI * 2);
    renderVinylOnce();
    vinylRAF = window.requestAnimationFrame(tick);
  };
  vinylRAF = window.requestAnimationFrame(tick);
}

function renderEditor(): void {
  if (!deck) return;
  const page = deck.pages.find((p) => p.id === activePageId) || deck.pages[0];
  const list = el("editor-list");
  list.innerHTML = "";
  for (let i = 0; i < page.widgets.length; i++) {
    const w = page.widgets[i];
    const row = document.createElement("div");
    row.className = "editor-row";
    const lbl = document.createElement("div");
    lbl.className = "editor-label mono tiny";
    const lblTitle = document.createElement("span");
    lblTitle.className = "editor-label-title";
    lblTitle.textContent = w.title || w.id;
    const lblMeta = document.createElement("span");
    lblMeta.className = "muted";
    lblMeta.textContent = `${w.id} · ${w.type}`;
    lbl.appendChild(lblTitle);
    lbl.appendChild(lblMeta);
    const coords = document.createElement("div");
    coords.className = "editor-coords";
    const makeNum = (val: number, label: string, minVal: number, onChange: (n: number) => void) => {
      const wrap = document.createElement("label");
      wrap.className = "editor-field";
      const cap = document.createElement("span");
      cap.className = "editor-field-lbl";
      cap.textContent = label;
      const n = document.createElement("input");
      n.type = "number";
      n.setAttribute("aria-label", `${w.id} ${label}`);
      n.value = String(val);
      n.min = String(minVal);
      n.max = "6";
      n.onchange = () => { onChange(Number(n.value)); renderDeck(); };
      wrap.appendChild(cap);
      wrap.appendChild(n);
      return wrap;
    };
    const del = document.createElement("button");
    del.type = "button";
    del.className = "btn btn-pill";
    setBtnContent(del, "trash", "DEL");
    del.setAttribute("aria-label", `Delete ${w.id}`);
    del.onclick = () => {
      page.widgets.splice(i, 1);
      renderDeck();
      renderEditor();
    };
    coords.appendChild(makeNum(w.col, "COL", 0, (v) => (w.col = v)));
    coords.appendChild(makeNum(w.row, "ROW", 0, (v) => (w.row = v)));
    coords.appendChild(makeNum(w.colSpan, "W", 1, (v) => (w.colSpan = Math.max(1, v))));
    coords.appendChild(makeNum(w.rowSpan, "H", 1, (v) => (w.rowSpan = Math.max(1, v))));
    coords.appendChild(del);
    row.appendChild(lbl);
    row.appendChild(coords);
    list.appendChild(row);
  }
  const cols = el("collections-list");
  cols.innerHTML = "";
  for (const col of deck.collections || []) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn btn-pill" + (col.enabled ? " btn-crimson" : "");
    b.textContent = `TRIGGER: ${col.name} (${col.enabled ? "ON" : "OFF"})`;
    b.onclick = () => {
      const next = !col.enabled;
      client.sendCommand("trigger.toggle", col.id, { enabled: next }, (err) => {
        if (err) {
          showToast("Toggle failed: " + err.message, "error");
          return;
        }
        col.enabled = next;
        renderEditor();
      });
    };
    cols.appendChild(b);
  }
}

function saveDeck(): void {
  if (!deck) return;
  const msg = el("editor-msg");
  const headers: Record<string, string> = {};
  const hadArm = Boolean(armToken);
  if (armToken) headers["X-Cyberdeck-Arm-Token"] = armToken;
  client.requestJSON("PUT", "/api/v1/deck", deck, (err) => {
    if (hadArm) resetArmUI();
    msg.textContent = err ? "Save failed: " + err.message : "Deck saved atomically. Interlock reset to LOCKED.";
  }, headers);
}

window.setInterval(renderClocks, 1000);
document.addEventListener("visibilitychange", syncVinylAnimation);
bootstrap();
