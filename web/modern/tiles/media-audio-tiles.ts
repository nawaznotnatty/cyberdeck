import { drawDotVinyl } from "../../runtime/dotmatrix";
import { MultiSpanWidget } from "../../runtime/types";
import { createIcon, setBtnContent } from "../icons";
import { AppStore, getPalette, getTheme, isMediaPlaying } from "../store";
import { createEmptyState } from "../ui";
import { prefersReducedMotion } from "../view-transition";
import { TileContext, TileContextMeta, TileRenderer } from "./context";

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
      const row = document.createElement("div");
      row.className = "fader-row";
      const slider = document.createElement("input");
      slider.type = "range";
      slider.min = "0";
      slider.max = "100";
      slider.setAttribute("aria-label", "Master volume");
      slider.value = String(Math.round((ctx.state.audioState.masterVolume || 0) * 100));
      const read = document.createElement("span");
      read.className = "mono fader-read";
      read.textContent = slider.value + "%";
      slider.oninput = () => {
        read.textContent = slider.value + "%";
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
      body.appendChild(row);
      return body;
    }

    // mixer
    const list = document.createElement("div");
    list.className = "list-tight";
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
        sl.oninput = () => {
          read.textContent = sl.value + "%";
        };
        sl.onchange = () => ctx.actions.sendCommand("audio.set", String(app.id), { volume: Number(sl.value) / 100 });
        row.appendChild(lbl);
        row.appendChild(sl);
        row.appendChild(read);
        frag.appendChild(row);
      }
      list.appendChild(frag);
    }
    body.appendChild(list);
    return body;
  },
  patch(elNode: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean {
    if (w.type === "fader") {
      const slider = elNode.querySelector<HTMLInputElement>('input[type="range"]');
      const read = elNode.querySelector<HTMLElement>(".fader-read");
      const muteBtn = elNode.querySelector<HTMLButtonElement>("button.btn-pill");
      if (!slider || !read || !muteBtn) return false;
      if (document.activeElement !== slider) {
        const valStr = String(Math.round((ctx.state.audioState.masterVolume || 0) * 100));
        slider.value = valStr;
        read.textContent = valStr + "%";
      }
      const muted = Boolean(ctx.state.audioState.masterMuted);
      muteBtn.className = "btn btn-pill" + (muted ? " btn-crimson" : "");
      muteBtn.setAttribute("aria-pressed", muted ? "true" : "false");
      setBtnContent(muteBtn, muted ? "mute" : "volume", muted ? "MUTED" : "MUTE");
      return true;
    }
    return false;
  },
};
