import { clearImageSrc } from "../../runtime/format";
import { MirrorMode, MultiSpanWidget } from "../../runtime/types";
import { createIcon, setBtnContent } from "../icons";
import { MirrorChunkAssembly } from "../store";
import { createEmptyState } from "../ui";
import { TileContext, TileRenderer } from "./context";

const MAX_MIRROR_CHUNKS = 512;
const MAX_MIRROR_BYTES = 4 * 1024 * 1024;

const mirrorTopologySyncMap = new WeakMap<
  HTMLElement,
  { syncTopo: () => void; selectDisplay: (nextDisp: string) => void }
>();

function assembleCMChunk(
  current: MirrorChunkAssembly | null,
  buf: ArrayBuffer
): { nextAssembly: MirrorChunkAssembly | null; frameBlob: Blob | null } {
  if (!buf || buf.byteLength < 12) {
    return { nextAssembly: current, frameBlob: null };
  }
  const dv = new DataView(buf);
  if (dv.getUint8(0) !== 0x43 || dv.getUint8(1) !== 0x4d) {
    return { nextAssembly: current, frameBlob: null };
  }
  const frameId = dv.getUint32(2, false);
  const chunkIdx = dv.getUint16(6, false);
  const chunkCount = dv.getUint16(8, false);
  if (chunkCount < 1 || chunkCount > MAX_MIRROR_CHUNKS || chunkIdx >= chunkCount) {
    return { nextAssembly: null, frameBlob: null };
  }
  const payloadLen = buf.byteLength - 12;
  if (payloadLen > MAX_MIRROR_BYTES) {
    return { nextAssembly: null, frameBlob: null };
  }

  let asm = current;
  if (!asm || asm.frameId !== frameId || asm.chunkCount !== chunkCount) {
    asm = {
      frameId,
      chunkCount,
      received: 0,
      totalBytes: 0,
      chunks: new Array<Uint8Array | null>(chunkCount).fill(null),
    };
  }

  const payload = new Uint8Array(buf, 12);
  if (asm.chunks[chunkIdx] === null) {
    if (asm.totalBytes + payload.byteLength > MAX_MIRROR_BYTES) {
      return { nextAssembly: null, frameBlob: null };
    }
    asm.chunks[chunkIdx] = payload;
    asm.received += 1;
    asm.totalBytes += payload.byteLength;
  }

  if (asm.received < asm.chunkCount) {
    return { nextAssembly: asm, frameBlob: null };
  }

  const jpegBytes = new Uint8Array(asm.totalBytes);
  let offset = 0;
  for (let i = 0; i < asm.chunks.length; i++) {
    const part = asm.chunks[i];
    if (part) {
      jpegBytes.set(part, offset);
      offset += part.byteLength;
    }
  }
  return {
    nextAssembly: null,
    frameBlob: new Blob([jpegBytes], { type: "image/jpeg" }),
  };
}

function waitForIceGathering(pc: RTCPeerConnection, timeoutMs: number): Promise<void> {
  if (pc.iceGatheringState === "complete") {
    return Promise.resolve();
  }
  return new Promise<void>((resolve) => {
    let settled = false;
    const finish = () => {
      if (settled) return;
      settled = true;
      pc.removeEventListener("icegatheringstatechange", onState);
      window.clearTimeout(timer);
      resolve();
    };
    const onState = () => {
      if (pc.iceGatheringState === "complete") finish();
    };
    const timer = window.setTimeout(finish, timeoutMs);
    pc.addEventListener("icegatheringstatechange", onState);
  });
}

export const contentTilesRenderer: TileRenderer = {
  types: ["mirror", "feed", "notes", "files"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    const topAnchored = w.type === "feed" || w.type === "notes" || w.type === "files";
    body.className = "tile-body" + (topAnchored ? " tile-body-top" : "");

    if (w.type === "mirror") {
      const m = ctx.state.mirror;
      const mirrorStreamURL = () => {
        const cur = ctx.state.mirror;
        const q = ctx.actions.authQuery();
        const sep = q ? "&" : "?";
        const disp = cur.display ? `&display=${encodeURIComponent(cur.display)}` : "";
        return `/api/v1/mirror/stream${q}${sep}w=${cur.width}&fps=${cur.fps}&q=${cur.quality}${disp}`;
      };
      const mirrorFrameURL = () => {
        const cur = ctx.state.mirror;
        const q = ctx.actions.authQuery();
        const sep = q ? "&" : "?";
        const disp = cur.display ? `&display=${encodeURIComponent(cur.display)}` : "";
        return `/api/v1/mirror/frame.jpg${q}${sep}w=${cur.width}&q=${cur.quality}${disp}&ts=${Date.now()}`;
      };

      const statusRow = document.createElement("div");
      statusRow.className = "mirror-status-row";
      const transportBadge = document.createElement("span");
      transportBadge.className = "tag mono";
      transportBadge.dataset.role = "mirror-badge";

      const updateBadge = () => {
        const cur = ctx.state.mirror;
        if (cur.zeroVideo) {
          transportBadge.textContent = "ZERO-VIDEO";
          transportBadge.className = "tag tag-accent mono";
        } else if (cur.streaming && cur.activeTransport === "webrtc") {
          transportBadge.textContent = "WEBRTC";
          transportBadge.className = "tag tag-accent mono";
        } else if (cur.streaming && cur.activeTransport === "mjpeg") {
          transportBadge.textContent = "MJPEG";
          transportBadge.className = "tag mono";
        } else if (cur.mode === "mjpeg") {
          transportBadge.textContent = "MJPEG // READY";
          transportBadge.className = "tag mono";
        } else {
          transportBadge.textContent = typeof RTCPeerConnection === "function" ? "WEBRTC // READY" : "MJPEG // READY";
          transportBadge.className = "tag mono";
        }
      };
      updateBadge();
      statusRow.appendChild(transportBadge);

      const placeholder = document.createElement("div");
      const showVideo = !m.zeroVideo && Boolean(m.streaming || m.snapshotUrl);
      placeholder.className = "touchpad-box" + (showVideo ? " hidden" : "");
      placeholder.style.minHeight = "128px";
      placeholder.appendChild(createIcon(m.zeroVideo ? "eye-off" : "mirror", 28));
      const pTxt = document.createElement("span");
      pTxt.textContent = m.zeroVideo
        ? "VIDEO PAUSED // INPUT ACTIVE"
        : m.error || "MIRROR STANDBY // PRESS START OR SNAPSHOT";
      placeholder.appendChild(pTxt);

      const img = document.createElement("img");
      img.className =
        "mirror-img" + (m.flipH ? " is-flipped" : "") + (showVideo ? "" : " hidden");
      img.alt = "Desktop mirror";
      if (!m.zeroVideo) {
        if (m.streaming && m.activeTransport === "mjpeg") {
          img.src = mirrorStreamURL();
        } else if (m.streaming && m.activeTransport === "webrtc" && m.objectUrl) {
          img.src = m.objectUrl;
        } else if (m.snapshotUrl) {
          img.src = m.snapshotUrl;
        }
      }

      const ctrl = document.createElement("button");
      ctrl.type = "button";
      ctrl.className = "btn btn-pill btn-rect" + (m.streaming && !m.zeroVideo ? " btn-crimson" : "");
      ctrl.textContent = m.streaming && !m.zeroVideo ? "STOP STREAM" : "START STREAM";

      const zeroBtn = document.createElement("button");
      zeroBtn.type = "button";
      zeroBtn.className = "btn btn-pill" + (m.zeroVideo ? " btn-crimson" : "");
      zeroBtn.setAttribute("aria-pressed", m.zeroVideo ? "true" : "false");
      zeroBtn.dataset.role = "mirror-zero-btn";
      setBtnContent(zeroBtn, m.zeroVideo ? "eye-off" : "mirror", "ZERO-VIDEO");

      const syncZeroBtn = () => {
        const isZero = ctx.state.mirror.zeroVideo;
        zeroBtn.className = "btn btn-pill" + (isZero ? " btn-crimson" : "");
        zeroBtn.setAttribute("aria-pressed", isZero ? "true" : "false");
        setBtnContent(zeroBtn, isZero ? "eye-off" : "mirror", "ZERO-VIDEO");
      };

      const stopMirrorStream = (standbyText = "MIRROR STANDBY // PRESS START OR SNAPSHOT", errText = "") => {
        ctx.actions.cleanupMirror();
        ctx.actions.updateMirror({
          streaming: false,
          activeTransport: "none",
          snapshotUrl: "",
          error: errText,
        });
        clearImageSrc(img);
        img.className = "mirror-img hidden" + (ctx.state.mirror.flipH ? " is-flipped" : "");
        placeholder.classList.remove("hidden");
        pTxt.textContent = ctx.state.mirror.zeroVideo ? "VIDEO PAUSED // INPUT ACTIVE" : errText || standbyText;
        ctrl.className = "btn btn-pill btn-rect";
        ctrl.textContent = "START STREAM";
        updateBadge();
      };

      const startMJPEGStream = () => {
        ctx.actions.cleanupMirror();
        ctx.actions.updateMirror({
          streaming: true,
          activeTransport: "mjpeg",
          snapshotUrl: "",
          error: "",
        });
        placeholder.classList.add("hidden");
        img.className = "mirror-img" + (ctx.state.mirror.flipH ? " is-flipped" : "");
        img.src = mirrorStreamURL();
        ctrl.className = "btn btn-pill btn-rect btn-crimson";
        ctrl.textContent = "STOP STREAM";
        updateBadge();
      };

      const startMirrorStream = () => {
        const cur = ctx.state.mirror;
        if (cur.mode === "mjpeg" || typeof RTCPeerConnection !== "function") {
          startMJPEGStream();
          return;
        }

        ctx.actions.cleanupMirror();
        const sid = ctx.state.mirror.sessionId;
        ctx.actions.updateMirror({
          streaming: true,
          activeTransport: "webrtc",
          snapshotUrl: "",
          error: "",
        });
        placeholder.classList.remove("hidden");
        pTxt.textContent = "NEGOTIATING WEBRTC STREAM...";
        img.className = "mirror-img hidden" + (ctx.state.mirror.flipH ? " is-flipped" : "");
        ctrl.className = "btn btn-pill btn-rect btn-crimson";
        ctrl.textContent = "STOP STREAM";
        updateBadge();

        const fallbackToMJPEG = (reason: string) => {
          if (ctx.state.mirror.sessionId !== sid || !ctx.state.mirror.streaming) return;
          ctx.actions.showToast("WebRTC fallback to MJPEG: " + reason, "info");
          startMJPEGStream();
        };

        let pc: RTCPeerConnection;
        let dc: RTCDataChannel;
        try {
          pc = new RTCPeerConnection({ iceServers: [] });
          dc = pc.createDataChannel("cyberdeck-mirror");
          dc.binaryType = "arraybuffer";
        } catch (_e) {
          fallbackToMJPEG("WebRTC initialization failed");
          return;
        }

        const connectTimer = window.setTimeout(() => {
          fallbackToMJPEG("connection timeout");
        }, 5000);
        ctx.actions.updateMirror({ pc, dc, connectTimer });

        const applyBinaryFrame = (buf: ArrayBuffer) => {
          if (ctx.state.mirror.sessionId !== sid || !ctx.state.mirror.streaming) return;
          const res = assembleCMChunk(ctx.state.mirror.chunkAssembly, buf);
          ctx.state.mirror.chunkAssembly = res.nextAssembly;
          if (!res.frameBlob) return;
          const nextUrl = URL.createObjectURL(res.frameBlob);
          const prevUrl = ctx.state.mirror.objectUrl;
          ctx.state.mirror.objectUrl = nextUrl;
          placeholder.classList.add("hidden");
          img.className = "mirror-img" + (ctx.state.mirror.flipH ? " is-flipped" : "");
          img.src = nextUrl;
          if (prevUrl) {
            try {
              URL.revokeObjectURL(prevUrl);
            } catch (_e) {}
          }
        };

        const bindDataChannel = (chan: RTCDataChannel) => {
          const prevDc = ctx.state.mirror.dc;
          if (prevDc && prevDc !== chan) {
            prevDc.onopen = null;
            prevDc.onmessage = null;
            prevDc.onerror = null;
            prevDc.onclose = null;
          }
          chan.binaryType = "arraybuffer";
          ctx.actions.updateMirror({ dc: chan });
          chan.onopen = () => {
            if (ctx.state.mirror.sessionId !== sid) return;
            if (ctx.state.mirror.connectTimer !== null) {
              window.clearTimeout(ctx.state.mirror.connectTimer);
              ctx.actions.updateMirror({ connectTimer: null });
            }
            pTxt.textContent = "WEBRTC CONNECTED // AWAITING FRAME...";
            updateBadge();
          };
          chan.onmessage = (ev: MessageEvent) => {
            if (ctx.state.mirror.sessionId !== sid || !ctx.state.mirror.streaming) return;
            if (typeof ev.data === "string") {
              try {
                const msg = JSON.parse(ev.data);
                if (msg && msg.type === "mirror.error") {
                  fallbackToMJPEG(String(msg.error || "mirror.error"));
                }
              } catch (_e) {}
              return;
            }
            if (ev.data instanceof ArrayBuffer) {
              applyBinaryFrame(ev.data);
              return;
            }
            if (typeof Blob !== "undefined" && ev.data instanceof Blob) {
              ev.data
                .arrayBuffer()
                .then((buf) => applyBinaryFrame(buf))
                .catch(() => {});
            }
          };
          chan.onerror = () => {
            fallbackToMJPEG("DataChannel error");
          };
          chan.onclose = () => {
            fallbackToMJPEG("DataChannel closed");
          };
        };

        bindDataChannel(dc);
        pc.ondatachannel = (ev: RTCDataChannelEvent) => {
          if (ctx.state.mirror.sessionId !== sid) return;
          if (ev.channel && ev.channel.label === "cyberdeck-mirror") {
            bindDataChannel(ev.channel);
          }
        };
        pc.oniceconnectionstatechange = () => {
          if (ctx.state.mirror.sessionId !== sid || !ctx.state.mirror.streaming) return;
          if (pc.iceConnectionState === "failed") {
            fallbackToMJPEG("ICE failed");
          }
        };
        pc.onconnectionstatechange = () => {
          if (ctx.state.mirror.sessionId !== sid || !ctx.state.mirror.streaming) return;
          if (pc.connectionState === "failed" || pc.connectionState === "closed") {
            fallbackToMJPEG("peer " + pc.connectionState);
          }
        };

        (async () => {
          try {
            const offer = await pc.createOffer();
            if (ctx.state.mirror.sessionId !== sid || !ctx.state.mirror.streaming) return;
            await pc.setLocalDescription(offer);
            await waitForIceGathering(pc, 1500);
            if (ctx.state.mirror.sessionId !== sid || !ctx.state.mirror.streaming) return;

            const localDesc = pc.localDescription || offer;
            const latest = ctx.state.mirror;
            ctx.actions.sendWebRTCOffer(
              {
                type: localDesc.type || "offer",
                sdp: localDesc.sdp || "",
                display: latest.display || undefined,
                w: latest.width,
                fps: latest.fps,
                q: latest.quality,
              },
              (err, _status, ans) => {
                if (ctx.state.mirror.sessionId !== sid || !ctx.state.mirror.streaming) return;
                if (err || !ans || !ans.sdp) {
                  fallbackToMJPEG(err ? err.message : "offer rejected");
                  return;
                }
                pc.setRemoteDescription({ type: "answer", sdp: ans.sdp }).catch((setErr) => {
                  fallbackToMJPEG(setErr instanceof Error ? setErr.message : "setRemoteDescription failed");
                });
              }
            );
          } catch (err) {
            fallbackToMJPEG(err instanceof Error ? err.message : "offer creation failed");
          }
        })();
      };

      img.onerror = () => {
        if (!ctx.state.mirror.streaming && !ctx.state.mirror.snapshotUrl) return;
        const errMsg = "STREAM UNAVAILABLE // CHECK mirror:view SCOPE OR --doctor";
        stopMirrorStream(errMsg, errMsg);
        ctx.actions.showToast("Mirror stream unavailable", "error");
      };

      const optBar = document.createElement("div");
      optBar.className = "mirror-opts-bar";

      const topoStrip = document.createElement("div");
      topoStrip.className = "mirror-topology-strip";
      topoStrip.dataset.role = "mirror-topology";
      topoStrip.setAttribute("role", "group");
      topoStrip.setAttribute("aria-label", "Display topology picker");

      const createTopoWireframe = (): HTMLElement => {
        const box = document.createElement("div");
        box.style.width = "72px";
        box.style.height = "42px";
        box.style.border = "1px dashed var(--border-strong)";
        box.style.borderRadius = "6px";
        box.style.display = "flex";
        box.style.alignItems = "center";
        box.style.justifyContent = "center";
        box.appendChild(createIcon("mirror", 16));
        return box;
      };

      const selectDisplay = (nextDisp: string) => {
        ctx.actions.updateMirror({ display: nextDisp });
        const dispSel = optBar.querySelector<HTMLSelectElement>('select[aria-label="Display selector"]');
        if (dispSel) dispSel.value = nextDisp;
        renderTopologyStrip();
        if (ctx.state.mirror.streaming && !ctx.state.mirror.zeroVideo) {
          if (ctx.state.mirror.activeTransport === "webrtc") startMirrorStream();
          else img.src = mirrorStreamURL();
        } else if (ctx.state.mirror.snapshotUrl && !ctx.state.mirror.zeroVideo) {
          const snapUrl = mirrorFrameURL();
          ctx.actions.updateMirror({ snapshotUrl: snapUrl });
          img.src = snapUrl;
        }
      };

      const renderTopologyStrip = () => {
        const cur = ctx.state.mirror;
        topoStrip.innerHTML = "";
        if (!cur.displays || cur.displays.length === 0) {
          topoStrip.classList.add("hidden");
          return;
        }
        topoStrip.classList.remove("hidden");
        const activeDisp = cur.display || cur.displays[0];
        const canFetchThumbs = !cur.zeroVideo && ctx.state.capabilities.mirror?.available !== false;
        const q = ctx.actions.authQuery();
        const sep = q ? "&" : "?";

        for (let i = 0; i < cur.displays.length; i++) {
          const d = cur.displays[i];
          const isActive = d === activeDisp;
          const card = document.createElement("button");
          card.type = "button";
          card.className = "mirror-topo-card" + (isActive ? " is-active" : "");
          card.setAttribute("aria-pressed", isActive ? "true" : "false");
          card.setAttribute("aria-label", `Display ${d}`);
          card.title = `Switch to display ${d}`;

          if (canFetchThumbs) {
            const thumb = document.createElement("img");
            thumb.width = 72;
            thumb.height = 42;
            thumb.alt = "";
            thumb.setAttribute("aria-hidden", "true");
            thumb.style.width = "72px";
            thumb.style.height = "42px";
            thumb.style.objectFit = "cover";
            thumb.style.borderRadius = "6px";
            thumb.style.display = "block";
            thumb.style.background = "#0A0A0A";
            thumb.src = `/api/v1/mirror/frame.jpg${q}${sep}display=${encodeURIComponent(d)}&w=240&q=45`;
            thumb.onerror = () => {
              if (thumb.parentNode) {
                thumb.parentNode.replaceChild(createTopoWireframe(), thumb);
              }
            };
            card.appendChild(thumb);
          } else {
            card.appendChild(createTopoWireframe());
          }

          const lbl = document.createElement("span");
          lbl.className = "mono tiny";
          lbl.textContent = d || `DISP ${i + 1}`;
          card.appendChild(lbl);
          card.onclick = () => {
            ctx.actions.vibrate(10);
            selectDisplay(d);
          };
          topoStrip.appendChild(card);
        }
      };
      renderTopologyStrip();
      mirrorTopologySyncMap.set(body, { syncTopo: renderTopologyStrip, selectDisplay });

      const modeSel = document.createElement("select");
      modeSel.className = "select-ctrl mono";
      modeSel.setAttribute("aria-label", "Mirror transport mode");
      const modeChoices: Array<[MirrorMode, string]> = [
        ["auto", "AUTO"],
        ["webrtc", "WEBRTC"],
        ["mjpeg", "MJPEG"],
      ];
      for (const [val, label] of modeChoices) {
        const opt = document.createElement("option");
        opt.value = val;
        opt.textContent = label;
        if (val === m.mode) opt.selected = true;
        modeSel.appendChild(opt);
      }
      modeSel.onchange = () => {
        const nextMode = modeSel.value as MirrorMode;
        ctx.actions.updateMirror({ mode: nextMode });
        updateBadge();
        if (ctx.state.mirror.streaming) {
          startMirrorStream();
        }
      };
      optBar.appendChild(modeSel);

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
          selectDisplay(dispSel.value);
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
          if (ctx.state.mirror.streaming) {
            if (ctx.state.mirror.activeTransport === "webrtc") startMirrorStream();
            else img.src = mirrorStreamURL();
          }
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
        if (ctx.state.mirror.zeroVideo) {
          ctx.actions.updateMirror({ zeroVideo: false, error: "" });
          syncZeroBtn();
          renderTopologyStrip();
        }
        if (!ctx.state.mirror.streaming) {
          startMirrorStream();
        } else {
          stopMirrorStream();
        }
      };

      const snapBtn = document.createElement("button");
      snapBtn.type = "button";
      snapBtn.className = "btn btn-pill";
      setBtnContent(snapBtn, "camera", "SNAP");
      snapBtn.onclick = () => {
        ctx.actions.vibrate(15);
        ctx.actions.cleanupMirror();
        const snapUrl = mirrorFrameURL();
        ctx.actions.updateMirror({
          zeroVideo: false,
          streaming: false,
          activeTransport: "none",
          error: "",
          snapshotUrl: snapUrl,
        });
        syncZeroBtn();
        renderTopologyStrip();
        placeholder.classList.add("hidden");
        img.className = "mirror-img" + (ctx.state.mirror.flipH ? " is-flipped" : "");
        img.src = snapUrl;
        ctrl.className = "btn btn-pill btn-rect";
        ctrl.textContent = "START STREAM";
        updateBadge();
      };

      zeroBtn.onclick = () => {
        ctx.actions.vibrate(12);
        const nextZero = !ctx.state.mirror.zeroVideo;
        if (nextZero) {
          ctx.actions.updateMirror({ zeroVideo: true });
          stopMirrorStream("VIDEO PAUSED // INPUT ACTIVE");
        } else {
          ctx.actions.updateMirror({ zeroVideo: false, error: "" });
          pTxt.textContent = "MIRROR STANDBY // PRESS START OR SNAPSHOT";
          updateBadge();
        }
        syncZeroBtn();
        renderTopologyStrip();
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
      ctrlBar.appendChild(zeroBtn);
      ctrlBar.appendChild(flipBtn);

      body.appendChild(statusRow);
      body.appendChild(topoStrip);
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
  patch(elNode: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean {
    if (w.type !== "mirror") return false;
    const m = ctx.state.mirror;
    const optBar = elNode.querySelector<HTMLElement>(".mirror-opts-bar");
    if (!optBar) return false;
    const bodyEl = elNode.querySelector<HTMLElement>(".tile-body");
    const mirrorHandlers = bodyEl ? mirrorTopologySyncMap.get(bodyEl) : undefined;
    let dispSel = optBar.querySelector<HTMLSelectElement>('select[aria-label="Display selector"]');
    if (m.displays.length > 0) {
      if (!dispSel) {
        if (!m.streaming) return false;
        dispSel = document.createElement("select");
        dispSel.className = "select-ctrl mono";
        dispSel.setAttribute("aria-label", "Display selector");
        const modeSel = optBar.querySelector('select[aria-label="Mirror transport mode"]');
        if (modeSel && modeSel.nextSibling) {
          optBar.insertBefore(dispSel, modeSel.nextSibling);
        } else {
          optBar.appendChild(dispSel);
        }
        dispSel.onchange = () => {
          if (mirrorHandlers) {
            mirrorHandlers.selectDisplay(dispSel!.value);
          } else {
            ctx.actions.updateMirror({ display: dispSel!.value });
          }
        };
      }
      dispSel.innerHTML = "";
      for (const d of m.displays) {
        const opt = document.createElement("option");
        opt.value = d;
        opt.textContent = d;
        if (d === m.display) opt.selected = true;
        dispSel.appendChild(opt);
      }
    } else if (dispSel && dispSel.parentNode) {
      dispSel.parentNode.removeChild(dispSel);
    }
    const img = elNode.querySelector<HTMLImageElement>(".mirror-img");
    if (img) {
      img.classList.toggle("is-flipped", m.flipH);
    }
    if (mirrorHandlers) mirrorHandlers.syncTopo();
    return true;
  },
};
