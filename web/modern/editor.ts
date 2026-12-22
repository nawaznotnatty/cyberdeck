import { CyberdeckClient } from "../runtime/client";
import {
  DeckDef,
  KNOWN_WIDGET_TYPES,
  MultiSpanWidget,
  PageDef,
  PageFolder,
  ServiceProbe,
  StarterTemplate,
  StreamDeckImportReport,
  WidgetAction,
} from "../runtime/types";
import {
  EditorPreviewMode,
  clampInt,
  getEffectiveWidgetPlacement,
  renderEditorCanvasWorkspace,
  resolveExpandedGridDimensions,
} from "./editor-canvas";
import { createActionPaletteTree, createIconPickerSection } from "./icon-picker";
import { createIcon, setBtnContent } from "./icons";
import { nativeVibrate } from "./native-bridge";
import { AppStore, DEFAULT_AUDIO_PROFILES, projectDeckForProfile } from "./store";
import { createEmptyState, el, showToast } from "./ui";
import { runViewTransition } from "./view-transition";

const SPARK_METRICS = ["cpu", "mem", "disk", "gpu", "net_rx", "net_tx", "cpu_temp", "gpu_temp", "battery"];
const DIAL_MODES = ["volume", "timeline", "zoom", "brightness", "windows"];
const WIDGET_TYPES = Object.keys(KNOWN_WIDGET_TYPES);
const ACTION_KINDS = ["none", "macro", "page", "audio", "media", "command", "plugin"];
const PAGE_ROW_DRAG_MIME = "application/x-cyberdeck-editor-page-row";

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

function generateUniqueWidgetId(cd: DeckDef, basePrefix = "tile"): string {
  const used = new Set<string>();
  for (const sw of cd.stickyWidgets || []) {
    if (sw && sw.id) used.add(sw.id);
  }
  for (const p of cd.pages || []) {
    for (const w of p.widgets || []) {
      if (w && w.id) used.add(w.id);
    }
  }
  const stamp = Date.now();
  let candidate = `${basePrefix}-${stamp}`;
  let n = 1;
  while (used.has(candidate)) {
    candidate = `${basePrefix}-${stamp}-${n}`;
    n++;
  }
  return candidate;
}

function generateUniqueFolderId(cd: DeckDef, title: string): string {
  const used = new Set<string>((cd.folders || []).map((f) => f.id));
  const slug =
    title
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-+|-+$/g, "")
      .slice(0, 20) || "folder";
  let candidate = `folder-${slug}`;
  let n = 2;
  while (used.has(candidate)) {
    candidate = `folder-${slug}-${n}`;
    n++;
  }
  return candidate;
}

function cloneWidgetDeep(w: MultiSpanWidget, nextId: string, col: number, row: number): MultiSpanWidget {
  return {
    ...w,
    id: nextId,
    title: (w.title || w.id) + " COPY",
    col,
    row,
    config: w.config ? { ...w.config } : undefined,
    localVars: w.localVars ? { ...w.localVars } : undefined,
    feedbacks: Array.isArray(w.feedbacks) ? w.feedbacks.map((f) => ({ ...f })) : undefined,
    action: w.action
      ? {
          ...w.action,
          params: w.action.params ? { ...w.action.params } : undefined,
        }
      : undefined,
    profileOverrides: w.profileOverrides
      ? Object.keys(w.profileOverrides).reduce<NonNullable<MultiSpanWidget["profileOverrides"]>>((acc, k) => {
          acc[k] = { ...w.profileOverrides![k] };
          return acc;
        }, {})
      : undefined,
  };
}

export function createEditorController(
  store: AppStore,
  client: CyberdeckClient,
  deps: EditorDeps
): EditorController {
  let pendingReplaceTemplateId = "";
  let selectedPackFile: File | null = null;
  let templatesLoading = false;

  let selectedWidgetId = "";
  let previewMode: EditorPreviewMode = "desktop";
  let iconPickerOpen = false;
  let iconSearchQuery = "";
  let iconCategory = "all";
  let actionExpandedKind = "";
  let renamingFolderId = "";
  let folderDraftTitle = "";
  let workspacePaneMode: "all" | "inspector" | "canvas" = "all";

  let canvasHostRef: HTMLElement | null = null;

  const ensureSelectedWidget = (page: PageDef | null): MultiSpanWidget | null => {
    if (!page || !Array.isArray(page.widgets) || page.widgets.length === 0) {
      selectedWidgetId = "";
      return null;
    }
    const found = page.widgets.find((w) => w.id === selectedWidgetId);
    if (found) return found;
    selectedWidgetId = page.widgets[0].id;
    return page.widgets[0];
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
    deps.syncRenderedDeckFromCanonical();
  };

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
          applyUpdatedCanonicalDeck(res.deck as DeckDef);
        }
        const backupNote = res && res.backup && res.backup.file ? " (backup: " + res.backup.file + ")" : "";
        msg.textContent = `Applied starter template "${tplId}" (${mode})${backupNote}. Interlock reset to LOCKED.`;
        showToast("Template applied: " + tplId, "ok");
        renderEditor();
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
          applyUpdatedCanonicalDeck(res.deck as DeckDef);
        }
        msg.textContent = `Imported Stream Deck pack (${mode}). Interlock reset to LOCKED.`;
        showToast("Stream Deck pack imported", "ok");
        renderEditor();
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

  const makeSelect = (
    wId: string,
    idx: number,
    field: string,
    label: string,
    options: string[],
    cur: string
  ): HTMLElement => {
    const wrap = document.createElement("label");
    wrap.className = "editor-field";
    const cap = document.createElement("span");
    cap.className = "editor-field-lbl";
    cap.textContent = label;
    const sel = document.createElement("select");
    sel.className = "select-ctrl mono";
    sel.dataset.idx = String(idx);
    sel.dataset.field = field;
    sel.setAttribute("aria-label", `${wId} ${label}`);
    for (const optVal of options) {
      const opt = document.createElement("option");
      opt.value = optVal;
      opt.textContent = optVal;
      if (optVal === cur) opt.selected = true;
      sel.appendChild(opt);
    }
    wrap.appendChild(cap);
    wrap.appendChild(sel);
    return wrap;
  };

  const makeText = (wId: string, idx: number, field: string, label: string, val: string): HTMLElement => {
    const wrap = document.createElement("label");
    wrap.className = "editor-field";
    const cap = document.createElement("span");
    cap.className = "editor-field-lbl";
    cap.textContent = label;
    const inp = document.createElement("input");
    inp.type = "text";
    inp.className = "input mono editor-target-inp";
    inp.value = val;
    inp.dataset.idx = String(idx);
    inp.dataset.field = field;
    inp.setAttribute("aria-label", `${wId} ${label}`);
    wrap.appendChild(cap);
    wrap.appendChild(inp);
    return wrap;
  };

  const makeNum = (
    wId: string,
    idx: number,
    field: string,
    val: number,
    label: string,
    minVal: number,
    maxVal: number
  ): HTMLElement => {
    const wrap = document.createElement("label");
    wrap.className = "editor-field";
    const cap = document.createElement("span");
    cap.className = "editor-field-lbl";
    cap.textContent = label;
    const n = document.createElement("input");
    n.type = "number";
    n.setAttribute("aria-label", `${wId} ${label}`);
    n.value = String(val);
    n.min = String(minVal);
    n.max = String(maxVal);
    n.dataset.idx = String(idx);
    n.dataset.field = field;
    wrap.appendChild(cap);
    wrap.appendChild(n);
    return wrap;
  };

  const reorderCanonicalPages = (sourceId: string, targetId: string): void => {
    const cd = store.state.canonicalDeck;
    if (!cd || !Array.isArray(cd.pages) || sourceId === targetId) return;
    const fromIdx = cd.pages.findIndex((p) => p.id === sourceId);
    const toIdx = cd.pages.findIndex((p) => p.id === targetId);
    if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) return;
    const nextPages = cd.pages.slice();
    const [moved] = nextPages.splice(fromIdx, 1);
    nextPages.splice(toIdx, 0, moved);
    for (let i = 0; i < nextPages.length; i++) {
      nextPages[i].order = i + 1;
    }
    cd.pages = nextPages;
    deps.syncRenderedDeckFromCanonical();
    renderEditor();
  };

  const buildFolderManagerPanel = (cd: DeckDef, activePage: PageDef | null): HTMLElement => {
    const panel = document.createElement("div");
    panel.className = "folder-tree";
    panel.setAttribute("role", "region");
    panel.setAttribute("aria-label", "Pages and nested folders");

    const headRow = document.createElement("div");
    headRow.className = "modal-head";
    const titleSpan = document.createElement("span");
    titleSpan.className = "mono tiny";
    titleSpan.innerHTML = "";
    const strong = document.createElement("strong");
    strong.textContent = "PAGES & NESTED FOLDERS";
    titleSpan.appendChild(strong);
    if (activePage) {
      const pCols = activePage.columns || cd.columns || 6;
      const pRows = activePage.rows || cd.rows || 4;
      const dim = document.createElement("span");
      dim.className = "muted";
      dim.textContent = ` // ACTIVE: ${activePage.title} (${pCols}×${pRows})`;
      titleSpan.appendChild(dim);
    }
    headRow.appendChild(titleSpan);
    panel.appendChild(headRow);

    const folders: PageFolder[] = Array.isArray(cd.folders) ? cd.folders : [];
    const folderIds = new Set(folders.map((f) => f.id));

    // Create Folder Row
    const createRow = document.createElement("div");
    createRow.className = "editor-coords";

    const newTitleInp = document.createElement("input");
    newTitleInp.type = "text";
    newTitleInp.id = "editor-new-folder-title";
    newTitleInp.className = "input mono";
    newTitleInp.placeholder = "New folder title...";
    newTitleInp.setAttribute("aria-label", "New folder title");
    newTitleInp.value = folderDraftTitle;
    newTitleInp.addEventListener("input", () => {
      folderDraftTitle = newTitleInp.value;
    });

    const parentSel = document.createElement("select");
    parentSel.id = "editor-new-folder-parent";
    parentSel.className = "select-ctrl mono";
    parentSel.setAttribute("aria-label", "Parent folder");
    const rootOpt = document.createElement("option");
    rootOpt.value = "";
    rootOpt.textContent = "PARENT: (ROOT)";
    parentSel.appendChild(rootOpt);
    for (const f of folders) {
      const opt = document.createElement("option");
      opt.value = f.id;
      opt.textContent = `PARENT: ${f.title}`;
      parentSel.appendChild(opt);
    }

    const addFolderBtn = document.createElement("button");
    addFolderBtn.type = "button";
    addFolderBtn.id = "btn-editor-add-folder";
    addFolderBtn.className = "btn btn-pill";
    setBtnContent(addFolderBtn, "folder", "+ FOLDER");
    addFolderBtn.onclick = () => {
      const title = newTitleInp.value.trim();
      if (!title) {
        showToast("Enter a folder title", "error");
        return;
      }
      if (!Array.isArray(cd.folders)) cd.folders = [];
      const newFolder: PageFolder = {
        id: generateUniqueFolderId(cd, title),
        title,
        order: cd.folders.length + 1,
      };
      if (parentSel.value && folderIds.has(parentSel.value)) {
        newFolder.parentId = parentSel.value;
      }
      cd.folders.push(newFolder);
      folderDraftTitle = "";
      deps.syncRenderedDeckFromCanonical();
      renderEditor();
    };

    createRow.appendChild(newTitleInp);
    createRow.appendChild(parentSel);
    createRow.appendChild(addFolderBtn);
    panel.appendChild(createRow);

    // Nested Folder Tree Nodes
    if (folders.length > 0) {
      const treeList = document.createElement("div");
      treeList.className = "editor-list";
      const visited = new Set<string>();

      const renderFolderBranch = (folder: PageFolder, depth: number): void => {
        if (depth > 8 || visited.has(folder.id)) return;
        visited.add(folder.id);

        const row = document.createElement("div");
        row.className = "editor-row";
        row.style.marginLeft = `${Math.min(depth, 4) * 14}px`;

        const left = document.createElement("div");
        left.className = "editor-coords";
        left.appendChild(createIcon("folder", 16));

        if (renamingFolderId === folder.id) {
          const renameInp = document.createElement("input");
          renameInp.type = "text";
          renameInp.className = "input mono";
          renameInp.value = folder.title;
          renameInp.setAttribute("aria-label", `Rename folder ${folder.title}`);

          const saveBtn = document.createElement("button");
          saveBtn.type = "button";
          saveBtn.className = "btn btn-crimson btn-pill";
          saveBtn.textContent = "SAVE";
          saveBtn.onclick = () => {
            const nextTitle = renameInp.value.trim();
            if (!nextTitle) {
              showToast("Folder title cannot be empty", "error");
              return;
            }
            folder.title = nextTitle;
            renamingFolderId = "";
            deps.syncRenderedDeckFromCanonical();
            renderEditor();
          };

          const cancelBtn = document.createElement("button");
          cancelBtn.type = "button";
          cancelBtn.className = "btn btn-pill";
          cancelBtn.textContent = "CANCEL";
          cancelBtn.onclick = () => {
            renamingFolderId = "";
            renderEditor();
          };

          left.appendChild(renameInp);
          left.appendChild(saveBtn);
          left.appendChild(cancelBtn);
        } else {
          const titleEl = document.createElement("strong");
          titleEl.className = "mono tiny";
          titleEl.textContent = folder.title;
          const idTag = document.createElement("span");
          idTag.className = "tag mono";
          idTag.textContent = folder.parentId ? `SUB OF ${folder.parentId}` : "ROOT";
          left.appendChild(titleEl);
          left.appendChild(idTag);
        }

        const acts = document.createElement("div");
        acts.className = "editor-coords";

        const renameBtn = document.createElement("button");
        renameBtn.type = "button";
        renameBtn.className = "btn btn-pill";
        renameBtn.textContent = "RENAME";
        renameBtn.onclick = () => {
          renamingFolderId = folder.id;
          renderEditor();
        };

        const delBtn = document.createElement("button");
        delBtn.type = "button";
        delBtn.className = "btn btn-pill";
        setBtnContent(delBtn, "trash", "DELETE");
        delBtn.setAttribute("aria-label", `Delete folder ${folder.title}`);
        delBtn.onclick = () => {
          const parentOfDeleted = folder.parentId && folder.parentId !== folder.id ? folder.parentId : undefined;
          for (const f of cd.folders || []) {
            if (f.parentId === folder.id) {
              if (parentOfDeleted) f.parentId = parentOfDeleted;
              else delete f.parentId;
            }
          }
          for (const p of cd.pages || []) {
            if (p.folderId === folder.id) {
              delete p.folderId;
            }
          }
          cd.folders = (cd.folders || []).filter((f) => f.id !== folder.id);
          if (renamingFolderId === folder.id) renamingFolderId = "";
          deps.syncRenderedDeckFromCanonical();
          renderEditor();
        };

        acts.appendChild(renameBtn);
        acts.appendChild(delBtn);

        row.appendChild(left);
        row.appendChild(acts);
        treeList.appendChild(row);

        const children = folders.filter((f) => f.parentId === folder.id);
        for (const ch of children) {
          renderFolderBranch(ch, depth + 1);
        }
      };

      const roots = folders.filter((f) => !f.parentId || !folderIds.has(f.parentId));
      for (const rf of roots) {
        renderFolderBranch(rf, 0);
      }
      // Fallback for any orphaned folder
      for (const f of folders) {
        if (!visited.has(f.id)) renderFolderBranch(f, 0);
      }
      panel.appendChild(treeList);
    }

    // Pages Reorder + Folder Assignment List
    const pagesWrap = document.createElement("div");
    pagesWrap.className = "editor-list";
    const pages = Array.isArray(cd.pages) ? cd.pages : [];
    for (let i = 0; i < pages.length; i++) {
      const p = pages[i];
      const pRow = document.createElement("div");
      pRow.className = "editor-row";
      pRow.draggable = true;
      pRow.dataset.pageId = p.id;

      pRow.addEventListener("dragstart", (ev) => {
        if (!ev.dataTransfer) return;
        ev.dataTransfer.effectAllowed = "move";
        ev.dataTransfer.setData(PAGE_ROW_DRAG_MIME, p.id);
        ev.dataTransfer.setData("text/plain", p.id);
        pRow.style.opacity = "0.5";
      });
      pRow.addEventListener("dragend", () => {
        pRow.style.opacity = "";
      });
      pRow.addEventListener("dragover", (ev) => {
        if (!ev.dataTransfer) return;
        const hasPage = Array.prototype.indexOf.call(ev.dataTransfer.types, PAGE_ROW_DRAG_MIME) >= 0;
        if (!hasPage) return;
        ev.preventDefault();
        ev.dataTransfer.dropEffect = "move";
        pRow.style.borderColor = "var(--accent)";
      });
      pRow.addEventListener("dragleave", () => {
        pRow.style.borderColor = "";
      });
      pRow.addEventListener("drop", (ev) => {
        pRow.style.borderColor = "";
        if (!ev.dataTransfer) return;
        const srcId = ev.dataTransfer.getData(PAGE_ROW_DRAG_MIME);
        if (!srcId || srcId === p.id) return;
        ev.preventDefault();
        ev.stopPropagation();
        reorderCanonicalPages(srcId, p.id);
      });

      const left = document.createElement("div");
      left.className = "editor-coords";

      const isAct = activePage && activePage.id === p.id;
      const selBtn = document.createElement("button");
      selBtn.type = "button";
      selBtn.className = "btn btn-pill" + (isAct ? " btn-crimson" : "");
      selBtn.textContent = `${i + 1}. ${p.title}`;
      selBtn.setAttribute("aria-pressed", isAct ? "true" : "false");
      selBtn.onclick = () => {
        store.state.activePageId = p.id;
        selectedWidgetId = "";
        deps.syncRenderedDeckFromCanonical();
        renderEditor();
      };
      left.appendChild(selBtn);

      const folderAssign = document.createElement("select");
      folderAssign.className = "select-ctrl mono";
      folderAssign.setAttribute("aria-label", `Assign folder for page ${p.title}`);
      const noneOpt = document.createElement("option");
      noneOpt.value = "";
      noneOpt.textContent = "FOLDER: (ROOT)";
      folderAssign.appendChild(noneOpt);
      for (const f of folders) {
        const fo = document.createElement("option");
        fo.value = f.id;
        fo.textContent = `FOLDER: ${f.title}`;
        if (p.folderId === f.id) fo.selected = true;
        folderAssign.appendChild(fo);
      }
      folderAssign.onchange = () => {
        if (folderAssign.value) p.folderId = folderAssign.value;
        else delete p.folderId;
        deps.syncRenderedDeckFromCanonical();
        renderEditor();
      };
      left.appendChild(folderAssign);

      const acts = document.createElement("div");
      acts.className = "editor-coords";

      const upBtn = document.createElement("button");
      upBtn.type = "button";
      upBtn.className = "btn btn-pill";
      upBtn.textContent = "UP";
      upBtn.disabled = i === 0;
      upBtn.setAttribute("aria-label", `Move page ${p.title} earlier`);
      upBtn.onclick = () => {
        if (i > 0) reorderCanonicalPages(p.id, pages[i - 1].id);
      };

      const downBtn = document.createElement("button");
      downBtn.type = "button";
      downBtn.className = "btn btn-pill";
      downBtn.textContent = "DOWN";
      downBtn.disabled = i === pages.length - 1;
      downBtn.setAttribute("aria-label", `Move page ${p.title} later`);
      downBtn.onclick = () => {
        if (i < pages.length - 1) reorderCanonicalPages(p.id, pages[i + 1].id);
      };

      acts.appendChild(upBtn);
      acts.appendChild(downBtn);

      pRow.appendChild(left);
      pRow.appendChild(acts);
      pagesWrap.appendChild(pRow);
    }
    panel.appendChild(pagesWrap);

    return panel;
  };

  const refreshCanvas = (): void => {
    const cd = store.state.canonicalDeck;
    if (!cd || !canvasHostRef) return;
    const page = getCanonicalActivePage(store);
    const gridMeta = resolveExpandedGridDimensions(page, cd, previewMode);

    renderEditorCanvasWorkspace({
      container: canvasHostRef,
      deck: cd,
      page,
      previewMode,
      selectedWidgetId,
      onChangePreviewMode: (mode) => {
        previewMode = mode;
        renderEditor();
      },
      onSelectWidget: (wid) => {
        selectedWidgetId = wid;
        renderEditor();
      },
      onMoveWidget: (wid, nextCol, nextRow) => {
        if (!page) return;
        const w = page.widgets.find((item) => item.id === wid);
        if (!w) return;
        selectedWidgetId = wid;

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
        deps.syncRenderedDeckFromCanonical();
        renderEditor();
      },
      onResizeWidget: (wid, nextSpanX, nextSpanY) => {
        if (!page) return;
        const w = page.widgets.find((item) => item.id === wid);
        if (!w) return;
        selectedWidgetId = wid;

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
        deps.syncRenderedDeckFromCanonical();
        renderEditor();
      },
    });
  };

  const buildInspectorPanel = (cd: DeckDef, page: PageDef | null): HTMLElement => {
    const inspector = document.createElement("div");
    inspector.className = "editor-inspector";
    inspector.setAttribute("role", "region");
    inspector.setAttribute("aria-label", "Left Tile Inspector");

    const head = document.createElement("div");
    head.className = "modal-head";
    const hTitle = document.createElement("span");
    hTitle.className = "mono tiny";
    const strong = document.createElement("strong");
    strong.textContent = "TILE INSPECTOR";
    hTitle.appendChild(strong);
    head.appendChild(hTitle);
    inspector.appendChild(head);

    if (!page || !page.widgets.length) {
      inspector.appendChild(createEmptyState("No tiles on this page. Click + TILE to add one."));
      return inspector;
    }

    const selected = ensureSelectedWidget(page) || page.widgets[0];
    const idx = page.widgets.findIndex((item) => item.id === selected.id);
    const cols = Math.max(1, page.columns || cd.columns || 6);
    const rows = Math.max(1, page.rows || cd.rows || 4);

    // Tile Selector Dropdown (quick jump across all page tiles)
    const selWrap = document.createElement("label");
    selWrap.className = "editor-field";
    const selLbl = document.createElement("span");
    selLbl.className = "editor-field-lbl";
    selLbl.textContent = `SELECTED TILE (${idx + 1} / ${page.widgets.length})`;
    const tileSel = document.createElement("select");
    tileSel.id = "editor-tile-select";
    tileSel.className = "select-ctrl mono";
    tileSel.setAttribute("aria-label", "Select tile to inspect");
    for (let i = 0; i < page.widgets.length; i++) {
      const pw = page.widgets[i];
      const opt = document.createElement("option");
      opt.value = pw.id;
      opt.textContent = `${pw.title || pw.id} [${pw.type}] (C${pw.col},R${pw.row})`;
      if (pw.id === selected.id) opt.selected = true;
      tileSel.appendChild(opt);
    }
    tileSel.onchange = () => {
      selectedWidgetId = tileSel.value;
      renderEditor();
    };
    selWrap.appendChild(selLbl);
    selWrap.appendChild(tileSel);
    inspector.appendChild(selWrap);

    // Main Inspector Form (.editor-row for CSS & delegated listener compatibility)
    const formRow = document.createElement("div");
    formRow.className = "editor-row";
    formRow.style.flexDirection = "column";
    formRow.style.alignItems = "stretch";

    const lbl = document.createElement("div");
    lbl.className = "editor-label mono tiny";
    const titleInp = document.createElement("input");
    titleInp.type = "text";
    titleInp.className = "input mono editor-text-inp";
    titleInp.value = selected.title || "";
    titleInp.placeholder = "Tile Title";
    titleInp.dataset.idx = String(idx);
    titleInp.dataset.field = "title";
    titleInp.setAttribute("aria-label", `${selected.id} title`);
    const lblMeta = document.createElement("span");
    lblMeta.className = "muted";
    lblMeta.textContent = `ID: ${selected.id}`;
    lbl.appendChild(titleInp);
    lbl.appendChild(lblMeta);
    formRow.appendChild(lbl);

    const fieldsGrid = document.createElement("div");
    fieldsGrid.className = "editor-coords";
    fieldsGrid.appendChild(makeSelect(selected.id, idx, "type", "TYPE", WIDGET_TYPES, selected.type));

    if (selected.type === "sparkline" || selected.type === "gauge") {
      const curMetric = String(selected.config?.metric || (selected.type === "gauge" ? "mem" : "cpu"));
      fieldsGrid.appendChild(makeSelect(selected.id, idx, "metric", "METRIC", SPARK_METRICS, curMetric));
    } else if (selected.type === "dial") {
      const curMode = String(selected.config?.mode || "volume");
      fieldsGrid.appendChild(makeSelect(selected.id, idx, "dialMode", "MODE", DIAL_MODES, curMode));
    } else if (selected.type === "git_status") {
      fieldsGrid.appendChild(
        makeText(selected.id, idx, "repoPath", "REPO PATH", String(selected.config?.repoPath || ""))
      );
    } else if (selected.type === "mirror_watch") {
      fieldsGrid.appendChild(
        makeText(selected.id, idx, "crop", "CROP X,Y,W,H", String(selected.config?.crop || "0,0,480,320"))
      );
    } else if (selected.type === "wol") {
      fieldsGrid.appendChild(makeText(selected.id, idx, "mac", "MAC", String(selected.config?.mac || "")));
    }

    const actKind = (selected.action && selected.action.kind) || "none";
    const actTarget = (selected.action && selected.action.target) || "";
    fieldsGrid.appendChild(makeSelect(selected.id, idx, "action", "ACTION", ACTION_KINDS, actKind));
    if (actKind !== "none") {
      fieldsGrid.appendChild(makeText(selected.id, idx, "target", "TARGET", actTarget));
    }

    const maxCol = Math.max(0, cols - (Number(selected.colSpan) || 1));
    const maxRow = Math.max(0, rows - (Number(selected.rowSpan) || 1));
    const maxW = Math.max(1, cols - (Number(selected.col) || 0));
    const maxH = Math.max(1, rows - (Number(selected.row) || 0));

    fieldsGrid.appendChild(makeNum(selected.id, idx, "col", selected.col, "COL", 0, maxCol));
    fieldsGrid.appendChild(makeNum(selected.id, idx, "row", selected.row, "ROW", 0, maxRow));
    fieldsGrid.appendChild(makeNum(selected.id, idx, "colSpan", selected.colSpan, "W", 1, maxW));
    fieldsGrid.appendChild(makeNum(selected.id, idx, "rowSpan", selected.rowSpan, "H", 1, maxH));
    formRow.appendChild(fieldsGrid);
    inspector.appendChild(formRow);

    // Profile Override Banner when previewing Tablet / Mobile
    if (previewMode === "tablet" || previewMode === "mobile") {
      const profileKey = previewMode === "tablet" ? "tablet" : "phone";
      const ov = selected.profileOverrides && selected.profileOverrides[profileKey];
      const ovBar = document.createElement("div");
      ovBar.className = "editor-coords";
      const ovTxt = document.createElement("span");
      ovTxt.className = "mono tiny muted";
      ovTxt.textContent = ov
        ? `${profileKey.toUpperCase()} OVERRIDE: C${ov.col},R${ov.row} · ${ov.colSpan}×${ov.rowSpan}`
        : `${profileKey.toUpperCase()} OVERRIDE: AUTO-CLAMPED`;
      ovBar.appendChild(ovTxt);
      if (ov) {
        const clrOv = document.createElement("button");
        clrOv.type = "button";
        clrOv.className = "btn btn-pill";
        clrOv.textContent = "RESET OVERRIDE";
        clrOv.onclick = () => {
          if (selected.profileOverrides) {
            delete selected.profileOverrides[profileKey];
            if (Object.keys(selected.profileOverrides).length === 0) {
              delete selected.profileOverrides;
            }
          }
          deps.syncRenderedDeckFromCanonical();
          renderEditor();
        };
        ovBar.appendChild(clrOv);
      }
      inspector.appendChild(ovBar);
    }

    // P3.1 Searchable SVG Icon & Glyph Picker
    inspector.appendChild(
      createIconPickerSection({
        currentIcon: String(selected.config?.icon || ""),
        currentGlyph: String(selected.config?.glyph || ""),
        widgetTitle: selected.title,
        isOpen: iconPickerOpen,
        searchQuery: iconSearchQuery,
        category: iconCategory,
        onToggleOpen: () => {
          iconPickerOpen = !iconPickerOpen;
          renderEditor();
        },
        onSearchChange: (q) => {
          iconSearchQuery = q;
        },
        onCategoryChange: (cat) => {
          iconCategory = cat;
          renderEditor();
        },
        onSelectIcon: (name) => {
          if (!selected.config) selected.config = {};
          if (name) selected.config.icon = name;
          else delete selected.config.icon;
          deps.syncRenderedDeckFromCanonical();
          renderEditor();
        },
        onGlyphChange: (glyph) => {
          if (!selected.config) selected.config = {};
          if (glyph) selected.config.glyph = glyph;
          else delete selected.config.glyph;
          deps.syncRenderedDeckFromCanonical();
          renderEditor();
        },
      })
    );

    // P3.1 Expandable Action Palette Tree
    inspector.appendChild(
      createActionPaletteTree({
        action: selected.action,
        deck: cd,
        expandedKind: actionExpandedKind,
        onExpandKind: (kind) => {
          actionExpandedKind = kind;
          renderEditor();
        },
        onChange: (nextAction: WidgetAction | undefined) => {
          selected.action = nextAction;
          deps.syncRenderedDeckFromCanonical();
          renderEditor();
        },
      })
    );

    // Deterministic Tile Actions: Move Up, Move Down, Duplicate, Delete
    const actionRow = document.createElement("div");
    actionRow.className = "editor-coords";

    const moveUpBtn = document.createElement("button");
    moveUpBtn.type = "button";
    moveUpBtn.className = "btn btn-pill";
    moveUpBtn.textContent = "MOVE UP";
    moveUpBtn.disabled = idx <= 0;
    moveUpBtn.onclick = () => {
      if (idx <= 0) return;
      const tmp = page.widgets[idx - 1];
      page.widgets[idx - 1] = page.widgets[idx];
      page.widgets[idx] = tmp;
      deps.syncRenderedDeckFromCanonical();
      renderEditor();
    };

    const moveDownBtn = document.createElement("button");
    moveDownBtn.type = "button";
    moveDownBtn.className = "btn btn-pill";
    moveDownBtn.textContent = "MOVE DOWN";
    moveDownBtn.disabled = idx < 0 || idx >= page.widgets.length - 1;
    moveDownBtn.onclick = () => {
      if (idx < 0 || idx >= page.widgets.length - 1) return;
      const tmp = page.widgets[idx + 1];
      page.widgets[idx + 1] = page.widgets[idx];
      page.widgets[idx] = tmp;
      deps.syncRenderedDeckFromCanonical();
      renderEditor();
    };

    const dupBtn = document.createElement("button");
    dupBtn.type = "button";
    dupBtn.className = "btn btn-pill";
    setBtnContent(dupBtn, "copy", "DUPLICATE");
    dupBtn.onclick = () => {
      const nextId = generateUniqueWidgetId(cd, "tile");
      const nextCol = clampInt((Number(selected.col) || 0) + 1, 0, Math.max(0, cols - (Number(selected.colSpan) || 1)));
      const nextRow = clampInt(
        nextCol === selected.col ? (Number(selected.row) || 0) + 1 : Number(selected.row) || 0,
        0,
        Math.max(0, rows - (Number(selected.rowSpan) || 1))
      );
      const copy = cloneWidgetDeep(selected, nextId, nextCol, nextRow);
      page.widgets.splice(idx + 1, 0, copy);
      selectedWidgetId = copy.id;
      deps.syncRenderedDeckFromCanonical();
      renderEditor();
    };

    const del = document.createElement("button");
    del.type = "button";
    del.className = "btn btn-pill";
    del.dataset.action = "delete-widget";
    del.dataset.idx = String(idx);
    setBtnContent(del, "trash", "DEL");
    del.setAttribute("aria-label", `Delete ${selected.id}`);

    actionRow.appendChild(moveUpBtn);
    actionRow.appendChild(moveDownBtn);
    actionRow.appendChild(dupBtn);
    actionRow.appendChild(del);
    inspector.appendChild(actionRow);

    return inspector;
  };

  const renderEditor = (): void => {
    const cd = store.state.canonicalDeck;
    if (!cd) return;
    const page = getCanonicalActivePage(store);
    const list = el("editor-list");
    list.innerHTML = "";
    canvasHostRef = null;

    // P3.2 Nested Page Folders & Drag-to-Reorder Panel
    list.appendChild(buildFolderManagerPanel(cd, page));

    // Compact view switcher (useful on mobile <= 640px; defaults to showing both)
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

    // P1.1 & P1.2 2-Column Split Workspace: Left Tile Inspector + 2D WYSIWYG Grid Canvas
    const workspace = document.createElement("div");
    workspace.className = "editor-workspace";
    if (workspacePaneMode !== "all") {
      workspace.style.gridTemplateColumns = "1fr";
    }

    const inspectorPane = buildInspectorPanel(cd, page);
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

    renderTemplatesList();
    renderImportReport();
  };

  const toggleEditor = (): void => {
    nativeVibrate(15);
    const nextEdit = !store.state.editMode;
    store.state.editMode = nextEdit;
    runViewTransition(
      () => {
        el("btn-edit").setAttribute("aria-pressed", nextEdit ? "true" : "false");
        el("btn-edit").classList.toggle("btn-edit-active", nextEdit);
        el("editor-panel").classList.toggle("hidden", !nextEdit);
        if (nextEdit) {
          renderEditor();
        }
      },
      { type: "editor-toggle" }
    );
    if (nextEdit) {
      // Re-fetch unprojected canonical deck outside view transition so slow/offline fetches never stall VT.
      client.requestJSON("GET", "/api/v1/deck?profile=default", null, (err, _s, fresh) => {
        if (!err && fresh) {
          store.state.canonicalDeck = fresh as DeckDef;
          store.state.deck = projectDeckForProfile(store.state.canonicalDeck, store.state.currentProfile);
        }
        if (store.state.editMode) renderEditor();
      });
      fetchTemplates();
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

    // Find first unoccupied 1x1 cell; fallback to bottom-left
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
    selectedWidgetId = w.id;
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
      if (!target || !target.dataset) return;
      const field = target.dataset.field;
      const idx = Number(target.dataset.idx);
      const cd = store.state.canonicalDeck;
      const page = getCanonicalActivePage(store);
      if (!field || !cd || !page || !Number.isInteger(idx) || idx < 0 || idx >= page.widgets.length) return;
      const w = page.widgets[idx];
      if (!w) return;
      const cols = Math.max(1, page.columns || cd.columns || 6);
      const rows = Math.max(1, page.rows || cd.rows || 4);

      if (field === "title") {
        w.title = target.value.trim() || w.id;
        deps.syncRenderedDeckFromCanonical();
        refreshCanvas();
      } else if (field === "type") {
        w.type = target.value;
        deps.syncRenderedDeckFromCanonical();
        renderEditor();
      } else if (field === "metric") {
        if (!w.config) w.config = {};
        w.config.metric = target.value;
        deps.syncRenderedDeckFromCanonical();
      } else if (field === "dialMode") {
        if (!w.config) w.config = {};
        w.config.mode = target.value;
        deps.syncRenderedDeckFromCanonical();
      } else if (field === "repoPath") {
        if (!w.config) w.config = {};
        w.config.repoPath = target.value.trim();
        deps.syncRenderedDeckFromCanonical();
      } else if (field === "crop") {
        if (!w.config) w.config = {};
        w.config.crop = target.value.trim();
        deps.syncRenderedDeckFromCanonical();
      } else if (field === "mac") {
        if (!w.config) w.config = {};
        w.config.mac = target.value.trim();
        deps.syncRenderedDeckFromCanonical();
      } else if (field === "action") {
        const v = target.value;
        if (v === "none") {
          w.action = undefined;
        } else {
          w.action = { kind: v, target: (w.action && w.action.target) || "", params: w.action?.params };
        }
        deps.syncRenderedDeckFromCanonical();
        renderEditor();
      } else if (field === "target") {
        const v = target.value.trim();
        const actKind = (w.action && w.action.kind) || "macro";
        if (!w.action) w.action = { kind: actKind, target: v };
        else w.action.target = v;
        deps.syncRenderedDeckFromCanonical();
        renderEditor();
      } else if (field === "col") {
        const nextCol = clampInt(Number(target.value), 0, Math.max(0, cols - (Number(w.colSpan) || 1)));
        w.col = nextCol;
        target.value = String(nextCol);
        deps.syncRenderedDeckFromCanonical();
        refreshCanvas();
      } else if (field === "row") {
        const nextRow = clampInt(Number(target.value), 0, Math.max(0, rows - (Number(w.rowSpan) || 1)));
        w.row = nextRow;
        target.value = String(nextRow);
        deps.syncRenderedDeckFromCanonical();
        refreshCanvas();
      } else if (field === "colSpan") {
        const nextW = clampInt(Number(target.value), 1, Math.max(1, cols - (Number(w.col) || 0)));
        w.colSpan = nextW;
        target.value = String(nextW);
        deps.syncRenderedDeckFromCanonical();
        refreshCanvas();
      } else if (field === "rowSpan") {
        const nextH = clampInt(Number(target.value), 1, Math.max(1, rows - (Number(w.row) || 0)));
        w.rowSpan = nextH;
        target.value = String(nextH);
        deps.syncRenderedDeckFromCanonical();
        refreshCanvas();
      }
    });

    el("editor-list").addEventListener("click", (ev) => {
      const btn = (ev.target as HTMLElement).closest<HTMLElement>('[data-action="delete-widget"]');
      if (!btn) return;
      const idx = Number(btn.dataset.idx);
      const page = getCanonicalActivePage(store);
      if (!page || !Number.isInteger(idx) || idx < 0 || idx >= page.widgets.length) return;
      const removed = page.widgets.splice(idx, 1)[0];
      if (removed && removed.id === selectedWidgetId) {
        const next = page.widgets[Math.min(idx, page.widgets.length - 1)];
        selectedWidgetId = next ? next.id : "";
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

    const sdFile = document.getElementById("sd-pack-file") as HTMLInputElement | null;
    const sdFilename = document.getElementById("sd-pack-filename");
    const sdConfirm = document.getElementById("sd-replace-confirm");
    if (sdFile) {
      sdFile.onchange = () => {
        selectedPackFile = sdFile.files && sdFile.files[0] ? sdFile.files[0] : null;
        if (sdFilename) {
          sdFilename.textContent = selectedPackFile ? selectedPackFile.name : "No file selected";
        }
        if (sdConfirm) sdConfirm.classList.add("hidden");
      };
    }
    const sdMergeBtn = document.getElementById("btn-sd-merge");
    if (sdMergeBtn) {
      sdMergeBtn.onclick = () => {
        nativeVibrate(15);
        runStreamDeckImport("merge", false);
      };
    }
    const sdReplaceBtn = document.getElementById("btn-sd-replace");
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
    toggleEditor,
    closeEditor,
    renderEditor,
    addWidget,
    addProbe,
    saveDeck,
    initListeners,
  };
}
