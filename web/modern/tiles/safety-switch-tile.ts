import { MultiSpanWidget } from "../../runtime/types";
import { createIcon, setBtnContent } from "../icons";
import { playSound } from "../soundpack";
import { TileContext, TileRenderer } from "./context";

const uncoveredMap = new Map<string, boolean>();

export const safetySwitchTilesRenderer: TileRenderer = {
  types: ["safety_switch", "wol"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body safety-body";

    const isWoL = w.type === "wol";
    const uncovered = Boolean(uncoveredMap.get(w.id));
    const hasArm = Boolean(ctx.state.armToken);

    const wrap = document.createElement("div");
    wrap.className = "safety-switch-wrap" + (uncovered ? " is-uncovered" : "");

    const statusBar = document.createElement("div");
    statusBar.className = "safety-status-row mono tiny";
    const stateTag = document.createElement("span");
    stateTag.className = "tag mono" + (uncovered && hasArm ? " tag-accent" : "");
    stateTag.textContent = !uncovered ? "COVER LOCKED" : hasArm ? "ARMED // READY" : "NEEDS ARMED";
    statusBar.appendChild(stateTag);

    const targetMeta = document.createElement("span");
    targetMeta.className = "muted";
    if (isWoL) {
      const hostId = String(w.config?.hostId || "");
      const host = ctx.state.fleetHosts.find((h) => h.id === hostId);
      targetMeta.textContent = "WOL // " + (host ? host.name.toUpperCase() : String(w.config?.mac || "LAN HOST").toUpperCase());
    } else {
      const actTarget = w.action?.target || String(w.config?.target || w.id);
      targetMeta.textContent = `MACRO // ${actTarget.toUpperCase()}`;
    }
    statusBar.appendChild(targetMeta);

    const guardChamber = document.createElement("div");
    guardChamber.className = "safety-chamber" + (uncovered ? " is-open" : "");

    const fireBtn = document.createElement("button");
    fireBtn.type = "button";
    const canFire = uncovered && hasArm;
    fireBtn.className = "btn safety-fire-btn" + (canFire ? " btn-crimson" : "");
    fireBtn.disabled = !uncovered;
    fireBtn.tabIndex = uncovered ? 0 : -1;
    setBtnContent(
      fireBtn,
      hasArm ? "unlock" : "lock",
      isWoL ? (hasArm ? "WAKE HOST" : "ARM TO WAKE") : hasArm ? "FIRE SWITCH" : "ARM TO FIRE"
    );

    fireBtn.onclick = () => {
      if (!uncoveredMap.get(w.id)) return;
      const armTok = ctx.state.armToken;
      if (!armTok) {
        playSound("alert");
        ctx.actions.showToast("Switch topbar LOCKED -> ARMED (ops:admin) first", "error");
        return;
      }
      playSound("arm");
      ctx.actions.vibrate(25);
      fireBtn.disabled = true;

      if (isWoL) {
        const hostId = String(w.config?.hostId || "");
        const mac = String(w.config?.mac || "");
        const broadcast = String(w.config?.broadcast || "");
        ctx.actions.wakeHost({ hostId: hostId || undefined, mac: mac || undefined, broadcast: broadcast || undefined }, armTok, (err) => {
          ctx.actions.resetArmUI();
          uncoveredMap.set(w.id, false);
          ctx.actions.patchTileById(w.id);
          if (err) {
            ctx.actions.showToast("WoL failed: " + err.message, "error");
            return;
          }
          ctx.actions.showToast("Magic packet sent", "ok");
        });
        return;
      }

      const target = w.action?.target || String(w.config?.target || w.id);
      const kind = w.action?.kind || "macro";
      const params: Record<string, unknown> = {
        ...(w.action?.params || {}),
        kind,
        safetySwitch: true,
      };
      ctx.actions.sendCommand(
        "safety.exec",
        target,
        params,
        (err) => {
          ctx.actions.resetArmUI();
          uncoveredMap.set(w.id, false);
          ctx.actions.patchTileById(w.id);
          if (err) {
            ctx.actions.showToast("Safety switch failed: " + err.message, "error");
            return;
          }
          ctx.actions.showToast(`${w.title} executed`, "ok");
        },
        armTok
      );
    };

    const coverBtn = document.createElement("button");
    coverBtn.type = "button";
    coverBtn.className = "safety-cover mono" + (uncovered ? " is-open" : "");
    coverBtn.setAttribute("aria-pressed", uncovered ? "true" : "false");
    const coverIcon = createIcon(uncovered ? "unlock" : "shield", 16);
    const coverLabel = document.createElement("span");
    coverLabel.textContent = uncovered ? "CLOSE COVER" : "FLIP COVER";
    coverBtn.appendChild(coverIcon);
    coverBtn.appendChild(coverLabel);
    coverBtn.onclick = () => {
      playSound("click");
      ctx.actions.vibrate(15);
      uncoveredMap.set(w.id, !uncoveredMap.get(w.id));
      ctx.actions.patchTileById(w.id);
    };

    guardChamber.appendChild(fireBtn);
    guardChamber.appendChild(coverBtn);

    wrap.appendChild(statusBar);
    wrap.appendChild(guardChamber);
    body.appendChild(wrap);
    return body;
  },
};
