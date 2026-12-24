import { drawVUMeter } from "../../runtime/dotmatrix";
import { MultiSpanWidget } from "../../runtime/types";
import { playSound } from "../soundpack";
import { TileContext, TileRenderer } from "./context";

export function paintTallyVUTileCanvas(node: HTMLElement, ctx: TileContext): void {
  const cv = node.querySelector<HTMLCanvasElement>('canvas[data-role="vu-meter"]');
  if (!cv) return;
  const muted = Boolean(ctx.state.tally.muted || ctx.state.audioState.masterMuted);
  drawVUMeter(
    cv,
    ctx.state.audioPeak.peak || 0,
    ctx.state.audioPeak.rms || 0,
    muted,
    ctx.meta.palette.fg,
    ctx.meta.palette.dim,
    ctx.meta.palette.accent,
    ctx.meta.dotShape,
    20
  );
}

export const tallyVUTileRenderer: TileRenderer = {
  types: ["tally_vu"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body tally-vu-body";

    const t = ctx.state.tally;
    const muted = Boolean(t.muted || ctx.state.audioState.masterMuted);
    const onCall = Boolean(t.onCall || ctx.state.focus.inMeeting);

    const pills = document.createElement("div");
    pills.className = "tally-pills-row";

    const mkBadge = (role: string, label: string, hot: boolean): HTMLElement => {
      const s = document.createElement("span");
      s.className = "tally-badge mono" + (hot ? " is-hot" : "");
      s.dataset.role = role;
      const dot = document.createElement("span");
      dot.className = "live-dot" + (hot ? " pulse" : " idle");
      dot.setAttribute("aria-hidden", "true");
      const txt = document.createElement("span");
      txt.textContent = label;
      s.appendChild(dot);
      s.appendChild(txt);
      return s;
    };

    pills.appendChild(mkBadge("tally-air", "ON AIR", Boolean(t.onAir)));
    pills.appendChild(mkBadge("tally-call", "ON CALL", onCall));
    pills.appendChild(mkBadge("tally-mute", "MUTED", muted));

    const vu = document.createElement("canvas");
    vu.className = "vu-canvas";
    vu.width = 320;
    vu.height = 24;
    vu.dataset.role = "vu-meter";
    vu.setAttribute("role", "meter");
    vu.setAttribute("aria-label", "Audio output peak level");
    vu.setAttribute("aria-valuemin", "0");
    vu.setAttribute("aria-valuemax", "100");
    vu.setAttribute("aria-valuenow", String(Math.round((ctx.state.audioPeak.peak || 0) * 100)));

    const actRow = document.createElement("div");
    actRow.className = "tally-actions";

    const airBtn = document.createElement("button");
    airBtn.type = "button";
    airBtn.className = "btn btn-pill" + (t.onAir ? " btn-crimson" : "");
    airBtn.dataset.role = "btn-on-air";
    airBtn.setAttribute("aria-pressed", t.onAir ? "true" : "false");
    airBtn.textContent = t.onAir ? "OFF AIR" : "GO ON AIR";
    airBtn.onclick = () => {
      playSound("click");
      ctx.actions.vibrate(15);
      const nextAir = !ctx.state.tally.onAir;
      ctx.actions.sendCommand("tally.set", "", { onAir: nextAir }, (err, res) => {
        if (err) {
          ctx.actions.showToast("Tally failed: " + err.message, "error");
          return;
        }
        if (res) ctx.actions.setTallyState(res);
      });
    };

    const muteBtn = document.createElement("button");
    muteBtn.type = "button";
    muteBtn.className = "btn btn-pill" + (muted ? " btn-crimson" : "");
    muteBtn.dataset.role = "btn-tally-mute";
    muteBtn.setAttribute("aria-pressed", muted ? "true" : "false");
    muteBtn.textContent = muted ? "UNMUTE" : "MUTE";
    muteBtn.onclick = () => {
      playSound("click");
      ctx.actions.vibrate(15);
      ctx.actions.sendCommand("audio.set", "master", { muted: !muted }, (err) => {
        if (err) {
          ctx.actions.showToast("Mute failed: " + err.message, "error");
          return;
        }
        ctx.actions.setAudioMasterMuted(!muted);
        ctx.actions.patchTilesByType("tally_vu");
        ctx.actions.patchTilesByType("fader");
      });
    };

    actRow.appendChild(airBtn);
    actRow.appendChild(muteBtn);

    body.appendChild(pills);
    body.appendChild(vu);
    body.appendChild(actRow);
    paintTallyVUTileCanvas(body, ctx);
    return body;
  },
  patch(elNode: HTMLElement, _w: MultiSpanWidget, ctx: TileContext): boolean {
    const cv = elNode.querySelector<HTMLCanvasElement>('canvas[data-role="vu-meter"]');
    if (!cv) return false;
    const t = ctx.state.tally;
    const muted = Boolean(t.muted || ctx.state.audioState.masterMuted);
    const onCall = Boolean(t.onCall || ctx.state.focus.inMeeting);

    const updateBadge = (role: string, hot: boolean) => {
      const b = elNode.querySelector<HTMLElement>(`[data-role="${role}"]`);
      if (!b) return;
      b.className = "tally-badge mono" + (hot ? " is-hot" : "");
      const dot = b.querySelector<HTMLElement>(".live-dot");
      if (dot) dot.className = "live-dot" + (hot ? " pulse" : " idle");
    };
    updateBadge("tally-air", Boolean(t.onAir));
    updateBadge("tally-call", onCall);
    updateBadge("tally-mute", muted);

    const airBtn = elNode.querySelector<HTMLButtonElement>('[data-role="btn-on-air"]');
    if (airBtn) {
      airBtn.className = "btn btn-pill" + (t.onAir ? " btn-crimson" : "");
      airBtn.setAttribute("aria-pressed", t.onAir ? "true" : "false");
      airBtn.textContent = t.onAir ? "OFF AIR" : "GO ON AIR";
    }
    const muteBtn = elNode.querySelector<HTMLButtonElement>('[data-role="btn-tally-mute"]');
    if (muteBtn) {
      muteBtn.className = "btn btn-pill" + (muted ? " btn-crimson" : "");
      muteBtn.setAttribute("aria-pressed", muted ? "true" : "false");
      muteBtn.textContent = muted ? "UNMUTE" : "MUTE";
    }

    cv.setAttribute("aria-valuenow", String(Math.round((ctx.state.audioPeak.peak || 0) * 100)));
    paintTallyVUTileCanvas(elNode, ctx);
    return true;
  },
};
