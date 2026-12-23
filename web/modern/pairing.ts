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

  const showPairScreen = (): void => {
    client.stop();
    clearSatellites();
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
        el("pair-host-fp").textContent =
          "HOST " +
          String(data.hostId || "").slice(0, 12).toUpperCase() +
          " // FP " +
          String(data.certFp || "").slice(0, 16).toUpperCase() +
          (data.pairingOpen ? " // PAIR OPEN" : " // PAIR CLOSED");
      }
    });
  };

  const showShell = (): void => {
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
    const name = (nameInput.value || "Deck").trim();
    const pin = (pinInput.value || "").trim();
    const pairToken = (tokInput.value || "").trim();
    pinInput.removeAttribute("aria-invalid");
    tokInput.removeAttribute("aria-invalid");
    if (!pin && !pairToken) {
      pinInput.setAttribute("aria-invalid", "true");
      tokInput.setAttribute("aria-invalid", "true");
      el("pair-status").textContent = "Enter a 6-digit PIN or paste a QR pair token.";
      pinInput.focus();
      return;
    }
    if (pin && !/^\d{6}$/.test(pin)) {
      pinInput.setAttribute("aria-invalid", "true");
      el("pair-status").textContent = "PIN must be exactly 6 digits.";
      pinInput.focus();
      return;
    }
    submitBtn.disabled = true;
    el("pair-status").textContent = "Pairing...";
    client.requestJSON(
      "POST",
      "/api/v1/pair/request",
      { deviceName: name, deviceType: "desktop", pin, pairToken },
      (err, status, data) => {
        submitBtn.disabled = false;
        if (err) {
          el("pair-status").textContent = "Error: " + err.message;
          pinInput.setAttribute("aria-invalid", "true");
          pinInput.focus();
          return;
        }
        if (status === 202) {
          el("pair-status").textContent =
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
