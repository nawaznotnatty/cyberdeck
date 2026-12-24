import { CyberdeckClient, TransportKind } from "../runtime/client";
import { clearImageSrc } from "../runtime/format";
import {
  AudioRoutingProfile,
  DeckDef,
  MAX_CHART_POINTS,
  MultiSpanWidget,
  TelemetrySnapshot,
  WireEnvelope,
} from "../runtime/types";
import { AmbientController } from "./ambient";
import { EditorController } from "./editor";
import { FleetController } from "./fleet";
import {
  setSatelliteFetchError,
  setSatelliteMacroEventHandler,
  setSatellitesSnapshot,
  upsertSatelliteSnapshot,
} from "./satellites";
import { ModalsController } from "./modals";
import { nativeVibrate } from "./native-bridge";
import { NotificationsController } from "./notifications";
import { PageTabsDeps, movePageByDelta, renderPageTabsWithFolders } from "./page-folders";
import { PairingController } from "./pairing";
import { playSound } from "./soundpack";
import { SplitPaneController } from "./split-pane";
import {
  AppStore,
  DEFAULT_AUDIO_PROFILES,
  applyFeedbackMap,
  cleanupMirrorResources,
  createEmptyMetricHistories,
  getActivePage,
  getPalette,
  getResolvedPageWidgets,
  getTheme,
  getViewportProfile,
  isHighRiskMacro,
  projectDeckForProfile,
  pushSnapshotHistories,
  upsertPendingApproval,
} from "./store";
import { TileContext } from "./tiles/context";
import { syncVinylAnimation } from "./tiles/media-audio-tiles";
import { buildTile, patchTileNode } from "./tiles/registry";
import { invalidateClockCache, renderClocks, updateLiveMeters } from "./tiles/telemetry-tiles";
import { el, showToast } from "./ui";
import { runViewTransition } from "./view-transition";

const ALL_METRICS = ["cpu", "mem", "disk", "gpu", "net_rx", "net_tx", "cpu_temp", "gpu_temp", "battery"];

export interface TransportDeps {
  modals: ModalsController;
  pairing: PairingController;
  editor: EditorController;
}

export interface TransportController {
  setFleet(fleet: FleetController): void;
  setAmbient(ambient: AmbientController): void;
  setNotifications(notifications: NotificationsController): void;
  setSplitPane(splitPane: SplitPaneController): void;
  setOnEvent(fn: (source: string, message: string) => void): void;
  syncTopbarTallyAndPulse(): void;
  loadInitialState(): void;
  handleEnvelope(env: WireEnvelope): void;
  handleTransport(kind: TransportKind): void;
  switchPage(pageId: string, focusTab?: boolean): void;
  dispatchWidgetAction(w: MultiSpanWidget): void;
  renderDeck(): void;
  scheduleRenderDeck(): void;
  syncRenderedDeckFromCanonical(): void;
  patchTileById(widgetId: string): void;
  patchTilesByType(tileType: string): void;
  connectPty(out: HTMLElement, conn: HTMLButtonElement): void;
  disconnectPty(): void;
  cleanupMirror(): void;
  flushOnVisible(): void;
  initListeners(): void;
}

export function createTransportController(
  store: AppStore,
  client: CyberdeckClient,
  deps: TransportDeps
): TransportController {
  let deckRenderRAF: number | null = null;
  let pendingDeckRender = false;
  let liveMetersRAF: number | null = null;
  let pendingLiveMeters = false;
  let fleetCtrl: FleetController | null = null;
  let ambientCtrl: AmbientController | null = null;
  let notificationsCtrl: NotificationsController | null = null;
  let splitPaneCtrl: SplitPaneController | null = null;
  let onEventCb: ((source: string, message: string) => void) | null = null;

  const setFleet = (fleet: FleetController): void => {
    fleetCtrl = fleet;
  };
  const setAmbient = (ambient: AmbientController): void => {
    ambientCtrl = ambient;
  };
  const setNotifications = (notifications: NotificationsController): void => {
    notificationsCtrl = notifications;
  };
  const setSplitPane = (splitPane: SplitPaneController): void => {
    splitPaneCtrl = splitPane;
  };
  const setOnEvent = (fn: (source: string, message: string) => void): void => {
    onEventCb = fn;
  };

  const syncTopbarTallyAndPulse = (): void => {
    const s = store.state;
    const bar = document.getElementById("topbar-tally");
    const muted = Boolean(s.tally.muted || s.audioState.masterMuted);
    const onCall = Boolean(s.tally.onCall || s.focus.inMeeting);
    const onAir = Boolean(s.tally.onAir || s.obs.streaming || s.obs.recording);

    if (bar) {
      bar.innerHTML = "";
      const items: Array<[string, boolean]> = [];
      if (onAir) items.push(["ON AIR", true]);
      if (onCall || s.focus.inMeeting) items.push([s.focus.inMeeting ? "IN MEETING" : "ON CALL", true]);
      if (muted) items.push(["MUTED", false]);
      if (items.length === 0) {
        bar.classList.add("hidden");
      } else {
        bar.classList.remove("hidden");
        for (const [label, isAccent] of items) {
          const pill = document.createElement("span");
          pill.className = "tag mono" + (isAccent ? " tag-accent" : "");
          pill.textContent = label;
          bar.appendChild(pill);
        }
      }
    }

    const pulse = document.getElementById("edge-pulse");
    if (pulse) {
      const hasAgentAlert = Object.values(s.agentTiles || {}).some(
        (a) => a.state === "blocked" || a.state === "error"
      );
      const hasBeaconFail = Object.values(s.beacons || {}).some((b) => b.state === "fail");
      const active = onAir || s.approvalQueue.length > 0 || hasAgentAlert || hasBeaconFail;
      pulse.classList.toggle("is-active", active);
      pulse.classList.toggle("is-critical", s.approvalQueue.length > 0 || hasAgentAlert || hasBeaconFail);
    }
  };

  const findGridNodeById = (grid: HTMLElement, widgetId: string): HTMLElement | null => {
    const children = grid.children;
    for (let i = 0; i < children.length; i++) {
      const child = children[i] as HTMLElement;
      if (child.dataset && child.dataset.id === widgetId) return child;
    }
    return null;
  };

  const closePtySocket = (): void => {
    const prev = store.state.ptyWS;
    if (!prev) return;
    store.state.ptyWS = null;
    prev.onopen = null;
    prev.onmessage = null;
    prev.onerror = null;
    prev.onclose = null;
    try {
      prev.close();
    } catch (_e) {}
  };

  const disconnectPty = (): void => {
    closePtySocket();
    patchTilesByType("terminal");
    if (splitPaneCtrl) splitPaneCtrl.refreshIfOpen();
  };

  const appendPtyText = (chunk: string): void => {
    store.state.ptyBuffer = (store.state.ptyBuffer + chunk).slice(-8000);
    const splitOut = document.getElementById("split-pty-out");
    if (splitOut) {
      splitOut.textContent = store.state.ptyBuffer;
      splitOut.scrollTop = splitOut.scrollHeight;
    }
    const tileOuts = document.querySelectorAll<HTMLElement>("pre.pty-out:not(#split-pty-out)");
    for (let i = 0; i < tileOuts.length; i++) {
      tileOuts[i].textContent = store.state.ptyBuffer;
      tileOuts[i].scrollTop = tileOuts[i].scrollHeight;
    }
  };

  const connectPty = (out: HTMLElement, conn: HTMLButtonElement): void => {
    if (!store.state.armToken) {
      appendPtyText("[ERROR] Switch LOCKED -> ARMED first.\n");
      return;
    }
    conn.disabled = true;
    client.requestJSON("POST", "/api/v1/interlock/arm", { scope: "terminal:pty" }, (err, _st, data) => {
      conn.disabled = false;
      deps.modals.resetArmUI();
      if (err || !data || !data.armToken) {
        const msg = err ? err.message : "terminal:pty arm denied";
        appendPtyText("[ERROR] " + msg + "\n");
        showToast("PTY connect failed: " + msg, "error");
        return;
      }
      const proto = window.location.protocol === "https:" ? "wss://" : "ws://";
      const armTok = String(data.armToken);
      const tokQuery = client.getToken() ? "?token=" + encodeURIComponent(client.getToken()) : "";
      const url = proto + window.location.host + "/api/v1/pty/ws" + tokQuery;
      closePtySocket();
      let ws: WebSocket;
      try {
        ws = new WebSocket(url);
      } catch (_e) {
        appendPtyText("[ERROR] PTY WebSocket initialization failed.\n");
        showToast("PTY connect failed", "error");
        patchTilesByType("terminal");
        if (splitPaneCtrl) splitPaneCtrl.refreshIfOpen();
        return;
      }
      store.state.ptyWS = ws;
      ws.onopen = () => {
        if (store.state.ptyWS !== ws) return;
        ws.send(JSON.stringify({ type: "pty.auth", armToken: armTok }));
      };
      ws.onmessage = (ev) => {
        if (store.state.ptyWS !== ws) return;
        try {
          const msg = JSON.parse(String(ev.data));
          if (msg.type === "pty.data") {
            appendPtyText(String(msg.payload));
          } else if (msg.type === "error" && msg.payload && msg.payload.error) {
            appendPtyText("[ERROR] " + String(msg.payload.error) + "\n");
          }
        } catch (parseErr) {
          appendPtyText("[WARN] malformed PTY frame: " + String(parseErr) + "\n");
        }
      };
      ws.onerror = () => {
        if (store.state.ptyWS !== ws) return;
        appendPtyText("[ERROR] PTY WebSocket connection failed.\n");
      };
      ws.onclose = () => {
        if (store.state.ptyWS === ws) store.state.ptyWS = null;
        patchTilesByType("terminal");
        if (splitPaneCtrl) splitPaneCtrl.refreshIfOpen();
      };
      if (out.isConnected) {
        out.textContent = store.state.ptyBuffer;
        out.scrollTop = out.scrollHeight;
      }
      conn.textContent = "DISCONNECT";
      patchTilesByType("terminal");
      if (splitPaneCtrl) splitPaneCtrl.refreshIfOpen();
    });
  };

  const cleanupMirror = (): void => {
    cleanupMirrorResources(store.state.mirror);
    if (typeof document !== "undefined") {
      const imgs = document.querySelectorAll<HTMLImageElement>("img.mirror-img");
      for (let i = 0; i < imgs.length; i++) {
        clearImageSrc(imgs[i]);
      }
    }
    store.state.mirror.streaming = false;
    store.state.mirror.activeTransport = "none";
  };

  const getTileContext = (): TileContext => {
    const s = store.state;
    const pal = getPalette();
    return {
      state: {
        telemetry: s.telemetry,
        metricHistories: s.metricHistories,
        agentTiles: s.agentTiles,
        feedbackResults: s.feedbackResults,
        toggleStates: s.toggleStates,
        capabilities: s.capabilities,
        mediaState: s.mediaState,
        audioState: s.audioState,
        audioProfiles: s.audioProfiles,
        activeAudioProfile: s.activeAudioProfile,
        notes: s.notes,
        files: s.files,
        feedData: s.feedData,
        mirror: s.mirror,
        ptyConnected: Boolean(s.ptyWS && s.ptyWS.readyState !== 2 && s.ptyWS.readyState !== 3),
        ptyBuffer: s.ptyBuffer,
        drafts: s.drafts,
        isUploading: s.isUploading,
        uploadStatus: s.uploadStatus,
        touchpadSens: s.touchpadSens,
        currentProfile: s.currentProfile,
        glyphs: s.glyphs,
        beacons: s.beacons,
        tally: s.tally,
        focus: s.focus,
        audioPeak: s.audioPeak,
        agentBudget: s.agentBudget,
        obs: s.obs,
        mqtt: s.mqtt,
        gitStatus: s.gitStatus,
        activeWindow: s.activeWindow,
        activePage: getActivePage(s),
        snippets: (s.canonicalDeck && s.canonicalDeck.snippets) || (s.deck && s.deck.snippets) || [],
        integrations: (s.canonicalDeck && s.canonicalDeck.integrations) || (s.deck && s.deck.integrations) || undefined,
        fleetHosts: s.fleetHosts,
        armToken: s.armToken,
      },
      actions: {
        vibrate: nativeVibrate,
        showToast,
        dispatchWidgetAction,
        sendCommand: (action, target, params, cb, armTok) => {
          if (action === "pty.data.raw") {
            if (s.ptyWS && s.ptyWS.readyState === 1) {
              try {
                s.ptyWS.send(JSON.stringify({ type: "pty.data", data: target }));
              } catch (_e) {
                showToast("PTY send failed", "error");
              }
            }
            return;
          }
          if (fleetCtrl) {
            fleetCtrl.sendActiveCommand(action, target, params, cb, armTok);
            return;
          }
          client.sendCommand(action, target, params, cb, armTok);
        },
        requestJSON: (m, p, b, cb, extraHeaders) => client.requestJSON(m, p, b, cb, extraHeaders),
        uploadFile: (p, f, cb, extraHeaders) => client.uploadFile(p, f, cb, extraHeaders),
        sendWebRTCOffer: (req, cb) => client.sendWebRTCOffer(req, cb),
        authQuery: () => client.authQuery(),
        patchTileById,
        patchTilesByType,
        scheduleRenderDeck,
        connectPty,
        disconnectPty,
        setMediaState: (next) => {
          s.mediaState = next;
        },
        setAudioState: (next) => {
          s.audioState = next;
          syncTopbarTallyAndPulse();
        },
        setAudioMasterMuted: (muted) => {
          s.audioState.masterMuted = muted;
          s.tally.muted = muted;
          syncTopbarTallyAndPulse();
        },
        setAudioProfiles: (profiles: AudioRoutingProfile[], activeId?: string) => {
          s.audioProfiles = profiles;
          if (typeof activeId === "string") {
            s.activeAudioProfile = activeId;
          }
        },
        setActiveAudioProfile: (profileId: string) => {
          s.activeAudioProfile = profileId;
        },
        setTouchpadSens: (sens) => {
          s.touchpadSens = sens;
        },
        setDraft: (key, value) => {
          s.drafts[key] = value;
        },
        updateMirror: (patch) => {
          Object.assign(s.mirror, patch);
        },
        cleanupMirror: () => {
          cleanupMirrorResources(s.mirror);
        },
        setUploadState: (isUploading, uploadStatus) => {
          s.isUploading = isUploading;
          s.uploadStatus = uploadStatus;
        },
        setFiles: (nextFiles) => {
          s.files = nextFiles;
        },
        syncVinylAnimation: () => syncVinylAnimation(store),
        resetArmUI: () => deps.modals.resetArmUI(),
        openQRShareModal: (opts) => deps.modals.openQRShareModal(opts),
        setFocusState: (next) => {
          s.focus = next;
          patchTilesByType("meeting_bar");
          syncTopbarTallyAndPulse();
        },
        setGitStatus: (next) => {
          s.gitStatus = next;
          patchTilesByType("git_status");
        },
        setOBSState: (next) => {
          s.obs = next;
          patchTilesByType("obs_scene");
          syncTopbarTallyAndPulse();
        },
        setMQTTState: (next) => {
          s.mqtt = next;
          patchTilesByType("scene_bridge");
        },
        setTallyState: (next) => {
          s.tally = next;
          patchTilesByType("tally_vu");
          syncTopbarTallyAndPulse();
        },
        focusPomodoro: (action, params, cb) => client.focusPomodoro(action, params, cb),
        injectSnippet: (id, armToken, cb) => client.injectSnippet(id, armToken, cb),
        wakeHost: (req, armToken, cb) => client.wakeHost(req, armToken, cb),
      },
      meta: {
        theme: getTheme(),
        palette: pal,
        dotShape: pal.shape,
      },
    };
  };

  const switchPage = (pageId: string, focusTab = false): void => {
    if (!pageId) return;
    const changed = store.state.activePageId !== pageId;
    store.state.activePageId = pageId;
    const applySwitch = () => {
      renderDeck();
      if (focusTab) {
        const nextTab = document.getElementById("tab-" + pageId);
        if (nextTab) nextTab.focus();
      }
    };
    if (changed) {
      runViewTransition(applySwitch, { type: "page-switch" });
    } else {
      applySwitch();
    }
    client.sendCommand("subscribe", pageId, { metrics: ALL_METRICS });
  };

  const dispatchWidgetAction = (w: MultiSpanWidget): void => {
    const s = store.state;
    if (!w.action || !w.action.kind || w.action.kind === "none") {
      if (w.type === "toggle") {
        s.toggleStates[w.id] = !s.toggleStates[w.id];
        patchTileById(w.id);
      }
      return;
    }
    const kind = w.action.kind;
    const target = w.action.target || "";
    const params: Record<string, unknown> = w.action.params ? { ...w.action.params } : {};

    if (kind === "macro") {
      const macros = (s.canonicalDeck && s.canonicalDeck.macros) || (s.deck && s.deck.macros) || [];
      const highRisk = isHighRiskMacro(macros, target);
      const usedArm = s.armToken;
      client.sendCommand(
        "macro.exec",
        target,
        params,
        (err) => {
          if (highRisk && usedArm) deps.modals.resetArmUI();
          if (err) {
            showToast("Action failed: " + err.message, "error");
            return;
          }
          if (w.type === "toggle") {
            s.toggleStates[w.id] = !s.toggleStates[w.id];
            if (target === "mute_toggle") {
              s.audioState.masterMuted = !s.audioState.masterMuted;
              patchTilesByType("fader");
            }
            patchTileById(w.id);
          }
          showToast(w.title + " executed", "ok");
        },
        usedArm || undefined
      );
      return;
    }

    if (kind === "page") {
      if (target) {
        switchPage(target);
        if (params.syncHost && s.armToken) {
          client.sendCommand("page.select", target, {}, undefined, s.armToken);
        }
      }
      return;
    }

    if (kind === "audio") {
      const audioTarget = target === "mute_toggle" || target === "" ? "master" : target;
      if (params.muted === undefined && (w.type === "toggle" || target === "mute_toggle")) {
        params.muted = !s.audioState.masterMuted;
      }
      client.sendCommand("audio.set", audioTarget, params, (err, st) => {
        if (err) {
          showToast("Audio failed: " + err.message, "error");
          return;
        }
        if (st) s.audioState = st;
        else if (typeof params.muted === "boolean" && audioTarget === "master") s.audioState.masterMuted = params.muted;
        patchTilesByType("fader");
        patchTilesByType("mixer");
        patchTilesByType("toggle");
      });
      return;
    }

    if (kind === "media") {
      client.sendCommand("media.cmd", target || "PlayPause", params, (err, st) => {
        if (err) {
          showToast("Media failed: " + err.message, "error");
          return;
        }
        if (st) s.mediaState = st;
        patchTilesByType("media");
        patchTilesByType("button");
        patchTilesByType("toggle");
        syncVinylAnimation(store);
      });
      return;
    }

    if (kind === "plugin") {
      client.sendCommand("plugin.invoke", target, { ...params, widgetId: w.id, page: s.activePageId }, (err) => {
        if (err) showToast("Plugin failed: " + err.message, "error");
        else showToast(w.title + " invoked", "ok");
      });
      return;
    }

    if (kind === "command") {
      const cmdTarget = typeof params.target === "string" ? params.target : "";
      client.sendCommand(
        target,
        cmdTarget,
        params,
        (err) => {
          if (err) showToast("Command failed: " + err.message, "error");
          else showToast(w.title + " sent", "ok");
        },
        s.armToken || undefined
      );
    }
  };

  const pageTabsDeps: PageTabsDeps = {
    onSelectPage: (pageId, focusTab) => switchPage(pageId, focusTab),
    onDeckReordered: () => {
      const tabs = el("page-tabs");
      renderPageTabsWithFolders(tabs, store, client, pageTabsDeps);
      if (store.state.editMode) deps.editor.renderEditor();
    },
    onResetArmUI: () => deps.modals.resetArmUI(),
  };

  const renderDeck = (): void => {
    if (deckRenderRAF !== null) {
      window.cancelAnimationFrame(deckRenderRAF);
      deckRenderRAF = null;
    }
    pendingDeckRender = false;

    const d = store.state.deck;
    const page = getActivePage(store.state);
    if (!d || !page) return;

    // Clean up active WebRTC peer connection / ObjectURL before unmounting the grid.
    cleanupMirror();

    const activeEl = document.activeElement as HTMLElement | null;
    const focusId = activeEl && activeEl.id ? activeEl.id : "";

    const tabs = el("page-tabs");
    renderPageTabsWithFolders(tabs, store, client, pageTabsDeps);

    const grid = el("deck-grid");
    grid.innerHTML = "";
    const gridFrag = document.createDocumentFragment();
    const ctx = getTileContext();
    const widgets = getResolvedPageWidgets(store.state);
    const heroPriority = ["fleet_swimlane", "agent_status", "mirror", "sparkline", "tally_vu", "clock"];
    let heroId = "";
    for (const t of heroPriority) {
      const hit = widgets.find((w) => w.type === t);
      if (hit) {
        heroId = hit.id;
        break;
      }
    }
    for (let i = 0; i < widgets.length; i++) {
      const node = buildTile(widgets[i], ctx);
      if (heroId && widgets[i].id === heroId && node.dataset) {
        node.dataset.tier = "hero";
        const head = node.querySelector<HTMLElement>(".tile-head");
        if (head && !head.querySelector(".tile-serial")) {
          const serial = document.createElement("span");
          serial.className = "tile-serial mono micro-demoted";
          serial.textContent = "UNIT // CD-01";
          const badges = head.querySelector(".tile-head-badges");
          if (badges) head.insertBefore(serial, badges);
          else head.appendChild(serial);
        }
      }
      gridFrag.appendChild(node);
    }
    grid.appendChild(gridFrag);

    store.state.hasMountedShell = true;
    invalidateClockCache();
    renderClocks(true);
    updateLiveMeters(store, ctx.meta);
    syncVinylAnimation(store);

    if (focusId) {
      const restore = document.getElementById(focusId);
      if (restore && typeof restore.focus === "function" && !restore.id.startsWith("tab-")) {
        restore.focus();
      }
    }
  };

  const scheduleRenderDeck = (): void => {
    if (!store.state.hasMountedShell) {
      renderDeck();
      return;
    }
    pendingDeckRender = true;
    if (deckRenderRAF !== null) return;
    deckRenderRAF = window.requestAnimationFrame(() => {
      deckRenderRAF = null;
      if (pendingDeckRender) renderDeck();
    });
  };

  const scheduleLiveMeters = (): void => {
    if (document.hidden === true) return;
    pendingLiveMeters = true;
    if (liveMetersRAF !== null) return;
    liveMetersRAF = window.requestAnimationFrame(() => {
      liveMetersRAF = null;
      if (pendingLiveMeters) {
        pendingLiveMeters = false;
        updateLiveMeters(store);
      }
    });
  };

  const patchTileById = (widgetId: string): void => {
    const page = getActivePage(store.state);
    if (!store.state.deck || !page) return;
    const grid = document.getElementById("deck-grid");
    if (!grid) return;
    const node = findGridNodeById(grid, widgetId);
    if (!node) return;
    const widgets = getResolvedPageWidgets(store.state);
    let targetWidget: MultiSpanWidget | null = null;
    for (let i = 0; i < widgets.length; i++) {
      if (widgets[i].id === widgetId) {
        targetWidget = widgets[i];
        break;
      }
    }
    if (!targetWidget) return;
    const ctx = getTileContext();
    patchTileNode(node, targetWidget, ctx, store.state.vinylAngle);
  };

  const patchTilesByType = (tileType: string): void => {
    const page = getActivePage(store.state);
    if (!store.state.deck || !page) return;
    const grid = document.getElementById("deck-grid");
    if (!grid) return;
    const nodes: HTMLElement[] = [];
    const children = grid.children;
    for (let i = 0; i < children.length; i++) {
      const child = children[i] as HTMLElement;
      if (child.dataset && child.dataset.type === tileType) {
        nodes.push(child);
      }
    }
    if (!nodes.length) return;
    const widgets = getResolvedPageWidgets(store.state);
    const byId: Record<string, MultiSpanWidget> = {};
    for (let i = 0; i < widgets.length; i++) {
      const w = widgets[i];
      if (w && w.id) byId[w.id] = w;
    }
    const ctx = getTileContext();
    for (let i = 0; i < nodes.length; i++) {
      const node = nodes[i];
      const id = node.dataset.id || "";
      const w = byId[id];
      if (w) {
        patchTileNode(node, w, ctx, store.state.vinylAngle);
      }
    }
  };

  const syncRenderedDeckFromCanonical = (): void => {
    if (!store.state.canonicalDeck) return;
    store.state.deck = projectDeckForProfile(store.state.canonicalDeck, store.state.currentProfile);
    renderDeck();
  };

  let lastTransportKind: TransportKind = "offline";
  let satLoadedOnce = false;
  const refreshSatellites = (): void => {
    satLoadedOnce = true;
    client.requestJSON("GET", "/api/v1/satellites", null, (satErr, satSt, satData) => {
      if (satErr) {
        if (satSt !== 401) {
          setSatelliteFetchError("SYNC FAILED");
          showToast("Satellite status unavailable: " + satErr.message, "error", { source: "satellite" });
        }
        return;
      }
      if (satData && Array.isArray(satData.satellites)) {
        setSatellitesSnapshot(satData.satellites);
      }
    });
  };
  setSatelliteMacroEventHandler((nodeName, ev) => {
    showToast(nodeName + " → " + String(ev.macroId || ev.control), "ok", { source: "satellite" });
  });

  const loadInitialState = (): void => {
    const s = store.state;
    s.currentProfile = getViewportProfile();
    client.requestJSON("GET", "/api/v1/deck?profile=default", null, (err, st, d) => {
      if (err || !d) {
        if (st !== 401) {
          deps.pairing.showPairScreen();
        }
        return;
      }
      s.canonicalDeck = d as DeckDef;
      s.deck = projectDeckForProfile(s.canonicalDeck, s.currentProfile);
      s.activePageId =
        s.canonicalDeck.activePageId || (s.canonicalDeck.pages[0] && s.canonicalDeck.pages[0].id) || "";
      if (Array.isArray(s.canonicalDeck.audioProfiles) && s.canonicalDeck.audioProfiles.length > 0) {
        s.audioProfiles = s.canonicalDeck.audioProfiles.slice();
      } else if (!s.audioProfiles.length) {
        s.audioProfiles = DEFAULT_AUDIO_PROFILES.map((p) => ({ ...p }));
      }
      deps.pairing.showShell();
      if (!s.hasMountedShell) {
        renderDeck();
      } else {
        scheduleRenderDeck();
      }
      client.start();

      client.requestJSON(
        "GET",
        "/api/v1/deck?profile=" + encodeURIComponent(s.currentProfile),
        null,
        (pErr, _ps, pd) => {
          if (!pErr && pd) {
            s.deck = pd as DeckDef;
            scheduleRenderDeck();
          }
        }
      );
      client.requestJSON("GET", "/api/v1/capabilities", null, (cErr, _cs, cap) => {
        if (!cErr && cap && cap.providers) {
          s.capabilities = cap.providers;
          patchTilesByType("touchpad");
          patchTilesByType("mixer");
        }
      });
      client.requestJSON("GET", "/api/v1/telemetry", null, (tErr, _ts, t) => {
        if (!tErr && t) {
          s.telemetry = t;
          pushSnapshotHistories(s, t);
          scheduleLiveMeters();
        }
      });
      client.requestJSON("GET", "/api/v1/telemetry/history?limit=60", null, (hErr, _hs, h) => {
        if (!hErr && h && Array.isArray(h.points)) {
          const pts: TelemetrySnapshot[] = h.points.slice(-MAX_CHART_POINTS);
          s.metricHistories = createEmptyMetricHistories();
          for (const p of pts) {
            pushSnapshotHistories(s, p);
          }
          scheduleLiveMeters();
        }
      });
      client.requestJSON("GET", "/api/v1/notes", null, (nErr, _ns, n) => {
        if (!nErr && n && Array.isArray(n.notes)) {
          s.notes = n.notes;
          patchTilesByType("notes");
        }
      });
      client.requestJSON("GET", "/api/v1/files", null, (fErr, _fs, f) => {
        if (!fErr && f && Array.isArray(f.files)) {
          s.files = f.files;
          patchTilesByType("files");
        }
      });
      client.requestJSON("GET", "/api/v1/approvals", null, (aErr, _as, ap) => {
        if (!aErr && ap && Array.isArray(ap.approvals)) {
          for (const item of ap.approvals) upsertPendingApproval(s, item);
          deps.modals.renderApproval();
        }
      });
      client.requestJSON("GET", "/api/v1/mirror/displays", null, (dErr, _ds, ds) => {
        if (!dErr && ds && Array.isArray(ds.displays)) {
          s.mirror.displays = ds.displays;
          if (!s.mirror.display && s.mirror.displays.length) s.mirror.display = s.mirror.displays[0];
          patchTilesByType("mirror");
        }
      });
      client.sendCommand("state.sync", "", {}, (sErr, syncData) => {
        if (!sErr && syncData) {
          if (syncData.agentTiles) {
            s.agentTiles = syncData.agentTiles;
            patchTilesByType("agent_status");
            patchTilesByType("fleet_swimlane");
          }
          if (syncData.feedbacks) {
            const changed = applyFeedbackMap(s, syncData.feedbacks);
            for (const wid of changed) patchTileById(wid);
          }
          if (Array.isArray(syncData.approvals)) {
            for (const item of syncData.approvals) upsertPendingApproval(s, item);
            deps.modals.renderApproval();
          }
          if (Array.isArray(syncData.notes)) {
            s.notes = syncData.notes;
            patchTilesByType("notes");
          }
          if (Array.isArray(syncData.audioProfiles) && syncData.audioProfiles.length > 0) {
            s.audioProfiles = syncData.audioProfiles;
          }
          if (typeof syncData.activeAudioProfile === "string") {
            s.activeAudioProfile = syncData.activeAudioProfile;
          }
          if (syncData.glyphs) {
            s.glyphs = syncData.glyphs;
            patchTilesByType("glyph_matrix");
          }
          if (syncData.beacons) {
            s.beacons = syncData.beacons;
            patchTilesByType("beacon");
          }
          if (syncData.tally) {
            s.tally = syncData.tally;
            patchTilesByType("tally_vu");
          }
          if (syncData.focus) {
            s.focus = syncData.focus;
            patchTilesByType("meeting_bar");
          }
          if (syncData.audioPeak) {
            s.audioPeak = syncData.audioPeak;
            patchTilesByType("tally_vu");
          }
          if (syncData.agentBudget) {
            s.agentBudget = syncData.agentBudget;
            patchTilesByType("fleet_swimlane");
          }
          if (syncData.obs) {
            s.obs = syncData.obs;
            patchTilesByType("obs_scene");
          }
          if (syncData.mqtt) {
            s.mqtt = syncData.mqtt;
            patchTilesByType("scene_bridge");
          }
          if (Array.isArray(syncData.fleetHosts)) {
            s.fleetHosts = syncData.fleetHosts;
            if (fleetCtrl) fleetCtrl.renderSwitcher();
          }
          if (syncData.window) {
            s.activeWindow = syncData.window;
            patchTilesByType("control_strip");
          }
          if (typeof syncData.hostState === "string") {
            s.hostState = syncData.hostState;
          }
          patchTilesByType("fader");
          patchTilesByType("mixer");
          patchTilesByType("dial");
          syncTopbarTallyAndPulse();
        }
      });
      client.getAudioPeak((pkErr, _ps, pk) => {
        if (!pkErr && pk) {
          s.audioPeak = pk;
          patchTilesByType("tally_vu");
        }
      });
      client.getAgentBudget((bErr, _bs, bd) => {
        if (!bErr && bd) {
          s.agentBudget = bd;
          patchTilesByType("fleet_swimlane");
        }
      });
      let gitWidgetId = "";
      if (s.deck && Array.isArray(s.deck.pages)) {
        for (const p of s.deck.pages) {
          if (!p || !Array.isArray(p.widgets)) continue;
          const gw = p.widgets.find((w: any) => w && w.type === "git_status" && w.id);
          if (gw) {
            gitWidgetId = String(gw.id);
            break;
          }
        }
      }
      if (gitWidgetId) {
        client.getGitStatus(gitWidgetId, (gErr, _gs, gt) => {
          if (!gErr && gt) {
            s.gitStatus = gt;
            patchTilesByType("git_status");
          }
        });
      }
      client.getCalendarNext((calErr, _cs, cal) => {
        if (!calErr && cal && cal.focus) {
          s.focus = cal.focus;
          patchTilesByType("meeting_bar");
          syncTopbarTallyAndPulse();
        }
      });
      if (fleetCtrl) fleetCtrl.refreshHosts();
      refreshSatellites();
      client.sendCommand("media.state", "", {}, (mErr, m) => {
        if (!mErr && m) {
          s.mediaState = m;
          patchTilesByType("media");
          patchTilesByType("button");
          patchTilesByType("toggle");
          syncVinylAnimation(store);
        }
      });
      client.sendCommand("audio.state", "", {}, (aErr, a) => {
        if (!aErr && a) {
          s.audioState = a;
          patchTilesByType("fader");
          patchTilesByType("mixer");
          patchTilesByType("toggle");
        }
      });
      client.sendCommand("feeds.fetch", "", {}, (fdErr, fd) => {
        if (!fdErr && fd) {
          s.feedData = fd;
          patchTilesByType("feed");
        }
      });
    });
  };

  const handleEnvelope = (env: WireEnvelope): void => {
    const s = store.state;
    switch (env.type) {
      case "telemetry.snapshot":
        if (env.payload) {
          s.telemetry = env.payload;
          pushSnapshotHistories(s, s.telemetry);
          scheduleLiveMeters();
          patchTilesByType("core_matrix");
          patchTilesByType("split_flap");
          if (ambientCtrl) ambientCtrl.render();
        }
        break;
      case "deck.updated":
        if (env.payload) {
          s.canonicalDeck = env.payload;
          s.deck = projectDeckForProfile(s.canonicalDeck!, s.currentProfile);
          s.activePageId = s.canonicalDeck!.activePageId || s.activePageId;
          if (Array.isArray(s.canonicalDeck!.audioProfiles) && s.canonicalDeck!.audioProfiles.length > 0) {
            s.audioProfiles = s.canonicalDeck!.audioProfiles.slice();
          }
          if (Array.isArray(s.canonicalDeck!.fleetHosts)) {
            s.fleetHosts = s.canonicalDeck!.fleetHosts.slice();
            if (fleetCtrl) fleetCtrl.renderSwitcher();
          }
          scheduleRenderDeck();
          if (s.editMode) deps.editor.renderEditor();
        }
        break;
      case "audio.profile.applied":
        if (env.payload) {
          if (typeof env.payload.profileId === "string") {
            s.activeAudioProfile = env.payload.profileId;
          }
          if (env.payload.audioState) {
            s.audioState = env.payload.audioState;
          }
          patchTilesByType("fader");
          patchTilesByType("mixer");
          patchTilesByType("toggle");
          patchTilesByType("dial");
          patchTilesByType("tally_vu");
          syncTopbarTallyAndPulse();
        }
        break;
      case "audio.peak":
        if (env.payload) {
          s.audioPeak = env.payload;
          patchTilesByType("tally_vu");
          if (ambientCtrl) ambientCtrl.render();
        }
        break;
      case "tally.updated":
        if (env.payload) {
          s.tally = env.payload;
          patchTilesByType("tally_vu");
          syncTopbarTallyAndPulse();
        }
        break;
      case "focus.update":
        if (env.payload) {
          s.focus = env.payload;
          patchTilesByType("meeting_bar");
          syncTopbarTallyAndPulse();
        }
        break;
      case "glyph.updated":
        if (env.payload && env.payload.tileId) {
          s.glyphs[env.payload.tileId] = env.payload;
          patchTilesByType("glyph_matrix");
        }
        break;
      case "beacon.updated":
        if (env.payload) {
          const tid = env.payload.tileId || "default";
          s.beacons[tid] = env.payload;
          if (env.payload.state === "fail") playSound("alert");
          if (notificationsCtrl && (env.payload.state === "fail" || env.payload.state === "pass")) {
            notificationsCtrl.push({
              severity: env.payload.state === "fail" ? "alert" : "ok",
              title: `Beacon ${String(env.payload.state).toUpperCase()}: ${env.payload.command || tid}`,
              detail: env.payload.lastLine ? String(env.payload.lastLine) : undefined,
              source: "beacon",
            });
          }
          patchTilesByType("beacon");
          patchTilesByType("glyph_matrix");
          syncTopbarTallyAndPulse();
          if (onEventCb) {
            onEventCb(
              "BUILD",
              `${String(env.payload.state || "UPDATE").toUpperCase()} ${String(env.payload.command || tid)}`.slice(0, 36)
            );
          }
        }
        break;
      case "obs.updated":
        if (env.payload) {
          s.obs = env.payload;
          patchTilesByType("obs_scene");
          syncTopbarTallyAndPulse();
        }
        break;
      case "mqtt.updated":
        if (env.payload) {
          s.mqtt = env.payload;
          patchTilesByType("scene_bridge");
        }
        break;
      case "window.active":
        if (env.payload) {
          s.activeWindow = env.payload;
          patchTilesByType("control_strip");
        }
        break;
      case "host.state":
        if (env.payload && env.payload.state) {
          const prev = s.hostState;
          s.hostState = String(env.payload.state);
          if (prev === "locked" && s.hostState === "active") {
            deps.modals.closeAOD();
          }
        }
        break;
      case "git.updated":
        if (env.payload) {
          s.gitStatus = env.payload;
          patchTilesByType("git_status");
          if (onEventCb && env.payload.available) {
            onEventCb(
              "GIT",
              `${env.payload.repo || "REPO"}@${env.payload.branch || "HEAD"} +${env.payload.insertions || 0}/-${env.payload.deletions || 0}`
            );
          }
        }
        break;
      case "satellite.updated":
        if (env.payload) {
          upsertSatelliteSnapshot(env.payload);
        }
        break;
      case "budget.updated":
        if (env.payload) {
          s.agentBudget = env.payload;
          patchTilesByType("fleet_swimlane");
        }
        break;
      case "agent.status":
        if (env.payload && env.payload.tileId) {
          s.agentTiles[env.payload.tileId] = env.payload;
          patchTilesByType("agent_status");
          patchTilesByType("fleet_swimlane");
          patchTilesByType("split_flap");
          patchTilesByType("glyph_matrix");
          syncTopbarTallyAndPulse();
          if (onEventCb) {
            onEventCb(
              "AGENT",
              `${String(env.payload.agentName || env.payload.tileId).slice(0, 12)} ${String(env.payload.state || "").toUpperCase()} ${Math.round(env.payload.progress || 0)}%`
            );
          }
          if (splitPaneCtrl && s.splitPaneMode === "fleet") splitPaneCtrl.refreshIfOpen();
        }
        break;
      case "agent.cleared":
        if (env.payload && env.payload.tileId) {
          delete s.agentTiles[env.payload.tileId];
          patchTilesByType("agent_status");
          patchTilesByType("fleet_swimlane");
          syncTopbarTallyAndPulse();
          if (splitPaneCtrl && s.splitPaneMode === "fleet") splitPaneCtrl.refreshIfOpen();
        }
        break;
      case "feedback.update":
        if (env.payload && env.payload.feedbacks) {
          const changedIds = applyFeedbackMap(s, env.payload.feedbacks);
          for (let i = 0; i < changedIds.length; i++) {
            patchTileById(changedIds[i]);
          }
        }
        break;
      case "approval.request":
        if (env.payload) {
          upsertPendingApproval(s, env.payload);
          deps.modals.renderApproval();
          syncTopbarTallyAndPulse();
          playSound("alert");
          if (notificationsCtrl) {
            notificationsCtrl.push({
              severity: "alert",
              title: "Approval Requested: " + String(env.payload.title || "MCP Action"),
              detail: env.payload.toolName
                ? `Tool: ${env.payload.toolName}`
                : env.payload.detail
                  ? String(env.payload.detail)
                  : undefined,
              source: "approval",
            });
          }
        }
        break;
      case "approval.resolved":
        if (env.payload && env.payload.id) {
          s.approvalQueue = s.approvalQueue.filter((item) => item.id !== env.payload.id);
          deps.modals.renderApproval();
          syncTopbarTallyAndPulse();
          if (notificationsCtrl) {
            notificationsCtrl.push({
              severity: env.payload.status === "approved" ? "ok" : "info",
              title: `Approval ${String(env.payload.status || "resolved").toUpperCase()}`,
              detail: String(env.payload.title || env.payload.id),
              source: "approval",
            });
          }
        }
        break;
      case "notify":
        if (env.payload) {
          const title = env.payload.title ? String(env.payload.title) : "";
          const msg = env.payload.message ? String(env.payload.message) : "";
          const lvl = String(env.payload.level || "info").toLowerCase();
          const toastKind =
            lvl === "alert" || lvl === "warn" || lvl === "error" ? "error" : lvl === "ok" ? "ok" : "info";
          showToast((title ? title + ": " : "") + msg, toastKind, { source: "notify" });
        }
        break;
      case "note.added":
        if (env.payload) {
          s.notes.unshift(env.payload);
          patchTilesByType("notes");
          if (splitPaneCtrl && s.splitPaneMode === "notes") splitPaneCtrl.refreshIfOpen();
        }
        break;
    }
  };

  const handleTransport = (kind: TransportKind): void => {
    const wasOffline = lastTransportKind === "offline";
    lastTransportKind = kind;
    el("conn-badge").textContent = kind.toUpperCase();
    el("conn-dot").classList.toggle("offline", kind === "offline");
    if (satLoadedOnce && wasOffline && kind !== "offline" && store.state.hasMountedShell) {
      refreshSatellites();
    }
  };

  const flushOnVisible = (): void => {
    if (document.hidden === true) return;
    if (pendingDeckRender) {
      renderDeck();
    } else {
      renderClocks(true);
      updateLiveMeters(store);
    }
    syncVinylAnimation(store);
  };

  const initListeners = (): void => {
    const tabs = el("page-tabs");
    tabs.addEventListener("click", (ev) => {
      const btn = (ev.target as HTMLElement).closest<HTMLButtonElement>(".tab-btn");
      if (!btn || !btn.dataset.pageId) return;
      nativeVibrate(15);
      switchPage(btn.dataset.pageId, true);
    });
    tabs.addEventListener("keydown", (ev) => {
      if (ev.key !== "ArrowRight" && ev.key !== "ArrowLeft" && ev.key !== "Home" && ev.key !== "End") return;
      const btn = (ev.target as HTMLElement).closest<HTMLButtonElement>(".tab-btn");
      const pages = store.state.deck?.pages;
      if (!btn || !pages || !pages.length || !btn.dataset.pageId) return;
      ev.preventDefault();
      if (ev.altKey && (ev.key === "ArrowLeft" || ev.key === "ArrowRight")) {
        const pid = btn.dataset.pageId;
        if (movePageByDelta(store, client, pid, ev.key === "ArrowLeft" ? -1 : 1, pageTabsDeps)) {
          const nextFocus = document.getElementById("tab-" + pid);
          if (nextFocus) nextFocus.focus();
        }
        return;
      }
      const idx = Number(btn.dataset.idx) || 0;
      let nextIdx = idx;
      if (ev.key === "ArrowRight") nextIdx = (idx + 1) % pages.length;
      else if (ev.key === "ArrowLeft") nextIdx = (idx - 1 + pages.length) % pages.length;
      else if (ev.key === "Home") nextIdx = 0;
      else if (ev.key === "End") nextIdx = pages.length - 1;
      switchPage(pages[nextIdx].id, true);
    });

    el("deck-grid").addEventListener("click", (ev) => {
      const btn = (ev.target as HTMLElement).closest<HTMLElement>(".tile-qs");
      if (!btn || !btn.dataset.id) return;
      const widgets = getResolvedPageWidgets(store.state);
      for (let i = 0; i < widgets.length; i++) {
        if (widgets[i].id === btn.dataset.id) {
          playSound("click");
          nativeVibrate(15);
          dispatchWidgetAction(widgets[i]);
          return;
        }
      }
    });
  };

  return {
    setFleet,
    setAmbient,
    setNotifications,
    setSplitPane,
    setOnEvent,
    syncTopbarTallyAndPulse,
    loadInitialState,
    handleEnvelope,
    handleTransport,
    switchPage,
    dispatchWidgetAction,
    renderDeck,
    scheduleRenderDeck,
    syncRenderedDeckFromCanonical,
    patchTileById,
    patchTilesByType,
    connectPty,
    disconnectPty,
    cleanupMirror,
    flushOnVisible,
    initListeners,
  };
}
