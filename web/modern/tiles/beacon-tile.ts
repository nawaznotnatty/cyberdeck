import { BeaconStatus, MultiSpanWidget } from "../../runtime/types";
import { TileContext, TileRenderer } from "./context";

export const beaconTileRenderer: TileRenderer = {
  types: ["beacon"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const b: BeaconStatus = ctx.state.beacons[w.id] ||
      ctx.state.beacons["default"] || {
        tileId: w.id,
        state: String(w.config?.state || "idle"),
        command: String(w.config?.command || "cyberdeck watch -- <cmd>"),
      };
    const st = String(b.state || "idle").toLowerCase();
    const isFail = st === "fail";
    const isRun = st === "running";
    const isPass = st === "pass";

    const body = document.createElement("div");
    body.className =
      "tile-body beacon-body" +
      (isFail ? " beacon-fail" : isPass ? " beacon-pass" : isRun ? " beacon-running" : "");

    const topRow = document.createElement("div");
    topRow.className = "beacon-top-row";

    const stateWrap = document.createElement("div");
    stateWrap.className = "beacon-state-wrap";

    const dot = document.createElement("span");
    dot.className = "live-dot" + (isRun ? " pulse" : isFail ? " beacon-dot-inv" : isPass ? "" : " idle");
    dot.setAttribute("aria-hidden", "true");

    const stateLabel = document.createElement("div");
    stateLabel.className = "tile-val tile-val-sm mono";
    stateLabel.textContent = isFail ? "FAIL" : isPass ? "PASS" : isRun ? "RUNNING" : "IDLE";

    stateWrap.appendChild(dot);
    stateWrap.appendChild(stateLabel);

    const metaTag = document.createElement("span");
    metaTag.className = "tag mono" + (isFail ? " beacon-tag-inv" : "");
    if (isFail) {
      metaTag.textContent = `EXIT ${b.exitCode ?? 1}`;
    } else if (typeof b.durationMs === "number" && b.durationMs > 0) {
      metaTag.textContent = `${(b.durationMs / 1000).toFixed(1)}S`;
    } else {
      metaTag.textContent = st.toUpperCase();
    }

    topRow.appendChild(stateWrap);
    topRow.appendChild(metaTag);

    const cmd = document.createElement("div");
    cmd.className = "mono tiny beacon-cmd";
    cmd.textContent = b.command || "cyberdeck watch -- <cmd>";

    const lastLine = document.createElement("div");
    lastLine.className = "mono tiny beacon-lastline";
    lastLine.textContent = b.lastLine || (isRun ? "Executing watch target..." : "Awaiting watch event");

    body.appendChild(topRow);
    body.appendChild(cmd);
    body.appendChild(lastLine);
    return body;
  },
};
