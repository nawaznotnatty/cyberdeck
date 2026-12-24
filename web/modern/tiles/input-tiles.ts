import { MultiSpanWidget } from "../../runtime/types";
import { createIcon } from "../icons";
import { copyTextToClipboard } from "../ui";
import { TileContext, TileRenderer } from "./context";

export interface TouchpadControlsOptions {
  padId?: string;
  padClassName?: string;
  kbInputId: string;
  kbAriaLabel: string;
  clipInputId: string;
  clipAriaLabel: string;
  includeHotkeys: boolean;
  inputAvailable: boolean;
  getSens(): number;
  setSens(next: number): void;
  getDraft(key: "kb" | "clip"): string;
  setDraft(key: "kb" | "clip", value: string): void;
  sendCommand(
    action: string,
    target: string,
    params?: Record<string, unknown>,
    cb?: (err: Error | null, data: any) => void
  ): void;
  showToast(message: string, kind?: "info" | "error" | "ok"): void;
  vibrate(ms?: number): void;
}

export function mountTouchpadControls(host: HTMLElement, opts: TouchpadControlsOptions): void {
  const padWrap = document.createElement("div");
  padWrap.className = "touchpad-surface-row";
  const pad = document.createElement("div");
  if (opts.padId) pad.id = opts.padId;
  pad.className = opts.padClassName || "touchpad-box";
  pad.setAttribute("role", "application");
  pad.setAttribute("aria-label", "Remote touchpad gesture surface. Drag to move pointer, tap to click.");
  pad.tabIndex = 0;
  const cross = document.createElement("div");
  cross.className = "crimson-dot";
  cross.setAttribute("aria-hidden", "true");
  const hint = document.createElement("span");
  const renderHint = (): void => {
    hint.textContent = opts.inputAvailable
      ? `DRAG // TAP CLICK (${opts.getSens()}x)`
      : "INPUT OFFLINE (SEE --doctor)";
  };
  renderHint();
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

  const flushMove = (): void => {
    if (moveRAF !== null) {
      window.cancelAnimationFrame(moveRAF);
      moveRAF = null;
    }
    if (pendingDx || pendingDy) {
      const dx = pendingDx;
      const dy = pendingDy;
      pendingDx = 0;
      pendingDy = 0;
      opts.sendCommand("input.pointer", "", { kind: "move", dx, dy });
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
    const sens = opts.getSens();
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
  pad.onpointerup = () => {
    flushMove();
    if (down && totalMove < 6 && Date.now() - downAt < 260) {
      opts.sendCommand("input.pointer", "", { kind: "click", button: "left" });
    }
    down = false;
  };
  pad.onpointercancel = () => {
    flushMove();
    down = false;
  };

  const scrollStrip = document.createElement("div");
  scrollStrip.className = "scroll-strip mono tiny";
  scrollStrip.textContent = "SCR";
  scrollStrip.title = "Drag vertically to scroll";
  scrollStrip.setAttribute("role", "slider");
  scrollStrip.setAttribute("aria-orientation", "vertical");
  scrollStrip.setAttribute("aria-label", "Vertical scroll strip");
  scrollStrip.setAttribute("aria-valuenow", "0");
  scrollStrip.tabIndex = 0;
  let sy = 0;
  let sDown = false;
  let pendingScrollDy = 0;
  let scrollRAF: number | null = null;

  const flushScroll = (): void => {
    if (scrollRAF !== null) {
      window.cancelAnimationFrame(scrollRAF);
      scrollRAF = null;
    }
    if (pendingScrollDy !== 0) {
      const dy = pendingScrollDy;
      pendingScrollDy = 0;
      opts.sendCommand("input.pointer", "", { kind: "scroll", dx: 0, dy });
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
  const endScroll = (): void => {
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
      opts.vibrate(10);
      opts.sendCommand("input.pointer", "", { kind: "click", button: btnName });
    };
    clicks.appendChild(cb);
  }
  const sensBtn = document.createElement("button");
  sensBtn.type = "button";
  sensBtn.className = "btn btn-pill";
  sensBtn.textContent = `${opts.getSens()}X`;
  sensBtn.title = "Cycle pointer sensitivity";
  sensBtn.onclick = () => {
    const steps = [1, 1.5, 2.5];
    const idx = (steps.indexOf(opts.getSens()) + 1) % steps.length;
    const nextSens = steps[idx];
    opts.setSens(nextSens);
    sensBtn.textContent = `${nextSens}X`;
    renderHint();
  };
  clicks.appendChild(sensBtn);
  host.appendChild(clicks);

  if (opts.includeHotkeys) {
    const hotkeysRow = document.createElement("div");
    hotkeysRow.className = "hotkey-row";
    const hkFrag = document.createDocumentFragment();
    for (const [keyCode, label] of [
      ["Escape", "ESC"],
      ["Tab", "TAB"],
      ["Return", "ENTER"],
      ["BackSpace", "BKSP"],
      ["Ctrl+c", "C-C"],
      ["Ctrl+v", "C-V"],
      ["Alt+Tab", "A-TAB"],
      ["Super_L", "SUPER"],
    ] as Array<[string, string]>) {
      const hb = document.createElement("button");
      hb.type = "button";
      hb.className = "btn btn-hotkey";
      hb.textContent = label;
      hb.onclick = () => {
        opts.vibrate(10);
        opts.sendCommand("input.keyboard", "", { key: keyCode }, (err) => {
          if (err) opts.showToast("Key failed: " + err.message, "error");
        });
      };
      hkFrag.appendChild(hb);
    }
    hotkeysRow.appendChild(hkFrag);
    host.appendChild(hotkeysRow);
  }

  const drawerToggleRow = document.createElement("div");
  drawerToggleRow.className = "touchpad-drawer-toggles";
  const kbToggle = document.createElement("button");
  kbToggle.type = "button";
  kbToggle.className = "btn btn-pill";
  kbToggle.setAttribute("aria-expanded", "false");
  kbToggle.textContent = "KEYBOARD";
  const clipToggle = document.createElement("button");
  clipToggle.type = "button";
  clipToggle.className = "btn btn-pill";
  clipToggle.setAttribute("aria-expanded", "false");
  clipToggle.textContent = "CLIPBOARD";
  drawerToggleRow.appendChild(kbToggle);
  drawerToggleRow.appendChild(clipToggle);
  host.appendChild(drawerToggleRow);

  const kbRow = document.createElement("div");
  kbRow.className = "fader-row hidden";
  const kbInp = document.createElement("input");
  kbInp.id = opts.kbInputId;
  kbInp.className = "input mono";
  kbInp.placeholder = "Type text to host...";
  kbInp.value = opts.getDraft("kb");
  kbInp.setAttribute("aria-label", opts.kbAriaLabel);
  kbInp.oninput = () => {
    opts.setDraft("kb", kbInp.value);
  };
  const kbSend = document.createElement("button");
  kbSend.type = "button";
  kbSend.className = "btn btn-pill";
  kbSend.textContent = "TYPE";
  const submitKb = (): void => {
    if (!kbInp.value) return;
    opts.sendCommand("input.keyboard", "", { text: kbInp.value }, (err) => {
      if (err) {
        opts.showToast("Type failed: " + err.message, "error");
        return;
      }
      opts.setDraft("kb", "");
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
  clipBox.className = "clip-sync-box hidden";
  const clipInp = document.createElement("input");
  clipInp.id = opts.clipInputId;
  clipInp.className = "input mono";
  clipInp.placeholder = "Clipboard sync buffer...";
  clipInp.value = opts.getDraft("clip");
  clipInp.setAttribute("aria-label", opts.clipAriaLabel);
  clipInp.oninput = () => {
    opts.setDraft("clip", clipInp.value);
  };
  const clipBtns = document.createElement("div");
  clipBtns.className = "media-controls";
  const readClipBtn = document.createElement("button");
  readClipBtn.type = "button";
  readClipBtn.className = "btn btn-pill btn-rect";
  readClipBtn.textContent = "PULL CLIP";
  readClipBtn.onclick = () => {
    opts.sendCommand("clipboard.read", "", {}, (err, res) => {
      if (err) {
        opts.showToast("Clipboard read failed: " + err.message, "error");
        return;
      }
      const txt = res && typeof res.text === "string" ? res.text : "";
      opts.setDraft("clip", txt);
      clipInp.value = txt;
      copyTextToClipboard(txt);
      opts.showToast(
        res && res.truncated ? "Host clipboard pulled (truncated 64KB)" : "Host clipboard pulled",
        "ok"
      );
    });
  };
  const writeClipBtn = document.createElement("button");
  writeClipBtn.type = "button";
  writeClipBtn.className = "btn btn-pill btn-rect";
  writeClipBtn.textContent = "PUSH CLIP";
  writeClipBtn.onclick = () => {
    const textToPush = clipInp.value;
    if (!textToPush) {
      opts.showToast("Enter text to push to host clipboard", "error");
      return;
    }
    opts.sendCommand("clipboard.write", "", { text: textToPush }, (err) => {
      if (err) {
        opts.showToast("Clipboard write failed: " + err.message, "error");
        return;
      }
      opts.showToast("Pushed to host clipboard", "ok");
    });
  };
  clipBtns.appendChild(readClipBtn);
  clipBtns.appendChild(writeClipBtn);
  clipBox.appendChild(clipInp);
  clipBox.appendChild(clipBtns);
  host.appendChild(clipBox);

  kbToggle.onclick = () => {
    const open = kbRow.classList.contains("hidden");
    kbRow.classList.toggle("hidden", !open);
    kbToggle.setAttribute("aria-expanded", open ? "true" : "false");
    kbToggle.classList.toggle("btn-inverted", open);
    if (open) kbInp.focus();
  };
  clipToggle.onclick = () => {
    const open = clipBox.classList.contains("hidden");
    clipBox.classList.toggle("hidden", !open);
    clipToggle.setAttribute("aria-expanded", open ? "true" : "false");
    clipToggle.classList.toggle("btn-inverted", open);
    if (open) clipInp.focus();
  };
}

export const inputTilesRenderer: TileRenderer = {
  types: ["touchpad", "terminal"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body";

    if (w.type === "touchpad") {
      mountTouchpadControls(body, {
        padClassName: "touchpad-box",
        kbInputId: "kb-draft-input",
        kbAriaLabel: "Remote keyboard text",
        clipInputId: "clip-draft-input",
        clipAriaLabel: "Clipboard sync buffer",
        includeHotkeys: true,
        inputAvailable: Boolean(ctx.state.capabilities.input?.available),
        getSens: () => ctx.state.touchpadSens,
        setSens: (next) => ctx.actions.setTouchpadSens(next),
        getDraft: (key) => ctx.state.drafts[key],
        setDraft: (key, value) => ctx.actions.setDraft(key, value),
        sendCommand: (action, target, params, cb) => ctx.actions.sendCommand(action, target, params, cb),
        showToast: (msg, kind) => ctx.actions.showToast(msg, kind),
        vibrate: (ms) => ctx.actions.vibrate(ms),
      });
      return body;
    }

    // terminal
    const wrap = document.createElement("div");
    wrap.className = "pty-shell-wrap";
    const chrome = document.createElement("div");
    chrome.className = "pty-chrome";
    const cLeft = document.createElement("span");
    cLeft.className = "pty-chrome-left";
    const cDot = document.createElement("span");
    cDot.className = "live-dot" + (ctx.state.ptyConnected ? " pulse" : " idle");
    cDot.dataset.role = "pty-dot";
    cLeft.appendChild(cDot);
    const cTxt = document.createElement("span");
    cTxt.dataset.role = "pty-status";
    cTxt.textContent = ctx.state.ptyConnected ? "PTY // CONNECTED" : "PTY // STANDBY";
    cLeft.appendChild(cTxt);
    chrome.appendChild(cLeft);
    chrome.appendChild(createIcon("terminal", 14));
    const out = document.createElement("pre");
    out.className = "pty-out";
    out.setAttribute("role", "log");
    out.setAttribute("aria-live", "polite");
    out.textContent = ctx.state.ptyBuffer || "Switch LOCKED -> ARMED (top bar), then CONNECT PTY.\n";
    wrap.appendChild(chrome);
    wrap.appendChild(out);

    const isArmed = Boolean(ctx.state.armToken);
    const connected = Boolean(ctx.state.ptyConnected);
    const row = document.createElement("div");
    row.className = "fader-row";
    const inp = document.createElement("input");
    inp.id = "pty-cmd-input";
    inp.className = "input mono";
    inp.placeholder = connected ? "command..." : "ARM & CONNECT PTY to run commands...";
    inp.disabled = !connected;
    inp.value = ctx.state.drafts.cmd;
    inp.setAttribute("aria-label", "Terminal command");
    inp.oninput = () => {
      ctx.actions.setDraft("cmd", inp.value);
    };
    const sendCmd = (): void => {
      if (!ctx.state.ptyConnected) return;
      ctx.actions.sendCommand("pty.data.raw", inp.value + "\n");
      ctx.actions.setDraft("cmd", "");
      inp.value = "";
    };
    inp.onkeydown = (ev) => {
      if (ev.key === "Enter" && ctx.state.ptyConnected) sendCmd();
    };
    const conn = document.createElement("button");
    conn.type = "button";
    conn.className = "btn btn-pill" + (connected || isArmed ? " btn-crimson" : "");
    conn.disabled = !connected && !isArmed;
    conn.dataset.role = "pty-conn-btn";
    conn.textContent = connected ? "DISCONNECT" : isArmed ? "CONNECT PTY" : "LOCKED — ARM TO CONNECT";
    conn.onclick = () => {
      ctx.actions.vibrate(15);
      if (ctx.state.ptyConnected) {
        ctx.actions.disconnectPty();
        return;
      }
      ctx.actions.connectPty(out, conn);
    };
    const acts = document.createElement("div");
    acts.className = "pty-actions-row";
    const sendBtn = document.createElement("button");
    sendBtn.type = "button";
    sendBtn.className = "btn btn-pill";
    sendBtn.dataset.role = "pty-send-btn";
    sendBtn.textContent = "SEND";
    sendBtn.disabled = !connected;
    sendBtn.onclick = sendCmd;
    const ctrlCBtn = document.createElement("button");
    ctrlCBtn.type = "button";
    ctrlCBtn.className = "btn btn-pill";
    ctrlCBtn.dataset.role = "pty-ctrlc-btn";
    ctrlCBtn.textContent = "CTRL+C";
    ctrlCBtn.disabled = !connected;
    ctrlCBtn.onclick = () => ctx.actions.sendCommand("pty.data.raw", "\x03");
    const clrBtn = document.createElement("button");
    clrBtn.type = "button";
    clrBtn.className = "btn btn-pill";
    clrBtn.textContent = "CLEAR";
    clrBtn.onclick = () => {
      out.textContent = "";
    };
    acts.appendChild(sendBtn);
    acts.appendChild(ctrlCBtn);
    acts.appendChild(clrBtn);

    row.appendChild(inp);
    row.appendChild(conn);
    body.appendChild(wrap);
    body.appendChild(row);
    body.appendChild(acts);
    return body;
  },
  patch(elNode: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean {
    if (w.type === "terminal") {
      const dot = elNode.querySelector<HTMLElement>('[data-role="pty-dot"]');
      const st = elNode.querySelector<HTMLElement>('[data-role="pty-status"]');
      const btn = elNode.querySelector<HTMLButtonElement>('[data-role="pty-conn-btn"]');
      const inp = elNode.querySelector<HTMLInputElement>("#pty-cmd-input");
      const sendBtn = elNode.querySelector<HTMLButtonElement>('[data-role="pty-send-btn"]');
      const ctrlCBtn = elNode.querySelector<HTMLButtonElement>('[data-role="pty-ctrlc-btn"]');
      if (!dot || !st || !btn) return false;
      const connected = Boolean(ctx.state.ptyConnected);
      const isArmed = Boolean(ctx.state.armToken);
      dot.className = "live-dot" + (connected ? " pulse" : " idle");
      st.textContent = connected ? "PTY // CONNECTED" : "PTY // STANDBY";
      btn.className = "btn btn-pill" + (connected || isArmed ? " btn-crimson" : "");
      btn.disabled = !connected && !isArmed;
      btn.textContent = connected ? "DISCONNECT" : isArmed ? "CONNECT PTY" : "LOCKED — ARM TO CONNECT";
      if (inp) {
        inp.disabled = !connected;
        inp.placeholder = connected ? "command..." : "ARM & CONNECT PTY to run commands...";
      }
      if (sendBtn) sendBtn.disabled = !connected;
      if (ctrlCBtn) ctrlCBtn.disabled = !connected;
      return true;
    }
    return false;
  },
};
