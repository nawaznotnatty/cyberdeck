import { DeckDef, KNOWN_WIDGET_TYPES, MultiSpanWidget, PageDef, WidgetAction } from "../runtime/types";
import { EditorPreviewMode, clampInt } from "./editor-canvas";
import { createActionPaletteTree, createIconPickerSection } from "./icon-picker";
import { setBtnContent } from "./icons";
import { createEmptyState } from "./ui";

const SPARK_METRICS = ["cpu", "mem", "disk", "gpu", "net_rx", "net_tx", "cpu_temp", "gpu_temp", "battery"];
const DIAL_MODES = ["volume", "timeline", "zoom", "brightness", "windows"];
const WIDGET_TYPES = Object.keys(KNOWN_WIDGET_TYPES);
const ACTION_KINDS = ["none", "macro", "page", "audio", "media", "command", "plugin"];

export interface InspectorState {
  selectedWidgetId: string;
  previewMode: EditorPreviewMode;
  iconPickerOpen: boolean;
  iconSearchQuery: string;
  iconCategory: string;
  actionExpandedKind: string;
}

export interface InspectorDeps {
  onDeckChanged(): void;
  onRerender(): void;
  onRefreshCanvas(): void;
}

export function generateUniqueWidgetId(cd: DeckDef, basePrefix = "tile"): string {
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

export function ensureSelectedWidget(page: PageDef | null, uiState: InspectorState): MultiSpanWidget | null {
  if (!page || !Array.isArray(page.widgets) || page.widgets.length === 0) {
    uiState.selectedWidgetId = "";
    return null;
  }
  const found = page.widgets.find((w) => w.id === uiState.selectedWidgetId);
  if (found) return found;
  uiState.selectedWidgetId = page.widgets[0].id;
  return page.widgets[0];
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

function makeFieldWrap(label: string): { wrap: HTMLLabelElement; append(node: HTMLElement): HTMLLabelElement } {
  const wrap = document.createElement("label");
  wrap.className = "editor-field";
  const cap = document.createElement("span");
  cap.className = "editor-field-lbl";
  cap.textContent = label;
  wrap.appendChild(cap);
  return {
    wrap,
    append(node: HTMLElement) {
      wrap.appendChild(node);
      return wrap;
    },
  };
}

function makeSelect(
  wId: string,
  idx: number,
  field: string,
  label: string,
  options: string[],
  cur: string
): HTMLElement {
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
  return makeFieldWrap(label).append(sel);
}

function makeText(wId: string, idx: number, field: string, label: string, val: string): HTMLElement {
  const inp = document.createElement("input");
  inp.type = "text";
  inp.className = "input mono editor-target-inp";
  inp.value = val;
  inp.dataset.idx = String(idx);
  inp.dataset.field = field;
  inp.setAttribute("aria-label", `${wId} ${label}`);
  return makeFieldWrap(label).append(inp);
}

function makeNum(
  wId: string,
  idx: number,
  field: string,
  val: number,
  label: string,
  minVal: number,
  maxVal: number
): HTMLElement {
  const n = document.createElement("input");
  n.type = "number";
  n.setAttribute("aria-label", `${wId} ${label}`);
  n.value = String(val);
  n.min = String(minVal);
  n.max = String(maxVal);
  n.dataset.idx = String(idx);
  n.dataset.field = field;
  return makeFieldWrap(label).append(n);
}

export function buildInspectorPanel(
  cd: DeckDef,
  page: PageDef | null,
  uiState: InspectorState,
  deps: InspectorDeps
): HTMLElement {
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

  const selected = ensureSelectedWidget(page, uiState) || page.widgets[0];
  const idx = page.widgets.findIndex((item) => item.id === selected.id);
  const cols = Math.max(1, page.columns || cd.columns || 6);
  const rows = Math.max(1, page.rows || cd.rows || 4);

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
    uiState.selectedWidgetId = tileSel.value;
    deps.onRerender();
  };
  selWrap.appendChild(selLbl);
  selWrap.appendChild(tileSel);
  inspector.appendChild(selWrap);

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

  if (uiState.previewMode === "tablet" || uiState.previewMode === "mobile") {
    const profileKey = uiState.previewMode === "tablet" ? "tablet" : "phone";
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
        deps.onDeckChanged();
        deps.onRerender();
      };
      ovBar.appendChild(clrOv);
    }
    inspector.appendChild(ovBar);
  }

  inspector.appendChild(
    createIconPickerSection({
      currentIcon: String(selected.config?.icon || ""),
      currentGlyph: String(selected.config?.glyph || ""),
      widgetTitle: selected.title,
      isOpen: uiState.iconPickerOpen,
      searchQuery: uiState.iconSearchQuery,
      category: uiState.iconCategory,
      onToggleOpen: () => {
        uiState.iconPickerOpen = !uiState.iconPickerOpen;
        deps.onRerender();
      },
      onSearchChange: (q) => {
        uiState.iconSearchQuery = q;
      },
      onCategoryChange: (cat) => {
        uiState.iconCategory = cat;
        deps.onRerender();
      },
      onSelectIcon: (name) => {
        if (!selected.config) selected.config = {};
        if (name) selected.config.icon = name;
        else delete selected.config.icon;
        deps.onDeckChanged();
        deps.onRerender();
      },
      onGlyphChange: (glyph) => {
        if (!selected.config) selected.config = {};
        if (glyph) selected.config.glyph = glyph;
        else delete selected.config.glyph;
        deps.onDeckChanged();
        deps.onRerender();
      },
    })
  );

  inspector.appendChild(
    createActionPaletteTree({
      action: selected.action,
      deck: cd,
      expandedKind: uiState.actionExpandedKind,
      onExpandKind: (kind) => {
        uiState.actionExpandedKind = kind;
        deps.onRerender();
      },
      onChange: (nextAction: WidgetAction | undefined) => {
        selected.action = nextAction;
        deps.onDeckChanged();
        deps.onRerender();
      },
    })
  );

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
    deps.onDeckChanged();
    deps.onRerender();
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
    deps.onDeckChanged();
    deps.onRerender();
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
    uiState.selectedWidgetId = copy.id;
    deps.onDeckChanged();
    deps.onRerender();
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
}

export function applyInspectorFieldChange(
  target: HTMLInputElement | HTMLSelectElement,
  cd: DeckDef,
  page: PageDef,
  deps: InspectorDeps
): void {
  const field = target.dataset.field;
  const idx = Number(target.dataset.idx);
  if (!field || !Number.isInteger(idx) || idx < 0 || idx >= page.widgets.length) return;
  const w = page.widgets[idx];
  if (!w) return;
  const cols = Math.max(1, page.columns || cd.columns || 6);
  const rows = Math.max(1, page.rows || cd.rows || 4);

  const ensureConfig = (): Record<string, unknown> => {
    if (!w.config) w.config = {};
    return w.config;
  };

  switch (field) {
    case "title":
      w.title = target.value.trim() || w.id;
      deps.onDeckChanged();
      deps.onRefreshCanvas();
      break;
    case "type":
      w.type = target.value;
      deps.onDeckChanged();
      deps.onRerender();
      break;
    case "metric":
      ensureConfig().metric = target.value;
      deps.onDeckChanged();
      break;
    case "dialMode":
      ensureConfig().mode = target.value;
      deps.onDeckChanged();
      break;
    case "repoPath":
      ensureConfig().repoPath = target.value.trim();
      deps.onDeckChanged();
      break;
    case "crop":
      ensureConfig().crop = target.value.trim();
      deps.onDeckChanged();
      break;
    case "mac":
      ensureConfig().mac = target.value.trim();
      deps.onDeckChanged();
      break;
    case "action": {
      const v = target.value;
      w.action = v === "none" ? undefined : { kind: v, target: (w.action && w.action.target) || "", params: w.action?.params };
      deps.onDeckChanged();
      deps.onRerender();
      break;
    }
    case "target": {
      const v = target.value.trim();
      const actKind = (w.action && w.action.kind) || "macro";
      if (!w.action) w.action = { kind: actKind, target: v };
      else w.action.target = v;
      deps.onDeckChanged();
      deps.onRerender();
      break;
    }
    case "col": {
      const nextCol = clampInt(Number(target.value), 0, Math.max(0, cols - (Number(w.colSpan) || 1)));
      w.col = nextCol;
      target.value = String(nextCol);
      deps.onDeckChanged();
      deps.onRefreshCanvas();
      break;
    }
    case "row": {
      const nextRow = clampInt(Number(target.value), 0, Math.max(0, rows - (Number(w.rowSpan) || 1)));
      w.row = nextRow;
      target.value = String(nextRow);
      deps.onDeckChanged();
      deps.onRefreshCanvas();
      break;
    }
    case "colSpan": {
      const nextW = clampInt(Number(target.value), 1, Math.max(1, cols - (Number(w.col) || 0)));
      w.colSpan = nextW;
      target.value = String(nextW);
      deps.onDeckChanged();
      deps.onRefreshCanvas();
      break;
    }
    case "rowSpan": {
      const nextH = clampInt(Number(target.value), 1, Math.max(1, rows - (Number(w.row) || 0)));
      w.rowSpan = nextH;
      target.value = String(nextH);
      deps.onDeckChanged();
      deps.onRefreshCanvas();
      break;
    }
  }
}
