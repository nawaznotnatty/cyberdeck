import { MultiSpanWidget } from "../../runtime/types";
import { CONTEXT_PACK_ORDER, CONTEXT_PACKS, ContextPackId, detectContextPack } from "../context-packs";
import { setBtnContent } from "../icons";
import { playSound } from "../soundpack";
import { TileContext, TileRenderer } from "./context";

let manualPackOverride: ContextPackId | "auto" = "auto";

export const controlStripTileRenderer: TileRenderer = {
  types: ["control_strip"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body control-strip-body";

    const detected = detectContextPack(ctx.state.activeWindow, ctx.state.activePage);
    const activePackId: ContextPackId =
      manualPackOverride !== "auto"
        ? manualPackOverride
        : typeof w.config?.pack === "string" && CONTEXT_PACKS[w.config.pack as ContextPackId]
          ? (w.config.pack as ContextPackId)
          : detected;
    const pack = CONTEXT_PACKS[activePackId];

    const header = document.createElement("div");
    header.className = "cstrip-header";

    const winLabel = document.createElement("span");
    winLabel.className = "mono tiny muted cstrip-win";
    const appText = ctx.state.activeWindow.appId || ctx.state.activeWindow.title || pack.matchHint;
    const fullLabel = `${pack.label} // ${String(appText).toUpperCase()}`;
    winLabel.textContent = fullLabel;
    winLabel.title = fullLabel;

    const switcher = document.createElement("div");
    switcher.className = "cstrip-mode-pills";

    const mkModeBtn = (id: ContextPackId | "auto", label: string) => {
      const active = manualPackOverride === id || (manualPackOverride === "auto" && id === "auto");
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn btn-pill cstrip-mode-btn" + (active ? " btn-inverted" : "");
      b.textContent = label;
      b.setAttribute("aria-pressed", active ? "true" : "false");
      b.onclick = () => {
        playSound("click");
        manualPackOverride = id;
        ctx.actions.patchTileById(w.id);
      };
      return b;
    };

    switcher.appendChild(mkModeBtn("auto", "AUTO"));
    for (const id of CONTEXT_PACK_ORDER) {
      switcher.appendChild(mkModeBtn(id, id.toUpperCase()));
    }

    header.appendChild(winLabel);
    header.appendChild(switcher);

    const strip = document.createElement("div");
    strip.className = "cstrip-actions";
    for (const act of pack.actions) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "btn btn-pill cstrip-act-btn";
      setBtnContent(btn, act.icon, act.label);
      btn.onclick = () => {
        playSound("click");
        ctx.actions.vibrate(12);
        let params = act.params || {};
        if (act.action === "audio.set" && act.target === "master") {
          params = { muted: !ctx.state.audioState.masterMuted };
        }
        ctx.actions.sendCommand(act.action, act.target, params, (err) => {
          if (err) {
            ctx.actions.showToast(`${act.label} failed: ${err.message}`, "error");
            return;
          }
          if (act.action === "audio.set") {
            ctx.actions.setAudioMasterMuted(!ctx.state.audioState.masterMuted);
          }
          ctx.actions.showToast(`${act.label} sent`, "ok");
        });
      };
      strip.appendChild(btn);
    }

    body.appendChild(header);
    body.appendChild(strip);
    return body;
  },
};
