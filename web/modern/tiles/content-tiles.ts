import { MultiSpanWidget } from "../../runtime/types";
import { createIcon, setBtnContent } from "../icons";
import { createEmptyState } from "../ui";
import { TileContext, TileRenderer } from "./context";

export const contentTilesRenderer: TileRenderer = {
  types: ["mirror", "feed", "notes", "files"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    const topAnchored = w.type === "feed" || w.type === "notes" || w.type === "files";
    body.className = "tile-body" + (topAnchored ? " tile-body-top" : "");

    if (w.type === "mirror") {
      const m = ctx.state.mirror;
      const mirrorStreamURL = () => {
        const q = ctx.actions.authQuery();
        const sep = q ? "&" : "?";
        const disp = m.display ? `&display=${encodeURIComponent(m.display)}` : "";
        return `/api/v1/mirror/stream${q}${sep}w=${m.width}&fps=${m.fps}&q=${m.quality}${disp}`;
      };
      const mirrorFrameURL = () => {
        const q = ctx.actions.authQuery();
        const sep = q ? "&" : "?";
        const disp = m.display ? `&display=${encodeURIComponent(m.display)}` : "";
        return `/api/v1/mirror/frame.jpg${q}${sep}w=${m.width}&q=${m.quality}${disp}&ts=${Date.now()}`;
      };

      const placeholder = document.createElement("div");
      placeholder.className = "touchpad-box" + (m.streaming || m.snapshotUrl ? " hidden" : "");
      placeholder.style.minHeight = "128px";
      placeholder.appendChild(createIcon("mirror", 28));
      const pTxt = document.createElement("span");
      pTxt.textContent = m.error || "MIRROR STANDBY // PRESS START OR SNAPSHOT";
      placeholder.appendChild(pTxt);

      const img = document.createElement("img");
      img.className =
        "mirror-img" + (m.flipH ? " is-flipped" : "") + (m.streaming || m.snapshotUrl ? "" : " hidden");
      img.alt = "Desktop mirror";
      if (m.streaming) {
        img.src = mirrorStreamURL();
      } else if (m.snapshotUrl) {
        img.src = m.snapshotUrl;
      }

      const ctrl = document.createElement("button");
      ctrl.type = "button";
      ctrl.className = "btn btn-pill btn-rect" + (m.streaming ? " btn-crimson" : "");
      ctrl.textContent = m.streaming ? "STOP STREAM" : "START STREAM";

      img.onerror = () => {
        if (!ctx.state.mirror.streaming && !ctx.state.mirror.snapshotUrl) return;
        const errMsg = "STREAM UNAVAILABLE // CHECK mirror:view SCOPE OR --doctor";
        ctx.actions.updateMirror({ streaming: false, snapshotUrl: "", error: errMsg });
        img.removeAttribute("src");
        img.classList.add("hidden");
        placeholder.classList.remove("hidden");
        pTxt.textContent = errMsg;
        ctrl.className = "btn btn-pill";
        ctrl.textContent = "START STREAM";
        ctx.actions.showToast("Mirror stream unavailable", "error");
      };

      const optBar = document.createElement("div");
      optBar.className = "mirror-opts-bar";

      if (m.displays.length > 0) {
        const dispSel = document.createElement("select");
        dispSel.className = "select-ctrl mono";
        dispSel.setAttribute("aria-label", "Display selector");
        for (const d of m.displays) {
          const opt = document.createElement("option");
          opt.value = d;
          opt.textContent = d;
          if (d === m.display) opt.selected = true;
          dispSel.appendChild(opt);
        }
        dispSel.onchange = () => {
          ctx.actions.updateMirror({ display: dispSel.value });
          if (ctx.state.mirror.streaming) img.src = mirrorStreamURL();
        };
        optBar.appendChild(dispSel);
      }

      const mkSel = (aria: string, choices: Array<[number, string]>, cur: number, onPick: (v: number) => void) => {
        const sel = document.createElement("select");
        sel.className = "select-ctrl mono";
        sel.setAttribute("aria-label", aria);
        for (const [val, label] of choices) {
          const opt = document.createElement("option");
          opt.value = String(val);
          opt.textContent = label;
          if (val === cur) opt.selected = true;
          sel.appendChild(opt);
        }
        sel.onchange = () => {
          onPick(Number(sel.value));
          if (ctx.state.mirror.streaming) img.src = mirrorStreamURL();
        };
        return sel;
      };
      optBar.appendChild(
        mkSel("Mirror width", [[640, "640W"], [800, "800W"], [1280, "1280W"]], m.width, (v) =>
          ctx.actions.updateMirror({ width: v })
        )
      );
      optBar.appendChild(
        mkSel("Mirror FPS", [[2, "2 FPS"], [4, "4 FPS"], [8, "8 FPS"], [15, "15 FPS"]], m.fps, (v) =>
          ctx.actions.updateMirror({ fps: v })
        )
      );
      optBar.appendChild(
        mkSel("Mirror quality", [[50, "Q50"], [65, "Q65"], [80, "Q80"]], m.quality, (v) =>
          ctx.actions.updateMirror({ quality: v })
        )
      );

      const ctrlBar = document.createElement("div");
      ctrlBar.className = "media-controls";

      ctrl.onclick = () => {
        ctx.actions.vibrate(15);
        if (!ctx.state.mirror.streaming) {
          ctx.actions.updateMirror({ streaming: true, snapshotUrl: "", error: "" });
          placeholder.classList.add("hidden");
          img.classList.remove("hidden");
          img.src = mirrorStreamURL();
          ctrl.className = "btn btn-pill btn-rect btn-crimson";
          ctrl.textContent = "STOP STREAM";
        } else {
          ctx.actions.updateMirror({ streaming: false });
          img.removeAttribute("src");
          img.classList.add("hidden");
          placeholder.classList.remove("hidden");
          pTxt.textContent = "MIRROR STANDBY // PRESS START OR SNAPSHOT";
          ctrl.className = "btn btn-pill btn-rect";
          ctrl.textContent = "START STREAM";
        }
      };

      const snapBtn = document.createElement("button");
      snapBtn.type = "button";
      snapBtn.className = "btn btn-pill";
      setBtnContent(snapBtn, "camera", "SNAP");
      snapBtn.onclick = () => {
        ctx.actions.vibrate(15);
        const snapUrl = mirrorFrameURL();
        ctx.actions.updateMirror({ streaming: false, error: "", snapshotUrl: snapUrl });
        placeholder.classList.add("hidden");
        img.classList.remove("hidden");
        img.src = snapUrl;
        ctrl.className = "btn btn-pill btn-rect";
        ctrl.textContent = "START STREAM";
      };

      const flipBtn = document.createElement("button");
      flipBtn.type = "button";
      flipBtn.className = "btn btn-pill" + (m.flipH ? " btn-inverted" : "");
      flipBtn.setAttribute("aria-pressed", m.flipH ? "true" : "false");
      setBtnContent(flipBtn, "flip", "FLIP-H");
      flipBtn.onclick = () => {
        const nextFlip = !ctx.state.mirror.flipH;
        ctx.actions.updateMirror({ flipH: nextFlip });
        img.classList.toggle("is-flipped", nextFlip);
        flipBtn.classList.toggle("btn-inverted", nextFlip);
        flipBtn.setAttribute("aria-pressed", nextFlip ? "true" : "false");
      };

      ctrlBar.appendChild(ctrl);
      ctrlBar.appendChild(snapBtn);
      ctrlBar.appendChild(flipBtn);

      body.appendChild(placeholder);
      body.appendChild(img);
      body.appendChild(optBar);
      body.appendChild(ctrlBar);
      return body;
    }

    if (w.type === "feed") {
      const list = document.createElement("div");
      list.className = "list-tight";
      const frag = document.createDocumentFragment();
      const svcs: any[] = ctx.state.feedData.services || [];
      for (const s of svcs) {
        const row = document.createElement("div");
        row.className = "list-row";
        const left = document.createElement("span");
        left.className = "list-row-left";
        const d = document.createElement("span");
        d.className = "list-dot" + (s.up ? "" : " down");
        d.setAttribute("aria-hidden", "true");
        const nameSpan = document.createElement("span");
        nameSpan.className = "list-row-name";
        nameSpan.textContent = String(s.name || "");
        left.appendChild(d);
        left.appendChild(nameSpan);
        const stSpan = document.createElement("span");
        stSpan.className = "list-row-status";
        stSpan.style.color = s.up ? "var(--fg)" : "var(--accent)";
        stSpan.textContent = (s.up ? "UP" : "DOWN") + " " + String(Number(s.latencyMs) || 0) + "ms";
        row.appendChild(left);
        row.appendChild(stSpan);
        frag.appendChild(row);
      }
      const hn: any[] = ctx.state.feedData.hn || [];
      for (const item of hn.slice(0, 4)) {
        const row = document.createElement("div");
        row.className = "list-row";
        const left = document.createElement("span");
        left.className = "list-row-left";
        const d = document.createElement("span");
        d.className = "list-dot muted-dot";
        d.setAttribute("aria-hidden", "true");
        const t = document.createElement("span");
        t.className = "list-row-name";
        t.textContent = String(item.title || "");
        left.appendChild(d);
        left.appendChild(t);
        row.appendChild(left);
        frag.appendChild(row);
      }
      if (!svcs.length && !hn.length) {
        frag.appendChild(createEmptyState("Awaiting radar probes & feed sync..."));
      }
      list.appendChild(frag);
      body.appendChild(list);
      return body;
    }

    if (w.type === "notes") {
      const form = document.createElement("div");
      form.className = "fader-row";
      const inp = document.createElement("input");
      inp.id = "note-draft-input";
      inp.className = "input mono";
      inp.placeholder = "Quick note...";
      inp.value = ctx.state.drafts.note;
      inp.setAttribute("aria-label", "Quick note");
      inp.oninput = () => {
        ctx.actions.setDraft("note", inp.value);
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
        ctx.actions.sendCommand("note.create", "", { text }, (err) => {
          save.disabled = false;
          if (err) {
            ctx.actions.showToast("Note failed: " + err.message, "error");
            return;
          }
          ctx.actions.setDraft("note", "");
          inp.value = "";
          ctx.actions.showToast("Note saved", "ok");
        });
      };
      save.onclick = submitNote;
      inp.onkeydown = (ev) => {
        if (ev.key === "Enter") submitNote();
      };
      form.appendChild(inp);
      form.appendChild(save);
      const list = document.createElement("div");
      list.className = "list-tight";
      if (!ctx.state.notes.length) {
        list.appendChild(createEmptyState("No notes yet — add one above."));
      } else {
        const frag = document.createDocumentFragment();
        for (const n of ctx.state.notes.slice(0, 5)) {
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
          frag.appendChild(r);
        }
        list.appendChild(frag);
      }
      body.appendChild(form);
      body.appendChild(list);
      return body;
    }

    // files
    const upLabel = document.createElement("label");
    upLabel.className = "btn btn-pill file-upload-btn";
    upLabel.appendChild(createIcon("upload", 15));
    const uTxt = document.createElement("span");
    uTxt.textContent = ctx.state.isUploading ? "UPLOADING..." : "UPLOAD FILE";
    upLabel.appendChild(uTxt);
    const up = document.createElement("input");
    up.type = "file";
    up.className = "file-overlay";
    up.disabled = ctx.state.isUploading;
    up.setAttribute("aria-label", "Upload file to Cyberdeck drop folder");
    up.onchange = () => {
      if (!up.files || !up.files[0]) return;
      const chosen = up.files[0];
      ctx.actions.setUploadState(true, "Uploading " + chosen.name + "...");
      ctx.actions.patchTilesByType("files");
      ctx.actions.uploadFile("/api/v1/files/upload", chosen, (err) => {
        if (err) {
          const errMsg = "Upload failed: " + String(err.message || "network error");
          ctx.actions.setUploadState(false, errMsg);
          ctx.actions.showToast(errMsg, "error");
          ctx.actions.patchTilesByType("files");
          return;
        }
        ctx.actions.setUploadState(false, "");
        ctx.actions.showToast("Uploaded " + chosen.name, "ok");
        ctx.actions.requestJSON("GET", "/api/v1/files", null, (_e, _s, d) => {
          if (d && Array.isArray(d.files)) ctx.actions.setFiles(d.files);
          ctx.actions.patchTilesByType("files");
        });
      });
    };
    upLabel.appendChild(up);
    const list = document.createElement("div");
    list.className = "list-tight";
    const frag = document.createDocumentFragment();
    if (ctx.state.uploadStatus) {
      const st = document.createElement("div");
      st.className = "mono tiny muted";
      st.setAttribute("role", "status");
      st.textContent = ctx.state.uploadStatus;
      frag.appendChild(st);
    }
    if (!ctx.state.files.length) {
      frag.appendChild(createEmptyState("No dropped files yet."));
    } else {
      for (const f of ctx.state.files.slice(0, 4)) {
        const a = document.createElement("a");
        a.href = "/api/v1/files/download/" + encodeURIComponent(f.name) + ctx.actions.authQuery();
        a.className = "mono tiny list-link";
        a.appendChild(createIcon("file", 13));
        const fn = document.createElement("span");
        fn.className = "list-row-name";
        fn.textContent = f.name + " (" + Math.ceil(f.size / 1024) + "KB)";
        a.appendChild(fn);
        frag.appendChild(a);
      }
    }
    list.appendChild(frag);
    body.appendChild(upLabel);
    body.appendChild(list);
    return body;
  },
};
