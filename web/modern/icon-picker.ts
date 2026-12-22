import { drawDotText5x7 } from "../runtime/dotmatrix";
import { DeckDef, WidgetAction } from "../runtime/types";
import { ICON_NAMES, createIcon } from "./icons";

const ICON_KEYWORDS: Record<string, string> = {
  play: "media start run video audio",
  pause: "media stop hold video audio",
  prev: "media back previous rewind",
  next: "media forward skip",
  volume: "audio sound speaker sfx",
  mute: "audio silent off sound",
  lock: "security arm disarm pad",
  unlock: "security arm open pad",
  moon: "theme dark night sleep",
  sun: "theme light day bright",
  eink: "theme mono display paper",
  clock: "time timer schedule focus",
  edit: "pencil layout design modify",
  plus: "add new create tile",
  trash: "delete remove bin",
  close: "cancel dismiss exit",
  save: "disk persist write",
  upload: "file drop send",
  file: "document note text",
  mirror: "screen display monitor cast",
  terminal: "pty shell cli bash console",
  legacy: "compat es5 old",
  flip: "mirror invert transform",
  camera: "video obs snapshot",
  sync: "refresh reload host",
  qr: "share code scan link",
  shield: "security safety guard ops",
  sliders: "mixer audio fader settings",
  server: "host rack node probe",
  folder: "page group directory tab",
  activity: "telemetry sparkline pulse doctor",
  "eye-off": "hide zero video privacy",
  copy: "clipboard duplicate resume",
  layout: "grid split workspace pane",
  layers: "pages stack deck",
  "check-square": "approve confirm done todo",
  bell: "notify alert notification",
  search: "find filter lookup",
  command: "cmd palette shortcut macro",
  "chevron-down": "expand dropdown",
  "chevron-right": "collapse arrow",
  zap: "macro action trigger bolt",
};

const ICON_CATEGORIES: Array<{ id: string; label: string; names: string[] }> = [
  { id: "all", label: "ALL", names: [] },
  {
    id: "media",
    label: "MEDIA",
    names: ["play", "pause", "prev", "next", "volume", "mute", "camera", "sliders"],
  },
  {
    id: "ops",
    label: "OPS",
    names: ["zap", "terminal", "activity", "shield", "lock", "unlock", "server", "sync", "check-square"],
  },
  {
    id: "ui",
    label: "UI",
    names: [
      "folder",
      "layers",
      "layout",
      "copy",
      "edit",
      "plus",
      "trash",
      "save",
      "upload",
      "file",
      "mirror",
      "eye-off",
      "bell",
      "qr",
      "clock",
      "command",
      "search",
      "sun",
      "moon",
      "eink",
      "legacy",
      "flip",
      "close",
      "chevron-down",
      "chevron-right",
    ],
  },
];

const ACTION_CATEGORIES: Array<{
  kind: string;
  label: string;
  icon: string;
  desc: string;
}> = [
  { kind: "macro", label: "Macro", icon: "zap", desc: "Execute host macro sequence" },
  { kind: "page", label: "Page Navigation", icon: "layers", desc: "Switch deck page (optional host sync)" },
  { kind: "audio", label: "Audio Control", icon: "volume", desc: "Master/app mute or volume" },
  { kind: "media", label: "Media Transport", icon: "play", desc: "PlayPause, Next, Previous, Stop" },
  { kind: "command", label: "Host Command", icon: "terminal", desc: "Direct command envelope" },
  { kind: "plugin", label: "Plugin Action", icon: "sliders", desc: "Invoke registered plugin handler" },
  { kind: "none", label: "None", icon: "close", desc: "No bound action" },
];

const MEDIA_TARGETS = ["PlayPause", "Next", "Previous", "Stop", "VolumeUp", "VolumeDown"];
const COMMAND_PRESETS: Array<{ label: string; action: string; target: string }> = [
  { label: "Pomodoro Start", action: "focus.pomodoro", target: "start" },
  { label: "Pomodoro Pause", action: "focus.pomodoro", target: "pause" },
  { label: "Pomodoro Reset", action: "focus.pomodoro", target: "reset" },
  { label: "OBS Switch Scene", action: "obs.scene", target: "Main" },
  { label: "MQTT Publish", action: "mqtt.publish", target: "scene" },
  { label: "Select Page", action: "page.select", target: "home" },
];

export interface IconPickerOptions {
  currentIcon: string;
  currentGlyph?: string;
  widgetTitle?: string;
  isOpen: boolean;
  searchQuery: string;
  category: string;
  onToggleOpen(): void;
  onSearchChange(query: string): void;
  onCategoryChange(cat: string): void;
  onSelectIcon(iconName: string): void;
  onGlyphChange?(glyph: string): void;
}

function paintDotPreview(canvas: HTMLCanvasElement, text: string): void {
  const isLight =
    document.documentElement.getAttribute("data-theme") === "light" ||
    document.documentElement.getAttribute("data-theme") === "braun" ||
    document.documentElement.getAttribute("data-theme") === "eink";
  const fg = isLight ? "#0A0A0A" : "#F4F4F4";
  const dim = isLight ? "#DCDCD6" : "#262626";
  drawDotText5x7(canvas, text || "ICON", fg, dim, { shape: "circle", colonColor: "#D71921" });
}

export function createIconPickerSection(opts: IconPickerOptions): HTMLElement {
  const wrap = document.createElement("div");
  wrap.className = "editor-field";

  const lbl = document.createElement("span");
  lbl.className = "editor-field-lbl";
  lbl.textContent = "SVG ICON & GLYPH PREVIEW";
  wrap.appendChild(lbl);

  const row = document.createElement("div");
  row.className = "editor-coords";

  const trigger = document.createElement("button");
  trigger.type = "button";
  trigger.className = "btn btn-pill";
  trigger.setAttribute("aria-expanded", opts.isOpen ? "true" : "false");
  trigger.appendChild(createIcon(opts.currentIcon || "play", 18));
  const tTxt = document.createElement("span");
  tTxt.textContent = opts.currentIcon ? `ICON: ${opts.currentIcon.toUpperCase()}` : "PICK ICON";
  trigger.appendChild(tTxt);
  trigger.appendChild(createIcon(opts.isOpen ? "chevron-down" : "chevron-right", 14));
  trigger.onclick = () => opts.onToggleOpen();
  row.appendChild(trigger);

  const dotPreview = document.createElement("canvas");
  dotPreview.width = 90;
  dotPreview.height = 28;
  dotPreview.title = "Dot-matrix glyph preview";
  dotPreview.setAttribute("aria-label", "Dot-matrix glyph preview");
  paintDotPreview(dotPreview, (opts.currentGlyph || opts.widgetTitle || opts.currentIcon || "TILE").slice(0, 5));
  row.appendChild(dotPreview);
  wrap.appendChild(row);

  if (!opts.isOpen) {
    return wrap;
  }

  const pop = document.createElement("div");
  pop.className = "icon-picker-pop";
  pop.setAttribute("role", "region");
  pop.setAttribute("aria-label", "SVG Icon Picker");

  const searchInp = document.createElement("input");
  searchInp.type = "search";
  searchInp.className = "input mono";
  searchInp.placeholder = "Search icons (play, audio, folder, terminal...)";
  searchInp.setAttribute("aria-label", "Search SVG icons");
  searchInp.value = opts.searchQuery;
  pop.appendChild(searchInp);

  const catRow = document.createElement("div");
  catRow.className = "editor-coords";
  for (const cat of ICON_CATEGORIES) {
    const cb = document.createElement("button");
    cb.type = "button";
    cb.className = "btn btn-pill" + (opts.category === cat.id ? " btn-inverted" : "");
    cb.textContent = cat.label;
    cb.onclick = () => opts.onCategoryChange(cat.id);
    catRow.appendChild(cb);
  }
  pop.appendChild(catRow);

  const grid = document.createElement("div");
  grid.className = "icon-picker-grid";

  const renderGridItems = (queryStr: string): void => {
    grid.innerHTML = "";
    const q = queryStr.trim().toLowerCase();
    const catObj = ICON_CATEGORIES.find((c) => c.id === opts.category);
    const allowedSet = catObj && catObj.names.length > 0 ? new Set(catObj.names) : null;

    const matches = ICON_NAMES.filter((name) => {
      if (allowedSet && !allowedSet.has(name)) return false;
      if (!q) return true;
      const kw = ICON_KEYWORDS[name] || "";
      return name.toLowerCase().includes(q) || kw.includes(q);
    });

    if (matches.length === 0) {
      const empty = document.createElement("div");
      empty.className = "mono tiny muted";
      empty.textContent = "No matching SVG icons.";
      grid.appendChild(empty);
      return;
    }

    for (const name of matches) {
      const btn = document.createElement("button");
      btn.type = "button";
      const isSelected = opts.currentIcon === name;
      btn.className = "btn" + (isSelected ? " btn-crimson" : "");
      btn.dataset.iconName = name;
      btn.title = name;
      btn.setAttribute("aria-label", `Select icon ${name}`);
      btn.setAttribute("aria-pressed", isSelected ? "true" : "false");
      btn.appendChild(createIcon(name, 20));
      btn.onclick = () => opts.onSelectIcon(name);
      grid.appendChild(btn);
    }
  };

  renderGridItems(opts.searchQuery);
  searchInp.addEventListener("input", () => {
    opts.onSearchChange(searchInp.value);
    renderGridItems(searchInp.value);
  });
  pop.appendChild(grid);

  const footRow = document.createElement("div");
  footRow.className = "editor-coords";

  if (opts.onGlyphChange) {
    const glyphInp = document.createElement("input");
    glyphInp.type = "text";
    glyphInp.className = "input mono";
    glyphInp.maxLength = 6;
    glyphInp.placeholder = "Dot glyph text (optional)";
    glyphInp.setAttribute("aria-label", "Dot-matrix glyph text");
    glyphInp.value = opts.currentGlyph || "";
    glyphInp.addEventListener("change", () => {
      opts.onGlyphChange?.(glyphInp.value.trim());
    });
    glyphInp.addEventListener("input", () => {
      paintDotPreview(dotPreview, (glyphInp.value || opts.widgetTitle || opts.currentIcon || "TILE").slice(0, 5));
    });
    footRow.appendChild(glyphInp);
  }

  const clearBtn = document.createElement("button");
  clearBtn.type = "button";
  clearBtn.className = "btn btn-pill";
  clearBtn.textContent = "RESET ICON";
  clearBtn.onclick = () => opts.onSelectIcon("");
  footRow.appendChild(clearBtn);
  pop.appendChild(footRow);

  wrap.appendChild(pop);
  return wrap;
}

export interface ActionTreeOptions {
  action?: WidgetAction;
  deck: DeckDef;
  expandedKind: string;
  onExpandKind(kind: string): void;
  onChange(next: WidgetAction | undefined): void;
}

export function createActionPaletteTree(opts: ActionTreeOptions): HTMLElement {
  const panel = document.createElement("div");
  panel.className = "action-tree-panel";
  panel.setAttribute("role", "tree");
  panel.setAttribute("aria-label", "Action Palette Tree");

  const curKind = (opts.action && opts.action.kind) || "none";
  const curTarget = (opts.action && opts.action.target) || "";

  const head = document.createElement("div");
  head.className = "editor-field-lbl";
  head.textContent = `ACTION PALETTE TREE // ${curKind.toUpperCase()}${curTarget ? ": " + curTarget : ""}`;
  panel.appendChild(head);

  const activeExpanded = opts.expandedKind || (curKind !== "none" ? curKind : "");

  for (const cat of ACTION_CATEGORIES) {
    const isExpanded = activeExpanded === cat.kind;
    const isCurrent = curKind === cat.kind;

    const branchBtn = document.createElement("button");
    branchBtn.type = "button";
    branchBtn.className = "btn btn-pill" + (isCurrent ? " btn-inverted" : "");
    branchBtn.setAttribute("role", "treeitem");
    branchBtn.setAttribute("aria-expanded", isExpanded ? "true" : "false");
    branchBtn.appendChild(createIcon(isExpanded ? "chevron-down" : "chevron-right", 14));
    branchBtn.appendChild(createIcon(cat.icon, 15));
    const lbl = document.createElement("span");
    lbl.textContent = cat.label;
    branchBtn.appendChild(lbl);

    branchBtn.onclick = () => {
      if (cat.kind === "none") {
        opts.onExpandKind("");
        opts.onChange(undefined);
        return;
      }
      opts.onExpandKind(isExpanded ? "" : cat.kind);
    };
    panel.appendChild(branchBtn);

    if (!isExpanded || cat.kind === "none") continue;

    const leafWrap = document.createElement("div");
    leafWrap.className = "editor-coords";
    leafWrap.setAttribute("role", "group");

    if (cat.kind === "macro") {
      const macros = Array.isArray(opts.deck.macros) ? opts.deck.macros : [];
      if (macros.length > 0) {
        for (const m of macros) {
          const mb = document.createElement("button");
          mb.type = "button";
          const activeLeaf = curKind === "macro" && curTarget === m.id;
          mb.className = "btn btn-pill" + (activeLeaf ? " btn-crimson" : "");
          mb.textContent = m.label ? `${m.label} (${m.id})` : m.id;
          mb.onclick = () => opts.onChange({ kind: "macro", target: m.id, params: opts.action?.params });
          leafWrap.appendChild(mb);
        }
      } else {
        const hint = document.createElement("span");
        hint.className = "mono tiny muted";
        hint.textContent = "No macros defined in deck; enter target ID below.";
        leafWrap.appendChild(hint);
      }
    } else if (cat.kind === "page") {
      const pages = Array.isArray(opts.deck.pages) ? opts.deck.pages : [];
      for (const p of pages) {
        const pb = document.createElement("button");
        pb.type = "button";
        const activeLeaf = curKind === "page" && curTarget === p.id;
        pb.className = "btn btn-pill" + (activeLeaf ? " btn-crimson" : "");
        pb.textContent = `${p.title} (${p.id})`;
        pb.onclick = () =>
          opts.onChange({
            kind: "page",
            target: p.id,
            params: opts.action?.params,
          });
        leafWrap.appendChild(pb);
      }
      const syncBtn = document.createElement("button");
      syncBtn.type = "button";
      const syncOn = Boolean(curKind === "page" && opts.action?.params?.syncHost);
      syncBtn.className = "btn btn-pill" + (syncOn ? " btn-inverted" : "");
      syncBtn.textContent = syncOn ? "SYNC HOST: ON" : "SYNC HOST: OFF";
      syncBtn.onclick = () => {
        const nextParams = { ...(opts.action?.params || {}), syncHost: !syncOn };
        opts.onChange({
          kind: "page",
          target: curKind === "page" && curTarget ? curTarget : (pages[0]?.id || ""),
          params: nextParams,
        });
      };
      leafWrap.appendChild(syncBtn);
    } else if (cat.kind === "audio") {
      const audioPresets: Array<{ label: string; target: string; params?: Record<string, unknown> }> = [
        { label: "Master Mute Toggle", target: "mute_toggle" },
        { label: "Master Vol 50%", target: "master", params: { volume: 0.5 } },
        { label: "Master Vol 100%", target: "master", params: { volume: 1.0 } },
      ];
      for (const ap of audioPresets) {
        const ab = document.createElement("button");
        ab.type = "button";
        const curVol = opts.action?.params?.volume;
        const presetVol = ap.params?.volume;
        const activeLeaf =
          curKind === "audio" && curTarget === ap.target && (presetVol === undefined ? curVol === undefined : curVol === presetVol);
        ab.className = "btn btn-pill" + (activeLeaf ? " btn-crimson" : "");
        ab.textContent = ap.label;
        ab.onclick = () => opts.onChange({ kind: "audio", target: ap.target, params: ap.params });
        leafWrap.appendChild(ab);
      }
    } else if (cat.kind === "media") {
      for (const mt of MEDIA_TARGETS) {
        const mb = document.createElement("button");
        mb.type = "button";
        const activeLeaf = curKind === "media" && curTarget === mt;
        mb.className = "btn btn-pill" + (activeLeaf ? " btn-crimson" : "");
        mb.textContent = mt;
        mb.onclick = () => opts.onChange({ kind: "media", target: mt });
        leafWrap.appendChild(mb);
      }
    } else if (cat.kind === "command") {
      for (const cp of COMMAND_PRESETS) {
        const cb = document.createElement("button");
        cb.type = "button";
        const activeLeaf = curKind === "command" && curTarget === cp.action;
        cb.className = "btn btn-pill" + (activeLeaf ? " btn-crimson" : "");
        cb.textContent = cp.label;
        cb.onclick = () =>
          opts.onChange({
            kind: "command",
            target: cp.action,
            params: { target: cp.target },
          });
        leafWrap.appendChild(cb);
      }
    } else if (cat.kind === "plugin") {
      const inp = document.createElement("input");
      inp.type = "text";
      inp.className = "input mono";
      inp.placeholder = "pluginId:actionId";
      inp.setAttribute("aria-label", "Plugin action target");
      inp.value = curKind === "plugin" ? curTarget : "";
      inp.onchange = () => {
        const val = inp.value.trim();
        if (val) opts.onChange({ kind: "plugin", target: val, params: opts.action?.params });
      };
      leafWrap.appendChild(inp);
    }

    panel.appendChild(leafWrap);
  }

  return panel;
}
