import { CyberdeckClient } from "../runtime/client";
import {
  DeckDef,
  KNOWN_WIDGET_TYPES,
  MultiSpanWidget,
  PageDef,
  ServiceProbe,
  StarterTemplate,
  StreamDeckImportReport,
} from "../runtime/types";
import { setBtnContent } from "./icons";
import { nativeVibrate } from "./native-bridge";
import { AppStore, DEFAULT_AUDIO_PROFILES, projectDeckForProfile } from "./store";
import { createEmptyState, el, showToast } from "./ui";
import { runViewTransition } from "./view-transition";

const SPARK_METRICS = ["cpu", "mem", "disk", "gpu", "net_rx", "net_tx", "cpu_temp", "gpu_temp", "battery"];
const DIAL_MODES = ["volume", "timeline", "zoom", "brightness", "windows"];
const WIDGET_TYPES = Object.keys(KNOWN_WIDGET_TYPES);
const ACTION_KINDS = ["none", "macro", "page", "audio", "media", "command", "plugin"];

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
  let pendingReplaceTemplateId = "";
  let selectedPackFile: File | null = null;
  let templatesLoading = false;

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

  const renderEditor = (): void => {
    const cd = store.state.canonicalDeck;
    if (!cd) return;
    const page = getCanonicalActivePage(store);
    const list = el("editor-list");
    list.innerHTML = "";

    if (page) {
      const frag = document.createDocumentFragment();
      for (let i = 0; i < page.widgets.length; i++) {
        const w = page.widgets[i];
        const row = document.createElement("div");
        row.className = "editor-row";

        const lbl = document.createElement("div");
        lbl.className = "editor-label mono tiny";
        const titleInp = document.createElement("input");
        titleInp.type = "text";
        titleInp.className = "input mono editor-text-inp";
        titleInp.value = w.title || "";
        titleInp.placeholder = "Tile Title";
        titleInp.dataset.idx = String(i);
        titleInp.dataset.field = "title";
        titleInp.setAttribute("aria-label", `${w.id} title`);
        const lblMeta = document.createElement("span");
        lblMeta.className = "muted";
        lblMeta.textContent = `ID: ${w.id}`;
        lbl.appendChild(titleInp);
        lbl.appendChild(lblMeta);

        const coords = document.createElement("div");
        coords.className = "editor-coords";
        coords.appendChild(makeSelect(w.id, i, "type", "TYPE", WIDGET_TYPES, w.type));

        if (w.type === "sparkline" || w.type === "gauge") {
          const curMetric = String(w.config?.metric || (w.type === "gauge" ? "mem" : "cpu"));
          coords.appendChild(makeSelect(w.id, i, "metric", "METRIC", SPARK_METRICS, curMetric));
        } else if (w.type === "dial") {
          const curMode = String(w.config?.mode || "volume");
          coords.appendChild(makeSelect(w.id, i, "dialMode", "MODE", DIAL_MODES, curMode));
        } else if (w.type === "git_status") {
          coords.appendChild(makeText(w.id, i, "repoPath", "REPO PATH", String(w.config?.repoPath || "")));
        } else if (w.type === "mirror_watch") {
          coords.appendChild(makeText(w.id, i, "crop", "CROP X,Y,W,H", String(w.config?.crop || "0,0,480,320")));
        } else if (w.type === "wol") {
          coords.appendChild(makeText(w.id, i, "mac", "MAC", String(w.config?.mac || "")));
        }

        const actKind = (w.action && w.action.kind) || "none";
        const actTarget = (w.action && w.action.target) || "";
        coords.appendChild(makeSelect(w.id, i, "action", "ACTION", ACTION_KINDS, actKind));
        if (actKind !== "none") {
          coords.appendChild(makeText(w.id, i, "target", "TARGET", actTarget));
        }

        coords.appendChild(makeNum(w.id, i, "col", w.col, "COL", 0, 23));
        coords.appendChild(makeNum(w.id, i, "row", w.row, "ROW", 0, 23));
        coords.appendChild(makeNum(w.id, i, "colSpan", w.colSpan, "W", 1, 12));
        coords.appendChild(makeNum(w.id, i, "rowSpan", w.rowSpan, "H", 1, 8));

        const del = document.createElement("button");
        del.type = "button";
        del.className = "btn btn-pill";
        del.dataset.action = "delete-widget";
        del.dataset.idx = String(i);
        setBtnContent(del, "trash", "DEL");
        del.setAttribute("aria-label", `Delete ${w.id}`);
        coords.appendChild(del);

        row.appendChild(lbl);
        row.appendChild(coords);
        frag.appendChild(row);
      }
      list.appendChild(frag);
    }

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
    const page = getCanonicalActivePage(store);
    if (!page) return;
    const w: MultiSpanWidget = {
      id: "tile-" + Date.now(),
      type: "button",
      title: "NEW MACRO",
      col: 0,
      row: Math.max(0, page.rows ? page.rows - 1 : 3),
      colSpan: 1,
      rowSpan: 1,
      scope: "macros:exec",
      action: { kind: "macro", target: "media_play_pause" },
    };
    page.widgets.push(w);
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
    client.requestJSON("PUT", "/api/v1/deck", cd, (err, _st, saved) => {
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
    }, headers);
  };

  const initListeners = (): void => {
    el("editor-list").addEventListener("change", (ev) => {
      const target = ev.target as HTMLInputElement | HTMLSelectElement | null;
      if (!target || !target.dataset) return;
      const field = target.dataset.field;
      const idx = Number(target.dataset.idx);
      const page = getCanonicalActivePage(store);
      if (!field || !page || !Number.isInteger(idx) || idx < 0 || idx >= page.widgets.length) return;
      const w = page.widgets[idx];
      if (!w) return;

      if (field === "title") {
        w.title = target.value.trim() || w.id;
        deps.syncRenderedDeckFromCanonical();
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
      } else if (field === "col") {
        w.col = Math.max(0, Number(target.value));
        deps.syncRenderedDeckFromCanonical();
      } else if (field === "row") {
        w.row = Math.max(0, Number(target.value));
        deps.syncRenderedDeckFromCanonical();
      } else if (field === "colSpan") {
        w.colSpan = Math.max(1, Number(target.value));
        deps.syncRenderedDeckFromCanonical();
      } else if (field === "rowSpan") {
        w.rowSpan = Math.max(1, Number(target.value));
        deps.syncRenderedDeckFromCanonical();
      }
    });

    el("editor-list").addEventListener("click", (ev) => {
      const btn = (ev.target as HTMLElement).closest<HTMLElement>('[data-action="delete-widget"]');
      if (!btn) return;
      const idx = Number(btn.dataset.idx);
      const page = getCanonicalActivePage(store);
      if (!page || !Number.isInteger(idx) || idx < 0 || idx >= page.widgets.length) return;
      page.widgets.splice(idx, 1);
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
