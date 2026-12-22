import { ICON_NAMES, createIcon } from "../icons";
import { MultiSpanWidget } from "../../runtime/types";
import { TileContext, TileRenderer, applyProfilePlacementAttrs } from "./context";

function resolveActionIconUrl(w: MultiSpanWidget, ctx: TileContext): string {
  const raw = w.config && typeof w.config.iconUrl === "string" ? w.config.iconUrl.trim() : "";
  if (!raw || !raw.startsWith("/") || raw.startsWith("//") || raw.startsWith("/\\")) return "";
  const q = ctx.actions.authQuery();
  if (!q) return raw;
  return raw + (raw.indexOf("?") >= 0 ? "&" + q.slice(1) : q);
}

function createActionIconNode(iconUrl: string, fallbackIconName: string): HTMLElement | SVGSVGElement {
  if (!iconUrl) {
    return createIcon(fallbackIconName, 26);
  }
  const img = document.createElement("img");
  img.className = "tile-qs-icon";
  img.width = 28;
  img.height = 28;
  img.alt = "";
  img.setAttribute("aria-hidden", "true");
  img.src = iconUrl;
  img.onerror = () => {
    if (img.parentNode) {
      img.parentNode.replaceChild(createIcon(fallbackIconName, 26), img);
    }
  };
  return img;
}

function computeActionTileView(w: MultiSpanWidget, ctx: TileContext) {
  const fb = ctx.state.feedbackResults[w.id];
  const isMuteToggle =
    w.type === "toggle" && (!w.action || w.action.target === "mute_toggle" || w.action.kind === "audio");
  const latched = isMuteToggle ? Boolean(ctx.state.audioState.masterMuted) : Boolean(ctx.state.toggleStates[w.id]);
  const isPlayAction = Boolean(w.action && w.action.target === "media_play_pause");
  const isPlayingNow = Boolean(isPlayAction && String(ctx.state.mediaState?.status || "").toLowerCase() === "playing");
  const rawIcon = w.config && typeof w.config.icon === "string" ? w.config.icon.trim() : "";
  const configuredIcon = rawIcon && ICON_NAMES.indexOf(rawIcon) >= 0 ? rawIcon : "";
  const iconName = isMuteToggle
    ? ctx.state.audioState.masterMuted
      ? "mute"
      : "volume"
    : isPlayAction
      ? isPlayingNow
        ? "pause"
        : "play"
      : configuredIcon || "play";
  const iconUrl = resolveActionIconUrl(w, ctx);

  let qsStyleClass = "";
  if (fb && fb.style === "alert") qsStyleClass = " qs-danger";
  else if (fb && fb.style === "active") qsStyleClass = " qs-active";
  else if (fb && fb.style === "ok") qsStyleClass = " qs-ok";
  else if (fb && fb.style === "muted") qsStyleClass = " qs-muted";
  else if (latched) qsStyleClass = isMuteToggle ? " qs-danger" : " qs-active";
  else if (isPlayingNow) qsStyleClass = " qs-active";

  const label = fb && fb.label ? fb.label : isMuteToggle && ctx.state.audioState.masterMuted ? "MUTED" : w.title;
  return { latched, iconName, iconUrl, qsStyleClass, label };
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
    if (view.iconUrl) {
      btn.dataset.iconUrl = view.iconUrl;
    }
    applyProfilePlacementAttrs(btn, w, ctx.state.currentProfile);
    if (w.type === "toggle") {
      btn.setAttribute("aria-pressed", view.latched ? "true" : "false");
    }

    const statusDot = document.createElement("span");
    statusDot.className = "tile-qs-dot";
    statusDot.setAttribute("aria-hidden", "true");
    btn.appendChild(statusDot);

    btn.appendChild(createActionIconNode(view.iconUrl, view.iconName));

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

    const prevIconUrl = elNode.dataset.iconUrl || "";
    if (elNode.dataset.icon !== view.iconName || prevIconUrl !== view.iconUrl) {
      elNode.dataset.icon = view.iconName;
      if (view.iconUrl) {
        elNode.dataset.iconUrl = view.iconUrl;
      } else {
        delete elNode.dataset.iconUrl;
      }
      const oldIcon = elNode.querySelector("svg.n-icon, img.tile-qs-icon");
      const nextIcon = createActionIconNode(view.iconUrl, view.iconName);
      if (oldIcon && oldIcon.parentNode) {
        oldIcon.parentNode.replaceChild(nextIcon, oldIcon);
      } else {
        elNode.insertBefore(nextIcon, elNode.lastChild);
      }
    }

    const lbl = elNode.querySelector<HTMLElement>('[data-role="qs-label"]') || elNode.lastElementChild;
    if (lbl) {
      lbl.textContent = view.label;
    }
    return true;
  },
};
