import { MultiSpanWidget } from "../../runtime/types";
import { initOpsPanel } from "../ops-panel";
import { actionTileRenderer } from "./action-tile";
import { agentTileRenderer, paintAgentTileCanvas } from "./agent-tile";
import { beaconTileRenderer } from "./beacon-tile";
import { contentTilesRenderer } from "./content-tiles";
import { TileContext, TileRenderer, applyProfilePlacementAttrs } from "./context";
import { controlStripTileRenderer } from "./control-strip-tile";
import { dialTileRenderer, paintDialTileCanvas } from "./dial-tile";
import { fleetHudTilesRenderer, paintFleetHudCanvas } from "./fleet-hud-tile";
import { inputTilesRenderer } from "./input-tiles";
import { integrationTilesRenderer } from "./integration-tiles";
import { mediaAudioTilesRenderer, paintMediaTileCanvas } from "./media-audio-tiles";
import { meetingTileRenderer, paintMeetingBarCanvas } from "./meeting-tile";
import { safetySwitchTilesRenderer } from "./safety-switch-tile";
import { snippetTileRenderer } from "./snippet-tile";
import { paintTallyVUTileCanvas, tallyVUTileRenderer } from "./tally-vu-tile";
import { paintTelemetryTileCanvas, telemetryTilesRenderer } from "./telemetry-tiles";
import { paintVisualMatrixCanvas, visualMatrixTilesRenderer } from "./visual-matrix-tiles";

const rendererMap: Record<string, TileRenderer> = {};

function registerRenderer(r: TileRenderer): void {
  for (let i = 0; i < r.types.length; i++) {
    rendererMap[r.types[i]] = r;
  }
}

registerRenderer(actionTileRenderer);
registerRenderer(telemetryTilesRenderer);
registerRenderer(agentTileRenderer);
registerRenderer(mediaAudioTilesRenderer);
registerRenderer(inputTilesRenderer);
registerRenderer(contentTilesRenderer);
registerRenderer(dialTileRenderer);
registerRenderer(safetySwitchTilesRenderer);
registerRenderer(tallyVUTileRenderer);
registerRenderer(controlStripTileRenderer);
registerRenderer(fleetHudTilesRenderer);
registerRenderer(meetingTileRenderer);
registerRenderer(snippetTileRenderer);
registerRenderer(beaconTileRenderer);
registerRenderer(visualMatrixTilesRenderer);
registerRenderer(integrationTilesRenderer);
initOpsPanel();

export function paintTileCanvases(
  node: HTMLElement,
  w: MultiSpanWidget,
  ctx: TileContext,
  vinylAngle = 0
): void {
  if (w.type === "clock" || w.type === "sparkline" || w.type === "gauge") {
    paintTelemetryTileCanvas(node, w, ctx);
  } else if (w.type === "agent_status") {
    paintAgentTileCanvas(node, ctx);
  } else if (w.type === "media") {
    paintMediaTileCanvas(node, ctx, vinylAngle);
  } else if (w.type === "dial") {
    paintDialTileCanvas(node, w, ctx);
  } else if (w.type === "tally_vu") {
    paintTallyVUTileCanvas(node, ctx);
  } else if (w.type === "fleet_swimlane") {
    paintFleetHudCanvas(node, ctx);
  } else if (w.type === "meeting_bar") {
    paintMeetingBarCanvas(node, ctx);
  } else if (w.type === "core_matrix" || w.type === "glyph_matrix") {
    paintVisualMatrixCanvas(node, w, ctx);
  }
}

const INSTRUMENT_TYPES = new Set([
  "clock",
  "sparkline",
  "gauge",
  "dial",
  "tally_vu",
  "media",
  "safety_switch",
  "wol",
  "core_matrix",
  "glyph_matrix",
  "split_flap",
  "beacon",
  "mirror",
  "mirror_watch",
  "fleet_swimlane",
  "meeting_bar",
]);

function resolveBaseTier(type: string): "instrument" | "utility" {
  return INSTRUMENT_TYPES.has(type) ? "instrument" : "utility";
}

export function buildTile(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
  if (w.type === "button" || w.type === "toggle") {
    return actionTileRenderer.build(w, ctx);
  }

  const fb = ctx.state.feedbackResults[w.id];
  const card = document.createElement("section");
  const fbStyle = fb ? fb.style : "";
  const isAlert = fbStyle === "alert";
  const agentHot =
    w.type === "agent_status" &&
    Boolean(
      ctx.state.agentTiles[w.id] &&
        (ctx.state.agentTiles[w.id].state === "blocked" || ctx.state.agentTiles[w.id].state === "error")
    );
  const beaconHot =
    w.type === "beacon" &&
    Boolean((ctx.state.beacons[w.id] || ctx.state.beacons["default"])?.state === "fail");

  card.className =
    "tile" +
    (w.sticky ? " sticky" : "") +
    (isAlert || agentHot || beaconHot
      ? " alert"
      : fbStyle === "active"
        ? " fb-active"
        : fbStyle === "ok"
          ? " fb-ok"
          : fbStyle === "muted"
            ? " fb-muted"
            : "");
  card.dataset.id = w.id;
  card.dataset.type = w.type;
  card.dataset.tier = resolveBaseTier(w.type);
  if (w.type === "gauge") {
    card.dataset.metric = String(w.config?.metric || "mem");
  }
  applyProfilePlacementAttrs(card, w, ctx.state.currentProfile);

  if (w.type !== "gauge") {
    const head = document.createElement("div");
    head.className = "tile-head";
    const title = document.createElement("span");
    title.textContent = fb && fb.label ? fb.label : w.title;
    head.appendChild(title);

    const badges = document.createElement("span");
    badges.className = "tile-head-badges";
    if (isAlert || beaconHot) {
      const at = document.createElement("span");
      at.className = "tile-alert-tag";
      at.textContent = beaconHot ? "FAIL" : "ALERT";
      badges.appendChild(at);
    } else if (fbStyle === "ok") {
      const ok = document.createElement("span");
      ok.className = "tile-pin";
      ok.textContent = "OK";
      badges.appendChild(ok);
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

  const renderer = rendererMap[w.type];
  if (renderer) {
    card.appendChild(renderer.build(w, ctx));
  } else {
    const body = document.createElement("div");
    body.className = "tile-body";
    const fbBox = document.createElement("div");
    fbBox.className = "mono tiny muted";
    fbBox.textContent = "Unsupported tile type (" + w.type + ")";
    body.appendChild(fbBox);
    card.appendChild(body);
  }

  return card;
}

function syncTileShellFeedback(node: HTMLElement, w: MultiSpanWidget, ctx: TileContext): void {
  if (w.type === "button" || w.type === "toggle") return;
  const fb = ctx.state.feedbackResults[w.id];
  const fbStyle = fb ? fb.style : "";
  const isAlert = fbStyle === "alert";
  const agentHot =
    w.type === "agent_status" &&
    Boolean(
      ctx.state.agentTiles[w.id] &&
        (ctx.state.agentTiles[w.id].state === "blocked" || ctx.state.agentTiles[w.id].state === "error")
    );
  const beaconHot =
    w.type === "beacon" &&
    Boolean((ctx.state.beacons[w.id] || ctx.state.beacons["default"])?.state === "fail");
  node.className =
    "tile" +
    (w.sticky ? " sticky" : "") +
    (isAlert || agentHot || beaconHot
      ? " alert"
      : fbStyle === "active"
        ? " fb-active"
        : fbStyle === "ok"
          ? " fb-ok"
          : fbStyle === "muted"
            ? " fb-muted"
            : "");
  const head = node.querySelector<HTMLElement>(".tile-head");
  if (head) {
    const titleEl = head.firstElementChild as HTMLElement | null;
    if (titleEl) {
      titleEl.textContent = fb && fb.label ? fb.label : w.title;
    }
  }
}

export function patchTileNode(
  node: HTMLElement,
  w: MultiSpanWidget,
  ctx: TileContext,
  vinylAngle = 0
): HTMLElement {
  const renderer = rendererMap[w.type];
  if (renderer && typeof renderer.patch === "function" && renderer.patch(node, w, ctx)) {
    syncTileShellFeedback(node, w, ctx);
    return node;
  }
  const next = buildTile(w, ctx);
  if (node.parentNode) {
    node.parentNode.replaceChild(next, node);
  }
  paintTileCanvases(next, w, ctx, vinylAngle);
  return next;
}
