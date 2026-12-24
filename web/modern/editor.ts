import { CyberdeckClient } from "../runtime/client";
import { DeckDef, MultiSpanWidget, PageDef, ServiceProbe } from "../runtime/types";
import {
  clampInt,
  getEffectiveWidgetPlacement,
  renderEditorCanvasWorkspace,
  resolveExpandedGridDimensions,
} from "./editor-canvas";
import {
  InspectorState,
  applyInspectorFieldChange,
  buildInspectorPanel,
  generateUniqueWidgetId,
} from "./editor-inspector";
import { FolderPanelState, buildFolderManagerPanel } from "./editor-pages";
import { createEditorTemplatesController } from "./editor-templates";
import { nativeVibrate } from "./native-bridge";
import { AppStore, DEFAULT_AUDIO_PROFILES, projectDeckForProfile } from "./store";
import { createEmptyState, el, showToast } from "./ui";
import { runViewTransition } from "./view-transition";

export interface EditorController {
  toggleEditor(): void;
  closeEditor(): void;
  renderEditor(): void;
  addWidget(): void;
  addProbe(): void;
  saveDeck(): void;
  initListeners(): void;
}

export interface EditorDeps {
  syncRenderedDeckFromCanonical(): void;
  resetArmUI(): void;
}

function getCanonicalActivePage(store: AppStore): PageDef | null {
  const cd = store.state.canonicalDeck;
  if (!cd || !Array.isArray(cd.pages) || cd.pages.length === 0) return null;
  return cd.pages.find((p) => p.id === store.state.activePageId) || cd.pages[0] || null;
}

export function createEditorController(
  store: AppStore,
  client: CyberdeckClient,
  deps: EditorDeps
): EditorController {
  const inspectorState: InspectorState = {
    selectedWidgetId: "",
    previewMode: "desktop",
    iconPickerOpen: false,
    iconSearchQuery: "",
    iconCategory: "all",
    actionExpandedKind: "",
  };
  const folderState: FolderPanelState = {
    renamingFolderId: "",
    folderDraftTitle: "",
  };
  let workspacePaneMode: "all" | "inspector" | "canvas" = "all";
  let canvasHostRef: HTMLElement | null = null;
  let isDirty = false;

  const setDirty = (next: boolean): void => {
    isDirty = next;
    const badge = document.getElementById("editor-dirty-badge");
    if (badge) badge.classList.toggle("hidden", !isDirty);
  };

  const applyUpdatedCanonicalDeck = (nextDeck: DeckDef): void => {
    store.state.canonicalDeck = nextDeck;
    store.state.activePageId =
      nextDeck.activePageId || (nextDeck.pages && nextDeck.pages[0] && nextDeck.pages[0].id) || "";
    if (Array.isArray(nextDeck.audioProfiles) && nextDeck.audioProfiles.length > 0) {
      store.state.audioProfiles = nextDeck.audioProfiles.slice();
    } else if (!store.state.audioProfiles.length) {
      store.state.audioProfiles = DEFAULT_AUDIO_PROFILES.map((p) => ({ ...p }));
    }
    setDirty(false);
    deps.syncRenderedDeckFromCanonical();
  };

  const templatesCtrl = createEditorTemplatesController(store, client, {
    applyUpdatedCanonicalDeck,
    resetArmUI: () => deps.resetArmUI(),
    onRerender: () => renderEditor(),
  });

  const refreshCanvas = (): void => {
    const cd = store.state.canonicalDeck;
    if (!cd || !canvasHostRef) return;
    const page = getCanonicalActivePage(store);
    const previewMode = inspectorState.previewMode;
    const gridMeta = resolveExpandedGridDimensions(page, cd, previewMode);

    renderEditorCanvasWorkspace({
      container: canvasHostRef,
      deck: cd,
      page,
      previewMode,
      selectedWidgetId: inspectorState.selectedWidgetId,
      onChangePreviewMode: (mode) => {
        inspectorState.previewMode = mode;
        renderEditor();
      },
      onSelectWidget: (wid) => {
        inspectorState.selectedWidgetId = wid;
        renderEditor();
      },
      onMoveWidget: (wid, nextCol, nextRow) => {
        if (!page) return;
        const w = page.widgets.find((item) => item.id === wid);
        if (!w) return;
        inspectorState.selectedWidgetId = wid;

        if (previewMode === "tablet" || previewMode === "mobile") {
          const pl = getEffectiveWidgetPlacement(w, gridMeta.cols, gridMeta.rows, gridMeta.profile, previewMode);
          if (!w.profileOverrides) w.profileOverrides = {};
          w.profileOverrides[gridMeta.profile] = {
            col: clampInt(nextCol, 0, Math.max(0, gridMeta.cols - pl.colSpan)),
            row: clampInt(nextRow, 0, Math.max(0, gridMeta.rows - pl.rowSpan)),
            colSpan: pl.colSpan,
            rowSpan: pl.rowSpan,
          };
        } else {
          const spanX = Math.max(1, Number(w.colSpan) || 1);
          const spanY = Math.max(1, Number(w.rowSpan) || 1);
          w.col = clampInt(nextCol, 0, Math.max(0, gridMeta.cols - spanX));
          w.row = clampInt(nextRow, 0, Math.max(0, gridMeta.rows - spanY));
          if (w.profileOverrides && w.profileOverrides.desktop) {
            w.profileOverrides.desktop.col = w.col;
            w.profileOverrides.desktop.row = w.row;
          }
        }
        setDirty(true);
        deps.syncRenderedDeckFromCanonical();
        renderEditor();
      },
      onResizeWidget: (wid, nextSpanX, nextSpanY) => {
        if (!page) return;
        const w = page.widgets.find((item) => item.id === wid);
        if (!w) return;
        inspectorState.selectedWidgetId = wid;

        if (previewMode === "tablet" || previewMode === "mobile") {
          const pl = getEffectiveWidgetPlacement(w, gridMeta.cols, gridMeta.rows, gridMeta.profile, previewMode);
          if (!w.profileOverrides) w.profileOverrides = {};
          w.profileOverrides[gridMeta.profile] = {
            col: pl.col,
            row: pl.row,
            colSpan: clampInt(nextSpanX, 1, Math.max(1, gridMeta.cols - pl.col)),
            rowSpan: clampInt(nextSpanY, 1, Math.max(1, gridMeta.rows - pl.row)),
          };
        } else {
          w.colSpan = clampInt(nextSpanX, 1, Math.max(1, gridMeta.cols - (Number(w.col) || 0)));
          w.rowSpan = clampInt(nextSpanY, 1, Math.max(1, gridMeta.rows - (Number(w.row) || 0)));
          if (w.profileOverrides && w.profileOverrides.desktop) {
            w.profileOverrides.desktop.colSpan = w.colSpan;
            w.profileOverrides.desktop.rowSpan = w.rowSpan;
          }
        }
        setDirty(true);
        deps.syncRenderedDeckFromCanonical();
        renderEditor();
      },
    });
  };

  const renderProbesAndCollections = (cd: DeckDef): void => {
    const probesList = el("probes-list");
    probesList.innerHTML = "";
    const probes: ServiceProbe[] = cd.serviceProbes || [];
    if (!probes.length) {
      probesList.appendChild(createEmptyState("No custom service probes configured (using default DNS probe)."));
    } else {
      const pFrag = document.createDocumentFragment();
      for (let idx = 0; idx < probes.length; idx++) {
        const pr = probes[idx];
        const prRow = document.createElement("div");
        prRow.className = "probe-row mono tiny";
        const txt = document.createElement("span");
        txt.textContent = `${pr.name} -> ${pr.target}`;
        const rm = document.createElement("button");
        rm.type = "button";
        rm.className = "btn btn-pill";
        rm.dataset.action = "remove-probe";
        rm.dataset.idx = String(idx);
        rm.textContent = "REMOVE";
        prRow.appendChild(txt);
        prRow.appendChild(rm);
        pFrag.appendChild(prRow);
      }
      probesList.appendChild(pFrag);
    }

    const cols = el("collections-list");
    cols.innerHTML = "";
    const cFrag = document.createDocumentFragment();
    for (const col of cd.collections || []) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn btn-pill" + (col.enabled ? " btn-crimson" : "");
      b.dataset.colId = col.id;
      b.textContent = `TRIGGER: ${col.name} (${col.enabled ? "ON" : "OFF"})`;
      cFrag.appendChild(b);
    }
    cols.appendChild(cFrag);
  };

  const renderEditor = (): void => {
    const cd = store.state.canonicalDeck;
    if (!cd) return;
    const page = getCanonicalActivePage(store);
    const list = el("editor-list");
    list.innerHTML = "";
    canvasHostRef = null;

    list.appendChild(
      buildFolderManagerPanel(cd, page, folderState, {
        getActivePageId: () => store.state.activePageId,
        setActivePageId: (pid) => {
          store.state.activePageId = pid;
        },
        clearSelectedWidget: () => {
          inspectorState.selectedWidgetId = "";
        },
        onDeckChanged: () => deps.syncRenderedDeckFromCanonical(),
        onRerender: () => renderEditor(),
      })
    );

    const viewBar = document.createElement("div");
    viewBar.className = "editor-coords";
    viewBar.setAttribute("role", "group");
    viewBar.setAttribute("aria-label", "Editor workspace view");
    const modes: Array<{ id: "all" | "inspector" | "canvas"; label: string }> = [
      { id: "all", label: "SPLIT WORKSPACE" },
      { id: "inspector", label: "INSPECTOR ONLY" },
      { id: "canvas", label: "CANVAS ONLY" },
    ];
    for (const m of modes) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn btn-pill" + (workspacePaneMode === m.id ? " btn-inverted" : "");
      b.textContent = m.label;
      b.onclick = () => {
        workspacePaneMode = m.id;
        renderEditor();
      };
      viewBar.appendChild(b);
    }
    list.appendChild(viewBar);

    const workspace = document.createElement("div");
    workspace.className = "editor-workspace";
    if (workspacePaneMode !== "all") {
      workspace.style.gridTemplateColumns = "1fr";
    }

    const inspectorPane = buildInspectorPanel(cd, page, inspectorState, {
      onDeckChanged: () => {
        setDirty(true);
        deps.syncRenderedDeckFromCanonical();
      },
      onRerender: () => renderEditor(),
      onRefreshCanvas: () => refreshCanvas(),
    });
    if (workspacePaneMode === "canvas") {
      inspectorPane.classList.add("hidden");
    }

    const canvasPane = document.createElement("div");
    canvasPane.className = "editor-canvas-pane";
    canvasPane.style.minWidth = "0";
    if (workspacePaneMode === "inspector") {
      canvasPane.classList.add("hidden");
    }
    canvasHostRef = canvasPane;

    workspace.appendChild(inspectorPane);
    workspace.appendChild(canvasPane);
    list.appendChild(workspace);

    refreshCanvas();
    renderProbesAndCollections(cd);
    templatesCtrl.renderTemplatesList();
    templatesCtrl.renderImportReport();
  };

  const toggleEditor = (): void => {
    nativeVibrate(15);
    const nextEdit = !store.state.editMode;
    store.state.editMode = nextEdit;
    runViewTransition(
      () => {
        el("btn-edit").setAttribute("aria-pressed", nextEdit ? "true" : "false");
        el("btn-edit").classList.toggle("btn-edit-active", nextEdit);
        const panel = el("editor-panel");
        panel.classList.toggle("hidden", !nextEdit);
        const shellBody = document.getElementById("shell-body");
        if (shellBody) shellBody.classList.toggle("is-editing", nextEdit);
        if (nextEdit) {
          renderEditor();
          panel.focus();
        }
      },
      { type: "editor-toggle" }
    );
    if (nextEdit) {
      client.requestJSON("GET", "/api/v1/deck?profile=default", null, (err, _s, fresh) => {
        if (!err && fresh) {
          store.state.canonicalDeck = fresh as DeckDef;
          store.state.deck = projectDeckForProfile(store.state.canonicalDeck, store.state.currentProfile);
        }
        if (store.state.editMode) renderEditor();
      });
      templatesCtrl.fetchTemplates();
    }
  };

  const closeEditor = (): void => {
    if (!store.state.editMode) return;
    store.state.editMode = false;
    runViewTransition(
      () => {
        el("btn-edit").setAttribute("aria-pressed", "false");
        el("btn-edit").classList.remove("btn-edit-active");
        el("editor-panel").classList.add("hidden");
        const shellBody = document.getElementById("shell-body");
        if (shellBody) shellBody.classList.remove("is-editing");
      },
      { type: "editor-toggle" }
    );
  };

  const addWidget = (): void => {
    const cd = store.state.canonicalDeck;
    const page = getCanonicalActivePage(store);
    if (!cd || !page) return;
    const cols = Math.max(1, page.columns || cd.columns || 6);
    const rows = Math.max(1, page.rows || cd.rows || 4);

    let targetCol = 0;
    let targetRow = Math.max(0, rows - 1);
    let found = false;
    for (let r = 0; r < rows && !found; r++) {
      for (let c = 0; c < cols && !found; c++) {
        const occupied = page.widgets.some(
          (existing) =>
            c >= existing.col &&
            c < existing.col + (existing.colSpan || 1) &&
            r >= existing.row &&
            r < existing.row + (existing.rowSpan || 1)
        );
        if (!occupied) {
          targetCol = c;
          targetRow = r;
          found = true;
        }
      }
    }

    const w: MultiSpanWidget = {
      id: generateUniqueWidgetId(cd, "tile"),
      type: "button",
      title: "NEW MACRO",
      col: targetCol,
      row: targetRow,
      colSpan: 1,
      rowSpan: 1,
      scope: "macros:exec",
      action: { kind: "macro", target: "media_play_pause" },
    };
    page.widgets.push(w);
    inspectorState.selectedWidgetId = w.id;
    setDirty(true);
    deps.syncRenderedDeckFromCanonical();
    renderEditor();
  };

  const addProbe = (): void => {
    const cd = store.state.canonicalDeck;
    if (!cd) return;
    const nameInp = el<HTMLInputElement>("probe-name");
    const targetInp = el<HTMLInputElement>("probe-target");
    const name = (nameInp.value || "").trim();
    const target = (targetInp.value || "").trim();
    if (!name || (!target.startsWith("http://") && !target.startsWith("https://") && !target.startsWith("tcp://"))) {
      showToast("Probe needs a name and http://, https://, or tcp:// target", "error");
      return;
    }
    if (!Array.isArray(cd.serviceProbes)) cd.serviceProbes = [];
    cd.serviceProbes.push({ id: "probe-" + Date.now(), name, target });
    nameInp.value = "";
    targetInp.value = "";
    setDirty(true);
    renderEditor();
  };

  const saveDeck = (): void => {
    const cd = store.state.canonicalDeck;
    if (!cd) return;
    const msg = el("editor-msg");
    const headers: Record<string, string> = {};
    const hadArm = Boolean(store.state.armToken);
    if (store.state.armToken) headers["X-Cyberdeck-Arm-Token"] = store.state.armToken;
    client.requestJSON(
      "PUT",
      "/api/v1/deck",
      cd,
      (err, _st, saved) => {
        if (hadArm) deps.resetArmUI();
        if (err) {
          msg.textContent = "Save failed: " + err.message;
          showToast("Save failed: " + err.message, "error");
          return;
        }
        if (saved) {
          store.state.canonicalDeck = saved as DeckDef;
          deps.syncRenderedDeckFromCanonical();
        }
        setDirty(false);
        msg.textContent = "Canonical deck saved atomically. Interlock reset to LOCKED.";
        showToast("Deck saved", "ok");
        renderEditor();
      },
      headers
    );
  };

  const initListeners = (): void => {
    el("editor-list").addEventListener("change", (ev) => {
      const target = ev.target as HTMLInputElement | HTMLSelectElement | null;
      const cd = store.state.canonicalDeck;
      const page = getCanonicalActivePage(store);
      if (!target || !target.dataset || !cd || !page) return;
      applyInspectorFieldChange(target, cd, page, {
        onDeckChanged: () => deps.syncRenderedDeckFromCanonical(),
        onRerender: () => renderEditor(),
        onRefreshCanvas: () => refreshCanvas(),
      });
    });

    el("editor-list").addEventListener("click", (ev) => {
      const btn = (ev.target as HTMLElement).closest<HTMLElement>('[data-action="delete-widget"]');
      if (!btn) return;
      const idx = Number(btn.dataset.idx);
      const page = getCanonicalActivePage(store);
      if (!page || !Number.isInteger(idx) || idx < 0 || idx >= page.widgets.length) return;
      const removed = page.widgets.splice(idx, 1)[0];
      if (removed && removed.id === inspectorState.selectedWidgetId) {
        const next = page.widgets[Math.min(idx, page.widgets.length - 1)];
        inspectorState.selectedWidgetId = next ? next.id : "";
      }
      deps.syncRenderedDeckFromCanonical();
      renderEditor();
    });

    el("probes-list").addEventListener("click", (ev) => {
      const btn = (ev.target as HTMLElement).closest<HTMLElement>('[data-action="remove-probe"]');
      if (!btn || !store.state.canonicalDeck?.serviceProbes) return;
      const idx = Number(btn.dataset.idx);
      if (!Number.isInteger(idx) || idx < 0 || idx >= store.state.canonicalDeck.serviceProbes.length) return;
      store.state.canonicalDeck.serviceProbes.splice(idx, 1);
      renderEditor();
    });

    el("collections-list").addEventListener("click", (ev) => {
      const btn = (ev.target as HTMLElement).closest<HTMLElement>("[data-col-id]");
      if (!btn || !store.state.canonicalDeck) return;
      const colId = btn.dataset.colId;
      const col = (store.state.canonicalDeck.collections || []).find((c) => c.id === colId);
      if (!col) return;
      const next = !col.enabled;
      client.sendCommand("trigger.toggle", col.id, { enabled: next }, (err) => {
        if (err) {
          showToast("Toggle failed: " + err.message, "error");
          return;
        }
        col.enabled = next;
        renderEditor();
      });
    });

    templatesCtrl.initStreamDeckListeners();
  };

  return {
    toggleEditor,
    closeEditor,
    renderEditor,
    addWidget,
    addProbe,
    saveDeck,
    initListeners,
  };
}
