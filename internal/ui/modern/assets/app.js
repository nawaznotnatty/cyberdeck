// Cyberdeck Modern - Tier 1 Client
// Progressive Transport: WebSocket -> SSE -> Long-Poll
// Zero eval, zero new Function, zero innerHTML with untrusted data

(() => {
  "use strict";

  // ==========================================================================
  // Constants & Configuration
  // ==========================================================================
  const ENDPOINTS = {
    WS: "/api/v1/ws",
    SSE: "/api/v1/events",
    POLL: "/api/v1/poll",
    MANIFEST: "/api/v1/manifest",
    ACTIONS: "/api/v1/actions",
  };

  const TRANSPORT_PRIORITY = ["ws", "sse", "poll"];
  const RECONNECT_BASE_MS = 1000;
  const RECONNECT_MAX_MS = 30000;
  const PING_INTERVAL_MS = 5000;
  const PONG_TIMEOUT_MS = 3000;

  // ==========================================================================
  // State
  // ==========================================================================
  const state = {
    transport: null,
    transportType: null,
    ws: null,
    es: null,
    pollTimer: null,
    reconnectTimer: null,
    reconnectAttempt: 0,
    pingTimer: null,
    pongTimer: null,
    lastPingSent: 0,
    seq: 0,
    manifest: null,
    pages: new Map(),
    currentPageId: null,
    widgets: new Map(),
    armed: false,
    editMode: false,
    dragSource: null,
    pendingApproval: null,
    latencySamples: [],
  };

  // ==========================================================================
  // DOM Element Cache
  // ==========================================================================
  const els = {
    transportStatus: null,
    pairStatus: null,
    approvalBanner: null,
    approvalPrompt: null,
    approvalActions: null,
    gridContainer: null,
    layoutToggle: null,
    layoutStatus: null,
    armedToggle: null,
    seqCounter: null,
    latencyDisplay: null,
  };

  // ==========================================================================
  // Utility Functions
  // ==========================================================================
  function qs(selector, root = document) {
    return root.querySelector(selector);
  }

  function qsa(selector, root = document) {
    return Array.from(root.querySelectorAll(selector));
  }

  function create(tag, props = {}, children = []) {
    const el = document.createElement(tag);
    Object.entries(props).forEach(([key, value]) => {
      if (key === "dataset") {
        Object.entries(value).forEach(([k, v]) => el.dataset[k] = v);
      } else if (key === "style") {
        Object.assign(el.style, value);
      } else if (key.startsWith("on") && typeof value === "function") {
        el.addEventListener(key.slice(2), value);
      } else {
        el.setAttribute(key, value);
      }
    });
    children.forEach(child => {
      if (typeof child === "string") {
        el.appendChild(document.createTextNode(child));
      } else if (child instanceof Node) {
        el.appendChild(child);
      }
    });
    return el;
  }

  function setText(el, text) {
    if (el) el.textContent = text;
  }

  function addClass(el, ...classes) {
    el.classList.add(...classes);
  }

  function removeClass(el, ...classes) {
    el.classList.remove(...classes);
  }

  function toggleClass(el, className, force) {
    el.classList.toggle(className, force);
  }

  function hasClass(el, className) {
    return el.classList.contains(className);
  }

  function now() {
    return performance.now();
  }

  function formatLatency(ms) {
    return `${Math.round(ms)}ms`;
  }

  function debounce(fn, ms) {
    let timer;
    return (...args) => {
      clearTimeout(timer);
      timer = setTimeout(() => fn(...args), ms);
    };
  }

  // ==========================================================================
  // Transport Layer
  // ==========================================================================
  function onTransportOpen() {
    state.reconnectAttempt = 0;
    updateTransportStatus("online");
    requestManifest();
    startPing();
  }

  function onTransportClose() {
    stopPing();
    updateTransportStatus("offline");
    scheduleReconnect();
  }

  function onTransportError(err) {
    console.error("[Transport] Error:", err);
  }

  function onTransportMessage(data) {
    try {
      const msg = JSON.parse(data);
      handleMessage(msg);
    } catch (e) {
      console.error("[Transport] Parse error:", e);
    }
  }

  function sendMessage(msg) {
    const payload = JSON.stringify(msg);
    switch (state.transportType) {
      case "ws":
        if (state.ws && state.ws.readyState === WebSocket.OPEN) {
          state.ws.send(payload);
        }
        break;
      case "sse":
      case "poll":
        fetch(ENDPOINTS.ACTIONS, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: payload,
        }).catch(console.error);
        break;
    }
  }

  // WebSocket Transport
  function tryWebSocket() {
    return new Promise((resolve, reject) => {
      try {
        const ws = new WebSocket(ENDPOINTS.WS.replace("http", "ws"));
        state.ws = ws;

        ws.onopen = () => {
          state.transportType = "ws";
          state.transport = ws;
          resolve();
        };

        ws.onmessage = (e) => onTransportMessage(e.data);
        ws.onclose = () => onTransportClose();
        ws.onerror = (e) => {
          onTransportError(e);
          reject(e);
        };
      } catch (e) {
        reject(e);
      }
    });
  }

  // SSE Transport
  function trySSE() {
    return new Promise((resolve, reject) => {
      try {
        const es = new EventSource(ENDPOINTS.SSE);
        state.es = es;

        es.onopen = () => {
          state.transportType = "sse";
          state.transport = es;
          resolve();
        };

        es.onmessage = (e) => onTransportMessage(e.data);
        es.onerror = () => {
          es.close();
          reject(new Error("SSE failed"));
        };
      } catch (e) {
        reject(e);
      }
    });
  }

  // Long-Poll Transport
  function tryLongPoll() {
    return new Promise((resolve) => {
      state.transportType = "poll";
      state.transport = { type: "poll" };
      resolve();
      pollLoop();
    });
  }

  function pollLoop() {
    if (state.transportType !== "poll") return;

    fetch(ENDPOINTS.POLL, { credentials: "include" })
      .then(res => {
        if (!res.ok) throw new Error(`Poll ${res.status}`);
        return res.json();
      })
      .then(data => {
        if (data && data.messages) {
          data.messages.forEach(onTransportMessage);
        }
      })
      .catch(err => {
        if (state.transportType === "poll") {
          console.error("[Poll] Error:", err);
        }
      })
      .finally(() => {
        if (state.transportType === "poll") {
          state.pollTimer = setTimeout(pollLoop, 2000);
        }
      });
  }

  // Transport Manager
  async function connectTransport() {
    for (const type of TRANSPORT_PRIORITY) {
      if (state.transport) break;

      try {
        switch (type) {
          case "ws": await tryWebSocket(); break;
          case "sse": await trySSE(); break;
          case "poll": await tryLongPoll(); break;
        }
        if (state.transport) {
          console.log(`[Transport] Connected via ${state.transportType.toUpperCase()}`);
          onTransportOpen();
          return;
        }
      } catch (e) {
        console.warn(`[Transport] ${type.toUpperCase()} failed:`, e.message);
      }
    }

    if (!state.transport) {
      console.error("[Transport] All transports exhausted");
      scheduleReconnect();
    }
  }

  function scheduleReconnect() {
    if (state.reconnectTimer) return;

    const delay = Math.min(
      RECONNECT_BASE_MS * Math.pow(2, state.reconnectAttempt) + Math.random() * 1000,
      RECONNECT_MAX_MS
    );
    state.reconnectAttempt++;

    state.reconnectTimer = setTimeout(() => {
      state.reconnectTimer = null;
      cleanupTransport();
      connectTransport();
    }, delay);
  }

  function cleanupTransport() {
    if (state.ws) {
      state.ws.onopen = state.ws.onmessage = state.ws.onclose = state.ws.onerror = null;
      state.ws.close();
      state.ws = null;
    }
    if (state.es) {
      state.es.onopen = state.es.onmessage = state.es.onerror = null;
      state.es.close();
      state.es = null;
    }
    if (state.pollTimer) {
      clearTimeout(state.pollTimer);
      state.pollTimer = null;
    }
    state.transport = null;
    state.transportType = null;
  }

  // Ping/Pong
  function startPing() {
    stopPing();
    state.pingTimer = setInterval(() => {
      if (state.transportType === "ws" && state.ws?.readyState === WebSocket.OPEN) {
        state.lastPingSent = now();
        state.ws.send(JSON.stringify({ type: "ping", timestamp: Date.now() }));
        state.pongTimer = setTimeout(() => {
          console.warn("[Transport] Pong timeout");
          state.ws.close();
        }, PONG_TIMEOUT_MS);
      }
    }, PING_INTERVAL_MS);
  }

  function stopPing() {
    if (state.pingTimer) clearInterval(state.pingTimer);
    if (state.pongTimer) clearTimeout(state.pongTimer);
    state.pingTimer = state.pongTimer = null;
  }

  // ==========================================================================
  // Message Handling
  // ==========================================================================
  function handleMessage(msg) {
    switch (msg.type) {
      case "pong":
        handlePong(msg);
        break;
      case "state_delta":
        handleStateDelta(msg);
        break;
      case "manifest":
        handleManifest(msg);
        break;
      case "approval_request":
        handleApprovalRequest(msg);
        break;
      case "approval_response":
        handleApprovalResponse(msg);
        break;
      case "action_result":
        handleActionResult(msg);
        break;
      case "pairing_status":
        handlePairingStatus(msg);
        break;
      default:
        console.debug("[Message] Unknown type:", msg.type);
    }
  }

  function handlePong(msg) {
    if (state.pongTimer) {
      clearTimeout(state.pongTimer);
      state.pongTimer = null;
    }
    const rtt = now() - state.lastPingSent;
    state.latencySamples.push(rtt);
    if (state.latencySamples.length > 10) state.latencySamples.shift();
    updateLatencyDisplay();
  }

  function handleStateDelta(msg) {
    state.seq = msg.seq;
    updateSeqDisplay();

    if (msg.deltas) {
      msg.deltas.forEach(delta => applyDelta(delta));
    }
  }

  function applyDelta(delta) {
    const widget = state.widgets.get(delta.widget_id);
    if (!widget) return;

    const { path, value } = delta;
    const parts = path.split(".");
    let target = widget.data;

    for (let i = 0; i < parts.length - 1; i++) {
      if (!(parts[i] in target)) target[parts[i]] = {};
      target = target[parts[i]];
    }

    target[parts[parts.length - 1]] = value;
    renderWidget(widget);
  }

  function handleManifest(msg) {
    state.manifest = msg;
    state.pages.clear();

    if (msg.pages) {
      msg.pages.forEach(page => state.pages.set(page.id, page));
    }

    // Select first page or default
    const firstPage = state.pages.keys().next().value;
    if (firstPage) {
      switchPage(firstPage);
    }

    updatePairStatus(msg.paired ? "paired" : "unpaired");
  }

  function handleApprovalRequest(msg) {
    state.pendingApproval = msg;
    showApprovalBanner(msg.prompt, msg.actions);
  }

  function handleApprovalResponse(msg) {
    hideApprovalBanner();
    state.pendingApproval = null;
  }

  function handleActionResult(msg) {
    // Could show toast/notification
    console.log("[Action] Result:", msg);
  }

  function handlePairingStatus(msg) {
    updatePairStatus(msg.status);
  }

  // ==========================================================================
  // Manifest & Page Management
  // ==========================================================================
  function requestManifest() {
    fetch(ENDPOINTS.MANIFEST, { credentials: "include" })
      .then(res => res.json())
      .then(handleManifest)
      .catch(err => console.error("[Manifest] Fetch failed:", err));
  }

  function switchPage(pageId) {
    const page = state.pages.get(pageId);
    if (!page) return;

    state.currentPageId = pageId;
    renderPage(page);
  }

  // ==========================================================================
  // Rendering
  // ==========================================================================
  function renderPage(page) {
    const container = els.gridContainer;
    container.innerHTML = "";

    // Apply grid template from page config
    if (page.grid_template_columns) {
      container.style.gridTemplateColumns = page.grid_template_columns;
    }
    if (page.grid_template_rows) {
      container.style.gridTemplateRows = page.grid_template_rows;
    }

    // Sort widgets by coord for consistent rendering
    const widgets = (page.widgets || []).sort((a, b) => {
      const ar = a.coord?.row ?? 0;
      const ac = a.coord?.col ?? 0;
      const br = b.coord?.row ?? 0;
      const bc = b.coord?.col ?? 0;
      return ar - br || ac - bc;
    });

    widgets.forEach(widgetDef => {
      const widget = createWidget(widgetDef);
      state.widgets.set(widgetDef.id, widget);
      container.appendChild(widget.element);
    });
  }

  function createWidget(def) {
    const span = def.span || { cols: 1, rows: 1 };
    const coord = def.coord || { col: 0, row: 0 };

    const el = create("div", {
      className: `widget-tile ${def.widget_type}-widget`,
      dataset: {
        widgetId: def.id,
        widgetType: def.widget_type,
      },
      style: {
        gridColumn: `span ${span.cols}`,
        gridRow: `span ${span.rows}`,
      },
    }, [
      create("div", { className: "widget-header" }, [
        create("span", { className: "widget-title" }, def.title || def.id),
        create("span", { className: "widget-type" }, def.widget_type),
      ]),
      create("div", { className: "widget-body" }),
      create("div", { className: "drag-handle", title: "Drag to reorder" }, "⋮⋮"),
    ]);

    const widget = {
      id: def.id,
      def,
      element: el,
      data: { ...def.local_vars },
      feedback: def.feedback_bindings || [],
      actions: def.actions || [],
      triggers: def.triggers || [],
    };

    // Add drag handlers
    setupDragHandlers(widget);

    // Add click handlers for buttons
    if (def.widget_type === "button") {
      setupButtonHandlers(widget);
    }

    // Initial render
    renderWidget(widget);

    return widget;
  }

  function renderWidget(widget) {
    const body = widget.element.querySelector(".widget-body");
    if (!body) return;

    const { def, data, feedback } = widget;
    body.innerHTML = "";

    switch (def.widget_type) {
      case "gauge":
        renderGauge(body, data, feedback);
        break;
      case "sparkline":
        renderSparkline(body, data);
        break;
      case "button":
        renderButton(body, widget);
        break;
      case "status":
        renderStatus(body, data);
        break;
      default:
        renderGeneric(body, data);
    }

    // Apply feedback bindings
    applyFeedback(widget);
  }

  function renderGeneric(body, data) {
    Object.entries(data).forEach(([key, value]) => {
      const row = create("div", { style: { display: "flex", justifyContent: "space-between", marginBottom: "4px" } }, [
        create("span", { className: "status-key" }, key),
        create("span", { className: "status-value" }, String(value)),
      ]);
      body.appendChild(row);
    });
  }

  function renderGauge(body, data, feedback) {
    const value = data.value ?? 0;
    const max = data.max ?? 100;
    const min = data.min ?? 0;
    const pct = Math.max(0, Math.min(1, (value - min) / (max - min)));
    const warningThreshold = data.warning_threshold ?? 80;

    const canvas = create("canvas", { className: "gauge-canvas" });
    body.appendChild(canvas);

    const ctx = canvas.getContext("2d");
    const dpr = window.devicePixelRatio || 1;
    const rect = canvas.getBoundingClientRect();
    canvas.width = rect.width * dpr;
    canvas.height = rect.height * dpr;
    ctx.scale(dpr, dpr);

    const cx = rect.width / 2;
    const cy = rect.height / 2;
    const radius = Math.min(cx, cy) - 10;

    // Background arc
    ctx.beginPath();
    ctx.arc(cx, cy, radius, -Math.PI * 0.75, Math.PI * 0.75);
    ctx.strokeStyle = "#333";
    ctx.lineWidth = 8;
    ctx.lineCap = "round";
    ctx.stroke();

    // Value arc
    const startAngle = -Math.PI * 0.75;
    const endAngle = startAngle + Math.PI * 1.5 * pct;
    ctx.beginPath();
    ctx.arc(cx, cy, radius, startAngle, endAngle);
    ctx.strokeStyle = value > warningThreshold ? "#ff3333" : "#33ff33";
    ctx.lineWidth = 8;
    ctx.lineCap = "round";
    ctx.stroke();

    // Value text
    const valueEl = create("div", { className: "widget-value" + (value > warningThreshold ? " warning" : "") }, [
      document.createTextNode(String(Math.round(value))),
      create("span", { className: "widget-unit" }, data.unit || ""),
    ]);
    body.appendChild(valueEl);

    const labelEl = create("div", { className: "widget-label" }, def.title || "");
    body.appendChild(labelEl);
  }

  function renderSparkline(body, data) {
    const points = data.points || [];
    if (points.length < 2) return;

    const canvas = create("canvas", { className: "sparkline-canvas" });
    body.appendChild(canvas);

    const ctx = canvas.getContext("2d");
    const dpr = window.devicePixelRatio || 1;
    const rect = canvas.getBoundingClientRect();
    canvas.width = rect.width * dpr;
    canvas.height = rect.height * dpr;
    ctx.scale(dpr, dpr);

    const w = rect.width;
    const h = rect.height;
    const padding = 10;

    const min = Math.min(...points);
    const max = Math.max(...points);
    const range = max - min || 1;

    ctx.beginPath();
    points.forEach((pt, i) => {
      const x = padding + (i / (points.length - 1)) * (w - 2 * padding);
      const y = h - padding - ((pt - min) / range) * (h - 2 * padding);
      if (i === 0) ctx.moveTo(x, y);
      else ctx.lineTo(x, y);
    });

    ctx.strokeStyle = "#ff3333";
    ctx.lineWidth = 2;
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    ctx.stroke();

    // Current value
    const valueEl = create("div", { className: "widget-value" }, [
      document.createTextNode(String(points[points.length - 1])),
      create("span", { className: "widget-unit" }, data.unit || ""),
    ]);
    body.appendChild(valueEl);
  }

  function renderButton(body, widget) {
    const { def, data } = widget;
    const btn = create("button", {
      className: "widget-button",
      disabled: !state.armed && def.armed,
    }, def.label || "Execute");

    if (def.armed) {
      addClass(btn, "armed");
    }
    if (def.pending) {
      addClass(btn, "pending");
    }

    btn.addEventListener("click", () => executeWidgetAction(widget, def.actions?.[0]));
    body.appendChild(btn);
  }

  function renderStatus(body, data) {
    const list = create("div", { className: "status-list" });
    Object.entries(data).forEach(([key, value]) => {
      const item = create("div", { className: "status-item" }, [
        create("span", { className: "status-key" }, key),
        create("span", { className: `status-value ${typeof value === "string" ? value : ""}` }, String(value)),
      ]);
      list.appendChild(item);
    });
    body.appendChild(list);
  }

  function applyFeedback(widget) {
    const { feedback, data, element } = widget;

    feedback.forEach(fb => {
      const value = evaluateExpression(fb.expression, data);
      if (value === undefined) return;

      if (fb.target_property === "color" || fb.target_property === "background") {
        element.style.setProperty("--widget-color", value);
        const bar = element.querySelector(".widget-feedback-bar");
        if (bar) bar.style.background = value;
      } else if (fb.target_property === "label") {
        const labelEl = element.querySelector(".widget-label");
        if (labelEl) labelEl.textContent = value;
      }
    });
  }

  // Safe expression evaluation (no eval, no new Function)
  function evaluateExpression(expr, vars) {
    // Simple expression evaluator for: comparison, ternary, arithmetic, string concat
    // Only supports the subset used in feedback_bindings
    try {
      // Replace variable references
      let processed = expr;
      Object.keys(vars).forEach(key => {
        const regex = new RegExp(`\\b${key}\\b`, "g");
        processed = processed.replace(regex, String(vars[key]));
      });

      // Handle ternary: a > b ? 'x' : 'y'
      const ternaryMatch = processed.match(/^(.+?)\s*\?\s*(.+?)\s*:\s*(.+)$/);
      if (ternaryMatch) {
        const condition = evaluateCondition(ternaryMatch[1].trim());
        return condition ? evaluateExpression(ternaryMatch[2].trim(), {}) : evaluateExpression(ternaryMatch[3].trim(), {});
      }

      // Handle simple comparison: a > b
      const compMatch = processed.match(/^(.+?)\s*(==|!=|<=|>=|<|>)\s*(.+)$/);
      if (compMatch) {
        const left = parseFloat(compMatch[1]);
        const right = parseFloat(compMatch[3]);
        switch (compMatch[2]) {
          case ">": return left > right;
          case "<": return left < right;
          case ">=": return left >= right;
          case "<=": return left <= right;
          case "==": return left == right;
          case "!=": return left != right;
        }
      }

      // Handle arithmetic - safe evaluator without eval/new Function
      if (/^[\d\s+\-*/().]+$/.test(processed)) {
        return evaluateArithmetic(processed);
      }

      // String concatenation with +
      if (processed.includes("+")) {
        return processed.split("+").map(s => s.trim().replace(/^['"]|['"]$/g, "")).join("");
      }

      return processed;
    } catch {
      return undefined;
    }
  }

  function evaluateCondition(cond) {
    const match = cond.match(/^(.+?)\s*(==|!=|<=|>=|<|>)\s*(.+)$/);
    if (!match) return Boolean(cond);
    const left = parseFloat(match[1]);
    const right = parseFloat(match[3]);
    switch (match[2]) {
      case ">": return left > right;
      case "<": return left < right;
      case ">=": return left >= right;
      case "<=": return left <= right;
      case "==": return left == right;
      case "!=": return left != right;
    }
    return false;
  }

  // Safe arithmetic evaluator (shunting-yard algorithm) - no eval/new Function
  function evaluateArithmetic(expr) {
    const tokens = tokenize(expr);
    const rpn = toRPN(tokens);
    return evalRPN(rpn);
  }

  function tokenize(expr) {
    const tokens = [];
    let i = 0;
    while (i < expr.length) {
      const ch = expr[i];
      if (/\s/.test(ch)) { i++; continue; }
      if (/[\d.]/.test(ch)) {
        let num = "";
        while (i < expr.length && /[\d.]/.test(expr[i])) num += expr[i++];
        tokens.push({ type: "num", value: parseFloat(num) });
      } else if ("+-*/()".includes(ch)) {
        tokens.push({ type: "op", value: ch });
        i++;
      } else {
        i++;
      }
    }
    return tokens;
  }

  function precedence(op) {
    if (op === "+" || op === "-") return 1;
    if (op === "*" || op === "/") return 2;
    return 0;
  }

  function toRPN(tokens) {
    const output = [];
    const stack = [];
    for (const tok of tokens) {
      if (tok.type === "num") output.push(tok);
      else if (tok.type === "op") {
        const o1 = tok.value;
        while (stack.length && stack[stack.length - 1].type === "op") {
          const o2 = stack[stack.length - 1].value;
          if (o2 === "(") break;
          if (precedence(o2) >= precedence(o1)) output.push(stack.pop());
          else break;
        }
        stack.push(tok);
      } else if (tok.value === "(") {
        stack.push(tok);
      } else if (tok.value === ")") {
        while (stack.length && stack[stack.length - 1].value !== "(") {
          output.push(stack.pop());
        }
        stack.pop(); // remove "("
      }
    }
    while (stack.length) output.push(stack.pop());
    return output;
  }

  function evalRPN(rpn) {
    const stack = [];
    for (const tok of rpn) {
      if (tok.type === "num") stack.push(tok.value);
      else if (tok.type === "op") {
        const b = stack.pop();
        const a = stack.pop();
        switch (tok.value) {
          case "+": stack.push(a + b); break;
          case "-": stack.push(a - b); break;
          case "*": stack.push(a * b); break;
          case "/": stack.push(a / b); break;
        }
      }
    }
    return stack[0];
  }

  // ==========================================================================
  // Actions
  // ==========================================================================
  function executeWidgetAction(widget, actionDef) {
    if (!actionDef) return;

    const { type, action, params = {} } = actionDef;

    // Check armed requirement
    if (actionDef.armed && !state.armed) {
      showToast("Armed interlock required");
      return;
    }

    const payload = {
      type: "action",
      page_id: state.currentPageId,
      widget_id: widget.id,
      action,
      params,
      armed: state.armed,
    };

    sendMessage(payload);
  }

  function executeAction(action, params = {}) {
    if (!state.currentPageId) return;

    const payload = {
      type: "action",
      page_id: state.currentPageId,
      action,
      params,
      armed: state.armed,
    };

    sendMessage(payload);
  }

  // ==========================================================================
  // Approval Banner
  // ==========================================================================
  function showApprovalBanner(prompt, actions) {
    setText(els.approvalPrompt, prompt);
    els.approvalActions.innerHTML = "";

    actions.forEach(action => {
      const btn = create("button", {
        className: `approval-btn ${action === "confirm" || action === "approve" ? "confirm" : "deny"}`,
      }, action.charAt(0).toUpperCase() + action.slice(1));

      btn.addEventListener("click", () => respondToApproval(action));
      els.approvalActions.appendChild(btn);
    });

    removeClass(els.approvalBanner, "hidden");
  }

  function hideApprovalBanner() {
    addClass(els.approvalBanner, "hidden");
  }

  function respondToApproval(action) {
    if (!state.pendingApproval) return;

    sendMessage({
      type: "approval_response",
      request_id: state.pendingApproval.request_id,
      response: action,
    });
  }

  // ==========================================================================
  // Drag & Drop Layout Editor
  // ==========================================================================
  function setupDragHandlers(widget) {
    const handle = widget.element.querySelector(".drag-handle");
    if (!handle) return;

    handle.addEventListener("mousedown", e => startDrag(e, widget));
    handle.addEventListener("touchstart", e => startDrag(e.touches[0], widget), { passive: false });
  }

  function startDrag(event, widget) {
    if (!state.editMode) return;

    event.preventDefault();
    state.dragSource = widget;
    addClass(widget.element, "dragging");
    document.body.style.cursor = "grabbing";

    const onMove = debounce(e => {
      const target = document.elementFromPoint(e.clientX, e.clientY);
      if (target) {
        const targetWidget = target.closest(".widget-tile");
        if (targetWidget && targetWidget !== widget.element) {
          handleDragOver(targetWidget);
        }
      }
    }, 50);

    const onUp = () => {
      document.removeEventListener("mousemove", onMove);
      document.removeEventListener("mouseup", onUp);
      document.removeEventListener("touchmove", onMove);
      document.removeEventListener("touchend", onUp);
      endDrag();
    };

    document.addEventListener("mousemove", onMove);
    document.addEventListener("mouseup", onUp);
    document.addEventListener("touchmove", onMove, { passive: false });
    document.addEventListener("touchend", onUp);
  }

  function handleDragOver(targetEl) {
    qsa(".widget-tile").forEach(el => removeClass(el, "drag-over"));
    addClass(targetEl, "drag-over");
  }

  function endDrag() {
    if (!state.dragSource) return;

    const target = document.querySelector(".widget-tile.drag-over");
    if (target && target !== state.dragSource.element) {
      reorderWidgets(state.dragSource, state.widgets.get(target.dataset.widgetId));
    }

    qsa(".widget-tile").forEach(el => {
      removeClass(el, "dragging");
      removeClass(el, "drag-over");
    });

    document.body.style.cursor = "";
    state.dragSource = null;
  }

  function reorderWidgets(source, target) {
    if (!source || !target || source === target) return;

    const container = els.gridContainer;
    const sourceIndex = Array.from(container.children).indexOf(source.element);
    const targetIndex = Array.from(container.children).indexOf(target.element);

    if (sourceIndex < targetIndex) {
      container.insertBefore(source.element, target.element.nextSibling);
    } else {
      container.insertBefore(source.element, target.element);
    }

    // Persist new layout
    persistLayout();
  }

  function persistLayout() {
    const page = state.pages.get(state.currentPageId);
    if (!page) return;

    const widgets = Array.from(els.gridContainer.children).map((el, index) => {
      const widgetId = el.dataset.widgetId;
      const widgetDef = page.widgets.find(w => w.id === widgetId);
      if (widgetDef) {
        return { ...widgetDef, order: index };
      }
      return null;
    }).filter(Boolean);

    // In a real implementation, this would POST to the host
    console.log("[Layout] Persisted:", widgets);
  }

  // ==========================================================================
  // Button Handlers
  // ==========================================================================
  function setupButtonHandlers(widget) {
    const btn = widget.element.querySelector(".widget-button");
    if (!btn) return;
  }

  // ==========================================================================
  // UI Updates
  // ==========================================================================
  function updateTransportStatus(status) {
    const el = els.transportStatus;
    if (!el) return;

    removeClass(el, "online", "offline", "connecting");
    addClass(el, status);
    setText(el, status.toUpperCase());
  }

  function updatePairStatus(status) {
    const el = els.pairStatus;
    if (!el) return;

    removeClass(el, "paired", "unpaired", "pairing");
    addClass(el, status);
    setText(el, status.toUpperCase());
  }

  function updateSeqDisplay() {
    setText(els.seqCounter, `SEQ: ${state.seq}`);
    addClass(els.seqCounter, "active");
    setTimeout(() => removeClass(els.seqCounter, "active"), 100);
  }

  function updateLatencyDisplay() {
    if (state.latencySamples.length === 0) {
      setText(els.latencyDisplay, "RTT: —ms");
      return;
    }
    const avg = state.latencySamples.reduce((a, b) => a + b, 0) / state.latencySamples.length;
    setText(els.latencyDisplay, `RTT: ${formatLatency(avg)}`);
    addClass(els.latencyDisplay, "active");
  }

  function showToast(message) {
    // Simple toast notification
    const toast = create("div", {
      style: {
        position: "fixed",
        bottom: "20px",
        left: "50%",
        transform: "translateX(-50%)",
        padding: "8px 16px",
        background: "var(--accent-bg)",
        border: "1px solid var(--accent-border)",
        borderRadius: "4px",
        color: "var(--accent)",
        fontFamily: "var(--font-mono)",
        fontSize: "12px",
        zIndex: 1000,
        animation: "slideUp 0.2s ease",
      },
    }, message);
    document.body.appendChild(toast);
    setTimeout(() => toast.remove(), 3000);
  }

  // ==========================================================================
  // Event Handlers
  // ==========================================================================
  function onLayoutToggle() {
    state.editMode = !state.editMode;
    toggleClass(els.layoutToggle, "active", state.editMode);
    toggleClass(els.gridContainer, "edit-mode", state.editMode);
    els.layoutToggle.setAttribute("aria-pressed", state.editMode);
    setText(els.layoutStatus, state.editMode ? "EDIT MODE" : "");
    if (state.editMode) addClass(els.layoutStatus, "active");
    else removeClass(els.layoutStatus, "active");
  }

  function onArmedToggle() {
    state.armed = els.armedToggle.checked;
    // Update armed state on all buttons
    qsa(".widget-button.armed").forEach(btn => {
      btn.disabled = !state.armed;
    });
  }

  function onKeyDown(e) {
    // Escape closes approval banner
    if (e.key === "Escape" && !hasClass(els.approvalBanner, "hidden")) {
      respondToApproval("deny");
    }
  }

  // ==========================================================================
  // Initialization
  // ==========================================================================
  function cacheElements() {
    els.transportStatus = qs("#transportStatus");
    els.pairStatus = qs("#pairStatus");
    els.approvalBanner = qs("#approvalBanner");
    els.approvalPrompt = qs("#approvalPrompt");
    els.approvalActions = qs("#approvalActions");
    els.gridContainer = qs("#gridContainer");
    els.layoutToggle = qs("#layoutToggle");
    els.layoutStatus = qs("#layoutStatus");
    els.armedToggle = qs("#armedToggle");
    els.seqCounter = qs("#seqCounter");
    els.latencyDisplay = qs("#latencyDisplay");
  }

  function bindEvents() {
    els.layoutToggle.addEventListener("click", onLayoutToggle);
    els.armedToggle.addEventListener("change", onArmedToggle);
    document.addEventListener("keydown", onKeyDown);
  }

  function init() {
    cacheElements();
    bindEvents();
    connectTransport();

    // Enable armed toggle after successful connection (simulated)
    setTimeout(() => {
      els.armedToggle.disabled = false;
    }, 2000);
  }

  // Start when DOM ready
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();