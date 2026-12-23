import { MultiSpanWidget } from "../runtime/types";
import { createIcon, setBtnContent } from "./icons";
import { AppStore, getResolvedPageWidgets } from "./store";
import { createEmptyState, openOpsTab, syncBackgroundInert } from "./ui";

export interface CommandPaletteActions {
  switchPage(pageId: string): void;
  applyTheme(themeId: string): void;
  openEditor(): void;
  openNotifications(): void;
  toggleSplitPane(): void;
  openQRShare(): void;
  openAOD(): void;
  openThemeStudio(): void;
  openLegacyHUD(): void;
  dispatchWidget(w: MultiSpanWidget): void;
  toggleArm(desiredArm: boolean): void;
  reconnectStream(): void;
  toggleSoundpack(): void;
}

interface PaletteItem {
  id: string;
  category: string;
  label: string;
  hint: string;
  icon: string;
  run(): void;
}

export interface CommandPaletteController {
  open(): void;
  close(): void;
  isOpen(): boolean;
  initListeners(): void;
}

export function createCommandPaletteController(
  store: AppStore,
  actions: CommandPaletteActions
): CommandPaletteController {
  let activeIdx = 0;
  let filteredItems: PaletteItem[] = [];
  let lastFocused: HTMLElement | null = null;

  const getModal = (): HTMLElement | null => document.getElementById("cmd-palette-modal");
  const getInput = (): HTMLInputElement | null =>
    document.getElementById("cmd-palette-input") as HTMLInputElement | null;
  const getList = (): HTMLElement | null => document.getElementById("cmd-palette-list");

  const isShellActive = (): boolean => {
    const shell = document.getElementById("shell");
    return Boolean(shell && !shell.classList.contains("hidden"));
  };

  const isOpen = (): boolean => {
    const m = getModal();
    return Boolean(m && !m.classList.contains("hidden"));
  };

  const buildRegistry = (): PaletteItem[] => {
    const items: PaletteItem[] = [];

    const pages = store.state.deck?.pages || [];
    for (const p of pages) {
      items.push({
        id: "page:" + p.id,
        category: "PAGE",
        label: `Switch Page: ${p.title}`,
        hint: p.id.toUpperCase(),
        icon: "layers",
        run: () => actions.switchPage(p.id),
      });
    }

    const widgets = getResolvedPageWidgets(store.state);
    for (const w of widgets) {
      if (w.type === "button" || w.type === "toggle") {
        items.push({
          id: "widget:" + w.id,
          category: "ACTION",
          label: `Run: ${w.title}`,
          hint: (w.action && w.action.target) || w.type.toUpperCase(),
          icon: "zap",
          run: () => actions.dispatchWidget(w),
        });
      }
    }

    items.push(
      {
        id: "nav:editor",
        category: "VIEW",
        label: "Open Editor",
        hint: "LAYOUT & CANVAS",
        icon: "edit",
        run: () => actions.openEditor(),
      },
      {
        id: "nav:doctor",
        category: "OPS",
        label: "Open Ops Doctor",
        hint: "CAPABILITIES",
        icon: "activity",
        run: () => openOpsTab("doctor"),
      },
      {
        id: "nav:logs",
        category: "OPS",
        label: "Open Audit Logs",
        hint: "REDACTED RING",
        icon: "terminal",
        run: () => openOpsTab("logs"),
      },
      {
        id: "nav:eink-sim",
        category: "OPS",
        label: "Open E-Ink Simulator",
        hint: "QUAD & PLAYLIST",
        icon: "eink",
        run: () => openOpsTab("eink"),
      },
      {
        id: "nav:notifications",
        category: "VIEW",
        label: "Open Notification History",
        hint: `${store.state.notifications.length} ITEMS`,
        icon: "bell",
        run: () => actions.openNotifications(),
      },
      {
        id: "nav:split-pane",
        category: "VIEW",
        label: "Toggle Split-Pane Workspace",
        hint: store.state.splitPaneOpen ? "COLLAPSE" : "DOCK SIDE PANE",
        icon: "layout",
        run: () => actions.toggleSplitPane(),
      },
      {
        id: "nav:qr",
        category: "SHARE",
        label: "Open QR Share",
        hint: "LAN HANDOFF",
        icon: "qr",
        run: () => actions.openQRShare(),
      },
      {
        id: "nav:aod",
        category: "VIEW",
        label: "Open Ambient Screensaver",
        hint: "OLED STANDBY",
        icon: "clock",
        run: () => actions.openAOD(),
      },
      {
        id: "nav:theme-studio",
        category: "THEME",
        label: "Open Theme Studio",
        hint: "ACCENTS & CARD",
        icon: "sliders",
        run: () => actions.openThemeStudio(),
      },
      {
        id: "nav:legacy",
        category: "VIEW",
        label: "Open Legacy HUD",
        hint: "/legacy/",
        icon: "legacy",
        run: () => actions.openLegacyHUD(),
      }
    );

    const themes: Array<[string, string]> = [
      ["dark", "Dark"],
      ["light", "Light"],
      ["braun", "Braun"],
      ["field", "Field"],
      ["eink", "E-Ink"],
    ];
    for (const [tid, tLabel] of themes) {
      items.push({
        id: "theme:" + tid,
        category: "THEME",
        label: `Theme: ${tLabel}`,
        hint: tid.toUpperCase(),
        icon: tid === "eink" ? "eink" : tid === "light" || tid === "braun" ? "sun" : "moon",
        run: () => actions.applyTheme(tid),
      });
    }

    const isArmed = Boolean(store.state.armToken);
    items.push(
      isArmed
        ? {
            id: "session:lock",
            category: "SESSION",
            label: "Lock Ops",
            hint: "DISARM",
            icon: "lock",
            run: () => actions.toggleArm(false),
          }
        : {
            id: "session:arm",
            category: "SESSION",
            label: "Arm Ops",
            hint: "INTERLOCK",
            icon: "unlock",
            run: () => actions.toggleArm(true),
          },
      {
        id: "session:reconnect",
        category: "SESSION",
        label: "Reconnect Stream",
        hint: "WS / SSE",
        icon: "sync",
        run: () => actions.reconnectStream(),
      },
      {
        id: "session:soundpack",
        category: "SESSION",
        label: "Toggle Soundpack",
        hint: "SFX",
        icon: "volume",
        run: () => actions.toggleSoundpack(),
      }
    );

    return items;
  };

  const renderList = (): void => {
    const list = getList();
    const inp = getInput();
    if (!list) return;
    const q = (inp ? inp.value : "").trim().toLowerCase();
    const all = buildRegistry();
    filteredItems = q
      ? all.filter(
          (item) =>
            item.label.toLowerCase().includes(q) ||
            item.category.toLowerCase().includes(q) ||
            item.hint.toLowerCase().includes(q)
        )
      : all;

    if (activeIdx >= filteredItems.length) {
      activeIdx = Math.max(0, filteredItems.length - 1);
    }

    list.innerHTML = "";
    if (!filteredItems.length) {
      if (inp) inp.removeAttribute("aria-activedescendant");
      list.appendChild(createEmptyState("No matching commands."));
      return;
    }

    const frag = document.createDocumentFragment();
    for (let i = 0; i < filteredItems.length; i++) {
      const item = filteredItems[i];
      const row = document.createElement("button");
      row.type = "button";
      row.id = `cmd-opt-${i}`;
      row.className = "cmd-palette-row" + (i === activeIdx ? " is-active" : "");
      row.setAttribute("role", "option");
      row.setAttribute("aria-selected", i === activeIdx ? "true" : "false");
      row.dataset.cmdIdx = String(i);

      const left = document.createElement("span");
      left.className = "cmd-palette-row-left";
      left.appendChild(createIcon(item.icon, 16));
      const cat = document.createElement("span");
      cat.className = "tag mono";
      cat.textContent = item.category;
      const lbl = document.createElement("span");
      lbl.className = "cmd-palette-label mono";
      lbl.textContent = item.label;
      left.appendChild(cat);
      left.appendChild(lbl);

      const hint = document.createElement("span");
      hint.className = "mono tiny muted";
      hint.textContent = item.hint;

      row.appendChild(left);
      row.appendChild(hint);

      row.onclick = () => {
        close();
        item.run();
      };
      row.onmouseenter = () => {
        activeIdx = i;
        updateActiveHighlight(false);
      };

      frag.appendChild(row);
    }
    list.appendChild(frag);
    updateActiveHighlight(true);
  };

  const updateActiveHighlight = (scrollIntoView: boolean): void => {
    const list = getList();
    const inp = getInput();
    if (!list) return;
    const rows = list.querySelectorAll<HTMLElement>(".cmd-palette-row");
    for (let i = 0; i < rows.length; i++) {
      const isAct = i === activeIdx;
      rows[i].classList.toggle("is-active", isAct);
      rows[i].setAttribute("aria-selected", isAct ? "true" : "false");
      if (isAct) {
        if (inp && rows[i].id) inp.setAttribute("aria-activedescendant", rows[i].id);
        if (scrollIntoView) rows[i].scrollIntoView({ block: "nearest" });
      }
    }
  };

  const open = (): void => {
    if (!isShellActive()) return;
    const modal = getModal();
    if (!modal) return;
    lastFocused = document.activeElement as HTMLElement | null;
    activeIdx = 0;
    const inp = getInput();
    if (inp) inp.value = "";
    modal.classList.remove("hidden");
    syncBackgroundInert();
    renderList();
    if (inp) inp.focus();
  };

  const close = (): void => {
    const modal = getModal();
    if (!modal || modal.classList.contains("hidden")) return;
    modal.classList.add("hidden");
    syncBackgroundInert();
    if (lastFocused && typeof lastFocused.focus === "function") {
      lastFocused.focus();
    } else {
      const trigger = document.getElementById("btn-cmd-palette");
      if (trigger) trigger.focus();
    }
    lastFocused = null;
  };

  const initListeners = (): void => {
    const trigger = document.getElementById("btn-cmd-palette");
    if (trigger) {
      setBtnContent(trigger, "command", "CMD", true);
      trigger.onclick = () => {
        if (isOpen()) close();
        else open();
      };
    }

    const closeBtn = document.getElementById("btn-cmd-close");
    if (closeBtn) {
      setBtnContent(closeBtn, "close", "ESC");
      closeBtn.onclick = () => close();
    }

    const modal = getModal();
    if (modal) {
      modal.addEventListener("click", (ev) => {
        if (ev.target === modal) close();
      });
    }

    const inp = getInput();
    if (inp) {
      inp.addEventListener("input", () => {
        activeIdx = 0;
        renderList();
      });
      inp.addEventListener("keydown", (ev) => {
        if (ev.key === "ArrowDown") {
          ev.preventDefault();
          if (filteredItems.length > 0) {
            activeIdx = (activeIdx + 1) % filteredItems.length;
            updateActiveHighlight(true);
          }
        } else if (ev.key === "ArrowUp") {
          ev.preventDefault();
          if (filteredItems.length > 0) {
            activeIdx = (activeIdx - 1 + filteredItems.length) % filteredItems.length;
            updateActiveHighlight(true);
          }
        } else if (ev.key === "Enter") {
          ev.preventDefault();
          const chosen = filteredItems[activeIdx];
          if (chosen) {
            close();
            chosen.run();
          }
        } else if (ev.key === "Escape") {
          ev.preventDefault();
          close();
        }
      });
    }

    document.addEventListener("keydown", (ev) => {
      if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "k") {
        if (!isShellActive()) return;
        ev.preventDefault();
        if (isOpen()) close();
        else open();
        return;
      }
      if (ev.key === "Escape" && isOpen()) {
        ev.preventDefault();
        close();
      }
    });
  };

  return {
    open,
    close,
    isOpen,
    initListeners,
  };
}
