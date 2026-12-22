import { CyberdeckClient } from "../runtime/client";
import { AgentTileStatus } from "../runtime/types";
import { createIcon, setBtnContent } from "./icons";
import { nativeVibrate } from "./native-bridge";
import { AppStore, SplitPaneMode, SplitPaneWidth } from "./store";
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
  onResetArmUI(): void;
}

function copyTextWithFallback(text: string): void {
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).catch(() => {});
    return;
  }
  try {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    document.execCommand("copy");
    document.body.removeChild(ta);
  } catch (_e) {}
}

function sortAgentsForTriage(tiles: Record<string, AgentTileStatus>): AgentTileStatus[] {
  const rank = (st: string): number => {
    const low = String(st || "").toLowerCase();
    if (low === "blocked" || low === "error") return 0;
    if (low === "running") return 1;
    if (low === "idle") return 2;
    return 3;
  };
  return Object.values(tiles || {}).sort((a, b) => rank(a.state) - rank(b.state));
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
    const padWrap = document.createElement("div");
    padWrap.className = "touchpad-surface-row";

    const pad = document.createElement("div");
    pad.id = "split-touchpad-surface";
    pad.className = "touchpad-box split-touchpad-box";
    const cross = document.createElement("div");
    cross.className = "crimson-dot";
    cross.setAttribute("aria-hidden", "true");
    const hint = document.createElement("span");
    hint.textContent = store.state.capabilities.input?.available
      ? `DRAG // TAP CLICK (${store.state.touchpadSens}x)`
      : "INPUT OFFLINE (SEE --doctor)";
    pad.appendChild(cross);
    pad.appendChild(hint);

    let lx = 0;
    let ly = 0;
    let down = false;
    let downAt = 0;
    let totalMove = 0;
    let pendingDx = 0;
    let pendingDy = 0;
    let moveRAF: number | null = null;

    const flushMove = () => {
      if (moveRAF !== null) {
        window.cancelAnimationFrame(moveRAF);
        moveRAF = null;
      }
      if (pendingDx || pendingDy) {
        const dx = pendingDx;
        const dy = pendingDy;
        pendingDx = 0;
        pendingDy = 0;
        client.sendCommand("input.pointer", "", { kind: "move", dx, dy });
      }
    };

    pad.onpointerdown = (ev) => {
      down = true;
      lx = ev.clientX;
      ly = ev.clientY;
      downAt = Date.now();
      totalMove = 0;
      pendingDx = 0;
      pendingDy = 0;
      try {
        pad.setPointerCapture(ev.pointerId);
      } catch (_e) {}
    };
    pad.onpointermove = (ev) => {
      if (!down) return;
      const rawDx = ev.clientX - lx;
      const rawDy = ev.clientY - ly;
      totalMove += Math.abs(rawDx) + Math.abs(rawDy);
      const sens = store.state.touchpadSens;
      const dx = Math.round(rawDx * sens);
      const dy = Math.round(rawDy * sens);
      lx = ev.clientX;
      ly = ev.clientY;
      if (dx || dy) {
        pendingDx += dx;
        pendingDy += dy;
        if (moveRAF === null) {
          moveRAF = window.requestAnimationFrame(flushMove);
        }
      }
    };
    const release = () => {
      flushMove();
      if (down && totalMove < 6 && Date.now() - downAt < 260) {
        client.sendCommand("input.pointer", "", { kind: "click", button: "left" });
      }
      down = false;
    };
    pad.onpointerup = release;
    pad.onpointercancel = () => {
      flushMove();
      down = false;
    };

    const scrollStrip = document.createElement("div");
    scrollStrip.className = "scroll-strip mono tiny";
    scrollStrip.textContent = "SCR";
    let sy = 0;
    let sDown = false;
    let pendingScrollDy = 0;
    let scrollRAF: number | null = null;
    const flushScroll = () => {
      if (scrollRAF !== null) {
        window.cancelAnimationFrame(scrollRAF);
        scrollRAF = null;
      }
      if (pendingScrollDy !== 0) {
        const dy = pendingScrollDy;
        pendingScrollDy = 0;
        client.sendCommand("input.pointer", "", { kind: "scroll", dx: 0, dy });
      }
    };
    scrollStrip.onpointerdown = (ev) => {
      sDown = true;
      sy = ev.clientY;
      pendingScrollDy = 0;
      try {
        scrollStrip.setPointerCapture(ev.pointerId);
      } catch (_e) {}
    };
    scrollStrip.onpointermove = (ev) => {
      if (!sDown) return;
      const dy = Math.round((ev.clientY - sy) / 8);
      if (dy !== 0) {
        sy = ev.clientY;
        pendingScrollDy += dy;
        if (scrollRAF === null) {
          scrollRAF = window.requestAnimationFrame(flushScroll);
        }
      }
    };
    const endScroll = () => {
      flushScroll();
      sDown = false;
    };
    scrollStrip.onpointerup = endScroll;
    scrollStrip.onpointercancel = endScroll;
    scrollStrip.onwheel = (ev) => {
      ev.preventDefault();
      pendingScrollDy += ev.deltaY > 0 ? -3 : 3;
      if (scrollRAF === null) {
        scrollRAF = window.requestAnimationFrame(flushScroll);
      }
    };

    padWrap.appendChild(pad);
    padWrap.appendChild(scrollStrip);
    host.appendChild(padWrap);

    const clicks = document.createElement("div");
    clicks.className = "media-controls";
    for (const [btnName, lblText] of [
      ["left", "LEFT"],
      ["middle", "MID"],
      ["right", "RIGHT"],
    ] as Array<[string, string]>) {
      const cb = document.createElement("button");
      cb.type = "button";
      cb.className = "btn btn-pill btn-rect";
      cb.textContent = lblText;
      cb.onclick = () => {
        nativeVibrate(10);
        client.sendCommand("input.pointer", "", { kind: "click", button: btnName });
      };
      clicks.appendChild(cb);
    }
    const sensBtn = document.createElement("button");
    sensBtn.type = "button";
    sensBtn.className = "btn btn-pill";
    sensBtn.textContent = `${store.state.touchpadSens}X`;
    sensBtn.onclick = () => {
      const opts = [1, 1.5, 2.5];
      const idx = (opts.indexOf(store.state.touchpadSens) + 1) % opts.length;
      store.state.touchpadSens = opts[idx];
      sensBtn.textContent = `${store.state.touchpadSens}X`;
      hint.textContent = store.state.capabilities.input?.available
        ? `DRAG // TAP CLICK (${store.state.touchpadSens}x)`
        : "INPUT OFFLINE (SEE --doctor)";
    };
    clicks.appendChild(sensBtn);
    host.appendChild(clicks);

    const kbRow = document.createElement("div");
    kbRow.className = "fader-row";
    const kbInp = document.createElement("input");
    kbInp.id = "split-kb-draft-input";
    kbInp.className = "input mono";
    kbInp.placeholder = "Type text to host...";
    kbInp.value = store.state.drafts.kb;
    kbInp.setAttribute("aria-label", "Split-pane remote keyboard text");
    kbInp.oninput = () => {
      store.state.drafts.kb = kbInp.value;
    };
    const kbSend = document.createElement("button");
    kbSend.type = "button";
    kbSend.className = "btn btn-pill";
    kbSend.textContent = "TYPE";
    const submitKb = () => {
      if (!kbInp.value) return;
      client.sendCommand("input.keyboard", "", { text: kbInp.value }, (err) => {
        if (err) {
          showToast("Type failed: " + err.message, "error");
          return;
        }
        store.state.drafts.kb = "";
        kbInp.value = "";
      });
    };
    kbSend.onclick = submitKb;
    kbInp.onkeydown = (ev) => {
      if (ev.key === "Enter") submitKb();
    };
    kbRow.appendChild(kbInp);
    kbRow.appendChild(kbSend);
    host.appendChild(kbRow);

    const clipBox = document.createElement("div");
    clipBox.className = "clip-sync-box";
    const clipInp = document.createElement("input");
    clipInp.id = "split-clip-draft-input";
    clipInp.className = "input mono";
    clipInp.placeholder = "Clipboard sync buffer...";
    clipInp.value = store.state.drafts.clip;
    clipInp.setAttribute("aria-label", "Split-pane clipboard sync buffer");
    clipInp.oninput = () => {
      store.state.drafts.clip = clipInp.value;
    };
    const clipBtns = document.createElement("div");
    clipBtns.className = "media-controls";
    const pullBtn = document.createElement("button");
    pullBtn.type = "button";
    pullBtn.className = "btn btn-pill btn-rect";
    pullBtn.textContent = "PULL CLIP";
    pullBtn.onclick = () => {
      client.sendCommand("clipboard.read", "", {}, (err, res) => {
        if (err) {
          showToast("Clipboard read failed: " + err.message, "error");
          return;
        }
        const txt = res && typeof res.text === "string" ? res.text : "";
        store.state.drafts.clip = txt;
        clipInp.value = txt;
        copyTextWithFallback(txt);
        showToast("Host clipboard pulled", "ok");
      });
    };
    const pushBtn = document.createElement("button");
    pushBtn.type = "button";
    pushBtn.className = "btn btn-pill btn-rect";
    pushBtn.textContent = "PUSH CLIP";
    pushBtn.onclick = () => {
      if (!clipInp.value) {
        showToast("Enter text to push to host clipboard", "error");
        return;
      }
      client.sendCommand("clipboard.write", "", { text: clipInp.value }, (err) => {
        if (err) {
          showToast("Clipboard write failed: " + err.message, "error");
          return;
        }
        showToast("Pushed to host clipboard", "ok");
      });
    };
    clipBtns.appendChild(pullBtn);
    clipBtns.appendChild(pushBtn);
    clipBox.appendChild(clipInp);
    clipBox.appendChild(clipBtns);
    host.appendChild(clipBox);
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
    out.textContent =
      store.state.ptyBuffer || "Switch LOCKED -> ARMED (top bar), then CONNECT PTY.\n";
    wrap.appendChild(chrome);
    wrap.appendChild(out);

    const row = document.createElement("div");
    row.className = "fader-row";
    const inp = document.createElement("input");
    inp.id = "split-pty-cmd-input";
    inp.className = "input mono";
    inp.placeholder = "command...";
    inp.value = store.state.drafts.cmd;
    inp.setAttribute("aria-label", "Split-pane terminal command");
    inp.oninput = () => {
      store.state.drafts.cmd = inp.value;
    };
    inp.onkeydown = (ev) => {
      const activeWs = store.state.ptyWS;
      if (ev.key === "Enter" && activeWs && activeWs.readyState === 1) {
        activeWs.send(JSON.stringify({ type: "pty.data", data: inp.value + "\n" }));
        store.state.drafts.cmd = "";
        inp.value = "";
      }
    };

    const conn = document.createElement("button");
    conn.id = "split-pty-conn-btn";
    conn.type = "button";
    conn.className = "btn btn-crimson btn-pill";
    conn.textContent = connected ? "DISCONNECT" : "CONNECT PTY";
    conn.onclick = () => {
      nativeVibrate(15);
      if (store.state.ptyWS && store.state.ptyWS.readyState !== 2 && store.state.ptyWS.readyState !== 3) {
        try {
          store.state.ptyWS.close();
        } catch (_e) {}
        store.state.ptyWS = null;
        renderPane();
        return;
      }
      if (!store.state.armToken) {
        out.textContent += "[ERROR] Switch LOCKED -> ARMED first.\n";
        return;
      }
      conn.disabled = true;
      client.requestJSON("POST", "/api/v1/interlock/arm", { scope: "terminal:pty" }, (err, _st, data) => {
        conn.disabled = false;
        deps.onResetArmUI();
        if (err || !data || !data.armToken) {
          const msg = err ? err.message : "terminal:pty arm denied";
          out.textContent += "[ERROR] " + msg + "\n";
          showToast("PTY connect failed: " + msg, "error");
          return;
        }
        const proto = window.location.protocol === "https:" ? "wss://" : "ws://";
        const url =
          proto +
          window.location.host +
          "/api/v1/pty/ws?token=" +
          encodeURIComponent(client.getToken()) +
          "&armToken=" +
          encodeURIComponent(String(data.armToken));
        const ws = new WebSocket(url);
        store.state.ptyWS = ws;
        ws.onmessage = (ev) => {
          try {
            const msg = JSON.parse(String(ev.data));
            if (msg.type === "pty.data") {
              store.state.ptyBuffer = (store.state.ptyBuffer + String(msg.payload)).slice(-8000);
              const curOut = document.getElementById("split-pty-out");
              if (curOut) {
                curOut.textContent = store.state.ptyBuffer;
                curOut.scrollTop = curOut.scrollHeight;
              }
            }
          } catch (_e) {}
        };
        ws.onerror = () => {
          out.textContent += "[ERROR] PTY WebSocket connection failed.\n";
        };
        ws.onclose = () => {
          if (store.state.ptyWS === ws) store.state.ptyWS = null;
          if (store.state.splitPaneOpen && store.state.splitPaneMode === "terminal") {
            renderPane();
          }
        };
        renderPane();
      });
    };

    row.appendChild(inp);
    row.appendChild(conn);
    host.appendChild(wrap);
    host.appendChild(row);
  };

  const renderFleetBody = (host: HTMLElement): void => {
    const lanes = sortAgentsForTriage(store.state.agentTiles);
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
      copyBtn.onclick = () => {
        const resume = `[Agent] ${a.agentName || a.tileId} (${a.state}) | Repo: ${a.repo || "local"}@${a.branch || "HEAD"} | Tool: ${a.currentTool || "-"} | Last: ${a.message || ""}`;
        copyTextWithFallback(resume);
        showToast("Copied resume context", "ok");
      };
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
    const submitNote = () => {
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
      for (const [m, label] of modes) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn btn-pill split-mode-btn" + (store.state.splitPaneMode === m ? " btn-crimson" : "");
        b.textContent = label;
        b.setAttribute("aria-pressed", store.state.splitPaneMode === m ? "true" : "false");
        b.onclick = () => setMode(m);
        modeBar.appendChild(b);
      }
    }

    if (!body) return;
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
