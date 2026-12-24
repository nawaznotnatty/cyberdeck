import { CyberdeckClient } from "../runtime/client";
import { createAmbientController } from "./ambient";
import { createCommandPaletteController } from "./command-palette";
import { createEditorController } from "./editor";
import { initFileDropOverlay } from "./filedrop-overlay";
import { createFleetController } from "./fleet";
import { createDotWordmark, createIcon, setBtnContent } from "./icons";
import { createModalsController, initSavedTheme, themeIconName } from "./modals";
import { nativeVibrate, refreshNativeBadges } from "./native-bridge";
import { createNotificationsController } from "./notifications";
import { createPairingController, getStoredToken } from "./pairing";
import { isSoundpackEnabled, toggleSoundpack } from "./soundpack";
import { createSplitPaneController } from "./split-pane";
import { createAppStore, getTheme, getViewportProfile, setRuntimeThemePack } from "./store";
import { createThemeStudioController } from "./theme-studio";
import { createEventTickerController } from "./ticker";
import { renderClocks, updateLiveMeters } from "./tiles/telemetry-tiles";
import { createTransportController, TransportController } from "./transport";
import { el, notifyAppRuntimeReady, openOpsTab, showToast } from "./ui";

function mountWordmarks(): void {
  const brand = el("brand-wordmark");
  brand.innerHTML = "";
  brand.appendChild(createDotWordmark("CYBERDECK", 1.35, 3.6));
  const pairBrand = el("pair-wordmark");
  pairBrand.innerHTML = "";
  pairBrand.appendChild(createDotWordmark("CYBERDECK", 1.4, 3.8));
}

function syncSoundButton(btn: HTMLElement | null): void {
  if (!btn) return;
  const on = isSoundpackEnabled();
  setBtnContent(btn, on ? "volume" : "mute", on ? "SFX: ON" : "SFX", true);
  btn.setAttribute("aria-pressed", on ? "true" : "false");
  btn.classList.toggle("btn-inverted", on);
}

function bootstrap(): void {
  initSavedTheme();
  const store = createAppStore();

  let transport: TransportController;
  let pairing: ReturnType<typeof createPairingController>;

  const client = new CyberdeckClient({
    token: getStoredToken(),
    onEnvelope: (env) => transport.handleEnvelope(env),
    onTransport: (kind) => transport.handleTransport(kind),
    onUnauthorized: () => pairing.showPairScreen(),
  });

  const modals = createModalsController(store, client);
  pairing = createPairingController(client, () => transport.loadInitialState());
  const editor = createEditorController(store, client, {
    syncRenderedDeckFromCanonical: () => transport.syncRenderedDeckFromCanonical(),
    resetArmUI: () => modals.resetArmUI(),
  });
  transport = createTransportController(store, client, { modals, pairing, editor });

  const ambient = createAmbientController(store, () => modals.closeAOD());
  const ticker = createEventTickerController();
  const fleet = createFleetController(
    store,
    client,
    () => {
      updateLiveMeters(store);
      transport.patchTilesByType("core_matrix");
      transport.patchTilesByType("split_flap");
    },
    () => transport.syncTopbarTallyAndPulse()
  );
  const themeStudio = createThemeStudioController(
    store,
    client,
    (base) => modals.applyTheme(base),
    () => {
      setRuntimeThemePack(store.state.activeThemePack);
      renderClocks(true);
      updateLiveMeters(store);
      transport.patchTilesByType("dial");
      transport.patchTilesByType("tally_vu");
      transport.patchTilesByType("fleet_swimlane");
      transport.patchTilesByType("meeting_bar");
      transport.patchTilesByType("core_matrix");
      transport.patchTilesByType("glyph_matrix");
    },
    (previewDeck, activePageId) => {
      store.state.deck = previewDeck;
      if (activePageId) store.state.activePageId = activePageId;
      transport.renderDeck();
    }
  );

  modals.setAmbient(ambient);
  modals.setOnEvent((src, msg) => ticker.push(src, msg));
  modals.setOnArmChanged(() => {
    transport.patchTilesByType("safety_switch");
    transport.patchTilesByType("wol");
    transport.patchTilesByType("snippet_vault");
    transport.patchTilesByType("terminal");
    splitPane.refreshIfOpen();
  });
  modals.setOnOpenThemeStudio(() => themeStudio.open());
  const notifications = createNotificationsController(store);
  const splitPane = createSplitPaneController(store, client, {
    connectPty: (out, conn) => transport.connectPty(out, conn),
    disconnectPty: () => transport.disconnectPty(),
  });
  const commandPalette = createCommandPaletteController(store, {
    switchPage: (pageId) => transport.switchPage(pageId, true),
    applyTheme: (themeId) => modals.applyTheme(themeId),
    openEditor: () => editor.toggleEditor(),
    openNotifications: () => notifications.open(),
    toggleSplitPane: () => splitPane.toggle(),
    openQRShare: () => modals.openQRShareModal(),
    openAOD: () => modals.openAOD(),
    openThemeStudio: () => themeStudio.open(),
    openLegacyHUD: () => {
      window.location.href = "/legacy/";
    },
    dispatchWidget: (w) => transport.dispatchWidgetAction(w),
    toggleArm: (desiredArm) => {
      const armed = Boolean(store.state.armToken);
      if (desiredArm !== armed) modals.toggleArm();
    },
    reconnectStream: () => client.start(),
    toggleSoundpack: () => {
      toggleSoundpack();
      syncSoundButton(document.getElementById("btn-sound"));
    },
  });

  transport.setFleet(fleet);
  transport.setAmbient(ambient);
  transport.setNotifications(notifications);
  transport.setSplitPane(splitPane);
  transport.setOnEvent((src, msg) => ticker.push(src, msg));

  mountWordmarks();
  refreshNativeBadges();

  const initialTheme = getTheme();
  setBtnContent(el("btn-theme"), themeIconName(initialTheme), initialTheme.toUpperCase(), true);
  setBtnContent(el("btn-arm"), "lock", "LOCKED", true);
  const opsBtn = document.getElementById("btn-ops");
  if (opsBtn) {
    setBtnContent(opsBtn, "activity", "DIAG", true);
    opsBtn.onclick = () => {
      nativeVibrate(12);
      openOpsTab("doctor");
    };
  }
  const tallyBtn = document.getElementById("topbar-tally");
  if (tallyBtn) {
    tallyBtn.onclick = () => {
      nativeVibrate(10);
      const target = document.querySelector<HTMLElement>('.tile[data-type="tally_vu"], .tile[data-type="media"]');
      if (target) {
        target.scrollIntoView({ behavior: "smooth", block: "center" });
        return;
      }
      const pages = store.state.deck?.pages || [];
      const ctrlPage = pages.find((p) => (p.widgets || []).some((w) => w.type === "tally_vu" || w.type === "media"));
      if (ctrlPage) transport.switchPage(ctrlPage.id, false);
    };
  }
  setBtnContent(el("btn-edit"), "edit", "EDIT");
  setBtnContent(el("btn-legacy"), "legacy", "LEGACY");
  const studioBtn = document.getElementById("btn-theme-studio");
  if (studioBtn) {
    studioBtn.innerHTML = "";
    studioBtn.appendChild(createIcon("sliders", 18));
  }
  const deckStudioBtn = document.getElementById("btn-deck-theme-studio");
  if (deckStudioBtn) {
    setBtnContent(deckStudioBtn, "sliders", "STUDIO");
    deckStudioBtn.onclick = () => {
      closeDeckDrawer();
      themeStudio.open();
    };
  }
  const qrBtn = document.getElementById("btn-qr-share");
  if (qrBtn) {
    setBtnContent(qrBtn, "qr", "QR SHARE");
    qrBtn.onclick = () => {
      closeDeckDrawer();
      modals.openQRShareModal();
    };
  }
  const tickerToggleBtn = document.getElementById("btn-ticker-toggle");
  if (tickerToggleBtn) {
    tickerToggleBtn.onclick = () => {
      nativeVibrate(10);
      ticker.toggle();
    };
  }
  const showcaseBtn = document.getElementById("btn-showcase-toggle");
  if (showcaseBtn) {
    showcaseBtn.onclick = () => {
      nativeVibrate(10);
      themeStudio.toggleShowcaseFrame();
      closeDeckDrawer();
    };
  }

  const deckMenuBtn = document.getElementById("btn-deck-menu");
  const deckDrawer = document.getElementById("deck-drawer");
  const closeDeckDrawer = (): void => {
    if (!deckDrawer || !deckMenuBtn) return;
    deckDrawer.classList.add("hidden");
    deckMenuBtn.setAttribute("aria-expanded", "false");
  };
  if (deckMenuBtn && deckDrawer) {
    deckMenuBtn.onclick = (ev) => {
      ev.stopPropagation();
      modals.closeThemeMenu({ immediate: true });
      const open = deckDrawer.classList.contains("hidden");
      deckDrawer.classList.toggle("hidden", !open);
      deckMenuBtn.setAttribute("aria-expanded", open ? "true" : "false");
    };
    document.addEventListener("click", (ev) => {
      if (!deckDrawer.classList.contains("hidden") && !deckDrawer.contains(ev.target as Node) && ev.target !== deckMenuBtn && !deckMenuBtn.contains(ev.target as Node)) {
        closeDeckDrawer();
      }
    });
    document.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") closeDeckDrawer();
    });
    for (const id of ["btn-ops", "btn-notifications", "btn-split-pane", "btn-edit"]) {
      const targetBtn = document.getElementById(id);
      if (targetBtn) {
        targetBtn.addEventListener("click", () => closeDeckDrawer());
      }
    }
  }
  const soundBtn = document.getElementById("btn-sound");
  syncSoundButton(soundBtn);
  if (soundBtn) {
    soundBtn.onclick = () => {
      nativeVibrate(10);
      toggleSoundpack();
      syncSoundButton(soundBtn);
    };
  }

  setBtnContent(el("btn-sync-host"), "sync", "SYNC HOST", true);
  setBtnContent(el("btn-add-widget"), "plus", "TILE");
  setBtnContent(el("btn-save-deck"), "save", "SAVE DECK");
  setBtnContent(el("btn-close-editor"), "close", "CLOSE");

  modals.renderThemeMenu();
  modals.initListeners();
  ambient.initListeners();
  themeStudio.initListeners();
  ticker.init();
  setRuntimeThemePack(store.state.activeThemePack);
  editor.initListeners();
  transport.initListeners();
  notifications.initListeners();
  splitPane.initListeners();
  commandPalette.initListeners();
  initFileDropOverlay(store, client, {
    onFilesChanged: () => transport.patchTilesByType("files"),
  });

  el("btn-legacy").onclick = () => {
    window.location.href = "/legacy/";
  };
  el("btn-sync-host").onclick = () => {
    nativeVibrate(15);
    const pageId = store.state.activePageId;
    if (!pageId) return;
    if (!store.state.armToken) {
      showToast("Switch LOCKED -> ARMED (ops:admin) to sync host page", "error");
      return;
    }
    client.sendCommand(
      "page.select",
      pageId,
      {},
      (err) => {
        if (err) {
          showToast("Sync host failed: " + err.message, "error");
          return;
        }
        showToast("Host synced to page " + pageId.toUpperCase(), "ok");
      },
      store.state.armToken
    );
  };

  el("btn-edit").onclick = editor.toggleEditor;
  el("btn-close-editor").onclick = editor.closeEditor;
  el("btn-add-widget").onclick = editor.addWidget;
  el("btn-add-probe").onclick = editor.addProbe;
  el("btn-save-deck").onclick = editor.saveDeck;
  el("btn-pair-submit").onclick = pairing.submitPairing;

  window.addEventListener("resize", () => {
    if (store.state.resizeTimer !== null) window.clearTimeout(store.state.resizeTimer);
    store.state.resizeTimer = window.setTimeout(() => {
      store.state.resizeTimer = null;
      const nextProf = getViewportProfile();
      if (nextProf !== store.state.currentProfile) {
        store.state.currentProfile = nextProf;
        transport.syncRenderedDeckFromCanonical();
      }
    }, 150);
  });

  window.setInterval(() => {
    renderClocks();
    modals.updateApprovalCountdown();
    modals.updateQRShareCountdown();
    const isPomodoro = store.state.focus.mode === "work" || store.state.focus.mode === "break";
    if (isPomodoro && (store.state.focus.remainingSec || 0) > 0) {
      store.state.focus.remainingSec = Math.max(0, store.state.focus.remainingSec - 1);
    }
    if (isPomodoro || store.state.focus?.nextMeeting) {
      transport.patchTilesByType("meeting_bar");
    }
  }, 1000);

  document.addEventListener("visibilitychange", () => {
    transport.flushOnVisible();
  });

  window.addEventListener("pagehide", () => {
    transport.cleanupMirror();
  });
  window.addEventListener("beforeunload", () => {
    transport.cleanupMirror();
  });

  notifyAppRuntimeReady({ store, client });
  transport.loadInitialState();
}

bootstrap();
