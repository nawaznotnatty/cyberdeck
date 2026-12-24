import { drawDotVinyl } from "../../runtime/dotmatrix";
import { AudioRoutingProfile, MultiSpanWidget } from "../../runtime/types";
import { createIcon, setBtnContent } from "../icons";
import { AppStore, DEFAULT_AUDIO_PROFILES, getPalette, getTheme, isMediaPlaying } from "../store";
import { createEmptyState } from "../ui";
import { prefersReducedMotion } from "../view-transition";
import { TileContext, TileContextMeta, TileRenderer } from "./context";

function getEffectiveProfiles(ctx: TileContext): AudioRoutingProfile[] {
  return ctx.state.audioProfiles && ctx.state.audioProfiles.length > 0
    ? ctx.state.audioProfiles
    : DEFAULT_AUDIO_PROFILES;
}

function populateProfileButtons(
  bar: HTMLElement,
  labelEl: HTMLElement,
  ctx: TileContext
): void {
  const profiles = getEffectiveProfiles(ctx);
  const active = ctx.state.activeAudioProfile || "";
  let activeName = active;
  for (const p of profiles) {
    if (p.id === active || p.id.toLowerCase() === active.toLowerCase()) {
      activeName = p.name || p.id;
      break;
    }
  }
  labelEl.textContent = "PROFILE: " + (activeName ? activeName.toUpperCase() : "NONE");
  bar.innerHTML = "";
  const frag = document.createDocumentFragment();
  for (const prof of profiles) {
    const isActive = Boolean(active && (prof.id === active || prof.id.toLowerCase() === active.toLowerCase()));
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "btn btn-pill audio-profile-btn" + (isActive ? " btn-crimson" : "");
    btn.dataset.profileId = prof.id;
    btn.setAttribute("aria-pressed", isActive ? "true" : "false");
    btn.textContent = String(prof.name || prof.id).toUpperCase();
    btn.onclick = () => {
      ctx.actions.vibrate(15);
      ctx.actions.sendCommand("audio.profile.apply", prof.id, {}, (err, res) => {
        if (err) {
          ctx.actions.showToast("Audio profile failed: " + err.message, "error");
          return;
        }
        const appliedId = res && res.profileId ? String(res.profileId) : prof.id;
        ctx.actions.setActiveAudioProfile(appliedId);
        if (res && res.audioState) {
          ctx.actions.setAudioState(res.audioState);
        }
        ctx.actions.patchTilesByType("fader");
        ctx.actions.patchTilesByType("mixer");
        ctx.actions.patchTilesByType("toggle");
        const warns = res && Array.isArray(res.warnings) && res.warnings.length ? " (" + res.warnings[0] + ")" : "";
        ctx.actions.showToast("Profile " + String(prof.name || prof.id).toUpperCase() + " active" + warns, "ok");
      });
    };
    frag.appendChild(btn);
  }
  bar.appendChild(frag);
}

const LED_LADDER_SEGS = 20;

function createLedLadder(pct: number): HTMLElement {
  const ladder = document.createElement("div");
  ladder.className = "led-ladder";
  ladder.setAttribute("aria-hidden", "true");
  for (let i = 0; i < LED_LADDER_SEGS; i++) {
    const seg = document.createElement("span");
    seg.className = "led-seg" + (i >= 16 ? " is-hot-zone" : "");
    ladder.appendChild(seg);
  }
  updateLedLadder(ladder, pct);
  return ladder;
}

function updateLedLadder(ladder: HTMLElement | null, pct: number): void {
  if (!ladder) return;
  const clamped = Math.max(0, Math.min(100, Number(pct) || 0));
  const lit = Math.round((clamped / 100) * LED_LADDER_SEGS);
  const segs = ladder.children;
  for (let i = 0; i < segs.length; i++) {
    segs[i].classList.toggle("is-lit", i < lit);
  }
}

function buildAudioProfileControls(ctx: TileContext): HTMLElement {
  const wrap = document.createElement("div");
  wrap.className = "audio-profiles-wrap";

  const head = document.createElement("div");
  head.className = "audio-profiles-head";
  const lbl = document.createElement("span");
  lbl.className = "mono tiny muted micro-demoted";
  lbl.dataset.role = "audio-profile-label";
  const snapToggle = document.createElement("button");
  snapToggle.type = "button";
  snapToggle.className = "btn btn-pill audio-snap-toggle";
  snapToggle.setAttribute("aria-expanded", "false");
  snapToggle.textContent = "+ SNAPSHOT";
  head.appendChild(lbl);
  head.appendChild(snapToggle);

  const bar = document.createElement("div");
  bar.className = "audio-profiles-bar";
  bar.dataset.role = "audio-profiles-bar";
  populateProfileButtons(bar, lbl, ctx);

  const snapRow = document.createElement("div");
  snapRow.className = "audio-snapshot-row hidden";
  snapToggle.onclick = () => {
    const open = snapRow.classList.contains("hidden");
    snapRow.classList.toggle("hidden", !open);
    snapToggle.setAttribute("aria-expanded", open ? "true" : "false");
    snapToggle.textContent = open ? "CLOSE" : "+ SNAPSHOT";
    if (open) {
      const i = snapRow.querySelector<HTMLInputElement>("input");
      if (i) i.focus();
    }
  };
  const inp = document.createElement("input");
  inp.type = "text";
  inp.className = "input mono audio-snapshot-inp";
  inp.placeholder = "Snapshot name (or active)";
  inp.setAttribute("aria-label", "Audio snapshot profile name");

  const snapBtn = document.createElement("button");
  snapBtn.type = "button";
  snapBtn.className = "btn btn-pill audio-snapshot-btn";
  setBtnContent(snapBtn, "save", "SAVE SNAPSHOT");
  snapBtn.onclick = () => {
    ctx.actions.vibrate(15);
    const rawName = inp.value.trim();
    const profiles = getEffectiveProfiles(ctx);
    let profileId = "";
    let profileName = "";
    if (rawName) {
      profileName = rawName;
      profileId = rawName
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, "-")
        .replace(/^-|-$/g, "");
      if (!profileId) profileId = "custom-" + Date.now().toString(36);
    } else if (ctx.state.activeAudioProfile) {
      profileId = ctx.state.activeAudioProfile;
      const existing = profiles.find((p) => p.id === profileId);
      profileName = existing ? existing.name : profileId;
    } else {
      profileId = "custom-" + Date.now().toString(36);
      profileName = "Custom";
    }

    snapBtn.disabled = true;
    ctx.actions.sendCommand("audio.profile.save", profileId, { id: profileId, name: profileName }, (err, saved) => {
      snapBtn.disabled = false;
      if (err) {
        ctx.actions.showToast("Snapshot failed: " + err.message, "error");
        return;
      }
      const nextProf: AudioRoutingProfile =
        saved && saved.id
          ? (saved as AudioRoutingProfile)
          : {
              id: profileId,
              name: profileName,
              masterVolume: Number(ctx.state.audioState.masterVolume) || 0.5,
              masterMuted: Boolean(ctx.state.audioState.masterMuted),
            };
      const curList = profiles.slice();
      const idx = curList.findIndex((p) => p.id.toLowerCase() === nextProf.id.toLowerCase());
      if (idx >= 0) curList[idx] = nextProf;
      else curList.push(nextProf);
      ctx.actions.setAudioProfiles(curList, nextProf.id);
      inp.value = "";
      ctx.actions.patchTilesByType("fader");
      ctx.actions.patchTilesByType("mixer");
      ctx.actions.showToast("Snapshot saved: " + nextProf.name, "ok");
    });
  };
  snapRow.appendChild(inp);
  snapRow.appendChild(snapBtn);

  wrap.appendChild(head);
  wrap.appendChild(bar);
  wrap.appendChild(snapRow);
  return wrap;
}

function syncAudioProfileControls(elNode: HTMLElement, ctx: TileContext): void {
  const lbl = elNode.querySelector<HTMLElement>('[data-role="audio-profile-label"]');
  const bar = elNode.querySelector<HTMLElement>('[data-role="audio-profiles-bar"]');
  if (lbl && bar) {
    populateProfileButtons(bar, lbl, ctx);
  }
}

export function renderVinylOnce(meta: TileContextMeta, playing: boolean, angle: number): void {
  const pal = meta.palette;
  const discs = document.querySelectorAll<HTMLCanvasElement>('canvas[data-role="vinyl-canvas"]');
  for (let i = 0; i < discs.length; i++) {
    drawDotVinyl(discs[i], angle, pal.fg, pal.dim, pal.accent, playing);
  }
}

export function paintMediaTileCanvas(node: HTMLElement, ctx: TileContext, vinylAngle: number): void {
  const disc = node.querySelector<HTMLCanvasElement>('canvas[data-role="vinyl-canvas"]');
  if (!disc) return;
  const playing = String(ctx.state.mediaState?.status || "").toLowerCase() === "playing";
  drawDotVinyl(
    disc,
    vinylAngle,
    ctx.meta.palette.fg,
    ctx.meta.palette.dim,
    ctx.meta.palette.accent,
    playing
  );
}

export function syncVinylAnimation(store: AppStore): void {
  const state = store.state;
  const pal = getPalette();
  const theme = getTheme();
  const playing = isMediaPlaying(state);
  renderVinylOnce({ theme, palette: pal, dotShape: pal.shape }, playing, state.vinylAngle);
  const shouldSpin = playing && theme !== "eink" && !prefersReducedMotion();
  if (!shouldSpin) {
    if (state.vinylRAF !== null) {
      window.cancelAnimationFrame(state.vinylRAF);
      state.vinylRAF = null;
    }
    return;
  }
  if (state.vinylRAF !== null) return;
  let last = performance.now();
  const tick = (now: number) => {
    if (!isMediaPlaying(state) || getTheme() === "eink" || prefersReducedMotion() || document.hidden) {
      state.vinylRAF = null;
      return;
    }
    const dt = (now - last) / 1000;
    last = now;
    state.vinylAngle = (state.vinylAngle + dt * 0.9) % (Math.PI * 2);
    const curPal = getPalette();
    const curTheme = getTheme();
    renderVinylOnce({ theme: curTheme, palette: curPal, dotShape: curPal.shape }, true, state.vinylAngle);
    state.vinylRAF = window.requestAnimationFrame(tick);
  };
  state.vinylRAF = window.requestAnimationFrame(tick);
}

export const mediaAudioTilesRenderer: TileRenderer = {
  types: ["media", "fader", "mixer"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body" + (w.type === "mixer" ? " tile-body-top" : "");

    if (w.type === "media") {
      const playing = String(ctx.state.mediaState?.status || "").toLowerCase() === "playing";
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
      t.textContent = ctx.state.mediaState.title || "No Active Media";
      const a = document.createElement("div");
      a.className = "mono tiny muted";
      a.dataset.role = "media-artist";
      a.textContent = ctx.state.mediaState.artist || ctx.state.mediaState.status || "Stopped";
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
        b.onclick = () => {
          ctx.actions.vibrate(15);
          ctx.actions.sendCommand("media.cmd", cmd, {}, (err, st) => {
            if (err) {
              ctx.actions.showToast("Media failed: " + err.message, "error");
              return;
            }
            if (st) {
              ctx.actions.setMediaState(st);
              ctx.actions.patchTilesByType("media");
              ctx.actions.patchTilesByType("button");
              ctx.actions.patchTilesByType("toggle");
              ctx.actions.syncVinylAnimation();
            }
          });
        };
        row.appendChild(b);
      }
      body.appendChild(top);
      body.appendChild(row);
      return body;
    }

    if (w.type === "fader") {
      const faderStack = document.createElement("div");
      faderStack.className = "fader-led-stack";
      const row = document.createElement("div");
      row.className = "fader-row";
      const slider = document.createElement("input");
      slider.type = "range";
      slider.min = "0";
      slider.max = "100";
      slider.setAttribute("aria-label", "Master volume");
      const initPct = Math.round((ctx.state.audioState.masterVolume || 0) * 100);
      slider.value = String(initPct);
      const read = document.createElement("span");
      read.className = "mono fader-read";
      read.textContent = slider.value + "%";
      const ladder = createLedLadder(ctx.state.audioState.masterMuted ? 0 : initPct);
      slider.oninput = () => {
        read.textContent = slider.value + "%";
        updateLedLadder(ladder, ctx.state.audioState.masterMuted ? 0 : Number(slider.value));
      };
      slider.onchange = () => {
        ctx.actions.sendCommand("audio.set", "master", { volume: Number(slider.value) / 100 }, (err) => {
          if (err) ctx.actions.showToast("Volume failed: " + err.message, "error");
        });
      };
      const muteBtn = document.createElement("button");
      muteBtn.type = "button";
      muteBtn.className = "btn btn-pill" + (ctx.state.audioState.masterMuted ? " btn-crimson" : "");
      muteBtn.setAttribute("aria-pressed", ctx.state.audioState.masterMuted ? "true" : "false");
      setBtnContent(
        muteBtn,
        ctx.state.audioState.masterMuted ? "mute" : "volume",
        ctx.state.audioState.masterMuted ? "MUTED" : "MUTE"
      );
      muteBtn.onclick = () => {
        ctx.actions.vibrate(15);
        const next = !ctx.state.audioState.masterMuted;
        ctx.actions.sendCommand("audio.set", "master", { muted: next }, (err) => {
          if (err) {
            ctx.actions.showToast("Mute failed: " + err.message, "error");
            return;
          }
          ctx.actions.setAudioMasterMuted(next);
          ctx.actions.patchTilesByType("fader");
          ctx.actions.patchTilesByType("toggle");
        });
      };
      row.appendChild(slider);
      row.appendChild(read);
      row.appendChild(muteBtn);
      faderStack.appendChild(row);
      faderStack.appendChild(ladder);
      body.appendChild(faderStack);
      body.appendChild(buildAudioProfileControls(ctx));
      return body;
    }

    // mixer
    const list = document.createElement("div");
    list.className = "list-tight";
    list.dataset.role = "mixer-list";
    const apps: any[] = ctx.state.audioState.apps || [];
    if (!apps.length) {
      list.appendChild(
        createEmptyState(
          ctx.state.capabilities.audio?.available
            ? "No active per-app audio streams."
            : "Audio backend offline (check --doctor)."
        )
      );
    } else {
      const frag = document.createDocumentFragment();
      for (const app of apps) {
        const stack = document.createElement("div");
        stack.className = "fader-led-stack mixer-app-item";
        stack.dataset.appId = String(app.id || "");
        const row = document.createElement("div");
        row.className = "fader-row";
        row.dataset.appId = String(app.id || "");
        const lbl = document.createElement("span");
        lbl.className = "mixer-label prose-line-sm";
        lbl.textContent = String(app.name || app.id).slice(0, 18);
        const sl = document.createElement("input");
        sl.type = "range";
        sl.min = "0";
        sl.max = "100";
        sl.setAttribute("aria-label", String(app.name || app.id) + " volume");
        const pctVal = Math.round((app.volume || 0) * 100);
        sl.value = String(pctVal);
        const read = document.createElement("span");
        read.className = "mono fader-read tiny";
        read.textContent = sl.value + "%";
        const ladder = createLedLadder(pctVal);
        sl.oninput = () => {
          read.textContent = sl.value + "%";
          updateLedLadder(ladder, Number(sl.value));
        };
        sl.onchange = () => ctx.actions.sendCommand("audio.set", String(app.id), { volume: Number(sl.value) / 100 });
        row.appendChild(lbl);
        row.appendChild(sl);
        row.appendChild(read);
        stack.appendChild(row);
        stack.appendChild(ladder);
        frag.appendChild(stack);
      }
      list.appendChild(frag);
    }
    body.appendChild(list);
    body.appendChild(buildAudioProfileControls(ctx));
    return body;
  },
  patch(elNode: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean {
    if (w.type === "fader") {
      const slider = elNode.querySelector<HTMLInputElement>('input[type="range"]');
      const read = elNode.querySelector<HTMLElement>(".fader-read");
      const muteBtn = elNode.querySelector<HTMLButtonElement>("button.btn-pill");
      const ladder = elNode.querySelector<HTMLElement>(".led-ladder");
      if (!slider || !read || !muteBtn) return false;
      const muted = Boolean(ctx.state.audioState.masterMuted);
      if (document.activeElement !== slider) {
        const pct = Math.round((ctx.state.audioState.masterVolume || 0) * 100);
        slider.value = String(pct);
        read.textContent = pct + "%";
        updateLedLadder(ladder, muted ? 0 : pct);
      }
      muteBtn.className = "btn btn-pill" + (muted ? " btn-crimson" : "");
      muteBtn.setAttribute("aria-pressed", muted ? "true" : "false");
      setBtnContent(muteBtn, muted ? "mute" : "volume", muted ? "MUTED" : "MUTE");
      syncAudioProfileControls(elNode, ctx);
      return true;
    }
    if (w.type === "mixer") {
      syncAudioProfileControls(elNode, ctx);
      const list = elNode.querySelector<HTMLElement>('[data-role="mixer-list"]');
      if (!list) return false;
      const apps: any[] = ctx.state.audioState.apps || [];
      const rows = list.querySelectorAll<HTMLElement>(".fader-row");
      if (apps.length !== rows.length) {
        // Avoid tearing down DOM if user is typing in snapshot input.
        const snapInp = elNode.querySelector<HTMLInputElement>(".audio-snapshot-inp");
        if (snapInp && document.activeElement === snapInp) return true;
        return false;
      }
      for (let i = 0; i < apps.length; i++) {
        const row = rows[i];
        if ((row.dataset.appId || "") !== String(apps[i].id || "")) {
          return false;
        }
        const sl = row.querySelector<HTMLInputElement>('input[type="range"]');
        const rd = row.querySelector<HTMLElement>(".fader-read");
        if (sl && rd && document.activeElement !== sl) {
          const pct = Math.round((apps[i].volume || 0) * 100);
          sl.value = String(pct);
          rd.textContent = pct + "%";
          updateLedLadder(row.parentElement ? row.parentElement.querySelector<HTMLElement>(".led-ladder") : null, pct);
        }
      }
      return true;
    }
    return false;
  },
};
