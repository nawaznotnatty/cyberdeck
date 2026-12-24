import { CyberdeckClient } from "../runtime/client";
import { setBtnContent } from "./icons";
import { AppStore } from "./store";
import { OpsTabName, createEmptyState, formatUtcMillis, maskLocalPaths, onAppRuntimeReady, registerOpsTabOpener, syncBackgroundInert } from "./ui";

interface DoctorCapability {
  name: string;
  available: boolean;
  backend: string;
  detail?: string;
}

interface DoctorReport {
  version: string;
  os: string;
  arch: string;
  configDir?: string;
  safeMode: boolean;
  legacyHttpEnabled: boolean;
  lanIPs: string[];
  tailscaleIPs: string[];
  capabilities: DoctorCapability[];
  generatedAt?: string;
}

interface AuditLogEntry {
  time: string;
  level: string;
  msg: string;
  attrs?: Record<string, unknown>;
}

interface IndexedAuditLogEntry {
  entry: AuditLogEntry;
  attrsText: string;
  searchHay: string;
}

interface DisplayMeta {
  filename?: string;
  image_url?: string;
  refresh_rate?: number;
  host_state?: string;
  etag?: string;
  resolved_layout?: string;
  playlist_slot?: string;
}

type LogLevelFilter = "ALL" | "INFO" | "WARN" | "ERROR";

let initialized = false;

export function initOpsPanel(): void {
  if (initialized) return;
  initialized = true;

  let runtimeRef: { store: AppStore; client: CyberdeckClient } | null = null;
  let activeTab: OpsTabName = "doctor";
  let lastFocused: HTMLElement | null = null;
  let logsTimer: number | null = null;
  let logsAutoRefresh = false;
  let logLevel: LogLevelFilter = "ALL";
  let logSearch = "";
  let cachedLogEntries: IndexedAuditLogEntry[] = [];

  let simSize = "800x480";
  let simLayout = "quad";
  let simTheme = "eink";
  let simTime = "live";
  let simObjectUrl = "";
  let simReqSeq = 0;

  let tabBodyEl: HTMLElement | null = null;
  const tabBtns: Record<OpsTabName, HTMLButtonElement | null> = {
    doctor: null,
    logs: null,
    eink: null,
  };

  const getModal = (): HTMLElement | null => document.getElementById("ops-modal");

  const isOpen = (): boolean => {
    const m = getModal();
    return Boolean(m && !m.classList.contains("hidden"));
  };

  const stopLogsAutoRefresh = (): void => {
    if (logsTimer !== null) {
      window.clearInterval(logsTimer);
      logsTimer = null;
    }
  };

  const startLogsAutoRefresh = (loadLogs: () => void): void => {
    stopLogsAutoRefresh();
    logsTimer = window.setInterval(() => {
      if (isOpen() && activeTab === "logs") {
        loadLogs();
      } else {
        stopLogsAutoRefresh();
      }
    }, 3000);
  };

  const renderOpsTable = (headers: string[], rows: Array<Array<string | Node>>): HTMLElement => {
    const wrap = document.createElement("div");
    wrap.className = "ops-table-wrap";
    const table = document.createElement("table");
    table.className = "ops-log-table";
    const thead = document.createElement("thead");
    const hr = document.createElement("tr");
    for (const h of headers) {
      const th = document.createElement("th");
      th.textContent = h;
      hr.appendChild(th);
    }
    thead.appendChild(hr);
    table.appendChild(thead);

    const tbody = document.createElement("tbody");
    for (const cells of rows) {
      const tr = document.createElement("tr");
      for (const cell of cells) {
        const td = document.createElement("td");
        if (typeof cell === "string") {
          td.textContent = cell;
        } else {
          td.appendChild(cell);
        }
        tr.appendChild(td);
      }
      tbody.appendChild(tr);
    }
    table.appendChild(tbody);
    wrap.appendChild(table);
    return wrap;
  };

  const revokeSimUrl = (): void => {
    if (simObjectUrl) {
      try {
        URL.revokeObjectURL(simObjectUrl);
      } catch (_e) {}
      simObjectUrl = "";
    }
  };

  const closeModal = (): void => {
    const modal = getModal();
    if (!modal || modal.classList.contains("hidden")) return;
    stopLogsAutoRefresh();
    revokeSimUrl();
    simReqSeq++;
    modal.classList.add("hidden");
    syncBackgroundInert();
    if (lastFocused && typeof lastFocused.focus === "function") {
      lastFocused.focus();
    } else {
      const btnOps = document.getElementById("btn-ops");
      if (btnOps) btnOps.focus();
    }
    lastFocused = null;
  };

  const syncTabButtons = (): void => {
    const tabs: OpsTabName[] = ["doctor", "logs", "eink"];
    for (const t of tabs) {
      const b = tabBtns[t];
      if (!b) continue;
      const isAct = activeTab === t;
      b.className = "btn btn-pill" + (isAct ? " btn-inverted" : "");
      b.setAttribute("aria-selected", isAct ? "true" : "false");
    }
  };

  const renderScaffold = (): void => {
    const modal = getModal();
    if (!modal) return;
    modal.innerHTML = "";

    const card = document.createElement("div");
    card.className = "modal-card";

    const head = document.createElement("div");
    head.className = "modal-head";
    const titleWrap = document.createElement("span");
    titleWrap.className = "mono";
    const strong = document.createElement("strong");
    strong.textContent = "OPS";
    titleWrap.appendChild(strong);
    titleWrap.appendChild(document.createTextNode(" // DOCTOR, AUDIT LOGS & E-INK SIM"));

    const closeBtn = document.createElement("button");
    closeBtn.id = "btn-ops-close";
    closeBtn.type = "button";
    closeBtn.className = "btn btn-pill";
    setBtnContent(closeBtn, "close", "CLOSE");
    closeBtn.onclick = () => closeModal();

    head.appendChild(titleWrap);
    head.appendChild(closeBtn);
    card.appendChild(head);

    const tabsRow = document.createElement("div");
    tabsRow.className = "ops-tabs";
    tabsRow.setAttribute("role", "tablist");
    tabsRow.setAttribute("aria-label", "Ops diagnostics tabs");

    const tabDefs: Array<{ id: OpsTabName; label: string; icon: string }> = [
      { id: "doctor", label: "DOCTOR", icon: "activity" },
      { id: "logs", label: "AUDIT LOGS", icon: "terminal" },
      { id: "eink", label: "E-INK SIM", icon: "eink" },
    ];
    for (const td of tabDefs) {
      const b = document.createElement("button");
      b.type = "button";
      b.id = "ops-tab-" + td.id;
      b.setAttribute("role", "tab");
      setBtnContent(b, td.icon, td.label);
      b.onclick = () => {
        if (activeTab !== td.id) {
          switchTab(td.id);
        }
      };
      tabBtns[td.id] = b;
      tabsRow.appendChild(b);
    }
    card.appendChild(tabsRow);

    const body = document.createElement("div");
    body.id = "ops-panel-body";
    body.style.display = "flex";
    body.style.flexDirection = "column";
    body.style.gap = "10px";
    tabBodyEl = body;
    card.appendChild(body);

    modal.appendChild(card);

    modal.onclick = (ev) => {
      if (ev.target === modal) closeModal();
    };
    syncTabButtons();
  };

  const renderForbiddenNotice = (container: HTMLElement, feature: string): void => {
    container.innerHTML = "";
    const box = document.createElement("div");
    box.className = "empty-state mono tiny";
    box.style.borderColor = "var(--accent)";
    box.setAttribute("role", "alert");
    box.textContent = `Access denied (403): Viewing ${feature} requires the ops:admin scope. Re-pair or grant ops:admin in Loopback Admin.`;
    container.appendChild(box);
  };

  const renderDoctorTab = (container: HTMLElement): void => {
    container.innerHTML = "";
    const toolbar = document.createElement("div");
    toolbar.className = "modal-actions-row";
    toolbar.style.alignItems = "center";
    toolbar.style.justifyContent = "space-between";

    const status = document.createElement("span");
    status.className = "mono tiny muted";
    status.textContent = "Probing host diagnostics...";

    const refreshBtn = document.createElement("button");
    refreshBtn.type = "button";
    refreshBtn.className = "btn btn-pill";
    setBtnContent(refreshBtn, "sync", "REFRESH");

    toolbar.appendChild(status);
    toolbar.appendChild(refreshBtn);
    container.appendChild(toolbar);

    const content = document.createElement("div");
    content.style.display = "flex";
    content.style.flexDirection = "column";
    content.style.gap = "10px";
    container.appendChild(content);

    const loadDoctor = () => {
      if (!runtimeRef) {
        status.textContent = "Runtime not ready";
        return;
      }
      refreshBtn.disabled = true;
      status.textContent = "Fetching /api/v1/ops/doctor...";
      runtimeRef.client.requestJSON("GET", "/api/v1/ops/doctor", null, (err, httpStatus, data: DoctorReport | null) => {
        refreshBtn.disabled = false;
        if (activeTab !== "doctor" || !isOpen()) return;
        if (httpStatus === 403) {
          status.textContent = "HTTP 403 // ops:admin required";
          renderForbiddenNotice(content, "host diagnostics");
          return;
        }
        if (err || !data) {
          status.textContent = "Diagnostics unavailable";
          content.innerHTML = "";
          content.appendChild(createEmptyState("Doctor report failed: " + (err ? err.message : "unknown error")));
          return;
        }

        status.textContent = data.generatedAt ? `UPDATED ${formatUtcMillis(data.generatedAt)}` : "DOCTOR REPORT READY";
        if (data.generatedAt) status.title = data.generatedAt;
        content.innerHTML = "";

        const tags = document.createElement("div");
        tags.className = "modal-actions-row";
        const metaTags: Array<[string, boolean]> = [
          [`VER ${data.version || "--"}`, false],
          [`${(data.os || "").toUpperCase()}/${(data.arch || "").toUpperCase()}`, false],
          [`SAFE MODE: ${data.safeMode ? "ON" : "OFF"}`, Boolean(data.safeMode)],
          [`LEGACY HTTP: ${data.legacyHttpEnabled ? "ON" : "OFF"}`, false],
          [`LAN: ${Array.isArray(data.lanIPs) && data.lanIPs.length ? data.lanIPs.join(", ") : "NONE"}`, false],
          [
            `TAILSCALE: ${Array.isArray(data.tailscaleIPs) && data.tailscaleIPs.length ? data.tailscaleIPs.join(", ") : "NONE"}`,
            false,
          ],
        ];
        for (const [label, hot] of metaTags) {
          const t = document.createElement("span");
          t.className = "tag mono" + (hot ? " tag-accent" : "");
          t.textContent = label;
          tags.appendChild(t);
        }
        content.appendChild(tags);

        const caps = Array.isArray(data.capabilities) ? data.capabilities : [];
        if (!caps.length) {
          content.appendChild(createEmptyState("No provider capabilities reported."));
          return;
        }

        const tableRows = caps.map((cap): Array<string | Node> => {
          const badge = document.createElement("span");
          badge.className = "tag mono" + (cap.available ? "" : " tag-accent");
          badge.textContent = cap.available ? "AVAILABLE" : "UNAVAILABLE";
          const rawDetail = String(cap.detail || "");
          let detail = maskLocalPaths(rawDetail);
          if (!cap.available && !detail && String(cap.name || "").toLowerCase().includes("tray")) {
            detail = "Headless session — no desktop tray bus detected.";
          }
          return [
            String(cap.name || ""),
            badge,
            String(cap.backend || "--"),
            detail,
          ];
        });
        content.appendChild(renderOpsTable(["PROVIDER", "STATUS", "BACKEND", "DETAIL"], tableRows));
      });
    };

    refreshBtn.onclick = loadDoctor;
    loadDoctor();
  };

  const renderLogsTab = (container: HTMLElement): void => {
    container.innerHTML = "";

    const controls = document.createElement("div");
    controls.className = "modal-actions-row";
    controls.style.alignItems = "center";

    const lvlBtns: Array<{ level: LogLevelFilter; btn: HTMLButtonElement }> = [];
    const levels: LogLevelFilter[] = ["ALL", "INFO", "WARN", "ERROR"];
    for (const lv of levels) {
      const b = document.createElement("button");
      b.type = "button";
      b.textContent = lv;
      lvlBtns.push({ level: lv, btn: b });
      controls.appendChild(b);
    }

    const searchInp = document.createElement("input");
    searchInp.type = "search";
    searchInp.className = "input mono";
    searchInp.style.flex = "1 1 180px";
    searchInp.placeholder = "Filter logs...";
    searchInp.value = logSearch;
    searchInp.setAttribute("aria-label", "Filter audit logs");

    const autoBtn = document.createElement("button");
    autoBtn.type = "button";

    const refreshBtn = document.createElement("button");
    refreshBtn.type = "button";
    refreshBtn.className = "btn btn-pill";
    setBtnContent(refreshBtn, "sync", "REFRESH");

    const exportBtn = document.createElement("button");
    exportBtn.type = "button";
    exportBtn.className = "btn btn-pill";
    exportBtn.textContent = "EXPORT REDACTED";
    exportBtn.onclick = () => {
      const sanitized = cachedLogEntries.map((row) => ({
        time: row.entry.time,
        level: row.entry.level,
        msg: maskLocalPaths(row.entry.msg),
        attrs: row.attrsText,
      }));
      const blob = new Blob([JSON.stringify(sanitized, null, 2)], { type: "application/json" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = "cyberdeck-audit-logs-redacted.json";
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      window.setTimeout(() => URL.revokeObjectURL(url), 2000);
    };

    controls.appendChild(searchInp);
    controls.appendChild(autoBtn);
    controls.appendChild(exportBtn);
    controls.appendChild(refreshBtn);
    container.appendChild(controls);

    const statusLine = document.createElement("div");
    statusLine.className = "mono tiny muted";
    statusLine.textContent = "Loading redacted audit logs...";
    container.appendChild(statusLine);

    const tableHost = document.createElement("div");
    tableHost.style.maxHeight = "360px";
    tableHost.style.overflowY = "auto";
    container.appendChild(tableHost);

    const syncControls = () => {
      for (const item of lvlBtns) {
        const isAct = logLevel === item.level;
        item.btn.className = "btn btn-pill" + (isAct ? (item.level === "ERROR" ? " btn-crimson" : " btn-inverted") : "");
        item.btn.setAttribute("aria-pressed", isAct ? "true" : "false");
      }
      autoBtn.className = "btn btn-pill" + (logsAutoRefresh ? " btn-inverted" : "");
      autoBtn.setAttribute("aria-pressed", logsAutoRefresh ? "true" : "false");
      autoBtn.textContent = logsAutoRefresh ? "AUTO: ON" : "AUTO: OFF";
    };

    const renderEntriesTable = () => {
      tableHost.innerHTML = "";
      const q = logSearch.trim().toLowerCase();
      const filtered = q
        ? cachedLogEntries.filter((row) => row.searchHay.includes(q))
        : cachedLogEntries;

      if (!filtered.length) {
        tableHost.appendChild(createEmptyState(cachedLogEntries.length ? "No logs match search filter." : "No audit log entries recorded."));
        return;
      }

      const tableRows = filtered.map(({ entry: ent, attrsText }): Array<string | Node> => {
        const lvlBadge = document.createElement("span");
        const lvUp = String(ent.level || "INFO").toUpperCase();
        lvlBadge.className = "tag mono" + (lvUp === "ERROR" || lvUp === "WARN" ? " tag-accent" : "");
        lvlBadge.textContent = lvUp;
        const timeSpan = document.createElement("span");
        timeSpan.textContent = formatUtcMillis(ent.time);
        timeSpan.title = String(ent.time || "");
        return [
          timeSpan,
          lvlBadge,
          maskLocalPaths(String(ent.msg || "")),
          attrsText,
        ];
      });
      tableHost.appendChild(renderOpsTable(["TIME", "LEVEL", "MESSAGE", "ATTRS"], tableRows));
    };

    const loadLogs = () => {
      if (!runtimeRef) return;
      const lvlQuery = logLevel !== "ALL" ? `&level=${encodeURIComponent(logLevel)}` : "";
      runtimeRef.client.requestJSON(
        "GET",
        `/api/v1/ops/logs?limit=150${lvlQuery}`,
        null,
        (err, httpStatus, data: { entries?: AuditLogEntry[]; count?: number } | null) => {
          if (activeTab !== "logs" || !isOpen()) return;
          if (httpStatus === 403) {
            logsAutoRefresh = false;
            stopLogsAutoRefresh();
            syncControls();
            statusLine.textContent = "HTTP 403 // ops:admin required";
            renderForbiddenNotice(tableHost, "audit logs");
            return;
          }
          if (err || !data) {
            statusLine.textContent = "Audit log fetch failed";
            tableHost.innerHTML = "";
            tableHost.appendChild(createEmptyState("Failed to load logs: " + (err ? err.message : "unknown error")));
            return;
          }
          const rawEntries = Array.isArray(data.entries) ? data.entries : [];
          cachedLogEntries = rawEntries.map((entry) => {
            const redactVal = (v: unknown): unknown => {
              if (typeof v === "string") {
                const masked = maskLocalPaths(v);
                if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(masked)) {
                  return masked.slice(0, 8) + "...";
                }
                if (/^[A-Za-z0-9_-]{24,}$/.test(masked)) {
                  return masked.slice(0, 10) + "...";
                }
                return masked;
              }
              if (v && typeof v === "object" && !Array.isArray(v)) {
                const out: Record<string, unknown> = {};
                for (const k of Object.keys(v as Record<string, unknown>)) {
                  out[k] = redactVal((v as Record<string, unknown>)[k]);
                }
                return out;
              }
              return v;
            };
            const attrsText = entry.attrs ? JSON.stringify(redactVal(entry.attrs)) : "";
            return {
              entry,
              attrsText,
              searchHay: `${entry.time} ${entry.level} ${entry.msg} ${attrsText}`.toLowerCase(),
            };
          });
          statusLine.textContent = `SHOWING ${cachedLogEntries.length} REDACTED ENTRIES (NEWEST FIRST)`;
          renderEntriesTable();
        }
      );
    };

    for (const item of lvlBtns) {
      item.btn.onclick = () => {
        logLevel = item.level;
        syncControls();
        loadLogs();
      };
    }

    searchInp.oninput = () => {
      logSearch = searchInp.value;
      renderEntriesTable();
    };

    autoBtn.onclick = () => {
      logsAutoRefresh = !logsAutoRefresh;
      syncControls();
      if (logsAutoRefresh) startLogsAutoRefresh(loadLogs);
      else stopLogsAutoRefresh();
    };

    refreshBtn.onclick = loadLogs;

    syncControls();
    if (logsAutoRefresh) startLogsAutoRefresh(loadLogs);
    loadLogs();
  };

  const renderEInkTab = (container: HTMLElement): void => {
    container.innerHTML = "";

    const controls = document.createElement("div");
    controls.className = "modal-actions-row";
    controls.style.alignItems = "center";

    const mkSelect = (
      aria: string,
      options: Array<[string, string]>,
      current: string,
      onChange: (val: string) => void
    ): HTMLSelectElement => {
      const sel = document.createElement("select");
      sel.className = "select-ctrl mono";
      sel.setAttribute("aria-label", aria);
      for (const [val, lbl] of options) {
        const opt = document.createElement("option");
        opt.value = val;
        opt.textContent = lbl;
        if (val === current) opt.selected = true;
        sel.appendChild(opt);
      }
      sel.onchange = () => {
        onChange(sel.value);
        renderPreview();
      };
      return sel;
    };

    controls.appendChild(
      mkSelect(
        "E-Ink panel size",
        [
          ["400x300", "400×300"],
          ["800x480", "800×480"],
          ["1024x758", "1024×758"],
        ],
        simSize,
        (v) => {
          simSize = v;
        }
      )
    );
    controls.appendChild(
      mkSelect(
        "E-Ink layout",
        [
          ["hud", "HUD"],
          ["focus", "FOCUS"],
          ["agent", "AGENT"],
          ["radar", "RADAR"],
          ["quad", "4-QUADRANT"],
          ["playlist", "PLAYLIST (TIME)"],
        ],
        simLayout,
        (v) => {
          simLayout = v;
        }
      )
    );
    controls.appendChild(
      mkSelect(
        "E-Ink theme",
        [
          ["eink", "E-INK (6-COLOR)"],
          ["bw", "BW (2-COLOR)"],
          ["light", "LIGHT"],
          ["dark", "DARK"],
        ],
        simTheme,
        (v) => {
          simTheme = v;
        }
      )
    );
    controls.appendChild(
      mkSelect(
        "Simulated time",
        [
          ["live", "TIME: LIVE"],
          ["07:00", "07:00 (MORNING)"],
          ["13:00", "13:00 (WORKDAY)"],
          ["19:00", "19:00 (EVENING)"],
          ["23:00", "23:00 (NIGHT)"],
        ],
        simTime,
        (v) => {
          simTime = v;
        }
      )
    );

    const renderBtn = document.createElement("button");
    renderBtn.type = "button";
    renderBtn.className = "btn btn-crimson btn-pill";
    setBtnContent(renderBtn, "eink", "RENDER FRAME");
    controls.appendChild(renderBtn);

    container.appendChild(controls);

    const stage = document.createElement("div");
    stage.className = "eink-sim-stage";
    container.appendChild(stage);

    const renderPreview = () => {
      if (!runtimeRef) return;
      const reqId = ++simReqSeq;
      const parts = simSize.split("x");
      const w = Number(parts[0]) || 800;
      const h = Number(parts[1]) || 480;
      let qs = `w=${w}&h=${h}&theme=${encodeURIComponent(simTheme)}&layout=${encodeURIComponent(simLayout)}`;
      if (simTime !== "live") {
        qs += `&at=${encodeURIComponent(simTime)}`;
      }

      stage.innerHTML = "";
      const loadingTxt = document.createElement("div");
      loadingTxt.className = "mono tiny muted";
      loadingTxt.textContent = `Rendering ${w}×${h} (${simLayout.toUpperCase()} // ${simTheme.toUpperCase()})...`;
      stage.appendChild(loadingTxt);

      runtimeRef.client.requestJSON(
        "GET",
        "/api/v1/display?" + qs,
        null,
        (err, _status, meta: DisplayMeta | null) => {
          if (reqId !== simReqSeq || activeTab !== "eink" || !isOpen()) return;
          if (err || !meta) {
            stage.innerHTML = "";
            stage.appendChild(createEmptyState("E-Ink display metadata failed: " + (err ? err.message : "unknown")));
            return;
          }

          const rawFramePath = typeof meta.image_url === "string" ? meta.image_url : "";
          const validFramePath =
            rawFramePath.startsWith("/api/v1/") &&
            !rawFramePath.startsWith("//") &&
            !rawFramePath.startsWith("/\\");
          const framePath = validFramePath ? rawFramePath : "/api/v1/render/frame.png?" + qs;
          const tok = runtimeRef ? runtimeRef.client.getToken() : "";
          const headers: Record<string, string> = tok ? { Authorization: "Bearer " + tok } : {};

          fetch(framePath, { headers })
            .then((res) => {
              if (!res.ok) throw new Error("HTTP " + res.status);
              return res.blob();
            })
            .then((blob) => {
              const nextUrl = URL.createObjectURL(blob);
              if (reqId !== simReqSeq || activeTab !== "eink" || !isOpen()) {
                try {
                  URL.revokeObjectURL(nextUrl);
                } catch (_e) {}
                return;
              }
              revokeSimUrl();
              simObjectUrl = nextUrl;

              stage.innerHTML = "";
              const metaRow = document.createElement("div");
              metaRow.className = "modal-actions-row";
              metaRow.style.justifyContent = "center";

              const kb = blob.size / 1024;
              const withinBudget = blob.size <= 90 * 1024;
              const sizeTag = document.createElement("span");
              sizeTag.className = "tag mono" + (withinBudget ? "" : " tag-accent");
              sizeTag.textContent = `${kb.toFixed(1)} KB (${withinBudget ? "<= 90KB OK" : "> 90KB"})`;
              metaRow.appendChild(sizeTag);

              const layoutTag = document.createElement("span");
              layoutTag.className = "tag mono";
              layoutTag.textContent = `RESOLVED: ${String(meta.resolved_layout || simLayout).toUpperCase()}`;
              metaRow.appendChild(layoutTag);

              if (meta.playlist_slot) {
                const slotTag = document.createElement("span");
                slotTag.className = "tag tag-accent mono";
                slotTag.textContent = `SLOT: ${String(meta.playlist_slot).toUpperCase()}`;
                metaRow.appendChild(slotTag);
              }

              const rateTag = document.createElement("span");
              rateTag.className = "tag mono";
              rateTag.textContent = `REFRESH: ${meta.refresh_rate || 60}S`;
              metaRow.appendChild(rateTag);

              stage.appendChild(metaRow);

              const previewImg = document.createElement("img");
              previewImg.alt = `Simulated E-Ink ${w}x${h} frame`;
              previewImg.src = nextUrl;
              previewImg.style.maxWidth = "100%";
              previewImg.style.height = "auto";
              previewImg.style.border = "1px solid var(--border-strong)";
              previewImg.style.borderRadius = "6px";
              previewImg.style.background = "#FFFFFF";
              previewImg.style.imageRendering = "pixelated";
              previewImg.onerror = () => {
                stage.innerHTML = "";
                stage.appendChild(createEmptyState("E-Ink preview could not decode image frame."));
                const retryBtn = document.createElement("button");
                retryBtn.type = "button";
                retryBtn.className = "btn btn-pill";
                retryBtn.textContent = "RETRY";
                retryBtn.onclick = renderPreview;
                stage.appendChild(retryBtn);
              };
              stage.appendChild(previewImg);

              const dlBtn = document.createElement("button");
              dlBtn.type = "button";
              dlBtn.className = "btn btn-pill";
              dlBtn.textContent = "DOWNLOAD FRAME";
              dlBtn.onclick = () => {
                const a = document.createElement("a");
                a.href = nextUrl;
                a.download = `cyberdeck-eink-${w}x${h}-${simLayout}.png`;
                document.body.appendChild(a);
                a.click();
                document.body.removeChild(a);
              };
              stage.appendChild(dlBtn);
            })
            .catch((fetchErr: unknown) => {
              if (reqId !== simReqSeq || activeTab !== "eink" || !isOpen()) return;
              stage.innerHTML = "";
              const msg = fetchErr instanceof Error ? fetchErr.message : "frame fetch failed";
              stage.appendChild(createEmptyState("E-Ink render failed: " + msg));
              const retryBtn = document.createElement("button");
              retryBtn.type = "button";
              retryBtn.className = "btn btn-pill";
              retryBtn.textContent = "RETRY";
              retryBtn.onclick = renderPreview;
              stage.appendChild(retryBtn);
            });
        }
      );
    };

    renderBtn.onclick = renderPreview;
    renderPreview();
  };

  const renderActiveTab = (): void => {
    if (!tabBodyEl) return;
    if (activeTab !== "logs") {
      stopLogsAutoRefresh();
    }
    if (activeTab !== "eink") {
      revokeSimUrl();
      simReqSeq++;
    }
    if (activeTab === "doctor") {
      renderDoctorTab(tabBodyEl);
    } else if (activeTab === "logs") {
      renderLogsTab(tabBodyEl);
    } else {
      renderEInkTab(tabBodyEl);
    }
  };

  const switchTab = (tab: OpsTabName): void => {
    activeTab = tab;
    syncTabButtons();
    renderActiveTab();
  };

  const openModal = (tab: OpsTabName): void => {
    const modal = getModal();
    if (!modal) return;
    if (!isOpen()) {
      lastFocused = document.activeElement as HTMLElement | null;
      modal.classList.remove("hidden");
      syncBackgroundInert();
      renderScaffold();
    }
    switchTab(tab);
    const focusTarget = tabBtns[tab] || document.getElementById("btn-ops-close");
    if (focusTarget) focusTarget.focus();
  };

  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && isOpen()) {
      ev.preventDefault();
      closeModal();
    }
  });

  registerOpsTabOpener((tab) => {
    openModal(tab);
  });

  onAppRuntimeReady((rt) => {
    runtimeRef = rt;
    if (isOpen()) {
      renderActiveTab();
    }
  });
}
