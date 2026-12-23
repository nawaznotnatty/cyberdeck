import { DeckDef, MultiSpanWidget, PageDef } from "../runtime/types";
import { createIcon } from "./icons";

export type EditorPreviewMode = "desktop" | "tablet" | "mobile" | "eink";

const TILE_DRAG_MIME = "application/x-cyberdeck-editor-tile";

const PREVIEW_PRESETS: Array<{ mode: EditorPreviewMode; label: string }> = [
  { mode: "desktop", label: "DESKTOP (6-COL)" },
  { mode: "tablet", label: "TABLET (4-COL)" },
  { mode: "mobile", label: "MOBILE (2-COL)" },
  { mode: "eink", label: "E-INK (MONO)" },
];

export interface GridResolution {
  cols: number;
  rows: number;
  profile: "desktop" | "tablet" | "phone";
}

export interface EffectivePlacement {
  col: number;
  row: number;
  colSpan: number;
  rowSpan: number;
  isOverride: boolean;
  hidden: boolean;
}

export function clampInt(val: number, min: number, max: number): number {
  const n = Math.round(Number(val));
  if (!isFinite(n)) return min;
  if (n < min) return min;
  if (n > max) return max;
  return n;
}

export function resolvePageGridDimensions(
  page: PageDef | null,
  deck: DeckDef,
  previewMode: EditorPreviewMode
): GridResolution {
  const baseCols = Math.max(1, (page && page.columns) || deck.columns || 6);
  const baseRows = Math.max(1, (page && page.rows) || deck.rows || 4);
  if (previewMode === "tablet") {
    return { cols: 4, rows: Math.max(baseRows, 4), profile: "tablet" };
  }
  if (previewMode === "mobile") {
    return { cols: 2, rows: Math.max(baseRows, 6), profile: "phone" };
  }
  return { cols: baseCols, rows: baseRows, profile: "desktop" };
}

export function resolveExpandedGridDimensions(
  page: PageDef | null,
  deck: DeckDef,
  previewMode: EditorPreviewMode
): GridResolution {
  const base = resolvePageGridDimensions(page, deck, previewMode);
  let rows = base.rows;
  const widgets = page && Array.isArray(page.widgets) ? page.widgets : [];
  for (const w of widgets) {
    const p = getEffectiveWidgetPlacement(w, base.cols, Math.max(rows, 24), base.profile, previewMode);
    if (!p.hidden && p.row + p.rowSpan > rows) {
      rows = Math.min(24, p.row + p.rowSpan);
    }
  }
  return { cols: base.cols, rows, profile: base.profile };
}

export function getEffectiveWidgetPlacement(
  w: MultiSpanWidget,
  cols: number,
  rows: number,
  profile: "desktop" | "tablet" | "phone",
  previewMode: EditorPreviewMode
): EffectivePlacement {
  const ov =
    (previewMode === "tablet" || previewMode === "mobile" || previewMode === "desktop") &&
    w.profileOverrides &&
    w.profileOverrides[profile]
      ? w.profileOverrides[profile]
      : null;

  const hidden = Boolean(ov && ov.hidden);
  const rawColSpan = Math.max(1, Number(ov ? ov.colSpan : w.colSpan) || 1);
  const rawRowSpan = Math.max(1, Number(ov ? ov.rowSpan : w.rowSpan) || 1);
  const colSpan = clampInt(rawColSpan, 1, cols);
  const rowSpan = clampInt(rawRowSpan, 1, Math.max(1, rows));
  const rawCol = Math.max(0, Number(ov ? ov.col : w.col) || 0);
  const rawRow = Math.max(0, Number(ov ? ov.row : w.row) || 0);
  const col = clampInt(rawCol, 0, Math.max(0, cols - colSpan));
  const row = clampInt(rawRow, 0, Math.max(0, rows - rowSpan));

  return {
    col,
    row,
    colSpan,
    rowSpan,
    isOverride: Boolean(ov),
    hidden,
  };
}

function resolveCanvasIconName(w: MultiSpanWidget): string {
  const custom = w.config && typeof w.config.icon === "string" ? w.config.icon.trim() : "";
  if (custom) return custom;
  switch (w.type) {
    case "sparkline":
    case "gauge":
    case "core_matrix":
      return "activity";
    case "dial":
    case "fader":
    case "mixer":
      return "sliders";
    case "terminal":
      return "terminal";
    case "mirror":
    case "mirror_watch":
      return "mirror";
    case "clock":
    case "meeting_bar":
      return "clock";
    case "files":
    case "notes":
    case "snippet_vault":
      return "file";
    case "toggle":
    case "safety_switch":
      return "shield";
    case "media":
      return "play";
    default:
      return "zap";
  }
}

export interface EditorCanvasOptions {
  container: HTMLElement;
  deck: DeckDef;
  page: PageDef | null;
  previewMode: EditorPreviewMode;
  selectedWidgetId: string;
  onChangePreviewMode(mode: EditorPreviewMode): void;
  onSelectWidget(widgetId: string): void;
  onMoveWidget(widgetId: string, col: number, row: number): void;
  onResizeWidget(widgetId: string, colSpan: number, rowSpan: number): void;
}

export function renderEditorCanvasWorkspace(opts: EditorCanvasOptions): void {
  const { container, deck, page, previewMode, selectedWidgetId } = opts;
  container.innerHTML = "";

  // 1. Viewport Preview Switcher Bar (P1.2)
  const previewBar = document.createElement("div");
  previewBar.className = "editor-preview-bar";
  previewBar.setAttribute("role", "group");
  previewBar.setAttribute("aria-label", "Simulated viewport preview");

  for (const preset of PREVIEW_PRESETS) {
    const btn = document.createElement("button");
    btn.type = "button";
    const isActive = previewMode === preset.mode;
    btn.className = "btn btn-pill" + (isActive ? " btn-inverted" : "");
    btn.dataset.previewBtn = preset.mode;
    btn.setAttribute("aria-pressed", isActive ? "true" : "false");
    btn.textContent = preset.label;
    btn.onclick = () => opts.onChangePreviewMode(preset.mode);
    previewBar.appendChild(btn);
  }
  container.appendChild(previewBar);

  // 2. Preview Frame Container (P1.2)
  const frame = document.createElement("div");
  frame.className = "editor-preview-frame";
  frame.dataset.preview = previewMode;
  if (previewMode === "eink") {
    frame.style.setProperty("--bg", "#FFFFFF");
    frame.style.setProperty("--bg-inset", "#FFFFFF");
    frame.style.setProperty("--surface", "#FFFFFF");
    frame.style.setProperty("--surface-2", "#F0F0F0");
    frame.style.setProperty("--border", "#000000");
    frame.style.setProperty("--border-strong", "#000000");
    frame.style.setProperty("--fg", "#000000");
    frame.style.setProperty("--muted", "#000000");
    frame.style.setProperty("--accent", "#000000");
  }

  const gridMeta = resolveExpandedGridDimensions(page, deck, previewMode);
  const cols = gridMeta.cols;
  const rows = gridMeta.rows;

  const widgets = page && Array.isArray(page.widgets) ? page.widgets : [];
  const sticky = Array.isArray(deck.stickyWidgets) ? deck.stickyWidgets : [];

  const canvasHead = document.createElement("div");
  canvasHead.className = "editor-subhead mono tiny muted";
  canvasHead.textContent = `${page ? page.title.toUpperCase() : "NO PAGE"} // ${cols}×${rows} GRID // ${previewMode.toUpperCase()} PREVIEW`;
  frame.appendChild(canvasHead);

  // 3. 2D WYSIWYG Grid Canvas (#editor-canvas)
  const canvas = document.createElement("div");
  canvas.id = "editor-canvas";
  canvas.className = "editor-canvas";
  canvas.style.gridTemplateColumns = `repeat(${cols}, minmax(0, 1fr))`;
  canvas.style.gridTemplateRows = `repeat(${rows}, minmax(74px, auto))`;
  canvas.setAttribute("role", "grid");
  canvas.setAttribute("aria-label", `2D deck layout canvas ${cols} by ${rows}`);

  const rowWrappers: HTMLElement[] = [];
  for (let r = 0; r < rows; r++) {
    const rw = document.createElement("div");
    rw.className = "editor-canvas-row";
    rw.setAttribute("role", "row");
    rw.setAttribute("aria-rowindex", String(r + 1));
    canvas.appendChild(rw);
    rowWrappers.push(rw);
  }
  const tileLayerRow = document.createElement("div");
  tileLayerRow.className = "editor-canvas-row";
  tileLayerRow.setAttribute("role", "row");
  canvas.appendChild(tileLayerRow);

  const cells: HTMLElement[][] = [];
  for (let r = 0; r < rows; r++) {
    const rowArr: HTMLElement[] = [];
    for (let c = 0; c < cols; c++) {
      const cell = document.createElement("div");
      cell.className = "editor-canvas-cell";
      cell.dataset.col = String(c);
      cell.dataset.row = String(r);
      cell.style.gridColumn = String(c + 1);
      cell.style.gridRow = String(r + 1);
      cell.style.zIndex = "1";
      cell.setAttribute("aria-hidden", "true");
      rowWrappers[r].appendChild(cell);
      rowArr.push(cell);
    }
    cells.push(rowArr);
  }

  const clearDropTargets = (): void => {
    for (let r = 0; r < cells.length; r++) {
      for (let c = 0; c < cells[r].length; c++) {
        cells[r][c].classList.remove("is-drop-target");
      }
    }
  };

  const highlightDropTargets = (col: number, row: number, colSpan: number, rowSpan: number): void => {
    clearDropTargets();
    for (let r = row; r < Math.min(rows, row + rowSpan); r++) {
      for (let c = col; c < Math.min(cols, col + colSpan); c++) {
        if (cells[r] && cells[r][c]) {
          cells[r][c].classList.add("is-drop-target");
        }
      }
    }
  };

  const resolveCellFromPoint = (
    clientX: number,
    clientY: number,
    colSpan: number,
    rowSpan: number
  ): { col: number; row: number } => {
    const rect = canvas.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return { col: 0, row: 0 };
    const relX = Math.max(0, Math.min(rect.width - 1, clientX - rect.left));
    const relY = Math.max(0, Math.min(rect.height - 1, clientY - rect.top));
    const rawCol = Math.floor((relX / rect.width) * cols);
    const rawRow = Math.floor((relY / rect.height) * rows);
    return {
      col: clampInt(rawCol, 0, Math.max(0, cols - colSpan)),
      row: clampInt(rawRow, 0, Math.max(0, rows - rowSpan)),
    };
  };

  const resolveCellFromEvent = (
    ev: DragEvent,
    colSpan: number,
    rowSpan: number
  ): { col: number; row: number } => {
    if (ev.clientX === 0 && ev.clientY === 0 && ev.target instanceof HTMLElement) {
      const cell = ev.target.closest<HTMLElement>(".editor-canvas-cell");
      if (cell && cell.dataset.col !== undefined && cell.dataset.row !== undefined) {
        return {
          col: clampInt(Number(cell.dataset.col), 0, Math.max(0, cols - colSpan)),
          row: clampInt(Number(cell.dataset.row), 0, Math.max(0, rows - rowSpan)),
        };
      }
    }
    return resolveCellFromPoint(ev.clientX, ev.clientY, colSpan, rowSpan);
  };

  let draggingWidget: { id: string; colSpan: number; rowSpan: number } | null = null;

  canvas.addEventListener("dragover", (ev) => {
    if (!draggingWidget) {
      if (!ev.dataTransfer || Array.prototype.indexOf.call(ev.dataTransfer.types, TILE_DRAG_MIME) < 0) return;
    }
    ev.preventDefault();
    if (ev.dataTransfer) ev.dataTransfer.dropEffect = "move";
    const spanX = draggingWidget ? draggingWidget.colSpan : 1;
    const spanY = draggingWidget ? draggingWidget.rowSpan : 1;
    const target = resolveCellFromEvent(ev, spanX, spanY);
    highlightDropTargets(target.col, target.row, spanX, spanY);
  });

  canvas.addEventListener("dragleave", (ev) => {
    if (ev.target === canvas) {
      clearDropTargets();
    }
  });

  canvas.addEventListener("drop", (ev) => {
    clearDropTargets();
    const id = (ev.dataTransfer && ev.dataTransfer.getData(TILE_DRAG_MIME)) || (draggingWidget && draggingWidget.id) || "";
    if (!id) return;
    ev.preventDefault();
    ev.stopPropagation();
    const spanX = draggingWidget && draggingWidget.id === id ? draggingWidget.colSpan : 1;
    const spanY = draggingWidget && draggingWidget.id === id ? draggingWidget.rowSpan : 1;
    const target = resolveCellFromEvent(ev, spanX, spanY);
    draggingWidget = null;
    opts.onMoveWidget(id, target.col, target.row);
  });

  // Render sticky reference tiles (visual guard so page tiles don't collide unwittingly)
  for (const sw of sticky) {
    const sp = getEffectiveWidgetPlacement(sw, cols, rows, gridMeta.profile, previewMode);
    if (sp.hidden) continue;
    const stTile = document.createElement("div");
    stTile.className = "editor-canvas-tile";
    stTile.style.gridColumn = `${sp.col + 1} / span ${sp.colSpan}`;
    stTile.style.gridRow = `${sp.row + 1} / span ${sp.rowSpan}`;
    stTile.style.zIndex = "2";
    stTile.style.opacity = "0.65";
    stTile.style.cursor = "default";
    stTile.dataset.stickyId = sw.id;

    const top = document.createElement("div");
    top.className = "tile-head";
    const tLeft = document.createElement("span");
    tLeft.appendChild(createIcon(resolveCanvasIconName(sw), 14));
    const tType = document.createElement("span");
    tType.textContent = ` ${sw.type.toUpperCase()}`;
    tLeft.appendChild(tType);
    const pin = document.createElement("span");
    pin.className = "tag mono";
    pin.textContent = "PINNED";
    top.appendChild(tLeft);
    top.appendChild(pin);

    const titleEl = document.createElement("div");
    titleEl.className = "mono tiny";
    titleEl.textContent = sw.title || sw.id;

    const coord = document.createElement("div");
    coord.className = "mono tiny muted";
    coord.textContent = `C${sp.col},R${sp.row} · ${sp.colSpan}×${sp.rowSpan}`;

    stTile.appendChild(top);
    stTile.appendChild(titleEl);
    stTile.appendChild(coord);
    canvas.appendChild(stTile);
  }

  // Render editable page widget tiles
  for (let i = 0; i < widgets.length; i++) {
    const w = widgets[i];
    const pl = getEffectiveWidgetPlacement(w, cols, rows, gridMeta.profile, previewMode);
    if (pl.hidden) continue;

    const isSelected = w.id === selectedWidgetId;
    const gridCell = document.createElement("div");
    gridCell.className = "editor-canvas-gridcell";
    gridCell.setAttribute("role", "gridcell");
    gridCell.style.gridColumn = `${pl.col + 1} / span ${pl.colSpan}`;
    gridCell.style.gridRow = `${pl.row + 1} / span ${pl.rowSpan}`;
    gridCell.style.zIndex = isSelected ? "4" : "3";

    const rawDesktopEnd = (Number(w.col) || 0) + (Math.max(1, Number(w.colSpan) || 1));
    const isClamped = (previewMode === "tablet" || previewMode === "mobile") && rawDesktopEnd > cols;

    const tile = document.createElement("div");
    tile.className = "editor-canvas-tile" + (isSelected ? " is-selected" : "");
    tile.dataset.widgetId = w.id;
    tile.dataset.idx = String(i);
    tile.tabIndex = 0;
    tile.draggable = true;
    tile.setAttribute("role", "button");
    tile.setAttribute(
      "aria-label",
      `${w.title || w.id} (${w.type}) at column ${pl.col}, row ${pl.row}, size ${pl.colSpan} by ${pl.rowSpan}`
    );
    tile.setAttribute("aria-pressed", isSelected ? "true" : "false");

    const top = document.createElement("div");
    top.className = "tile-head";
    const headLeft = document.createElement("span");
    headLeft.style.display = "inline-flex";
    headLeft.style.alignItems = "center";
    headLeft.style.gap = "5px";
    headLeft.appendChild(createIcon(resolveCanvasIconName(w), 15));
    const typeSpan = document.createElement("span");
    typeSpan.textContent = w.type.toUpperCase();
    headLeft.appendChild(typeSpan);
    top.appendChild(headLeft);

    if (pl.isOverride) {
      const ovBadge = document.createElement("span");
      ovBadge.className = "tag tag-accent mono";
      ovBadge.textContent = gridMeta.profile.toUpperCase();
      top.appendChild(ovBadge);
    } else if (isClamped) {
      const clBadge = document.createElement("span");
      clBadge.className = "tag mono";
      clBadge.textContent = "CLAMPED";
      top.appendChild(clBadge);
    }

    const titleEl = document.createElement("div");
    titleEl.className = "mono";
    titleEl.style.fontWeight = "700";
    titleEl.style.fontSize = "12px";
    titleEl.style.overflow = "hidden";
    titleEl.style.textOverflow = "ellipsis";
    titleEl.style.whiteSpace = "nowrap";
    titleEl.textContent = w.title || w.id;

    const coordBadge = document.createElement("div");
    coordBadge.className = "mono tiny muted";
    coordBadge.textContent = `C${pl.col},R${pl.row} · ${pl.colSpan}×${pl.rowSpan}`;

    const resizeHandle = document.createElement("button");
    resizeHandle.type = "button";
    resizeHandle.className = "editor-resize-handle";
    resizeHandle.dataset.role = "resize-handle";
    resizeHandle.draggable = false;
    resizeHandle.tabIndex = 0;
    resizeHandle.title = "Drag or press arrow keys to resize tile span";
    resizeHandle.setAttribute("aria-label", `Resize ${w.title || w.id} (${pl.colSpan} by ${pl.rowSpan})`);
    resizeHandle.addEventListener("keydown", (ev) => {
      let dw = 0;
      let dh = 0;
      if (ev.key === "ArrowRight") dw = 1;
      else if (ev.key === "ArrowLeft") dw = -1;
      else if (ev.key === "ArrowDown") dh = 1;
      else if (ev.key === "ArrowUp") dh = -1;
      if (dw === 0 && dh === 0) return;
      ev.preventDefault();
      ev.stopPropagation();
      const nextW = clampInt(pl.colSpan + dw, 1, Math.max(1, cols - pl.col));
      const nextH = clampInt(pl.rowSpan + dh, 1, Math.max(1, rows - pl.row));
      if (nextW !== pl.colSpan || nextH !== pl.rowSpan) {
        opts.onResizeWidget(w.id, nextW, nextH);
      }
    });

    tile.appendChild(top);
    tile.appendChild(titleEl);
    tile.appendChild(coordBadge);
    tile.appendChild(resizeHandle);

    let resizingNow = false;

    resizeHandle.addEventListener("dragstart", (ev) => {
      ev.preventDefault();
      ev.stopPropagation();
    });

    resizeHandle.addEventListener("pointerdown", (ev) => {
      ev.preventDefault();
      ev.stopPropagation();
      resizingNow = true;
      opts.onSelectWidget(w.id);

      const startX = ev.clientX;
      const startY = ev.clientY;
      const startSpanX = pl.colSpan;
      const startSpanY = pl.rowSpan;
      const canvasRect = canvas.getBoundingClientRect();
      const cellW = Math.max(32, canvasRect.width / cols);
      const cellH = Math.max(48, canvasRect.height / rows);
      let nextSpanX = startSpanX;
      let nextSpanY = startSpanY;

      const onMove = (moveEv: PointerEvent) => {
        const dCols = Math.round((moveEv.clientX - startX) / cellW);
        const dRows = Math.round((moveEv.clientY - startY) / cellH);
        nextSpanX = clampInt(startSpanX + dCols, 1, Math.max(1, cols - pl.col));
        nextSpanY = clampInt(startSpanY + dRows, 1, Math.max(1, rows - pl.row));
        tile.style.gridColumn = `${pl.col + 1} / span ${nextSpanX}`;
        tile.style.gridRow = `${pl.row + 1} / span ${nextSpanY}`;
        coordBadge.textContent = `C${pl.col},R${pl.row} · ${nextSpanX}×${nextSpanY}`;
      };

      const onUp = () => {
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onUp);
        window.removeEventListener("pointercancel", onUp);
        resizingNow = false;
        if (nextSpanX !== startSpanX || nextSpanY !== startSpanY) {
          opts.onResizeWidget(w.id, nextSpanX, nextSpanY);
        }
      };

      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", onUp);
      window.addEventListener("pointercancel", onUp);
    });

    tile.addEventListener("dragstart", (ev) => {
      if (resizingNow) {
        ev.preventDefault();
        return;
      }
      draggingWidget = { id: w.id, colSpan: pl.colSpan, rowSpan: pl.rowSpan };
      if (ev.dataTransfer) {
        ev.dataTransfer.effectAllowed = "move";
        ev.dataTransfer.setData(TILE_DRAG_MIME, w.id);
        ev.dataTransfer.setData("text/plain", w.id);
      }
      tile.style.opacity = "0.5";
    });

    tile.addEventListener("dragend", () => {
      tile.style.opacity = "";
      draggingWidget = null;
      clearDropTargets();
    });

    // Touch pointer drag-to-move fallback (for mobile/touch browsers where HTML5 drag may not start)
    tile.addEventListener("pointerdown", (ev) => {
      if (ev.pointerType !== "touch") return;
      if ((ev.target as HTMLElement).closest(".editor-resize-handle")) return;
      const startX = ev.clientX;
      const startY = ev.clientY;
      let moved = false;
      let lastCol = pl.col;
      let lastRow = pl.row;

      const onTouchMove = (mEv: PointerEvent) => {
        const dist = Math.hypot(mEv.clientX - startX, mEv.clientY - startY);
        if (dist > 10) {
          moved = true;
          const target = resolveCellFromPoint(mEv.clientX, mEv.clientY, pl.colSpan, pl.rowSpan);
          lastCol = target.col;
          lastRow = target.row;
          highlightDropTargets(lastCol, lastRow, pl.colSpan, pl.rowSpan);
        }
      };

      const onTouchEnd = () => {
        window.removeEventListener("pointermove", onTouchMove);
        window.removeEventListener("pointerup", onTouchEnd);
        window.removeEventListener("pointercancel", onTouchEnd);
        clearDropTargets();
        if (moved && (lastCol !== pl.col || lastRow !== pl.row)) {
          opts.onMoveWidget(w.id, lastCol, lastRow);
        }
      };

      window.addEventListener("pointermove", onTouchMove);
      window.addEventListener("pointerup", onTouchEnd);
      window.addEventListener("pointercancel", onTouchEnd);
    });

    tile.addEventListener("click", (ev) => {
      if ((ev.target as HTMLElement).closest(".editor-resize-handle")) return;
      opts.onSelectWidget(w.id);
    });

    tile.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter" || ev.key === " ") {
        ev.preventDefault();
        opts.onSelectWidget(w.id);
        return;
      }
      let dx = 0;
      let dy = 0;
      if (ev.key === "ArrowLeft") dx = -1;
      else if (ev.key === "ArrowRight") dx = 1;
      else if (ev.key === "ArrowUp") dy = -1;
      else if (ev.key === "ArrowDown") dy = 1;
      if (dx === 0 && dy === 0) return;
      ev.preventDefault();
      if (ev.shiftKey) {
        const nextW = clampInt(pl.colSpan + dx, 1, Math.max(1, cols - pl.col));
        const nextH = clampInt(pl.rowSpan + dy, 1, Math.max(1, rows - pl.row));
        if (nextW !== pl.colSpan || nextH !== pl.rowSpan) {
          opts.onResizeWidget(w.id, nextW, nextH);
        }
      } else {
        const nextC = clampInt(pl.col + dx, 0, Math.max(0, cols - pl.colSpan));
        const nextR = clampInt(pl.row + dy, 0, Math.max(0, rows - pl.rowSpan));
        if (nextC !== pl.col || nextR !== pl.row) {
          opts.onMoveWidget(w.id, nextC, nextR);
        }
      }
    });

    gridCell.appendChild(tile);
    tileLayerRow.appendChild(gridCell);
  }

  frame.appendChild(canvas);
  container.appendChild(frame);
}
