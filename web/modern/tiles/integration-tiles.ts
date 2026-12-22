import { MultiSpanWidget } from "../../runtime/types";
import { playSound } from "../soundpack";
import { createEmptyState } from "../ui";
import { TileContext, TileRenderer } from "./context";

export const integrationTilesRenderer: TileRenderer = {
  types: ["obs_scene", "scene_bridge"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body tile-body-top";

    if (w.type === "obs_scene") {
      const obs = ctx.state.obs;
      const statusRow = document.createElement("div");
      statusRow.className = "int-status-row mono tiny";
      const dot = document.createElement("span");
      dot.className = "live-dot" + (obs.recording || obs.streaming ? " pulse" : obs.connected ? "" : " idle");
      const stTxt = document.createElement("span");
      stTxt.textContent = obs.connected
        ? `OBS // ${obs.currentScene || "CONNECTED"}`
        : obs.error
          ? `OBS OFFLINE (${obs.error})`
          : "OBS // OFFLINE";
      statusRow.appendChild(dot);
      statusRow.appendChild(stTxt);
      body.appendChild(statusRow);

      const scenes = obs.scenes && obs.scenes.length ? obs.scenes : ["Main", "Code", "BRB"];
      const sceneBar = document.createElement("div");
      sceneBar.className = "int-pills-row";
      for (const sc of scenes.slice(0, 6)) {
        const active = obs.currentScene === sc;
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn btn-pill" + (active ? " btn-crimson" : "");
        b.setAttribute("aria-pressed", active ? "true" : "false");
        b.textContent = sc.toUpperCase();
        b.onclick = () => {
          playSound("click");
          ctx.actions.vibrate(12);
          ctx.actions.sendCommand("obs.cmd", "scene", { scene: sc }, (err, res) => {
            if (err) {
              ctx.actions.showToast("OBS scene failed: " + err.message, "error");
              return;
            }
            if (res) ctx.actions.setOBSState(res);
          });
        };
        sceneBar.appendChild(b);
      }
      body.appendChild(sceneBar);

      const transportRow = document.createElement("div");
      transportRow.className = "int-pills-row";
      const toggles: Array<[string, string, boolean]> = [
        ["stream.toggle", obs.streaming ? "STOP STREAM" : "STREAM", obs.streaming],
        ["record.toggle", obs.recording ? "STOP REC" : "REC", obs.recording],
        ["replay.save", "REPLAY", false],
      ];
      for (const [cmd, lbl, hot] of toggles) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn btn-pill" + (hot ? " btn-crimson" : "");
        b.setAttribute("aria-pressed", hot ? "true" : "false");
        b.textContent = lbl;
        b.onclick = () => {
          playSound("click");
          ctx.actions.vibrate(15);
          ctx.actions.sendCommand("obs.cmd", cmd, {}, (err, res) => {
            if (err) {
              ctx.actions.showToast("OBS command failed: " + err.message, "error");
              return;
            }
            if (res) ctx.actions.setOBSState(res);
            ctx.actions.showToast(`OBS ${lbl} OK`, "ok");
          });
        };
        transportRow.appendChild(b);
      }
      body.appendChild(transportRow);

      if (obs.inputs && obs.inputs.length > 0) {
        const inputsRow = document.createElement("div");
        inputsRow.className = "int-pills-row";
        for (const inp of obs.inputs.slice(0, 4)) {
          const b = document.createElement("button");
          b.type = "button";
          b.className = "btn btn-pill" + (inp.muted ? " btn-crimson" : "");
          b.textContent = `${inp.name.toUpperCase()}: ${inp.muted ? "MUTED" : "LIVE"}`;
          b.onclick = () => {
            playSound("click");
            ctx.actions.sendCommand("obs.cmd", "input.mute", { input: inp.name, muted: !inp.muted }, (err, res) => {
              if (err) {
                ctx.actions.showToast("OBS mute failed: " + err.message, "error");
                return;
              }
              if (res) ctx.actions.setOBSState(res);
            });
          };
          inputsRow.appendChild(b);
        }
        body.appendChild(inputsRow);
      }
      return body;
    }

    // scene_bridge (Home Assistant / LAN MQTT)
    const mq = ctx.state.mqtt;
    const statusRow = document.createElement("div");
    statusRow.className = "int-status-row mono tiny";
    const dot = document.createElement("span");
    dot.className = "live-dot" + (mq.connected ? "" : " idle");
    const stTxt = document.createElement("span");
    stTxt.textContent = mq.connected
      ? `MQTT // ${mq.broker || "LAN CONNECTED"}`
      : mq.error
        ? `MQTT OFFLINE (${mq.error})`
        : "MQTT // STANDBY";
    statusRow.appendChild(dot);
    statusRow.appendChild(stTxt);
    body.appendChild(statusRow);

    const scenes = ctx.state.integrations?.mqtt?.scenes || [];
    const bar = document.createElement("div");
    bar.className = "int-pills-row";
    if (!scenes.length) {
      bar.appendChild(createEmptyState("No LAN MQTT scenes configured in deck.integrations.mqtt.scenes."));
    } else {
      for (const sc of scenes.slice(0, 8)) {
        const active = mq.lastScene === sc.id;
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn btn-pill" + (active ? " btn-crimson" : "");
        b.textContent = String(sc.label || sc.id).toUpperCase();
        b.onclick = () => {
          playSound("click");
          ctx.actions.vibrate(12);
          ctx.actions.sendCommand("mqtt.scene", sc.id, {}, (err, res) => {
            if (err) {
              ctx.actions.showToast("Scene failed: " + err.message, "error");
              return;
            }
            if (res) ctx.actions.setMQTTState(res);
            ctx.actions.showToast(`Scene "${sc.label}" triggered`, "ok");
          });
        };
        bar.appendChild(b);
      }
    }
    body.appendChild(bar);
    return body;
  },
};
