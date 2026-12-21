import { createIcon } from "../icons";
import { MultiSpanWidget } from "../../runtime/types";
import { TileContext, TileRenderer, applyProfilePlacementAttrs } from "./context";

function computeActionTileView(w: MultiSpanWidget, ctx: TileContext) {
  const fb = ctx.state.feedbackResults[w.id];
  const isMuteToggle =
    w.type === "toggle" && (!w.action || w.action.target === "mute_toggle" || w.action.kind === "audio");
  const latched = isMuteToggle ? Boolean(ctx.state.audioState.masterMuted) : Boolean(ctx.state.toggleStates[w.id]);
  const isPlayAction = Boolean(w.action && w.action.target === "media_play_pause");
  const isPlayingNow = Boolean(isPlayAction && String(ctx.state.mediaState?.status || "").toLowerCase() === "playing");
  const iconName = isMuteToggle
    ? ctx.state.audioState.masterMuted
      ? "mute"
      : "volume"
    : isPlayAction
      ? isPlayingNow
        ? "pause"
        : "play"
      : "play";

  let qsStyleClass = "";
  if (fb && fb.style === "alert") qsStyleClass = " qs-danger";
  else if (fb && fb.style === "active") qsStyleClass = " qs-active";
  else if (fb && fb.style === "ok") qsStyleClass = " qs-ok";
  else if (fb && fb.style === "muted") qsStyleClass = " qs-muted";
  else if (latched) qsStyleClass = isMuteToggle ? " qs-danger" : " qs-active";
  else if (isPlayingNow) qsStyleClass = " qs-active";

  const label = fb && fb.label ? fb.label : isMuteToggle && ctx.state.audioState.masterMuted ? "MUTED" : w.title;
  return { latched, iconName, qsStyleClass, label };
}

export const actionTileRenderer: TileRenderer = {
  types: ["button", "toggle"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const view = computeActionTileView(w, ctx);
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "tile-qs" + view.qsStyleClass;
    btn.dataset.id = w.id;
    btn.dataset.type = w.type;
    btn.dataset.icon = view.iconName;
    applyProfilePlacementAttrs(btn, w, ctx.state.currentProfile);
    if (w.type === "toggle") {
      btn.setAttribute("aria-pressed", view.latched ? "true" : "false");
    }

    const statusDot = document.createElement("span");
    statusDot.className = "tile-qs-dot";
    statusDot.setAttribute("aria-hidden", "true");
    btn.appendChild(statusDot);

    btn.appendChild(createIcon(view.iconName, 26));

    const lbl = document.createElement("span");
    lbl.dataset.role = "qs-label";
    lbl.textContent = view.label;
    btn.appendChild(lbl);

    return btn;
  },
  patch(elNode: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean {
    if (elNode.tagName !== "BUTTON") return false;
    const view = computeActionTileView(w, ctx);
    elNode.className = "tile-qs" + view.qsStyleClass;
    applyProfilePlacementAttrs(elNode, w, ctx.state.currentProfile);
    if (w.type === "toggle") {
      elNode.setAttribute("aria-pressed", view.latched ? "true" : "false");
    } else {
      elNode.removeAttribute("aria-pressed");
    }

    if (elNode.dataset.icon !== view.iconName) {
      elNode.dataset.icon = view.iconName;
      const oldSvg = elNode.querySelector("svg.n-icon");
      const nextSvg = createIcon(view.iconName, 26);
      if (oldSvg && oldSvg.parentNode) {
        oldSvg.parentNode.replaceChild(nextSvg, oldSvg);
      } else {
        elNode.insertBefore(nextSvg, elNode.lastChild);
      }
    }

    const lbl = elNode.querySelector<HTMLElement>('[data-role="qs-label"]') || elNode.lastElementChild;
    if (lbl) {
      lbl.textContent = view.label;
    }
    return true;
  },
};
