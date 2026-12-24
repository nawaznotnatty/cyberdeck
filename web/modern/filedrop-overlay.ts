import { CyberdeckClient } from "../runtime/client";
import { createIcon } from "./icons";
import { AppStore } from "./store";
import { showToast } from "./ui";

export const MAX_DROP_FILE_BYTES = 50 * 1024 * 1024; // 50 MiB matching feeds.MaxDropFileBytes

export interface FileDropOverlayDeps {
  onFilesChanged(): void;
}

function isFileDragEvent(ev: DragEvent): boolean {
  const dt = ev.dataTransfer;
  if (!dt || !dt.types) return false;
  for (let i = 0; i < dt.types.length; i++) {
    if (dt.types[i] === "Files") return true;
  }
  return false;
}

export function sanitizeDropFilename(rawName: string): string {
  const base = String(rawName || "")
    .replace(/\\/g, "/")
    .split("/")
    .pop() || "";
  const cleaned = base.replace(/[\x00-\x1f\x7f]/g, "").trim();
  if (!cleaned || cleaned === "." || cleaned === "..") return "";
  return cleaned;
}

export function initFileDropOverlay(
  store: AppStore,
  client: CyberdeckClient,
  deps: FileDropOverlayDeps
): () => void {
  let dragDepth = 0;

  const getOverlay = (): HTMLElement | null => document.getElementById("filedrop-overlay");

  const ensureOverlayContent = (overlay: HTMLElement): void => {
    if (overlay.dataset.initialized === "1") return;
    overlay.dataset.initialized = "1";
    const card = overlay.querySelector<HTMLElement>(".filedrop-card");
    if (card && !card.querySelector(".n-icon")) {
      card.insertBefore(createIcon("upload", 32), card.firstChild);
    }
  };

  const showOverlay = (): void => {
    const overlay = getOverlay();
    if (!overlay) return;
    ensureOverlayContent(overlay);
    overlay.classList.remove("hidden");
  };

  const hideOverlay = (): void => {
    const overlay = getOverlay();
    if (!overlay) return;
    overlay.classList.add("hidden");
  };

  const onDragEnter = (ev: DragEvent): void => {
    if (!isFileDragEvent(ev)) return;
    ev.preventDefault();
    dragDepth += 1;
    showOverlay();
  };

  const onDragOver = (ev: DragEvent): void => {
    if (!isFileDragEvent(ev)) return;
    ev.preventDefault();
    if (ev.dataTransfer) {
      ev.dataTransfer.dropEffect = "copy";
    }
    showOverlay();
  };

  const onDragLeave = (ev: DragEvent): void => {
    if (!isFileDragEvent(ev) && dragDepth === 0) return;
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0 || ev.relatedTarget === null) {
      dragDepth = 0;
      hideOverlay();
    }
  };

  const onDrop = (ev: DragEvent): void => {
    if (!isFileDragEvent(ev)) return;
    ev.preventDefault();
    dragDepth = 0;
    hideOverlay();

    const files = ev.dataTransfer?.files;
    if (!files || files.length === 0) return;

    if (!store.state.capabilities.feeds?.available) {
      showToast("Sandboxed filedrop unavailable (feeds provider disabled)", "error", {
        source: "filedrop",
      });
      return;
    }

    if (store.state.isUploading) {
      showToast("Upload already in progress", "info", { source: "filedrop" });
      return;
    }

    const rawFile = files[0];
    const safeName = sanitizeDropFilename(rawFile.name);
    if (!safeName) {
      showToast("Rejected invalid filedrop filename", "error", { source: "filedrop" });
      return;
    }

    if (rawFile.size <= 0) {
      showToast("Rejected empty file: " + safeName, "error", { source: "filedrop" });
      return;
    }

    if (rawFile.size > MAX_DROP_FILE_BYTES) {
      showToast(
        `File "${safeName}" exceeds 50 MiB filedrop limit`,
        "error",
        { source: "filedrop" }
      );
      return;
    }

    const uploadFileObj =
      safeName === rawFile.name ? rawFile : new File([rawFile], safeName, { type: rawFile.type });

    store.state.isUploading = true;
    store.state.uploadStatus = `Uploading ${safeName}...`;
    deps.onFilesChanged();

    client.uploadFile("/api/v1/files/upload", uploadFileObj, (err) => {
      if (err) {
        const msg = "Upload failed: " + String(err.message || "network error");
        store.state.isUploading = false;
        store.state.uploadStatus = msg;
        deps.onFilesChanged();
        showToast(msg, "error", { source: "filedrop" });
        return;
      }
      store.state.isUploading = false;
      store.state.uploadStatus = "";
      showToast(`Uploaded ${safeName} to sandboxed filedrop`, "ok", { source: "filedrop" });
      client.requestJSON("GET", "/api/v1/files", null, (_fErr, _st, res) => {
        if (res && Array.isArray(res.files)) {
          store.state.files = res.files;
        }
        deps.onFilesChanged();
      });
    });
  };

  document.addEventListener("dragenter", onDragEnter);
  document.addEventListener("dragover", onDragOver);
  document.addEventListener("dragleave", onDragLeave);
  document.addEventListener("drop", onDrop);

  return () => {
    document.removeEventListener("dragenter", onDragEnter);
    document.removeEventListener("dragover", onDragOver);
    document.removeEventListener("dragleave", onDragLeave);
    document.removeEventListener("drop", onDrop);
  };
}
