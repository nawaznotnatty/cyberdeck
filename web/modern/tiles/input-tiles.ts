import { MultiSpanWidget } from "../../runtime/types";
import { createIcon } from "../icons";
import { TileContext, TileRenderer } from "./context";

export const inputTilesRenderer: TileRenderer = {
  types: ["touchpad", "terminal"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body";

    if (w.type === "touchpad") {
      const padWrap = document.createElement("div");
      padWrap.className = "touchpad-surface-row";
      const pad = document.createElement("div");
      pad.className = "touchpad-box";
      const cross = document.createElement("div");
      cross.className = "crimson-dot";
      cross.setAttribute("aria-hidden", "true");
      const hint = document.createElement("span");
      hint.textContent = ctx.state.capabilities.input?.available
        ? `DRAG // TAP CLICK (${ctx.state.touchpadSens}x)`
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
          ctx.actions.sendCommand("input.pointer", "", { kind: "move", dx, dy });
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
        const sens = ctx.state.touchpadSens;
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
          ctx.actions.sendCommand("input.pointer", "", { kind: "click", button: "left" });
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
      scrollStrip.title = "Drag vertically to scroll";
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
          ctx.actions.sendCommand("input.pointer", "", { kind: "scroll", dx: 0, dy });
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
      body.appendChild(padWrap);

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
          ctx.actions.vibrate(10);
          ctx.actions.sendCommand("input.pointer", "", { kind: "click", button: btnName });
        };
        clicks.appendChild(cb);
      }
      const sensBtn = document.createElement("button");
      sensBtn.type = "button";
      sensBtn.className = "btn btn-pill";
      sensBtn.textContent = `${ctx.state.touchpadSens}X`;
      sensBtn.title = "Cycle pointer sensitivity";
      sensBtn.onclick = () => {
        const opts = [1, 1.5, 2.5];
        const idx = (opts.indexOf(ctx.state.touchpadSens) + 1) % opts.length;
        const nextSens = opts[idx];
        ctx.actions.setTouchpadSens(nextSens);
        sensBtn.textContent = `${nextSens}X`;
        hint.textContent = ctx.state.capabilities.input?.available
          ? `DRAG // TAP CLICK (${nextSens}x)`
          : "INPUT OFFLINE (SEE --doctor)";
      };
      clicks.appendChild(sensBtn);
      body.appendChild(clicks);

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
          ctx.actions.vibrate(10);
          ctx.actions.sendCommand("input.keyboard", "", { key: keyCode }, (err) => {
            if (err) ctx.actions.showToast("Key failed: " + err.message, "error");
          });
        };
        hkFrag.appendChild(hb);
      }
      hotkeysRow.appendChild(hkFrag);
      body.appendChild(hotkeysRow);

      const kbRow = document.createElement("div");
      kbRow.className = "fader-row";
      const kbInp = document.createElement("input");
      kbInp.id = "kb-draft-input";
      kbInp.className = "input mono";
      kbInp.placeholder = "Type text to host...";
      kbInp.value = ctx.state.drafts.kb;
      kbInp.setAttribute("aria-label", "Remote keyboard text");
      kbInp.oninput = () => {
        ctx.actions.setDraft("kb", kbInp.value);
      };
      const kbSend = document.createElement("button");
      kbSend.type = "button";
      kbSend.className = "btn btn-pill";
      kbSend.textContent = "TYPE";
      const submitKb = () => {
        if (!kbInp.value) return;
        ctx.actions.sendCommand("input.keyboard", "", { text: kbInp.value }, (err) => {
          if (err) {
            ctx.actions.showToast("Type failed: " + err.message, "error");
            return;
          }
          ctx.actions.setDraft("kb", "");
          kbInp.value = "";
        });
      };
      kbSend.onclick = submitKb;
      kbInp.onkeydown = (ev) => {
        if (ev.key === "Enter") submitKb();
      };
      kbRow.appendChild(kbInp);
      kbRow.appendChild(kbSend);
      body.appendChild(kbRow);

      const clipBox = document.createElement("div");
      clipBox.className = "clip-sync-box";
      const clipInp = document.createElement("input");
      clipInp.id = "clip-draft-input";
      clipInp.className = "input mono";
      clipInp.placeholder = "Clipboard sync buffer...";
      clipInp.value = ctx.state.drafts.clip;
      clipInp.setAttribute("aria-label", "Clipboard sync buffer");
      clipInp.oninput = () => {
        ctx.actions.setDraft("clip", clipInp.value);
      };
      const clipBtns = document.createElement("div");
      clipBtns.className = "media-controls";
      const readClipBtn = document.createElement("button");
      readClipBtn.type = "button";
      readClipBtn.className = "btn btn-pill btn-rect";
      readClipBtn.textContent = "PULL CLIP";
      readClipBtn.onclick = () => {
        ctx.actions.sendCommand("clipboard.read", "", {}, (err, res) => {
          if (err) {
            ctx.actions.showToast("Clipboard read failed: " + err.message, "error");
            return;
          }
          const txt = res && typeof res.text === "string" ? res.text : "";
          ctx.actions.setDraft("clip", txt);
          clipInp.value = txt;
          if (navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(txt).catch(() => {});
          }
          ctx.actions.showToast(res && res.truncated ? "Host clipboard pulled (truncated 64KB)" : "Host clipboard pulled", "ok");
        });
      };
      const writeClipBtn = document.createElement("button");
      writeClipBtn.type = "button";
      writeClipBtn.className = "btn btn-pill btn-rect";
      writeClipBtn.textContent = "PUSH CLIP";
      writeClipBtn.onclick = () => {
        const textToPush = clipInp.value;
        if (!textToPush) {
          ctx.actions.showToast("Enter text to push to host clipboard", "error");
          return;
        }
        ctx.actions.sendCommand("clipboard.write", "", { text: textToPush }, (err) => {
          if (err) {
            ctx.actions.showToast("Clipboard write failed: " + err.message, "error");
            return;
          }
          ctx.actions.showToast("Pushed to host clipboard", "ok");
        });
      };
      clipBtns.appendChild(readClipBtn);
      clipBtns.appendChild(writeClipBtn);
      clipBox.appendChild(clipInp);
      clipBox.appendChild(clipBtns);
      body.appendChild(clipBox);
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
    out.textContent = ctx.state.ptyBuffer || "Switch LOCKED -> ARMED (top bar), then CONNECT PTY.\n";
    wrap.appendChild(chrome);
    wrap.appendChild(out);

    const row = document.createElement("div");
    row.className = "fader-row";
    const inp = document.createElement("input");
    inp.id = "pty-cmd-input";
    inp.className = "input mono";
    inp.placeholder = "command...";
    inp.value = ctx.state.drafts.cmd;
    inp.setAttribute("aria-label", "Terminal command");
    inp.oninput = () => {
      ctx.actions.setDraft("cmd", inp.value);
    };
    inp.onkeydown = (ev) => {
      if (ev.key === "Enter" && ctx.state.ptyConnected) {
        ctx.actions.sendCommand("pty.data.raw", inp.value + "\n");
        ctx.actions.setDraft("cmd", "");
        inp.value = "";
      }
    };
    const conn = document.createElement("button");
    conn.type = "button";
    conn.className = "btn btn-crimson btn-pill";
    conn.dataset.role = "pty-conn-btn";
    conn.textContent = ctx.state.ptyConnected ? "DISCONNECT" : "CONNECT PTY";
    conn.onclick = () => {
      ctx.actions.vibrate(15);
      if (ctx.state.ptyConnected) {
        ctx.actions.disconnectPty();
        return;
      }
      ctx.actions.connectPty(out, conn);
    };
    row.appendChild(inp);
    row.appendChild(conn);
    body.appendChild(wrap);
    body.appendChild(row);
    return body;
  },
  patch(elNode: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean {
    if (w.type === "terminal") {
      const dot = elNode.querySelector<HTMLElement>('[data-role="pty-dot"]');
      const st = elNode.querySelector<HTMLElement>('[data-role="pty-status"]');
      const btn = elNode.querySelector<HTMLButtonElement>('[data-role="pty-conn-btn"]');
      if (!dot || !st || !btn) return false;
      dot.className = "live-dot" + (ctx.state.ptyConnected ? " pulse" : " idle");
      st.textContent = ctx.state.ptyConnected ? "PTY // CONNECTED" : "PTY // STANDBY";
      btn.textContent = ctx.state.ptyConnected ? "DISCONNECT" : "CONNECT PTY";
      return true;
    }
    return false;
  },
};
