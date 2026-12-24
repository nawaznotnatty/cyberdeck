import { CyberdeckClient } from "../runtime/client";
import { DeckDef, StarterTemplate, StreamDeckImportReport } from "../runtime/types";
import { nativeVibrate } from "./native-bridge";
import { AppStore } from "./store";
import { createEmptyState, el, showToast } from "./ui";

export interface EditorTemplatesController {
  renderTemplatesList(): void;
  renderImportReport(): void;
  fetchTemplates(): void;
  initStreamDeckListeners(): void;
}

export interface EditorTemplatesDeps {
  applyUpdatedCanonicalDeck(nextDeck: DeckDef): void;
  resetArmUI(): void;
  onRerender(): void;
}

export function createEditorTemplatesController(
  store: AppStore,
  client: CyberdeckClient,
  deps: EditorTemplatesDeps
): EditorTemplatesController {
  let pendingReplaceTemplateId = "";
  let selectedPackFile: File | null = null;
  let templatesLoading = false;

  const applyTemplateAction = (tplId: string, mode: "merge" | "replace", confirmOverwrite: boolean): void => {
    const armTok = store.state.armToken;
    if (!armTok) {
      showToast("Switch LOCKED -> ARMED (ops:admin) first", "error");
      return;
    }
    const msg = el("editor-msg");
    client.applyTemplate(
      { templateId: tplId, mode, confirmOverwrite, backupFirst: mode === "replace" },
      (err, _st, res) => {
        deps.resetArmUI();
        if (err) {
          msg.textContent = "Template apply failed: " + err.message;
          showToast("Template failed: " + err.message, "error");
          return;
        }
        pendingReplaceTemplateId = "";
        if (res && res.deck) {
          deps.applyUpdatedCanonicalDeck(res.deck as DeckDef);
        }
        const backupNote = res && res.backup && res.backup.file ? " (backup: " + res.backup.file + ")" : "";
        msg.textContent = `Applied starter template "${tplId}" (${mode})${backupNote}. Interlock reset to LOCKED.`;
        showToast("Template applied: " + tplId, "ok");
        deps.onRerender();
      },
      armTok
    );
  };

  const renderTemplatesList = (): void => {
    const host = document.getElementById("templates-list");
    if (!host) return;
    host.innerHTML = "";
    const templates: StarterTemplate[] = store.state.templates || [];
    if (!templates.length) {
      host.appendChild(
        createEmptyState(templatesLoading ? "Loading curated starter templates..." : "No starter templates available.")
      );
      return;
    }
    const frag = document.createDocumentFragment();
    for (const tpl of templates) {
      const card = document.createElement("div");
      card.className = "template-card";

      const head = document.createElement("div");
      head.className = "template-card-head";
      const title = document.createElement("strong");
      title.className = "mono";
      title.textContent = tpl.name;
      const meta = document.createElement("span");
      meta.className = "tag mono";
      meta.textContent = `${tpl.category.toUpperCase()} · ${tpl.pageCount}P / ${tpl.widgetCount}T`;
      head.appendChild(title);
      head.appendChild(meta);

      const desc = document.createElement("p");
      desc.className = "tiny muted template-desc";
      desc.textContent = tpl.description;

      const actions = document.createElement("div");
      actions.className = "template-actions";

      const mergeBtn = document.createElement("button");
      mergeBtn.type = "button";
      mergeBtn.className = "btn btn-pill";
      mergeBtn.textContent = "MERGE";
      mergeBtn.onclick = () => {
        nativeVibrate(15);
        pendingReplaceTemplateId = "";
        applyTemplateAction(tpl.id, "merge", false);
      };

      const replaceBtn = document.createElement("button");
      replaceBtn.type = "button";
      replaceBtn.className = "btn btn-pill";
      replaceBtn.textContent = "REPLACE (BACKUP)";
      replaceBtn.onclick = () => {
        nativeVibrate(15);
        pendingReplaceTemplateId = pendingReplaceTemplateId === tpl.id ? "" : tpl.id;
        renderTemplatesList();
      };

      actions.appendChild(mergeBtn);
      actions.appendChild(replaceBtn);

      card.appendChild(head);
      card.appendChild(desc);
      card.appendChild(actions);

      if (pendingReplaceTemplateId === tpl.id) {
        const confirmBar = document.createElement("div");
        confirmBar.className = "sd-confirm-bar";
        const warnTxt = document.createElement("span");
        warnTxt.className = "mono tiny";
        warnTxt.textContent = `Replace current deck with "${tpl.name}"? Existing deck will be backed up first.`;
        const confirmActs = document.createElement("div");
        confirmActs.className = "sd-confirm-actions";

        const confirmBtn = document.createElement("button");
        confirmBtn.type = "button";
        confirmBtn.className = "btn btn-crimson btn-pill";
        confirmBtn.textContent = "CONFIRM REPLACE";
        confirmBtn.onclick = () => {
          nativeVibrate(15);
          applyTemplateAction(tpl.id, "replace", true);
        };

        const cancelBtn = document.createElement("button");
        cancelBtn.type = "button";
        cancelBtn.className = "btn btn-pill";
        cancelBtn.textContent = "CANCEL";
        cancelBtn.onclick = () => {
          pendingReplaceTemplateId = "";
          renderTemplatesList();
        };

        confirmActs.appendChild(confirmBtn);
        confirmActs.appendChild(cancelBtn);
        confirmBar.appendChild(warnTxt);
        confirmBar.appendChild(confirmActs);
        card.appendChild(confirmBar);
      }

      frag.appendChild(card);
    }
    host.appendChild(frag);
  };

  const renderImportReport = (): void => {
    const box = document.getElementById("sd-import-report");
    if (!box) return;
    const rep: StreamDeckImportReport | null = store.state.importReport;
    if (!rep) {
      box.classList.add("hidden");
      box.innerHTML = "";
      return;
    }
    box.classList.remove("hidden");
    box.innerHTML = "";
    const summary = document.createElement("div");
    summary.className = "mono tiny";
    summary.textContent = `IMPORTED ${rep.kind.toUpperCase()} "${rep.name}": ${rep.pagesAdded} page(s), ${rep.widgetsAdded} widget(s), ${rep.iconsImported} icon(s).`;
    box.appendChild(summary);
    if (Array.isArray(rep.warnings) && rep.warnings.length > 0) {
      const warnList = document.createElement("div");
      warnList.className = "sd-warnings-list mono tiny";
      for (const w of rep.warnings) {
        const item = document.createElement("div");
        item.className = "sd-warning-item";
        item.textContent = "WARN: " + w;
        warnList.appendChild(item);
      }
      box.appendChild(warnList);
    }
  };

  const runStreamDeckImport = (mode: "merge" | "replace", confirmOverwrite: boolean): void => {
    if (!selectedPackFile) {
      showToast("Choose a .streamDeckProfile or .streamDeckPlugin file first", "error");
      return;
    }
    const armTok = store.state.armToken;
    if (!armTok) {
      showToast("Switch LOCKED -> ARMED (ops:admin) first", "error");
      return;
    }
    const msg = el("editor-msg");
    const confirmBox = document.getElementById("sd-replace-confirm");
    if (confirmBox) confirmBox.classList.add("hidden");

    client.importStreamDeckPack(
      selectedPackFile,
      mode,
      confirmOverwrite,
      (err, _st, res) => {
        deps.resetArmUI();
        if (err) {
          msg.textContent = "Stream Deck import failed: " + err.message;
          showToast("Import failed: " + err.message, "error");
          return;
        }
        if (res && res.report) {
          store.state.importReport = res.report;
        }
        if (res && res.deck) {
          deps.applyUpdatedCanonicalDeck(res.deck as DeckDef);
        }
        msg.textContent = `Imported Stream Deck pack (${mode}). Interlock reset to LOCKED.`;
        showToast("Stream Deck pack imported", "ok");
        deps.onRerender();
      },
      armTok
    );
  };

  const fetchTemplates = (): void => {
    templatesLoading = true;
    client.listTemplates((err, _st, data) => {
      templatesLoading = false;
      if (!err && data && Array.isArray(data.templates)) {
        store.state.templates = data.templates;
      }
      if (store.state.editMode) {
        renderTemplatesList();
      }
    });
  };

  const initStreamDeckListeners = (): void => {
    const sdFile = document.getElementById("sd-pack-file") as HTMLInputElement | null;
    const sdFilename = document.getElementById("sd-pack-filename");
    const sdConfirm = document.getElementById("sd-replace-confirm");
    const sdMergeBtn = document.getElementById("btn-sd-merge") as HTMLButtonElement | null;
    const sdReplaceBtn = document.getElementById("btn-sd-replace") as HTMLButtonElement | null;
    const syncPackButtons = (): void => {
      const hasFile = Boolean(selectedPackFile);
      if (sdMergeBtn) sdMergeBtn.disabled = !hasFile;
      if (sdReplaceBtn) sdReplaceBtn.disabled = !hasFile;
    };
    syncPackButtons();
    if (sdFile) {
      sdFile.onchange = () => {
        selectedPackFile = sdFile.files && sdFile.files[0] ? sdFile.files[0] : null;
        if (sdFilename) {
          sdFilename.textContent = selectedPackFile ? selectedPackFile.name : "No file selected";
        }
        syncPackButtons();
        if (sdConfirm) sdConfirm.classList.add("hidden");
      };
    }
    if (sdMergeBtn) {
      sdMergeBtn.onclick = () => {
        nativeVibrate(15);
        runStreamDeckImport("merge", false);
      };
    }
    if (sdReplaceBtn) {
      sdReplaceBtn.onclick = () => {
        nativeVibrate(15);
        if (!selectedPackFile) {
          showToast("Choose a .streamDeckProfile or .streamDeckPlugin file first", "error");
          return;
        }
        if (sdConfirm) sdConfirm.classList.toggle("hidden");
      };
    }
    const sdReplaceConfirmBtn = document.getElementById("btn-sd-replace-confirm");
    if (sdReplaceConfirmBtn) {
      sdReplaceConfirmBtn.onclick = () => {
        nativeVibrate(15);
        runStreamDeckImport("replace", true);
      };
    }
    const sdReplaceCancelBtn = document.getElementById("btn-sd-replace-cancel");
    if (sdReplaceCancelBtn) {
      sdReplaceCancelBtn.onclick = () => {
        if (sdConfirm) sdConfirm.classList.add("hidden");
      };
    }
  };

  return {
    renderTemplatesList,
    renderImportReport,
    fetchTemplates,
    initStreamDeckListeners,
  };
}
