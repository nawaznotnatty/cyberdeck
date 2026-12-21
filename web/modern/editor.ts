import { CyberdeckClient } from "../runtime/client";
import { DeckDef, KNOWN_WIDGET_TYPES, MultiSpanWidget, PageDef, ServiceProbe } from "../runtime/types";
import { setBtnContent } from "./icons";
import { nativeVibrate } from "./native-bridge";
import { AppStore, projectDeckForProfile } from "./store";
import { createEmptyState, el, showToast } from "./ui";
import { runViewTransition } from "./view-transition";

const SPARK_METRICS = ["cpu", "mem", "disk", "gpu", "net_rx", "net_tx", "cpu_temp", "gpu_temp", "battery"];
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
