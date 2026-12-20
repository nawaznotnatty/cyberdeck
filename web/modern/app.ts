import { CyberdeckClient, TransportKind } from "../runtime/client";
import { drawDotClock, drawSparkline, formatTime } from "../runtime/dotmatrix";
import {
  AgentTileStatus,
  ApprovalPrompt,
  DeckDef,
  MAX_CHART_POINTS,
  MultiSpanWidget,
  TelemetrySnapshot,
  WireEnvelope,
  pushCappedPoint,
  sanitizeWidget,
} from "../runtime/types";

const TOKEN_KEY = "cyberdeck_token";
const THEME_KEY = "cyberdeck_theme";
const themes = ["dark", "light", "eink"];

let deck: DeckDef | null = null;
let activePageId = "";
let telemetry: TelemetrySnapshot = { timestamp: "", cpuPercent: 0, memPercent: 0, diskPercent: 0 };
let cpuHistory: number[] = [];
let gpuHistory: number[] = [];
let agentTiles: Record<string, AgentTileStatus> = {};
let feedbackStyles: Record<string, string> = {};
let capabilities: Record<string, any> = {};
let mediaState: any = { status: "Stopped", title: "", artist: "" };
let audioState: any = { masterVolume: 0.5, masterMuted: false, apps: [] };
let notes: Array<{ id: string; text: string; createdAt: string }> = [];
let files: Array<{ name: string; size: number }> = [];
let feedData: any = { services: [], hn: [] };
let pendingApproval: ApprovalPrompt | null = null;
let armToken = "";
let armTimer: number | null = null;
let editMode = false;
let ptyWS: WebSocket | null = null;
let ptyBuffer = "";

function el<T extends HTMLElement>(id: string): T {
  return document.getElementById(id) as T;
}

const storedToken = localStorage.getItem(TOKEN_KEY) || "";
const savedTheme = localStorage.getItem(THEME_KEY) || "dark";
document.documentElement.setAttribute("data-theme", savedTheme);

const client = new CyberdeckClient({
  token: storedToken,
  onEnvelope: handleEnvelope,
  onTransport: (kind: TransportKind) => {
    const badge = el("conn-badge");
    const dot = el("conn-dot");
    badge.textContent = kind.toUpperCase();
    dot.classList.toggle("offline", kind === "offline");
  },
  onUnauthorized: () => {
    showPairScreen();
  },
});

function showPairScreen(): void {
  el("shell").classList.add("hidden");
  el("pair-screen").classList.remove("hidden");
  client.requestJSON("GET", "/api/v1/pair/info", null, (err, _st, data) => {
    if (!err && data) {
      el("pair-host-fp").textContent =
        "Host: " + String(data.hostId || "").slice(0, 12) + " | FP: " + String(data.certFp || "").slice(0, 16) + (data.pairingOpen ? " | PAIR OPEN" : " | PAIR CLOSED");
    }
  });
}

function showShell(): void {
  el("pair-screen").classList.add("hidden");
  el("shell").classList.remove("hidden");
}

function bootstrap(): void {
  el("btn-theme").textContent = (document.documentElement.getAttribute("data-theme") || "dark").toUpperCase();

  el("btn-theme").onclick = () => {
    const cur = document.documentElement.getAttribute("data-theme") || "dark";
    const next = themes[(themes.indexOf(cur) + 1) % themes.length];
    document.documentElement.setAttribute("data-theme", next);
    localStorage.setItem(THEME_KEY, next);
    el("btn-theme").textContent = next.toUpperCase();
    renderClocks();
    updateLiveMeters();
  };

  el("btn-oled").onclick = () => {
    el("oled-screen").classList.remove("hidden");
    renderClocks();
  };
  el("oled-screen").onclick = () => {
    el("oled-screen").classList.add("hidden");
  };

  el("btn-legacy").onclick = () => {
    window.location.href = "/legacy/";
  };

  el("btn-edit").onclick = () => {
    editMode = !editMode;
    el("btn-edit").setAttribute("aria-pressed", editMode ? "true" : "false");
    el("editor-panel").classList.toggle("hidden", !editMode);
    if (editMode) renderEditor();
  };
  el("btn-close-editor").onclick = () => {
    editMode = false;
    el("btn-edit").setAttribute("aria-pressed", "false");
    el("editor-panel").classList.add("hidden");
  };
  el("btn-add-widget").onclick = () => {
    if (!deck) return;
    const page = deck.pages.find((p) => p.id === activePageId) || deck.pages[0];
    page.widgets.push({
      id: "tile-" + Date.now(),
      type: "button",
      title: "NEW MACRO",
      col: 0,
      row: Math.max(0, page.rows ? page.rows - 1 : 3),
      colSpan: 1,
      rowSpan: 1,
      scope: "macros:exec",
      action: { kind: "macro", target: "media_play_pause" },
    });
    renderDeck();
    renderEditor();
  };
  el("btn-save-deck").onclick = saveDeck;

  el("btn-arm").onclick = toggleArm;
  el("btn-approve").onclick = () => respondApproval(true);
  el("btn-deny").onclick = () => respondApproval(false);
  el("btn-pair-submit").onclick = submitPairing;

  loadInitialState();
}

function submitPairing(): void {
  const name = (el<HTMLInputElement>("pair-name").value || "Deck").trim();
  const pin = (el<HTMLInputElement>("pair-pin").value || "").trim();
  const pairToken = (el<HTMLInputElement>("pair-token").value || "").trim();
  el("pair-status").textContent = "Pairing...";
  client.requestJSON("POST", "/api/v1/pair/request", { deviceName: name, deviceType: "desktop", pin, pairToken }, (err, status, data) => {
    if (err) {
      el("pair-status").textContent = "Error: " + err.message;
      return;
    }
    if (status === 202) {
      el("pair-status").textContent = "Pending host approval (ID: " + data.requestId + "). Approve on Loopback Admin.";
      return;
    }
    if (data && (data.legacySessionToken || data.credential)) {
      const tok = data.credential || data.legacySessionToken;
      localStorage.setItem(TOKEN_KEY, tok);
      client.setToken(tok);
      loadInitialState();
    }
  });
}

function loadInitialState(): void {
  client.requestJSON("GET", "/api/v1/deck", null, (err, _st, d) => {
    if (err || !d) {
      showPairScreen();
      return;
    }
    deck = d as DeckDef;
    activePageId = deck.activePageId || (deck.pages[0] && deck.pages[0].id) || "";
    showShell();
    client.start();
    client.requestJSON("GET", "/api/v1/capabilities", null, (cErr, _cs, cap) => {
      if (!cErr && cap && cap.providers) capabilities = cap.providers;
      renderDeck();
    });
    client.requestJSON("GET", "/api/v1/telemetry", null, (tErr, _ts, t) => {
      if (!tErr && t) {
        telemetry = t;
        cpuHistory = pushCappedPoint(cpuHistory, t.cpuPercent || 0, MAX_CHART_POINTS);
        gpuHistory = pushCappedPoint(gpuHistory, t.gpuPercent || 0, MAX_CHART_POINTS);
        renderDeck();
      }
    });
    client.requestJSON("GET", "/api/v1/telemetry/history?limit=60", null, (hErr, _hs, h) => {
      if (!hErr && h && Array.isArray(h.points)) {
        cpuHistory = h.points.slice(-MAX_CHART_POINTS).map((p: any) => Number(p.cpuPercent) || 0);
        gpuHistory = h.points.slice(-MAX_CHART_POINTS).map((p: any) => Number(p.gpuPercent) || 0);
        renderDeck();
      }
    });
    client.requestJSON("GET", "/api/v1/notes", null, (nErr, _ns, n) => {
      if (!nErr && n && Array.isArray(n.notes)) notes = n.notes;
    });
    client.requestJSON("GET", "/api/v1/files", null, (fErr, _fs, f) => {
      if (!fErr && f && Array.isArray(f.files)) files = f.files;
    });
    client.sendCommand("state.sync", "", {}, (sErr, s) => {
      if (!sErr && s && s.agentTiles) agentTiles = s.agentTiles;
      renderDeck();
    });
    client.sendCommand("media.state", "", {}, (mErr, m) => {
      if (!mErr && m) mediaState = m;
    });
    client.sendCommand("audio.state", "", {}, (aErr, a) => {
      if (!aErr && a) audioState = a;
    });
    client.sendCommand("feeds.fetch", "", {}, (fdErr, fd) => {
      if (!fdErr && fd) feedData = fd;
    });
  });
}

function handleEnvelope(env: WireEnvelope): void {
  switch (env.type) {
    case "telemetry.snapshot":
      if (env.payload) {
        telemetry = env.payload;
        cpuHistory = pushCappedPoint(cpuHistory, telemetry.cpuPercent || 0, MAX_CHART_POINTS);
        gpuHistory = pushCappedPoint(gpuHistory, telemetry.gpuPercent || 0, MAX_CHART_POINTS);
        updateLiveMeters();
      }
      break;
    case "deck.updated":
      if (env.payload) {
        deck = env.payload;
        activePageId = deck!.activePageId || activePageId;
        renderDeck();
      }
      break;
    case "agent.status":
      if (env.payload && env.payload.tileId) {
        agentTiles[env.payload.tileId] = env.payload;
        renderDeck();
      }
      break;
    case "feedback.update":
      if (env.payload && env.payload.feedbacks) {
        const map: Record<string, string> = {};
        for (const wid in env.payload.feedbacks) {
          const list = env.payload.feedbacks[wid];
          if (Array.isArray(list) && list.length > 0 && list[0].style) {
            map[wid] = String(list[0].style);
          }
        }
        feedbackStyles = map;
        renderDeck();
      }
      break;
    case "approval.request":
      if (env.payload) {
        pendingApproval = env.payload;
        renderApproval();
      }
      break;
    case "approval.resolved":
      if (pendingApproval && env.payload && env.payload.id === pendingApproval.id) {
        pendingApproval = null;
        renderApproval();
      }
      break;
    case "note.added":
      if (env.payload) {
        notes.unshift(env.payload);
        renderDeck();
      }
      break;
  }
}

function renderApproval(): void {
  const banner = el("approval-banner");
  if (!pendingApproval || pendingApproval.status !== "pending") {
    banner.classList.add("hidden");
    return;
  }
  el("approval-title").textContent = pendingApproval.title;
  el("approval-detail").textContent = pendingApproval.detail || "";
  banner.classList.remove("hidden");
}

function respondApproval(approved: boolean): void {
  if (!pendingApproval) return;
  client.sendCommand("approval.respond", pendingApproval.id, { approved }, () => {
    pendingApproval = null;
    renderApproval();
  });
}

function resetArmUI(): void {
  armToken = "";
  if (armTimer !== null) {
    window.clearTimeout(armTimer);
    armTimer = null;
  }
  const btn = el("btn-arm");
  btn.textContent = "LOCKED";
  btn.setAttribute("aria-pressed", "false");
  btn.classList.remove("armed");
}

function toggleArm(): void {
  const btn = el("btn-arm");
  if (armToken) {
    client.requestJSON("POST", "/api/v1/interlock/lock", {}, () => {
      resetArmUI();
    });
    return;
  }
  // Arm ops:admin or terminal:pty depending on active page.
  const scope = activePageId === "ops" ? "terminal:pty" : "ops:admin";
  client.requestJSON("POST", "/api/v1/interlock/arm", { scope }, (err, _st, data) => {
    if (err || !data || !data.armToken) {
      btn.textContent = "DENIED";
      window.setTimeout(() => {
        if (!armToken) btn.textContent = "LOCKED";
      }, 1200);
      return;
    }
    armToken = data.armToken;
    btn.textContent = "ARMED";
    btn.setAttribute("aria-pressed", "true");
    btn.classList.add("armed");
    if (armTimer !== null) window.clearTimeout(armTimer);
    armTimer = window.setTimeout(() => {
      resetArmUI();
    }, 28000);
  });
}

function renderDeck(): void {
  if (!deck) return;
  const tabs = el("page-tabs");
  tabs.innerHTML = "";
  for (const p of deck.pages) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn tab-btn" + (p.id === activePageId ? " active" : "");
    if (p.id === activePageId) b.setAttribute("aria-current", "page");
    b.textContent = p.title;
    b.onclick = () => {
      activePageId = p.id;
      renderDeck();
      // Subscribe active page metrics cleanly.
      client.sendCommand("subscribe", p.id, { metrics: ["cpu", "mem", "disk", "gpu"] });
    };
    tabs.appendChild(b);
  }

  const page = deck.pages.find((p) => p.id === activePageId) || deck.pages[0];
  const grid = el("deck-grid");
  grid.innerHTML = "";
  const rawWidgets: any[] = [...(deck.stickyWidgets || []), ...(page.widgets || [])];
  for (const raw of rawWidgets) {
    const w = sanitizeWidget(raw);
    grid.appendChild(buildTile(w));
  }
  renderClocks();
  updateLiveMeters();
}

function buildTile(w: MultiSpanWidget): HTMLElement {
  const card = document.createElement("section");
  const fb = feedbackStyles[w.id] || "";
  card.className = "tile" + (w.sticky ? " sticky" : "") + (fb === "alert" ? " alert" : "");
  card.dataset.id = w.id;
  card.dataset.type = w.type;
  card.style.gridColumn = `${w.col + 1} / span ${w.colSpan}`;
  card.style.gridRow = `${w.row + 1} / span ${w.rowSpan}`;

  const head = document.createElement("div");
  head.className = "tile-head";
  const title = document.createElement("span");
  title.textContent = w.title;
  head.appendChild(title);
  if (w.sticky) {
    const tag = document.createElement("span");
    tag.className = "tile-pin";
    tag.textContent = "PIN";
    head.appendChild(tag);
  }
  card.appendChild(head);

  const body = document.createElement("div");
  body.className = "tile-body";

  switch (w.type) {
    case "clock": {
      const c = document.createElement("canvas");
      c.className = "clock-canvas";
      c.width = 280;
      c.height = 80;
      c.dataset.role = "clock-canvas";
      body.appendChild(c);
      break;
    }
    case "sparkline": {
      const val = document.createElement("div");
      val.className = "tile-val";
      val.id = "val-" + w.id;
      val.textContent = Math.round(telemetry.cpuPercent || 0) + "%";
      const c = document.createElement("canvas");
      c.className = "spark-canvas";
      c.width = 320;
      c.height = 64;
      c.id = "spark-" + w.id;
      body.appendChild(val);
      body.appendChild(c);
      break;
    }
    case "gauge": {
      const metric = String(w.config?.metric || "mem");
      const val = document.createElement("div");
      val.className = "tile-val";
      val.id = "gauge-val-" + w.id;
      const track = document.createElement("div");
      track.className = "meter-track";
      const fill = document.createElement("div");
      fill.className = "meter-fill";
      fill.id = "gauge-fill-" + w.id;
      track.appendChild(fill);
      body.appendChild(val);
      body.appendChild(track);
      card.dataset.metric = metric;
      break;
    }
    case "agent_status": {
      const st = agentTiles[w.id] || { state: String(w.config?.state || "idle"), progress: 0, message: String(w.config?.message || "Ready"), badge: "" };
      if (st.state === "blocked" || st.state === "error") card.classList.add("alert");
      const sLine = document.createElement("div");
      sLine.className = "tile-val tile-val-sm";
      sLine.textContent = st.state.toUpperCase() + (st.badge ? " // " + st.badge : "");
      const msg = document.createElement("div");
      msg.className = "mono tiny muted";
      msg.textContent = st.message || "";
      const track = document.createElement("div");
      track.className = "meter-track";
      const fill = document.createElement("div");
      fill.className = "meter-fill" + (st.state === "blocked" || st.state === "error" ? " critical" : "");
      fill.style.width = Math.max(0, Math.min(100, st.progress || 0)) + "%";
      track.appendChild(fill);
      body.appendChild(sLine);
      body.appendChild(msg);
      body.appendChild(track);
      break;
    }
    case "media": {
      const t = document.createElement("div");
      t.className = "mono media-title";
      t.textContent = mediaState.title || "No Active Media";
      const a = document.createElement("div");
      a.className = "tiny muted";
      a.textContent = mediaState.artist || mediaState.status || "Stopped";
      const row = document.createElement("div");
      row.className = "media-controls";
      for (const [label, cmd] of [["PREV", "Previous"], ["PLAY", "PlayPause"], ["NEXT", "Next"]]) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn";
        b.textContent = label;
        b.onclick = () => client.sendCommand("media.cmd", cmd, {}, (_e, st) => { if (st) { mediaState = st; renderDeck(); } });
        row.appendChild(b);
      }
      body.appendChild(t);
      body.appendChild(a);
      body.appendChild(row);
      break;
    }
    case "fader": {
      const row = document.createElement("div");
      row.className = "fader-row";
      const slider = document.createElement("input");
      slider.type = "range";
      slider.min = "0";
      slider.max = "100";
      slider.setAttribute("aria-label", "Master volume");
      slider.value = String(Math.round((audioState.masterVolume || 0) * 100));
      const read = document.createElement("span");
      read.className = "mono";
      read.textContent = slider.value + "%";
      slider.oninput = () => {
        read.textContent = slider.value + "%";
      };
      slider.onchange = () => {
        client.sendCommand("audio.set", "master", { volume: Number(slider.value) / 100 });
      };
      const muteBtn = document.createElement("button");
      muteBtn.type = "button";
      muteBtn.className = "btn" + (audioState.masterMuted ? " btn-crimson" : "");
      muteBtn.textContent = audioState.masterMuted ? "MUTED" : "MUTE";
      muteBtn.onclick = () => {
        const next = !audioState.masterMuted;
        audioState.masterMuted = next;
        client.sendCommand("audio.set", "master", { muted: next });
        renderDeck();
      };
      row.appendChild(slider);
      row.appendChild(read);
      row.appendChild(muteBtn);
      body.appendChild(row);
      break;
    }
    case "mixer": {
      const list = document.createElement("div");
      list.className = "list-tight";
      const apps: any[] = audioState.apps || [];
      if (!apps.length) {
        const empty = document.createElement("span");
        empty.className = "mono tiny muted";
        empty.textContent = capabilities.audio?.available ? "No active per-app streams" : "Audio backend offline";
        list.appendChild(empty);
      } else {
        for (const app of apps) {
          const row = document.createElement("div");
          row.className = "fader-row";
          const lbl = document.createElement("span");
          lbl.className = "mono tiny mixer-label";
          lbl.textContent = String(app.name || app.id).slice(0, 18);
          const sl = document.createElement("input");
          sl.type = "range";
          sl.min = "0";
          sl.max = "100";
          sl.setAttribute("aria-label", String(app.name || app.id) + " volume");
          sl.value = String(Math.round((app.volume || 0) * 100));
          sl.onchange = () => client.sendCommand("audio.set", String(app.id), { volume: Number(sl.value) / 100 });
          row.appendChild(lbl);
          row.appendChild(sl);
          list.appendChild(row);
        }
      }
      body.appendChild(list);
      break;
    }
    case "button":
    case "toggle": {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn" + (w.type === "toggle" && audioState.masterMuted ? " btn-crimson" : "");
      b.style.flex = "1";
      b.textContent = w.title;
      b.onclick = () => {
        if (w.action && w.action.kind === "macro") {
          client.sendCommand("macro.exec", w.action.target);
        }
      };
      body.appendChild(b);
      break;
    }
    case "touchpad": {
      const pad = document.createElement("div");
      pad.className = "touchpad-box";
      pad.textContent = capabilities.input?.available ? "DRAG POINTER / TAP CLICK" : "INPUT OFFLINE (SEE --doctor)";
      let lx = 0;
      let ly = 0;
      let down = false;
      pad.onpointerdown = (ev) => { down = true; lx = ev.clientX; ly = ev.clientY; };
      pad.onpointermove = (ev) => {
        if (!down) return;
        const dx = Math.round(ev.clientX - lx);
        const dy = Math.round(ev.clientY - ly);
        lx = ev.clientX;
        ly = ev.clientY;
        if (dx || dy) client.sendCommand("input.pointer", "", { kind: "move", dx, dy });
      };
      pad.onpointerup = () => { down = false; };
      const clicks = document.createElement("div");
      clicks.className = "media-controls";
      for (const btn of ["left", "right"]) {
        const cb = document.createElement("button");
        cb.type = "button";
        cb.className = "btn";
        cb.textContent = btn.toUpperCase() + " CLICK";
        cb.onclick = () => client.sendCommand("input.pointer", "", { kind: "click", button: btn });
        clicks.appendChild(cb);
      }
      body.appendChild(pad);
      body.appendChild(clicks);
      break;
    }
    case "mirror": {
      const placeholder = document.createElement("div");
      placeholder.className = "touchpad-box";
      placeholder.style.minHeight = "120px";
      placeholder.textContent = "MIRROR STANDBY — PRESS START";
      const img = document.createElement("img");
      img.className = "mirror-img hidden";
      img.alt = "Desktop mirror";
      const ctrl = document.createElement("button");
      ctrl.type = "button";
      ctrl.className = "btn";
      ctrl.textContent = "START MJPEG STREAM";
      let streaming = false;
      ctrl.onclick = () => {
        streaming = !streaming;
        if (streaming) {
          placeholder.classList.add("hidden");
          img.classList.remove("hidden");
          img.src = "/api/v1/mirror/stream" + client.authQuery() + (client.authQuery() ? "&" : "?") + "w=800&fps=4";
          ctrl.textContent = "STOP STREAM";
        } else {
          img.removeAttribute("src");
          img.classList.add("hidden");
          placeholder.classList.remove("hidden");
          ctrl.textContent = "START MJPEG STREAM";
        }
      };
      body.appendChild(placeholder);
      body.appendChild(img);
      body.appendChild(ctrl);
      break;
    }
    case "terminal": {
      const out = document.createElement("pre");
      out.className = "pty-out";
      out.textContent = ptyBuffer || "Press ARM (top bar) then CONNECT PTY.\n";
      const row = document.createElement("div");
      row.className = "fader-row";
      const inp = document.createElement("input");
      inp.className = "input mono";
      inp.placeholder = "command...";
      inp.onkeydown = (ev) => {
        if (ev.key === "Enter" && ptyWS && ptyWS.readyState === 1) {
          ptyWS.send(JSON.stringify({ type: "pty.data", data: inp.value + "\n" }));
          inp.value = "";
        }
      };
      const conn = document.createElement("button");
      conn.type = "button";
      conn.className = "btn btn-crimson";
      conn.textContent = ptyWS ? "DISCONNECT" : "CONNECT PTY";
      conn.onclick = () => {
        if (ptyWS) {
          ptyWS.close();
          ptyWS = null;
          renderDeck();
          return;
        }
        if (!armToken) {
          out.textContent += "[ERROR] Switch LOCKED -> ARMED first.\n";
          return;
        }
        const proto = window.location.protocol === "https:" ? "wss://" : "ws://";
        const url = proto + window.location.host + "/api/v1/pty/ws?token=" + encodeURIComponent(client.getToken()) + "&armToken=" + encodeURIComponent(armToken);
        // Single-use armToken is consumed during upgrade; reset UI immediately to LOCKED.
        resetArmUI();
        ptyWS = new WebSocket(url);
        ptyWS.onmessage = (ev) => {
          try {
            const msg = JSON.parse(String(ev.data));
            if (msg.type === "pty.data") {
              ptyBuffer = (ptyBuffer + String(msg.payload)).slice(-8000);
              out.textContent = ptyBuffer;
              out.scrollTop = out.scrollHeight;
            }
          } catch (_e) {}
        };
        ptyWS.onclose = () => { ptyWS = null; };
        conn.textContent = "DISCONNECT";
      };
      row.appendChild(inp);
      row.appendChild(conn);
      body.appendChild(out);
      body.appendChild(row);
      break;
    }
    case "feed": {
      const list = document.createElement("div");
      list.className = "list-tight";
      const svcs: any[] = feedData.services || [];
      for (const s of svcs) {
        const row = document.createElement("div");
        row.className = "list-row";
        const nameSpan = document.createElement("span");
        nameSpan.className = "list-row-name";
        nameSpan.textContent = String(s.name || "");
        const stSpan = document.createElement("span");
        stSpan.className = "list-row-status";
        stSpan.style.color = s.up ? "var(--fg)" : "var(--accent)";
        stSpan.textContent = (s.up ? "UP" : "DOWN") + " " + String(Number(s.latencyMs) || 0) + "ms";
        row.appendChild(nameSpan);
        row.appendChild(stSpan);
        list.appendChild(row);
      }
      const hn: any[] = feedData.hn || [];
      for (const item of hn.slice(0, 4)) {
        const row = document.createElement("div");
        row.className = "list-row";
        row.textContent = String(item.title || "");
        list.appendChild(row);
      }
      if (!svcs.length && !hn.length) {
        const empty = document.createElement("span");
        empty.className = "mono tiny muted";
        empty.textContent = "Awaiting radar & feed sync...";
        list.appendChild(empty);
      }
      body.appendChild(list);
      break;
    }
    case "notes": {
      const form = document.createElement("div");
      form.className = "fader-row";
      const inp = document.createElement("input");
      inp.className = "input mono";
      inp.placeholder = "Quick note...";
      const save = document.createElement("button");
      save.type = "button";
      save.className = "btn";
      save.textContent = "ADD";
      save.onclick = () => {
        if (!inp.value.trim()) return;
        client.sendCommand("note.create", "", { text: inp.value.trim() });
        inp.value = "";
      };
      form.appendChild(inp);
      form.appendChild(save);
      const list = document.createElement("div");
      list.className = "list-tight";
      for (const n of notes.slice(0, 5)) {
        const r = document.createElement("div");
        r.className = "list-row";
        r.textContent = n.text;
        list.appendChild(r);
      }
      body.appendChild(form);
      body.appendChild(list);
      break;
    }
    case "files": {
      const upLabel = document.createElement("label");
      upLabel.className = "btn";
      upLabel.textContent = "UPLOAD FILE";
      const up = document.createElement("input");
      up.type = "file";
      up.className = "hidden";
      up.onchange = () => {
        if (!up.files || !up.files[0]) return;
        const fd = new FormData();
        fd.append("file", up.files[0]);
        fetch("/api/v1/files/upload", {
          method: "POST",
          headers: client.getToken() ? { Authorization: "Bearer " + client.getToken() } : {},
          body: fd,
        }).then(() => {
          client.requestJSON("GET", "/api/v1/files", null, (_e, _s, d) => {
            if (d && Array.isArray(d.files)) {
              files = d.files;
              renderDeck();
            }
          });
        });
      };
      upLabel.appendChild(up);
      const list = document.createElement("div");
      list.className = "list-tight";
      for (const f of files.slice(0, 4)) {
        const a = document.createElement("a");
        a.href = "/api/v1/files/download/" + encodeURIComponent(f.name) + client.authQuery();
        a.className = "mono tiny list-link";
        a.textContent = f.name + " (" + Math.ceil(f.size / 1024) + "KB)";
        list.appendChild(a);
      }
      body.appendChild(upLabel);
      body.appendChild(list);
      break;
    }
    default: {
      const fbBox = document.createElement("div");
      fbBox.className = "mono tiny muted";
      fbBox.textContent = "Unsupported tile type (" + w.type + ")";
      body.appendChild(fbBox);
    }
  }

  card.appendChild(body);
  return card;
}

function updateLiveMeters(): void {
  if (!deck) return;
  const page = deck.pages.find((p) => p.id === activePageId) || deck.pages[0];
  const all = [...(deck.stickyWidgets || []), ...(page.widgets || [])];
  const theme = document.documentElement.getAttribute("data-theme") || "dark";
  const fg = theme === "dark" ? "#F4F4F4" : "#0A0A0A";
  const grid = theme === "dark" ? "#2A2A2A" : theme === "light" ? "#D0D0D0" : "#888888";

  for (const raw of all) {
    const w = sanitizeWidget(raw);
    if (w.type === "sparkline") {
      const metric = String(w.config?.metric || "cpu");
      const val = metric === "gpu" ? telemetry.gpuPercent || 0 : telemetry.cpuPercent || 0;
      const pts = metric === "gpu" ? gpuHistory : cpuHistory;
      const ve = document.getElementById("val-" + w.id);
      if (ve) ve.textContent = Math.round(val) + "%";
      const cv = document.getElementById("spark-" + w.id) as HTMLCanvasElement | null;
      if (cv) drawSparkline(cv, pts, fg, "#D71921", 80, grid);
    } else if (w.type === "gauge") {
      const metric = String(w.config?.metric || "mem");
      let val = 0;
      if (metric === "mem") val = telemetry.memPercent || 0;
      else if (metric === "disk") val = telemetry.diskPercent || 0;
      else if (metric === "gpu") val = telemetry.gpuPercent || 0;
      else val = telemetry.cpuPercent || 0;
      const ve = document.getElementById("gauge-val-" + w.id);
      if (ve) ve.textContent = Math.round(val) + "%";
      const fl = document.getElementById("gauge-fill-" + w.id);
      if (fl) {
        fl.style.width = Math.max(0, Math.min(100, val)) + "%";
        fl.classList.toggle("critical", val >= 85);
      }
    }
  }
}

function renderClocks(): void {
  const theme = document.documentElement.getAttribute("data-theme") || "dark";
  const fg = theme === "dark" ? "#F4F4F4" : "#0A0A0A";
  const dim = theme === "dark" ? "#1E1E1E" : theme === "light" ? "#E2E2E2" : "#FFFFFF";
  const str = formatTime(new Date(), false);
  const canvases = document.querySelectorAll<HTMLCanvasElement>('canvas[data-role="clock-canvas"]');
  for (let i = 0; i < canvases.length; i++) {
    drawDotClock(canvases[i], str, fg, dim);
  }
  const oled = document.getElementById("oled-clock") as HTMLCanvasElement | null;
  if (oled && !el("oled-screen").classList.contains("hidden")) {
    drawDotClock(oled, formatTime(new Date(), true), "#F4F4F4", "#121212");
  }
}

function renderEditor(): void {
  if (!deck) return;
  const page = deck.pages.find((p) => p.id === activePageId) || deck.pages[0];
  const list = el("editor-list");
  list.innerHTML = "";
  for (let i = 0; i < page.widgets.length; i++) {
    const w = page.widgets[i];
    const row = document.createElement("div");
    row.className = "editor-row";
    const lbl = document.createElement("div");
    lbl.className = "editor-label mono tiny";
    const lblTitle = document.createElement("span");
    lblTitle.className = "editor-label-title";
    lblTitle.textContent = w.title || w.id;
    const lblMeta = document.createElement("span");
    lblMeta.className = "muted";
    lblMeta.textContent = `${w.id} · ${w.type}`;
    lbl.appendChild(lblTitle);
    lbl.appendChild(lblMeta);
    const coords = document.createElement("div");
    coords.className = "editor-coords";
    const makeNum = (val: number, label: string, minVal: number, onChange: (n: number) => void) => {
      const wrap = document.createElement("label");
      wrap.className = "editor-field";
      const cap = document.createElement("span");
      cap.className = "editor-field-lbl";
      cap.textContent = label;
      const n = document.createElement("input");
      n.type = "number";
      n.setAttribute("aria-label", `${w.id} ${label}`);
      n.value = String(val);
      n.min = String(minVal);
      n.max = "6";
      n.onchange = () => { onChange(Number(n.value)); renderDeck(); };
      wrap.appendChild(cap);
      wrap.appendChild(n);
      return wrap;
    };
    const del = document.createElement("button");
    del.type = "button";
    del.className = "btn";
    del.textContent = "DEL";
    del.setAttribute("aria-label", `Delete ${w.id}`);
    del.onclick = () => {
      page.widgets.splice(i, 1);
      renderDeck();
      renderEditor();
    };
    coords.appendChild(makeNum(w.col, "COL", 0, (v) => (w.col = v)));
    coords.appendChild(makeNum(w.row, "ROW", 0, (v) => (w.row = v)));
    coords.appendChild(makeNum(w.colSpan, "W", 1, (v) => (w.colSpan = Math.max(1, v))));
    coords.appendChild(makeNum(w.rowSpan, "H", 1, (v) => (w.rowSpan = Math.max(1, v))));
    coords.appendChild(del);
    row.appendChild(lbl);
    row.appendChild(coords);
    list.appendChild(row);
  }
  const cols = el("collections-list");
  cols.innerHTML = "";
  for (const col of deck.collections || []) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn" + (col.enabled ? " btn-crimson" : "");
    b.textContent = `TRIGGER: ${col.name} (${col.enabled ? "ON" : "OFF"})`;
    b.onclick = () => {
      col.enabled = !col.enabled;
      client.sendCommand("trigger.toggle", col.id, { enabled: col.enabled });
      renderEditor();
    };
    cols.appendChild(b);
  }
}

function saveDeck(): void {
  if (!deck) return;
  const msg = el("editor-msg");
  const headers: Record<string, string> = {};
  const hadArm = Boolean(armToken);
  if (armToken) headers["X-Cyberdeck-Arm-Token"] = armToken;
  client.requestJSON("PUT", "/api/v1/deck", deck, (err) => {
    if (hadArm) resetArmUI();
    msg.textContent = err ? "Save failed: " + err.message : "Deck saved atomically. Interlock reset to LOCKED.";
  }, headers);
}

function escapeHTML(s: string): string {
  return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c] || c));
}

window.setInterval(renderClocks, 1000);
bootstrap();
