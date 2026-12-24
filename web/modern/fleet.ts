import { CyberdeckClient } from "../runtime/client";
import { FleetHostRef } from "../runtime/types";
import { playSound } from "./soundpack";
import { AppStore, pushSnapshotHistories } from "./store";
import { showToast } from "./ui";

export interface FleetController {
  refreshHosts(): void;
  renderSwitcher(): void;
  selectHost(hostId: string): void;
  pollActiveRemote(): void;
  sendActiveCommand(
    action: string,
    target: string,
    params?: Record<string, unknown>,
    cb?: (err: Error | null, data: any) => void,
    armToken?: string
  ): void;
}

export function createFleetController(
  store: AppStore,
  client: CyberdeckClient,
  onRemoteTelemetry: () => void,
  onHostChanged: () => void
): FleetController {
  let pollTimer: number | null = null;
  let telemetryReqSeq = 0;

  const stopPolling = (): void => {
    if (pollTimer !== null) {
      window.clearInterval(pollTimer);
      pollTimer = null;
    }
  };

  const pollActiveRemote = (): void => {
    const hid = store.state.activeFleetHostId;
    if (!hid) return;
    const reqSeq = ++telemetryReqSeq;
    client.getFleetTelemetry(hid, (err, _st, data) => {
      if (reqSeq !== telemetryReqSeq || store.state.activeFleetHostId !== hid) return;
      if (!err && data) {
        store.state.telemetry = data;
        pushSnapshotHistories(store.state, data);
        onRemoteTelemetry();
      }
    });
  };

  const renderSwitcher = (): void => {
    const hostEl = document.getElementById("fleet-switcher");
    if (!hostEl) return;
    const hosts: FleetHostRef[] = store.state.fleetHosts || [];
    if (!hosts.length) {
      hostEl.classList.add("hidden");
      hostEl.innerHTML = "";
      return;
    }
    hostEl.classList.remove("hidden");
    hostEl.innerHTML = "";

    const frag = document.createDocumentFragment();
    const localBtn = document.createElement("button");
    localBtn.type = "button";
    localBtn.className = "btn btn-pill fleet-pill" + (!store.state.activeFleetHostId ? " btn-crimson" : "");
    localBtn.textContent = "LOCAL";
    localBtn.setAttribute("aria-pressed", !store.state.activeFleetHostId ? "true" : "false");
    localBtn.onclick = () => selectHost("");
    frag.appendChild(localBtn);

    for (const h of hosts) {
      const active = store.state.activeFleetHostId === h.id;
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn btn-pill fleet-pill" + (active ? " btn-crimson" : "");
      b.textContent = String(h.name || h.id).toUpperCase();
      b.title = `${h.origin}${h.hasCredential ? " (PAIRED)" : " (NO CREDENTIAL)"}`;
      b.setAttribute("aria-pressed", active ? "true" : "false");
      b.onclick = () => selectHost(h.id);
      frag.appendChild(b);
    }
    hostEl.appendChild(frag);
  };

  const selectHost = (hostId: string): void => {
    playSound("click");
    stopPolling();
    const reqSeq = ++telemetryReqSeq;
    store.state.activeFleetHostId = hostId;
    renderSwitcher();

    if (!hostId) {
      client.requestJSON("GET", "/api/v1/telemetry", null, (err, _st, data) => {
        if (reqSeq !== telemetryReqSeq || store.state.activeFleetHostId !== "") return;
        if (!err && data) {
          store.state.telemetry = data;
          pushSnapshotHistories(store.state, data);
          onRemoteTelemetry();
        }
      });
      onHostChanged();
      showToast("Switched to LOCAL HOST", "ok");
      return;
    }

    const host = (store.state.fleetHosts || []).find((h) => h.id === hostId);
    if (host && !host.hasCredential) {
      showToast(`Remote host ${host.name} has no paired credential escrowed`, "error");
    }
    pollActiveRemote();
    pollTimer = window.setInterval(() => {
      if (!document.hidden && store.state.activeFleetHostId === hostId) {
        pollActiveRemote();
      }
    }, 2500);
    onHostChanged();
    showToast("Fleet target: " + (host?.name || hostId).toUpperCase(), "info");
  };

  const refreshHosts = (): void => {
    client.listFleetHosts((err, _st, data) => {
      if (!err && data && Array.isArray(data.hosts)) {
        store.state.fleetHosts = data.hosts;
        if (
          store.state.activeFleetHostId &&
          !data.hosts.some((h) => h.id === store.state.activeFleetHostId)
        ) {
          store.state.activeFleetHostId = "";
          stopPolling();
        }
        renderSwitcher();
      }
    });
  };

  const sendActiveCommand = (
    action: string,
    target: string,
    params?: Record<string, unknown>,
    cb?: (err: Error | null, data: any) => void,
    armToken?: string
  ): void => {
    const hid = store.state.activeFleetHostId;
    if (!hid) {
      client.sendCommand(action, target, params, cb, armToken);
      return;
    }
    const remoteAllowed =
      action === "state.sync" ||
      action === "media.cmd" ||
      action === "audio.set" ||
      action === "audio.profile.apply" ||
      action === "macro.exec";
    if (remoteAllowed) {
      client.sendFleetCommand(hid, action, target, params, (err, _st, data) => {
        if (cb) cb(err, data);
      }, armToken);
    } else {
      client.sendCommand(action, target, params, cb, armToken);
    }
  };

  return {
    refreshHosts,
    renderSwitcher,
    selectHost,
    pollActiveRemote,
    sendActiveCommand,
  };
}
