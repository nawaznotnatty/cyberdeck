import { CyberdeckClient } from "../runtime/client";
import { createIcon, setBtnContent } from "./icons";
import { nativeVibrate } from "./native-bridge";
import { AppStore, SplitPaneMode, SplitPaneWidth } from "./store";
import { copyAgentResumeContext, sortAgentLanes } from "./tiles/agent-tile";
import { mountTouchpadControls } from "./tiles/input-tiles";
import { createEmptyState, showToast } from "./ui";

export interface SplitPaneController {
  open(): void;
  close(): void;
  toggle(): void;
  isOpen(): boolean;
  setMode(mode: SplitPaneMode): void;
  setWidth(width: SplitPaneWidth): void;
  refreshIfOpen(): void;
  initListeners(): void;
}

export interface SplitPaneDeps {
  connectPty(out: HTMLElement, conn: HTMLButtonElement): void;
  disconnectPty(): void;
}

export function createSplitPaneController(
  store: AppStore,
  client: CyberdeckClient,
  deps: SplitPaneDeps
): SplitPaneController {
  const getAside = (): HTMLElement | null => document.getElementById("split-pane-aside");
  const getShell = (): HTMLElement | null => document.getElementById("workspace-shell");

  const isOpen = (): boolean => store.state.splitPaneOpen;

  const syncShellState = (): void => {
    const aside = getAside();
    const shell = getShell();
    const btn = document.getElementById("btn-split-pane");
    const open = store.state.splitPaneOpen;
    const wide = store.state.splitPaneWidth === "wide";

    if (aside) {
      aside.classList.toggle("hidden", !open);
      aside.classList.toggle("is-wide", wide);
    }
    if (shell) {
      shell.classList.toggle("is-split-open", open);
      shell.classList.toggle("is-split-wide", open && wide);
    }
    if (btn) {
      btn.setAttribute("aria-pressed", open ? "true" : "false");
      btn.classList.toggle("btn-inverted", open);
    }
  };

  const renderTouchpadBody = (host: HTMLElement): void => {
    mountTouchpadControls(host, {
      padId: "split-touchpad-surface",
      padClassName: "touchpad-box split-touchpad-box",
      kbInputId: "split-kb-draft-input",
      kbAriaLabel: "Split-pane remote keyboard text",
      clipInputId: "split-clip-draft-input",
      clipAriaLabel: "Split-pane clipboard sync buffer",
      includeHotkeys: false,
      inputAvailable: Boolean(store.state.capabilities.input?.available),
      getSens: () => store.state.touchpadSens,
      setSens: (next) => {
        store.state.touchpadSens = next;
      },
      getDraft: (key) => store.state.drafts[key],
      setDraft: (key, value) => {
        store.state.drafts[key] = value;
      },
      sendCommand: (action, target, params, cb) => client.sendCommand(action, target, params, cb),
      showToast: (msg, kind) => showToast(msg, kind),
      vibrate: (ms) => nativeVibrate(ms),
    });
  };

  const renderTerminalBody = (host: HTMLElement): void => {
    const connected = Boolean(
      store.state.ptyWS && store.state.ptyWS.readyState !== 2 && store.state.ptyWS.readyState !== 3
    );

    const wrap = document.createElement("div");
    wrap.className = "pty-shell-wrap";
    const chrome = document.createElement("div");
    chrome.className = "pty-chrome";
    const cLeft = document.createElement("span");
    cLeft.className = "pty-chrome-left";
    const cDot = document.createElement("span");
    cDot.className = "live-dot" + (connected ? " pulse" : " idle");
    const cTxt = document.createElement("span");
    cTxt.textContent = connected ? "PTY // CONNECTED" : "PTY // STANDBY";
    cLeft.appendChild(cDot);
    cLeft.appendChild(cTxt);
    chrome.appendChild(cLeft);
    chrome.appendChild(createIcon("terminal", 14));

    const out = document.createElement("pre");
    out.id = "split-pty-out";
    out.className = "pty-out split-pty-out";
    out.setAttribute("role", "log");
    out.setAttribute("aria-live", "polite");
    out.textContent =
      store.state.ptyBuffer || "Switch LOCKED -> ARMED (top bar), then CONNECT PTY.\n";
    wrap.appendChild(chrome);
    wrap.appendChild(out);

    const isArmed = Boolean(store.state.armToken);
    const row = document.createElement("div");
    row.className = "fader-row";
    const inp = document.createElement("input");
    inp.id = "split-pty-cmd-input";
    inp.className = "input mono";
    inp.placeholder = connected ? "command..." : "ARM & CONNECT PTY to run commands...";
    inp.value = store.state.drafts.cmd;
    inp.disabled = !connected;
    inp.setAttribute("aria-label", "Split-pane terminal command");
    inp.oninput = () => {
      store.state.drafts.cmd = inp.value;
    };
    const sendLine = (): void => {
      const activeWs = store.state.ptyWS;
      if (activeWs && activeWs.readyState === 1) {
        try {
          activeWs.send(JSON.stringify({ type: "pty.data", data: inp.value + "\n" }));
          store.state.drafts.cmd = "";
          inp.value = "";
        } catch (_e) {
          showToast("PTY send failed", "error");
        }
      }
    };
    inp.onkeydown = (ev) => {
      if (ev.key === "Enter" && connected) sendLine();
    };

    const conn = document.createElement("button");
    conn.id = "split-pty-conn-btn";
    conn.type = "button";
    conn.className = "btn btn-pill" + (connected || isArmed ? " btn-crimson" : "");
    conn.disabled = !connected && !isArmed;
    conn.textContent = connected ? "DISCONNECT" : isArmed ? "CONNECT PTY" : "LOCKED — ARM";
    conn.onclick = () => {
      nativeVibrate(15);
      if (connected) {
        deps.disconnectPty();
        return;
      }
      deps.connectPty(out, conn);
    };

    const acts = document.createElement("div");
    acts.className = "pty-actions-row";
    const sendBtn = document.createElement("button");
    sendBtn.type = "button";
    sendBtn.className = "btn btn-pill";
    sendBtn.textContent = "SEND";
    sendBtn.disabled = !connected;
    sendBtn.onclick = sendLine;

    const ctrlCBtn = document.createElement("button");
    ctrlCBtn.type = "button";
    ctrlCBtn.className = "btn btn-pill";
    ctrlCBtn.textContent = "CTRL+C";
    ctrlCBtn.disabled = !connected;
    ctrlCBtn.onclick = () => {
      const activeWs = store.state.ptyWS;
      if (activeWs && activeWs.readyState === 1) {
        try {
          activeWs.send(JSON.stringify({ type: "pty.data", data: "\x03" }));
        } catch (_e) {}
      }
    };

    const clrBtn = document.createElement("button");
    clrBtn.type = "button";
    clrBtn.className = "btn btn-pill";
    clrBtn.textContent = "CLEAR";
    clrBtn.onclick = () => {
      store.state.ptyBuffer = "";
      out.textContent = "";
    };
    acts.appendChild(sendBtn);
    acts.appendChild(ctrlCBtn);
    acts.appendChild(clrBtn);

    row.appendChild(inp);
    row.appendChild(conn);
    host.appendChild(wrap);
    host.appendChild(row);
    host.appendChild(acts);
  };

  const renderFleetBody = (host: HTMLElement): void => {
    const lanes = sortAgentLanes(Object.values(store.state.agentTiles || {}));
    if (!lanes.length) {
      host.appendChild(createEmptyState("No active AI agent lanes reporting."));
      return;
    }
    const list = document.createElement("div");
    list.className = "fleet-lanes-list split-fleet-list";
    for (const a of lanes) {
      const stLow = String(a.state || "idle").toLowerCase();
      const isHot = stLow === "blocked" || stLow === "error";
      const row = document.createElement("div");
      row.className = "fleet-lane-row" + (isHot ? " is-hot" : "");

      const head = document.createElement("div");
      head.className = "fleet-lane-head mono tiny";
      const left = document.createElement("span");
      left.className = "list-row-left";
      const dot = document.createElement("span");
      dot.className = "live-dot" + (isHot || stLow === "running" ? " pulse" : " idle");
      const nm = document.createElement("strong");
      nm.textContent = String(a.agentName || a.tileId).toUpperCase();
      left.appendChild(dot);
      left.appendChild(nm);

      const badge = document.createElement("span");
      badge.className = "tag mono" + (isHot ? " tag-accent" : "");
      badge.textContent = `${stLow.toUpperCase()} ${Math.round(a.progress || 0)}%`;
      head.appendChild(left);
      head.appendChild(badge);
      row.appendChild(head);

      const msg = document.createElement("div");
      msg.className = "mono tiny muted";
      msg.textContent = a.message || (a.branch ? `${a.repo || ""}@${a.branch}` : "");
      if (msg.textContent) row.appendChild(msg);

      const copyBtn = document.createElement("button");
      copyBtn.type = "button";
      copyBtn.className = "btn btn-pill split-resume-btn";
      setBtnContent(copyBtn, "copy", "RESUME");
      copyBtn.onclick = () => copyAgentResumeContext(a, showToast);
      row.appendChild(copyBtn);
      list.appendChild(row);
    }
    host.appendChild(list);
  };

  const renderNotesBody = (host: HTMLElement): void => {
    const form = document.createElement("div");
    form.className = "fader-row";
    const inp = document.createElement("input");
    inp.id = "split-note-draft-input";
    inp.className = "input mono";
    inp.placeholder = "Quick note...";
    inp.value = store.state.drafts.note;
    inp.setAttribute("aria-label", "Split-pane quick note");
    inp.oninput = () => {
      store.state.drafts.note = inp.value;
    };
    const save = document.createElement("button");
    save.type = "button";
    save.className = "btn btn-pill";
    setBtnContent(save, "plus", "ADD");
    const submitNote = (): void => {
      const text = inp.value.trim();
      if (!text) {
        inp.setAttribute("aria-invalid", "true");
        inp.focus();
        return;
      }
      inp.removeAttribute("aria-invalid");
      save.disabled = true;
      client.sendCommand("note.create", "", { text }, (err) => {
        save.disabled = false;
        if (err) {
          showToast("Note failed: " + err.message, "error");
          return;
        }
        store.state.drafts.note = "";
        inp.value = "";
        showToast("Note saved", "ok");
      });
    };
    save.onclick = submitNote;
    inp.onkeydown = (ev) => {
      if (ev.key === "Enter") submitNote();
    };
    form.appendChild(inp);
    form.appendChild(save);
    host.appendChild(form);

    const list = document.createElement("div");
    list.className = "list-tight split-notes-list";
    if (!store.state.notes.length) {
      list.appendChild(createEmptyState("No notes yet — add one above."));
    } else {
      for (const n of store.state.notes.slice(0, 10)) {
        const r = document.createElement("div");
        r.className = "list-row";
        const left = document.createElement("span");
        left.className = "list-row-left";
        const d = document.createElement("span");
        d.className = "list-dot muted-dot";
        d.setAttribute("aria-hidden", "true");
        const txt = document.createElement("span");
        txt.className = "list-row-name";
        txt.textContent = n.text;
        left.appendChild(d);
        left.appendChild(txt);
        r.appendChild(left);
        list.appendChild(r);
      }
    }
    host.appendChild(list);
  };

  const renderPane = (): void => {
    syncShellState();
    const aside = getAside();
    if (!aside || !store.state.splitPaneOpen) return;

    const modeBar = document.getElementById("split-pane-modes");
    const widthBtn = document.getElementById("btn-split-width");
    const body = document.getElementById("split-pane-body");

    if (widthBtn) {
      widthBtn.textContent = store.state.splitPaneWidth === "wide" ? "COMPACT" : "WIDE";
    }

    if (modeBar) {
      modeBar.innerHTML = "";
      const modes: Array<[SplitPaneMode, string]> = [
        ["touchpad", "TOUCHPAD"],
        ["terminal", "TERMINAL"],
        ["fleet", "FLEET"],
        ["notes", "NOTES"],
      ];
      for (let i = 0; i < modes.length; i++) {
        const [m, label] = modes[i];
        const isAct = store.state.splitPaneMode === m;
        const b = document.createElement("button");
        b.type = "button";
        b.id = `split-tab-${m}`;
        b.className = "btn btn-pill split-mode-btn" + (isAct ? " btn-inverted" : "");
        b.textContent = label;
        b.setAttribute("role", "tab");
        b.setAttribute("aria-selected", isAct ? "true" : "false");
        b.setAttribute("aria-controls", "split-pane-body");
        b.tabIndex = isAct ? 0 : -1;
        b.onclick = () => setMode(m);
        b.onkeydown = (ev) => {
          if (ev.key === "ArrowRight" || ev.key === "ArrowLeft") {
            ev.preventDefault();
            const nextIdx = (i + (ev.key === "ArrowRight" ? 1 : -1) + modes.length) % modes.length;
            setMode(modes[nextIdx][0]);
            const nextBtn = document.getElementById(`split-tab-${modes[nextIdx][0]}`);
            if (nextBtn) nextBtn.focus();
          }
        };
        modeBar.appendChild(b);
      }
    }

    if (!body) return;
    body.setAttribute("role", "tabpanel");
    body.setAttribute("aria-labelledby", `split-tab-${store.state.splitPaneMode}`);
    body.innerHTML = "";
    switch (store.state.splitPaneMode) {
      case "touchpad":
        renderTouchpadBody(body);
        break;
      case "terminal":
        renderTerminalBody(body);
        break;
      case "fleet":
        renderFleetBody(body);
        break;
      case "notes":
        renderNotesBody(body);
        break;
    }
  };

  const open = (): void => {
    store.state.splitPaneOpen = true;
    renderPane();
  };

  const close = (): void => {
    store.state.splitPaneOpen = false;
    syncShellState();
  };

  const toggle = (): void => {
    if (store.state.splitPaneOpen) close();
    else open();
  };

  const setMode = (mode: SplitPaneMode): void => {
    store.state.splitPaneMode = mode;
    if (!store.state.splitPaneOpen) store.state.splitPaneOpen = true;
    renderPane();
  };

  const setWidth = (width: SplitPaneWidth): void => {
    store.state.splitPaneWidth = width;
    renderPane();
  };

  const refreshIfOpen = (): void => {
    if (store.state.splitPaneOpen) {
      renderPane();
    }
  };

  const initListeners = (): void => {
    const topBtn = document.getElementById("btn-split-pane");
    if (topBtn) {
      topBtn.innerHTML = "";
      topBtn.appendChild(createIcon("layout", 18));
      topBtn.onclick = () => {
        nativeVibrate(12);
        toggle();
      };
    }

    const collapseBtn = document.getElementById("btn-split-collapse");
    if (collapseBtn) {
      setBtnContent(collapseBtn, "close", "COLLAPSE");
      collapseBtn.onclick = () => close();
    }

    const widthBtn = document.getElementById("btn-split-width");
    if (widthBtn) {
      widthBtn.onclick = () => {
        setWidth(store.state.splitPaneWidth === "wide" ? "compact" : "wide");
      };
    }

    syncShellState();
  };

  return {
    open,
    close,
    toggle,
    isOpen,
    setMode,
    setWidth,
    refreshIfOpen,
    initListeners,
  };
}
