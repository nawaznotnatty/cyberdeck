import { CyberdeckClient, TransportKind } from "../runtime/client";
import {
  AudioRoutingProfile,
  DeckDef,
  MAX_CHART_POINTS,
  MultiSpanWidget,
  TelemetrySnapshot,
  WireEnvelope,
} from "../runtime/types";
import { EditorController } from "./editor";
import { ModalsController } from "./modals";
import { nativeVibrate } from "./native-bridge";
import { PairingController } from "./pairing";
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
  loadInitialState(): void;
  handleEnvelope(env: WireEnvelope): void;
  handleTransport(kind: TransportKind): void;
  renderDeck(): void;
  scheduleRenderDeck(): void;
  syncRenderedDeckFromCanonical(): void;
  patchTileById(widgetId: string): void;
  patchTilesByType(tileType: string): void;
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

  const findGridNodeById = (grid: HTMLElement, widgetId: string): HTMLElement | null => {
    const children = grid.children;
    for (let i = 0; i < children.length; i++) {
      const child = children[i] as HTMLElement;
      if (child.dataset && child.dataset.id === widgetId) return child;
    }
    return null;
  };

  const disconnectPty = (): void => {
    if (store.state.ptyWS) {
      try {
        store.state.ptyWS.close();
      } catch (_e) {}
      store.state.ptyWS = null;
    }
    patchTilesByType("terminal");
  };

  const connectPty = (out: HTMLElement, conn: HTMLButtonElement): void => {
    if (!store.state.armToken) {
      out.textContent += "[ERROR] Switch LOCKED -> ARMED first.\n";
      return;
    }
    const proto = window.location.protocol === "https:" ? "wss://" : "ws://";
    const url =
      proto +
      window.location.host +
      "/api/v1/pty/ws?token=" +
      encodeURIComponent(client.getToken()) +
      "&armToken=" +
      encodeURIComponent(store.state.armToken);
    deps.modals.resetArmUI();
    const ws = new WebSocket(url);
    store.state.ptyWS = ws;
    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(String(ev.data));
        if (msg.type === "pty.data") {
          store.state.ptyBuffer = (store.state.ptyBuffer + String(msg.payload)).slice(-8000);
          out.textContent = store.state.ptyBuffer;
          out.scrollTop = out.scrollHeight;
        }
      } catch (_e) {}
    };
    ws.onclose = () => {
      if (store.state.ptyWS === ws) store.state.ptyWS = null;
      patchTilesByType("terminal");
    };
    conn.textContent = "DISCONNECT";
    patchTilesByType("terminal");
  };

  const cleanupMirror = (): void => {
    cleanupMirrorResources(store.state.mirror);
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
      },
      actions: {
        vibrate: nativeVibrate,
        showToast,
        dispatchWidgetAction,
        sendCommand: (action, target, params, cb, armTok) => {
          if (action === "pty.data.raw") {
            if (s.ptyWS && s.ptyWS.readyState === 1) {
              s.ptyWS.send(JSON.stringify({ type: "pty.data", data: target }));
            }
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
        },
        setAudioMasterMuted: (muted) => {
          s.audioState.masterMuted = muted;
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
    tabs.innerHTML = "";
    const tabsFrag = document.createDocumentFragment();
    const pages = d.pages;
    for (let i = 0; i < pages.length; i++) {
      const p = pages[i];
      const b = document.createElement("button");
      b.type = "button";
      b.id = "tab-" + p.id;
      b.dataset.pageId = p.id;
      b.dataset.idx = String(i);
      b.setAttribute("role", "tab");
      const isActive = p.id === store.state.activePageId;
      b.setAttribute("aria-selected", isActive ? "true" : "false");
      b.setAttribute("tabindex", isActive ? "0" : "-1");
      b.className = "btn tab-btn" + (isActive ? " active" : "");
      b.textContent = p.title;
      tabsFrag.appendChild(b);
    }
    tabs.appendChild(tabsFrag);

    const grid = el("deck-grid");
    grid.innerHTML = "";
    const gridFrag = document.createDocumentFragment();
    const ctx = getTileContext();
    const widgets = getResolvedPageWidgets(store.state);
    for (let i = 0; i < widgets.length; i++) {
      gridFrag.appendChild(buildTile(widgets[i], ctx));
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

  const loadInitialState = (): void => {
    const s = store.state;
    s.currentProfile = getViewportProfile();
    client.requestJSON("GET", "/api/v1/deck?profile=default", null, (err, _st, d) => {
      if (err || !d) {
        deps.pairing.showPairScreen();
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
          patchTilesByType("fader");
          patchTilesByType("mixer");
        }
      });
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
        }
        break;
      case "agent.status":
        if (env.payload && env.payload.tileId) {
          s.agentTiles[env.payload.tileId] = env.payload;
          patchTilesByType("agent_status");
        }
        break;
      case "agent.cleared":
        if (env.payload && env.payload.tileId) {
          delete s.agentTiles[env.payload.tileId];
          patchTilesByType("agent_status");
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
        }
        break;
      case "approval.resolved":
        if (env.payload && env.payload.id) {
          s.approvalQueue = s.approvalQueue.filter((item) => item.id !== env.payload.id);
          deps.modals.renderApproval();
        }
        break;
      case "notify":
        if (env.payload) {
          const title = env.payload.title ? String(env.payload.title) : "";
          const msg = env.payload.message ? String(env.payload.message) : "";
          const lvl = String(env.payload.level || "info").toLowerCase();
          const toastKind =
            lvl === "alert" || lvl === "warn" || lvl === "error" ? "error" : lvl === "ok" ? "ok" : "info";
          showToast((title ? title + ": " : "") + msg, toastKind);
        }
        break;
      case "note.added":
        if (env.payload) {
          s.notes.unshift(env.payload);
          patchTilesByType("notes");
        }
        break;
    }
  };

  const handleTransport = (kind: TransportKind): void => {
    el("conn-badge").textContent = kind.toUpperCase();
    el("conn-dot").classList.toggle("offline", kind === "offline");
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
      if (!btn || !pages || !pages.length) return;
      ev.preventDefault();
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
          nativeVibrate(15);
          dispatchWidgetAction(widgets[i]);
          return;
        }
      }
    });
  };

  return {
    loadInitialState,
    handleEnvelope,
    handleTransport,
    renderDeck,
    scheduleRenderDeck,
    syncRenderedDeckFromCanonical,
    patchTileById,
    patchTilesByType,
    cleanupMirror,
    flushOnVisible,
    initListeners,
  };
}
