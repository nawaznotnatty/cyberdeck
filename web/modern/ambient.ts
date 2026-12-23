import {
  drawDotText5x7,
  drawDotVinyl,
  drawGlyphDialClock,
  drawRadialGauge,
  drawSegmentedBar,
  drawVUMeter,
} from "../runtime/dotmatrix";
import { formatBytesPerSec } from "../runtime/format";
import { AppStore, isMediaPlaying } from "./store";
import { prefersReducedMotion } from "./view-transition";

export type AmbientSlideId = "clock" | "vitals" | "media" | "fleet" | "system";

const SLIDES: Array<{ id: AmbientSlideId; label: string }> = [
  { id: "clock", label: "CLOCK" },
  { id: "vitals", label: "VITALS" },
  { id: "media", label: "NOW PLAYING" },
  { id: "fleet", label: "AI FLEET" },
  { id: "system", label: "ENV // HOST" },
];

export interface AmbientController {
  onOpen(): void;
  onClose(): void;
  revealChrome(): void;
  render(force?: boolean): void;
  setSlide(idx: number): void;
  nextSlide(): void;
  prevSlide(): void;
  toggleNightDim(): void;
  initListeners(): void;
}

function isNightHours(now: Date): boolean {
  const h = now.getHours();
  return h >= 22 || h < 6;
}

export function createAmbientController(store: AppStore, onRequestClose: () => void): AmbientController {
  let activeSlide = 0;
  let rotateTimer: number | null = null;
  let shiftTimer: number | null = null;
  let tickTimer: number | null = null;
  let chromeHideTimer: number | null = null;
  let shiftIdx = 0;
  let manualDimOverride: boolean | null = null;
  let vinylAngle = 0;

  const SHIFT_OFFSETS: Array<[number, number]> = [
    [0, 0],
    [3, 2],
    [-3, 3],
    [4, -2],
    [-2, -3],
  ];

  const isOpen = (): boolean => {
    const scr = document.getElementById("oled-screen");
    return Boolean(scr && !scr.classList.contains("hidden"));
  };

  const applyBurnInShift = (): void => {
    const stage = document.getElementById("oled-stage");
    if (!stage) return;
    const [dx, dy] = SHIFT_OFFSETS[shiftIdx % SHIFT_OFFSETS.length];
    stage.style.transform = `translate(${dx}px, ${dy}px)`;
  };

  const syncNightDim = (): void => {
    const scr = document.getElementById("oled-screen");
    const dimBtn = document.getElementById("btn-oled-dim");
    if (!scr) return;
    const dimmed = manualDimOverride !== null ? manualDimOverride : isNightHours(new Date());
    scr.classList.toggle("is-night-dim", dimmed);
    if (dimBtn) {
      dimBtn.setAttribute("aria-pressed", dimmed ? "true" : "false");
      dimBtn.textContent = dimmed ? "NIGHT DIM: ON" : "NIGHT DIM: AUTO";
    }
  };

  const setChromeIdle = (idle: boolean): void => {
    const scr = document.getElementById("oled-screen");
    if (scr) scr.classList.toggle("is-chrome-idle", idle);
  };

  const revealChrome = (): void => {
    setChromeIdle(false);
    if (chromeHideTimer !== null) window.clearTimeout(chromeHideTimer);
    chromeHideTimer = window.setTimeout(() => {
      if (isOpen()) setChromeIdle(true);
    }, 5000);
  };

  const syncActionRing = (): void => {
    const muteBtn = document.getElementById("btn-oled-mute");
    const appBtn = document.getElementById("btn-oled-approve");
    const denyBtn = document.getElementById("btn-oled-deny");
    const muted = Boolean(store.state.audioState?.masterMuted);
    if (muteBtn) {
      muteBtn.textContent = muted ? "UNMUTE MIC" : "MUTE MIC";
      muteBtn.classList.toggle("btn-crimson", muted);
      muteBtn.setAttribute("aria-pressed", muted ? "true" : "false");
    }
    const hasPending = store.state.approvalQueue.length > 0;
    if (appBtn) appBtn.classList.toggle("hidden", !hasPending);
    if (denyBtn) denyBtn.classList.toggle("hidden", !hasPending);
  };

  const renderSlideDots = (): void => {
    const dots = document.getElementById("oled-slide-dots");
    if (!dots) return;
    dots.innerHTML = "";
    const frag = document.createDocumentFragment();
    for (let i = 0; i < SLIDES.length; i++) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn btn-pill oled-slide-pill" + (i === activeSlide ? " btn-inverted" : "");
      b.dataset.slideIdx = String(i);
      b.setAttribute("role", "tab");
      b.setAttribute("aria-selected", i === activeSlide ? "true" : "false");
      b.setAttribute("aria-controls", `oled-slide-${SLIDES[i].id}`);
      b.textContent = SLIDES[i].label;
      b.onclick = (ev) => {
        ev.stopPropagation();
        revealChrome();
        setSlide(i);
      };
      frag.appendChild(b);
    }
    dots.appendChild(frag);

    const panels = document.querySelectorAll<HTMLElement>(".oled-slide");
    for (let i = 0; i < panels.length; i++) {
      const id = panels[i].dataset.slide;
      panels[i].classList.toggle("hidden", id !== SLIDES[activeSlide].id);
    }
  };

  const render = (force = false): void => {
    if (!isOpen() && !force) return;
    const now = new Date();
    const slide = SLIDES[activeSlide].id;
    const accent = store.state.activeThemePack?.accentHex || "#D71921";
    const fg = "#F4F4F4";
    const dim = "#1F1F1F";

    syncNightDim();
    syncActionRing();

    const clockCanvas = document.getElementById("oled-clock") as HTMLCanvasElement | null;
    if (clockCanvas && (slide === "clock" || force)) {
      drawGlyphDialClock(clockCanvas, now, fg, dim, accent);
      clockCanvas.setAttribute(
        "aria-label",
        `Standby clock ${now.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`
      );
      const sub = document.getElementById("oled-clock-sub");
      if (sub) {
        const parts: string[] = [];
        if (store.state.tally.onAir) parts.push("ON AIR");
        if (store.state.focus.inMeeting) parts.push("IN MEETING");
        if (store.state.focus.nextMeeting?.summary) {
          parts.push("NEXT: " + store.state.focus.nextMeeting.summary.slice(0, 28).toUpperCase());
        }
        sub.textContent = parts.length ? parts.join(" // ") : "AMBIENT STANDBY // OLED SAFE";
      }
    }

    if (slide === "vitals") {
      const t = store.state.telemetry;
      const specs: Array<[string, number, string]> = [
        ["oled-g-cpu", t.cpuPercent || 0, "CPU"],
        ["oled-g-gpu", t.gpuPercent || 0, "GPU"],
        ["oled-g-mem", t.memPercent || 0, "MEM"],
        ["oled-g-dsk", t.diskPercent || 0, "DSK"],
      ];
      for (const [id, val, lbl] of specs) {
        const cv = document.getElementById(id) as HTMLCanvasElement | null;
        if (cv) {
          drawRadialGauge(cv, val, fg, dim, accent, 85, "circle", lbl);
          cv.setAttribute("aria-label", `${lbl} ${Math.round(val)} percent${val >= 85 ? " high" : ""}`);
        }
      }
      const vc = document.getElementById("oled-vitals-caption");
      if (vc) {
        const ts = now.toISOString().slice(11, 19) + " UTC";
        vc.textContent = `VITALS // LIVE · ${ts} · CPU ${Math.round(t.cpuPercent || 0)}% MEM ${Math.round(t.memPercent || 0)}%`;
      }
    }

    const liveSum = document.getElementById("oled-live-summary");
    if (liveSum && !force) {
      const t = store.state.telemetry;
      liveSum.textContent = `Slide ${SLIDES[activeSlide].label}. CPU ${Math.round(t.cpuPercent || 0)}%, memory ${Math.round(t.memPercent || 0)}%.`;
    }

    if (slide === "media") {
      const m = store.state.mediaState || {};
      const playing = isMediaPlaying(store.state);
      if (playing && !prefersReducedMotion()) {
        vinylAngle = (vinylAngle + 0.08) % (Math.PI * 2);
      }
      const vc = document.getElementById("oled-media-vinyl") as HTMLCanvasElement | null;
      if (vc) drawDotVinyl(vc, vinylAngle, fg, dim, accent, playing);
      const vu = document.getElementById("oled-media-vu") as HTMLCanvasElement | null;
      if (vu) {
        const pk = store.state.audioPeak;
        drawVUMeter(
          vu,
          pk.peak || (playing ? 0.55 : 0),
          pk.rms || (playing ? 0.35 : 0),
          Boolean(store.state.audioState.masterMuted),
          fg,
          dim,
          accent,
          "circle",
          20
        );
      }
      const titleEl = document.getElementById("oled-media-title");
      const artistEl = document.getElementById("oled-media-artist");
      if (titleEl) titleEl.textContent = String(m.title || "NO ACTIVE MEDIA").toUpperCase();
      if (artistEl) artistEl.textContent = String(m.artist || m.status || "STANDBY").toUpperCase();
    }

    if (slide === "fleet") {
      const box = document.getElementById("oled-fleet-list");
      if (box) {
        box.innerHTML = "";
        const tiles = Object.values(store.state.agentTiles || {});
        if (!tiles.length) {
          const empty = document.createElement("div");
          empty.className = "mono tiny muted";
          empty.textContent = "NO ACTIVE AI AGENT LANES";
          box.appendChild(empty);
        } else {
          for (const a of tiles.slice(0, 4)) {
            const row = document.createElement("div");
            row.className = "oled-fleet-row mono";
            const name = document.createElement("span");
            name.textContent = `${String(a.agentName || a.tileId).toUpperCase()} // ${String(a.state).toUpperCase()}`;
            const prog = document.createElement("span");
            prog.className = a.state === "blocked" || a.state === "error" ? "oled-hot" : "";
            prog.textContent = `${Math.round(a.progress || 0)}%`;
            row.appendChild(name);
            row.appendChild(prog);
            box.appendChild(row);
          }
        }
      }
      const bdgBar = document.getElementById("oled-budget-bar") as HTMLCanvasElement | null;
      const bdgText = document.getElementById("oled-budget-text");
      const budget = store.state.agentBudget;
      if (bdgText) {
        const usd = budget ? budget.totalCostUsd : 0;
        const tok = budget ? budget.totalTokens : 0;
        bdgText.textContent = `DAILY BURN: ${tok.toLocaleString()} TOK // $${usd.toFixed(2)}`;
      }
      if (bdgBar) {
        const pct = Math.min(100, ((budget?.totalCostUsd || 0) / 10) * 100);
        drawSegmentedBar(bdgBar, pct, fg, dim, accent, pct >= 85, 20, "circle");
      }
    }

    if (slide === "system") {
      const t = store.state.telemetry;
      const banner = document.getElementById("oled-sys-banner") as HTMLCanvasElement | null;
      if (banner) {
        const temp = t.cpuTempC ? `${Math.round(t.cpuTempC)}C` : "--C";
        drawDotText5x7(banner, `CPU ${Math.round(t.cpuPercent || 0)}% ${temp}`, fg, "transparent", { shape: "circle" });
      }
      const stats = document.getElementById("oled-sys-stats");
      if (stats) {
        const lines = [
          `NET RX ${formatBytesPerSec(t.netRxBps || 0)} // TX ${formatBytesPerSec(t.netTxBps || 0)}`,
          `FAN ${t.fanRpm || 0} RPM // LOAD ${(t.load1 || 0).toFixed(2)}`,
          store.state.gitStatus?.available
            ? `GIT ${store.state.gitStatus.repo}@${store.state.gitStatus.branch} (+${store.state.gitStatus.insertions}/-${store.state.gitStatus.deletions})`
            : "GIT // IDLE",
        ];
        stats.textContent = lines.join("  |  ");
      }
    }
  };

  const setSlide = (idx: number): void => {
    activeSlide = ((idx % SLIDES.length) + SLIDES.length) % SLIDES.length;
    renderSlideDots();
    render(true);
  };

  const nextSlide = (): void => setSlide(activeSlide + 1);
  const prevSlide = (): void => setSlide(activeSlide - 1);

  const toggleNightDim = (): void => {
    const cur = manualDimOverride !== null ? manualDimOverride : isNightHours(new Date());
    manualDimOverride = !cur;
    syncNightDim();
    syncActionRing();
  };

  const onOpen = (): void => {
    activeSlide = 0;
    renderSlideDots();
    applyBurnInShift();
    render(true);
    revealChrome();

    if (rotateTimer !== null) window.clearInterval(rotateTimer);
    if (shiftTimer !== null) window.clearInterval(shiftTimer);
    if (tickTimer !== null) window.clearInterval(tickTimer);

    if (!prefersReducedMotion()) {
      rotateTimer = window.setInterval(() => {
        if (!document.hidden && isOpen()) nextSlide();
      }, 12000);
    }
    shiftTimer = window.setInterval(() => {
      if (!isOpen()) return;
      shiftIdx += 1;
      applyBurnInShift();
    }, 60000);
    tickTimer = window.setInterval(() => {
      if (!document.hidden && isOpen()) render(false);
    }, 1000);
  };

  const onClose = (): void => {
    if (rotateTimer !== null) {
      window.clearInterval(rotateTimer);
      rotateTimer = null;
    }
    if (shiftTimer !== null) {
      window.clearInterval(shiftTimer);
      shiftTimer = null;
    }
    if (tickTimer !== null) {
      window.clearInterval(tickTimer);
      tickTimer = null;
    }
    if (chromeHideTimer !== null) {
      window.clearTimeout(chromeHideTimer);
      chromeHideTimer = null;
    }
    setChromeIdle(false);
  };

  const initListeners = (): void => {
    const prevBtn = document.getElementById("btn-oled-prev");
    const nextBtn = document.getElementById("btn-oled-next");
    const dimBtn = document.getElementById("btn-oled-dim");
    const wakeBtn = document.getElementById("btn-oled-wake");
    if (prevBtn) {
      prevBtn.onclick = (ev) => {
        ev.stopPropagation();
        prevSlide();
      };
    }
    if (nextBtn) {
      nextBtn.onclick = (ev) => {
        ev.stopPropagation();
        nextSlide();
      };
    }
    if (dimBtn) {
      dimBtn.onclick = (ev) => {
        ev.stopPropagation();
        toggleNightDim();
      };
    }
    if (wakeBtn) {
      wakeBtn.onclick = (ev) => {
        ev.stopPropagation();
        onRequestClose();
      };
    }
    const scr = document.getElementById("oled-screen");
    if (scr) {
      let touchStartX = 0;
      scr.addEventListener("touchstart", (ev) => {
        if (ev.touches.length) touchStartX = ev.touches[0].clientX;
      }, { passive: true });
      scr.addEventListener("touchend", (ev) => {
        if (!ev.changedTouches.length) return;
        const dx = ev.changedTouches[0].clientX - touchStartX;
        if (Math.abs(dx) > 48) {
          if (dx < 0) nextSlide();
          else prevSlide();
        }
      }, { passive: true });
    }
  };

  return {
    onOpen,
    onClose,
    revealChrome,
    render,
    setSlide,
    nextSlide,
    prevSlide,
    toggleNightDim,
    initListeners,
  };
}
