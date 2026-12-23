import { CyberdeckClient } from "../runtime/client";
import { safeStorageGet, safeStorageSet } from "../runtime/format";
import { clearSatellites } from "./satellites";
import { el } from "./ui";
import { runViewTransition } from "./view-transition";

export const TOKEN_KEY = "cyberdeck_token";

export function getStoredToken(): string {
  return safeStorageGet(TOKEN_KEY);
}

export interface PairingController {
  showPairScreen(): void;
  showShell(): void;
  submitPairing(): void;
}

export function createPairingController(client: CyberdeckClient, onPaired: () => void): PairingController {
  let pairInfoInFlight = false;
  let pairMode: "pin" | "qr" = "pin";

  const syncSkipLink = (pairingActive: boolean): void => {
    const skip = document.querySelector<HTMLAnchorElement>(".skip-link");
    if (!skip) return;
    skip.setAttribute("href", pairingActive ? "#pair-name" : "#deck-grid");
    skip.textContent = pairingActive ? "Skip to pairing form" : "Skip to deck controls";
  };

  const setPairMode = (mode: "pin" | "qr"): void => {
    pairMode = mode;
    const pinTab = document.getElementById("pair-mode-pin");
    const qrTab = document.getElementById("pair-mode-qr");
    const pinGrp = document.getElementById("pair-pin-group");
    const qrGrp = document.getElementById("pair-token-group");
    if (pinTab) {
      pinTab.setAttribute("aria-selected", mode === "pin" ? "true" : "false");
      pinTab.classList.toggle("btn-inverted", mode === "pin");
    }
    if (qrTab) {
      qrTab.setAttribute("aria-selected", mode === "qr" ? "true" : "false");
      qrTab.classList.toggle("btn-inverted", mode === "qr");
    }
    if (pinGrp) pinGrp.classList.toggle("hidden", mode !== "pin");
    if (qrGrp) qrGrp.classList.toggle("hidden", mode !== "qr");
    const pinInput = document.getElementById("pair-pin") as HTMLInputElement | null;
    const tokInput = document.getElementById("pair-token") as HTMLInputElement | null;
    if (pinInput) pinInput.removeAttribute("aria-invalid");
    if (tokInput) tokInput.removeAttribute("aria-invalid");
    const statusEl = document.getElementById("pair-status");
    if (statusEl) {
      statusEl.textContent = "";
      statusEl.classList.remove("is-error");
    }
  };

  const wirePairModeTabs = (): void => {
    const pinTab = document.getElementById("pair-mode-pin");
    const qrTab = document.getElementById("pair-mode-qr");
    if (pinTab && !pinTab.dataset.wired) {
      pinTab.dataset.wired = "1";
      pinTab.onclick = () => setPairMode("pin");
    }
    if (qrTab && !qrTab.dataset.wired) {
      qrTab.dataset.wired = "1";
      qrTab.onclick = () => setPairMode("qr");
    }
  };

  const showPairScreen = (): void => {
    client.stop();
    clearSatellites();
    wirePairModeTabs();
    setPairMode(pairMode);
    syncSkipLink(true);
    const shellEl = el("shell");
    const pairEl = el("pair-screen");
    const needsSwitch = pairEl.classList.contains("hidden") || !shellEl.classList.contains("hidden");
    if (needsSwitch) {
      runViewTransition(
        () => {
          shellEl.classList.add("hidden");
          pairEl.classList.remove("hidden");
        },
        { type: "shell-switch" }
      );
    }
    if (pairInfoInFlight) return;
    pairInfoInFlight = true;
    client.requestJSON("GET", "/api/v1/pair/info", null, (err, _st, data) => {
      pairInfoInFlight = false;
      if (!err && data) {
        const isOpen = Boolean(data.pairingOpen);
        el("pair-host-fp").textContent =
          "HOST " +
          String(data.hostId || "").slice(0, 12).toUpperCase() +
          " // FP " +
          String(data.certFp || "").slice(0, 16).toUpperCase() +
          (isOpen ? " // PAIR OPEN" : " // PAIR CLOSED");
        if (!isOpen) {
          const st = el("pair-status");
          st.textContent = "Pairing window is currently closed on Loopback Admin.";
          st.classList.add("is-error");
        }
      }
    });
  };

  const showShell = (): void => {
    syncSkipLink(false);
    const pairEl = el("pair-screen");
    const shellEl = el("shell");
    const wasPairOpen = !pairEl.classList.contains("hidden");
    if (wasPairOpen) {
      runViewTransition(
        () => {
          pairEl.classList.add("hidden");
          shellEl.classList.remove("hidden");
        },
        { type: "shell-switch" }
      );
    } else {
      pairEl.classList.add("hidden");
      shellEl.classList.remove("hidden");
    }
  };

  const submitPairing = (): void => {
    const nameInput = el<HTMLInputElement>("pair-name");
    const pinInput = el<HTMLInputElement>("pair-pin");
    const tokInput = el<HTMLInputElement>("pair-token");
    const submitBtn = el<HTMLButtonElement>("btn-pair-submit");
    const statusEl = el("pair-status");
    const name = (nameInput.value || "Deck").trim();
    const pin = pairMode === "pin" ? (pinInput.value || "").trim() : "";
    const pairToken = pairMode === "qr" ? (tokInput.value || "").trim() : "";
    pinInput.removeAttribute("aria-invalid");
    tokInput.removeAttribute("aria-invalid");
    statusEl.classList.remove("is-error");
    if (pairMode === "pin" && !pin) {
      pinInput.setAttribute("aria-invalid", "true");
      statusEl.textContent = "Enter the 6-digit PIN from Loopback Admin.";
      statusEl.classList.add("is-error");
      pinInput.focus();
      return;
    }
    if (pairMode === "qr" && !pairToken) {
      tokInput.setAttribute("aria-invalid", "true");
      statusEl.textContent = "Paste the QR pair token from Loopback Admin.";
      statusEl.classList.add("is-error");
      tokInput.focus();
      return;
    }
    if (pin && !/^\d{6}$/.test(pin)) {
      pinInput.setAttribute("aria-invalid", "true");
      statusEl.textContent = "PIN must be exactly 6 digits.";
      statusEl.classList.add("is-error");
      pinInput.focus();
      return;
    }
    submitBtn.disabled = true;
    statusEl.textContent = "Pairing...";
    client.requestJSON(
      "POST",
      "/api/v1/pair/request",
      { deviceName: name, deviceType: "desktop", pin, pairToken },
      (err, status, data) => {
        submitBtn.disabled = false;
        if (err) {
          statusEl.textContent = "Error: " + err.message;
          statusEl.classList.add("is-error");
          const activeInp = pairMode === "pin" ? pinInput : tokInput;
          activeInp.setAttribute("aria-invalid", "true");
          activeInp.focus();
          return;
        }
        if (status === 202) {
          statusEl.textContent =
            "Pending host approval (ID: " + data.requestId + "). Approve on Loopback Admin.";
          return;
        }
        if (data && (data.legacySessionToken || data.credential)) {
          const tok = data.credential || data.legacySessionToken;
          safeStorageSet(TOKEN_KEY, tok);
          client.setToken(tok);
          onPaired();
        }
      }
    );
  };

  return {
    showPairScreen,
    showShell,
    submitPairing,
  };
}
