import { CyberdeckClient } from "../runtime/client";
import { createEditorController } from "./editor";
import { createDotWordmark, createIcon, setBtnContent } from "./icons";
import { createModalsController, initSavedTheme, themeIconName } from "./modals";
import { nativeVibrate, refreshNativeBadges } from "./native-bridge";
import { createPairingController, getStoredToken } from "./pairing";
import { createAppStore, getTheme, getViewportProfile } from "./store";
import { renderClocks } from "./tiles/telemetry-tiles";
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

  mountWordmarks();
  refreshNativeBadges();

  const initialTheme = getTheme();
  setBtnContent(el("btn-theme"), themeIconName(initialTheme), initialTheme.toUpperCase());
  setBtnContent(el("btn-arm"), "lock", "LOCKED");
  el("btn-edit").innerHTML = "";
  el("btn-edit").appendChild(createIcon("edit", 18));
  el("btn-legacy").innerHTML = "";
  el("btn-legacy").appendChild(createIcon("legacy", 18));
  setBtnContent(el("btn-sync-host"), "sync", "SYNC HOST");
  setBtnContent(el("btn-add-widget"), "plus", "TILE");
  setBtnContent(el("btn-save-deck"), "save", "SAVE DECK");
  setBtnContent(el("btn-close-editor"), "close", "CLOSE");

  modals.renderThemeMenu();
  modals.initListeners();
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
