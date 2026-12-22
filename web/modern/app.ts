import { CyberdeckClient } from "../runtime/client";
import { createAmbientController } from "./ambient";
import { createEditorController } from "./editor";
import { createFleetController } from "./fleet";
import { createDotWordmark, createIcon, setBtnContent } from "./icons";
import { createModalsController, initSavedTheme, themeIconName } from "./modals";
import { nativeVibrate, refreshNativeBadges } from "./native-bridge";
import { createPairingController, getStoredToken } from "./pairing";
import { isSoundpackEnabled, toggleSoundpack } from "./soundpack";
import { createAppStore, getTheme, getViewportProfile, setRuntimeThemePack } from "./store";
import { createThemeStudioController } from "./theme-studio";
import { renderClocks, updateLiveMeters } from "./tiles/telemetry-tiles";
import { createTransportController, TransportController } from "./transport";
import { el, showToast } from "./ui";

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
  setBtnContent(btn, on ? "volume" : "mute", on ? "SFX: ON" : "SFX");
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
    }
  );

  modals.setAmbient(ambient);
  modals.setOnArmChanged(() => {
    transport.patchTilesByType("safety_switch");
    transport.patchTilesByType("wol");
    transport.patchTilesByType("snippet_vault");
  });
  modals.setOnOpenThemeStudio(() => themeStudio.open());
  transport.setFleet(fleet);
  transport.setAmbient(ambient);

  mountWordmarks();
  refreshNativeBadges();

  const initialTheme = getTheme();
  setBtnContent(el("btn-theme"), themeIconName(initialTheme), initialTheme.toUpperCase());
  setBtnContent(el("btn-arm"), "lock", "LOCKED");
  el("btn-edit").innerHTML = "";
  el("btn-edit").appendChild(createIcon("edit", 18));
  el("btn-legacy").innerHTML = "";
  el("btn-legacy").appendChild(createIcon("legacy", 18));
  const studioBtn = document.getElementById("btn-theme-studio");
  if (studioBtn) {
    studioBtn.innerHTML = "";
    studioBtn.appendChild(createIcon("sliders", 18));
  }
  const qrBtn = document.getElementById("btn-qr-share");
  if (qrBtn) {
    qrBtn.innerHTML = "";
    qrBtn.appendChild(createIcon("qr", 18));
    qrBtn.onclick = () => modals.openQRShareModal();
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

  setBtnContent(el("btn-sync-host"), "sync", "SYNC HOST");
  setBtnContent(el("btn-add-widget"), "plus", "TILE");
  setBtnContent(el("btn-save-deck"), "save", "SAVE DECK");
  setBtnContent(el("btn-close-editor"), "close", "CLOSE");

  modals.renderThemeMenu();
  modals.initListeners();
  ambient.initListeners();
  themeStudio.initListeners();
  setRuntimeThemePack(store.state.activeThemePack);
  editor.initListeners();
  transport.initListeners();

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

  transport.loadInitialState();
}

bootstrap();
