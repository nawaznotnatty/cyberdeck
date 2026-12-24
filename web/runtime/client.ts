import {
  AudioPeak,
  AudioRoutingProfile,
  CalendarEvent,
  CropRect,
  DailyAgentBudget,
  FleetHostRef,
  FocusState,
  GitStatus,
  ShareQRResponse,
  StarterTemplate,
  StreamDeckImportReport,
  ThemePack,
  WebRTCAnswerResponse,
  WireEnvelope,
} from "./types";

export type TransportKind = "ws" | "sse" | "xhr" | "offline";

export interface ClientOptions {
  token?: string;
  onEnvelope: (env: WireEnvelope) => void;
  onTransport: (kind: TransportKind) => void;
  onUnauthorized: () => void;
}

/**
 * Framework-free three-tier transport negotiator (WebSocket -> SSE -> XHR polling)
 * with single-shot fallback guards, cancellable retry timers, and jittered backoff.
 * Compatible down to Android 4.4 / iOS 9 once transpiled to ES5.
 */
export class CyberdeckClient {
  private token: string;
  private onEnvelope: (env: WireEnvelope) => void;
  private onTransport: (kind: TransportKind) => void;
  private onUnauthorized: () => void;
  private ws: WebSocket | null = null;
  private sse: EventSource | null = null;
  private pollTimer: number | null = null;
  private retryTimer: number | null = null;
  private closed = false;
  private seq = 0;
  private cmdSeq = 0;
  private retries = 0;
  private pollFailures = 0;

  constructor(opts: ClientOptions) {
    this.token = opts.token || "";
    this.onEnvelope = opts.onEnvelope;
    this.onTransport = opts.onTransport;
    this.onUnauthorized = opts.onUnauthorized;
  }

  public setToken(tok: string): void {
    this.token = tok;
  }

  public getToken(): string {
    return this.token;
  }

  public authQuery(): string {
    return this.token ? "?token=" + encodeURIComponent(this.token) : "";
  }

  private handleJSONResponse(
    xhr: XMLHttpRequest,
    cb: (err: Error | null, status: number, data: any) => void
  ): void {
    if (xhr.readyState !== 4) return;
    if (xhr.status === 401) {
      this.onUnauthorized();
    }
    let parsed: any = null;
    try {
      parsed = xhr.responseText ? JSON.parse(xhr.responseText) : null;
    } catch (_e) {
      parsed = null;
    }
    if (xhr.status >= 200 && xhr.status < 300) {
      cb(null, xhr.status, parsed);
    } else {
      const msg = parsed && parsed.error ? String(parsed.error) : xhr.status === 0 ? "network error" : "HTTP " + xhr.status;
      cb(new Error(msg), xhr.status, parsed);
    }
  }

  private nextCmdId(): string {
    return Date.now() + "-" + (++this.cmdSeq);
  }

  public requestJSON(
    method: string,
    path: string,
    body: unknown,
    cb: (err: Error | null, status: number, data: any) => void,
    extraHeaders?: Record<string, string>
  ): void {
    const xhr = new XMLHttpRequest();
    let settled = false;
    xhr.open(method, path, true);
    xhr.timeout = 15000;
    xhr.setRequestHeader("Content-Type", "application/json");
    if (this.token) {
      xhr.setRequestHeader("Authorization", "Bearer " + this.token);
    }
    if (extraHeaders) {
      for (const k in extraHeaders) {
        if (Object.prototype.hasOwnProperty.call(extraHeaders, k)) {
          xhr.setRequestHeader(k, extraHeaders[k]);
        }
      }
    }
    xhr.ontimeout = () => {
      if (settled) return;
      settled = true;
      cb(new Error("request timeout"), 0, null);
    };
    xhr.onreadystatechange = () => {
      if (settled || xhr.readyState !== 4) return;
      settled = true;
      this.handleJSONResponse(xhr, cb);
    };
    xhr.send(body === null || body === undefined ? null : JSON.stringify(body));
  }

  public uploadFile(
    path: string,
    file: File,
    cb: (err: Error | null, status: number, data: any) => void,
    extraHeaders?: Record<string, string>
  ): void {
    var xhr = new XMLHttpRequest();
    var settled = false;
    xhr.open("POST", path, true);
    xhr.timeout = 120000;
    if (this.token) {
      xhr.setRequestHeader("Authorization", "Bearer " + this.token);
    }
    if (extraHeaders) {
      for (var k in extraHeaders) {
        if (Object.prototype.hasOwnProperty.call(extraHeaders, k)) {
          xhr.setRequestHeader(k, extraHeaders[k]);
        }
      }
    }
    xhr.ontimeout = () => {
      if (settled) return;
      settled = true;
      cb(new Error("upload timeout"), 0, null);
    };
    xhr.onreadystatechange = () => {
      if (settled || xhr.readyState !== 4) return;
      settled = true;
      this.handleJSONResponse(xhr, cb);
    };
    var fd = new FormData();
    fd.append("file", file);
    xhr.send(fd);
  }

  public listTemplates(
    cb: (err: Error | null, status: number, data: { templates: StarterTemplate[] } | null) => void
  ): void {
    this.requestJSON("GET", "/api/v1/templates", null, cb);
  }

  public applyTemplate(
    req: { templateId: string; mode: "merge" | "replace"; confirmOverwrite?: boolean; backupFirst?: boolean },
    cb: (err: Error | null, status: number, data: any) => void,
    armToken?: string
  ): void {
    var extraHeaders: Record<string, string> | undefined = undefined;
    if (armToken) {
      extraHeaders = { "X-Cyberdeck-Arm-Token": armToken };
    }
    this.requestJSON("POST", "/api/v1/deck/templates/apply", req, cb, extraHeaders);
  }

  public sendWebRTCOffer(
    req: { type: string; sdp: string; display?: string; w?: number; fps?: number; q?: number; crop?: CropRect },
    cb: (err: Error | null, status: number, data: WebRTCAnswerResponse | null) => void
  ): void {
    this.requestJSON("POST", "/api/v1/mirror/webrtc/offer", req, cb);
  }

  public getAudioPeak(
    cb: (err: Error | null, status: number, data: AudioPeak | null) => void
  ): void {
    this.requestJSON("GET", "/api/v1/audio/peak", null, cb);
  }

  public getAgentBudget(
    cb: (err: Error | null, status: number, data: DailyAgentBudget | null) => void
  ): void {
    this.requestJSON("GET", "/api/v1/agents/budget", null, cb);
  }

  public getGitStatus(
    widgetId: string,
    cb: (err: Error | null, status: number, data: GitStatus | null) => void
  ): void {
    var path = "/api/v1/git/status";
    if (widgetId) {
      path += "?widgetId=" + encodeURIComponent(widgetId);
    }
    this.requestJSON("GET", path, null, cb);
  }

  public getCalendarNext(
    cb: (
      err: Error | null,
      status: number,
      data: { next: CalendarEvent | null; inMeeting: boolean; focus: FocusState } | null
    ) => void
  ): void {
    this.requestJSON("GET", "/api/v1/calendar/next", null, cb);
  }

  public focusPomodoro(
    action: string,
    params: Record<string, unknown> | null,
    cb: (err: Error | null, status: number, data: FocusState | null) => void
  ): void {
    var payload: Record<string, unknown> = { action: action };
    if (params) {
      for (var k in params) {
        if (Object.prototype.hasOwnProperty.call(params, k)) {
          payload[k] = params[k];
        }
      }
    }
    this.requestJSON("POST", "/api/v1/focus/pomodoro", payload, cb);
  }

  public injectSnippet(
    id: string,
    armToken: string | undefined,
    cb: (err: Error | null, status: number, data: any) => void
  ): void {
    var extraHeaders: Record<string, string> | undefined = undefined;
    if (armToken) {
      extraHeaders = { "X-Cyberdeck-Arm-Token": armToken };
    }
    this.requestJSON(
      "POST",
      "/api/v1/snippets/" + encodeURIComponent(id) + "/inject",
      armToken ? { armToken: armToken } : {},
      cb,
      extraHeaders
    );
  }

  public createShareQR(
    req: { text?: string; file?: string },
    cb: (err: Error | null, status: number, data: ShareQRResponse | null) => void
  ): void {
    this.requestJSON("POST", "/api/v1/share/qr", req, cb);
  }

  public validateThemePack(
    pack: ThemePack,
    cb: (err: Error | null, status: number, data: any) => void
  ): void {
    this.requestJSON("POST", "/api/v1/theme/validate", pack, cb);
  }

  public wakeHost(
    req: { hostId?: string; mac?: string; broadcast?: string },
    armToken: string,
    cb: (err: Error | null, status: number, data: any) => void
  ): void {
    var extraHeaders: Record<string, string> = {};
    if (armToken) {
      extraHeaders["X-Cyberdeck-Arm-Token"] = armToken;
    }
    this.requestJSON("POST", "/api/v1/wol/wake", req, cb, extraHeaders);
  }

  public listFleetHosts(
    cb: (err: Error | null, status: number, data: { hosts: FleetHostRef[] } | null) => void
  ): void {
    this.requestJSON("GET", "/api/v1/fleet/hosts", null, cb);
  }

  public getFleetTelemetry(
    hostId: string,
    cb: (err: Error | null, status: number, data: any) => void
  ): void {
    this.requestJSON("GET", "/api/v1/fleet/" + encodeURIComponent(hostId) + "/telemetry", null, cb);
  }

  public getFleetDeck(
    hostId: string,
    cb: (err: Error | null, status: number, data: any) => void
  ): void {
    this.requestJSON("GET", "/api/v1/fleet/" + encodeURIComponent(hostId) + "/deck", null, cb);
  }

  public sendFleetCommand(
    hostId: string,
    action: string,
    target: string,
    params: Record<string, unknown> | undefined,
    cb: (err: Error | null, status: number, data: any) => void,
    armToken?: string
  ): void {
    var payload: Record<string, unknown> = {
      id: this.nextCmdId(),
      action: action,
      target: target,
      params: params || {},
    };
    var extraHeaders: Record<string, string> | undefined = undefined;
    if (armToken) {
      payload.armToken = armToken;
      extraHeaders = { "X-Cyberdeck-Arm-Token": armToken };
    }
    this.requestJSON(
      "POST",
      "/api/v1/fleet/" + encodeURIComponent(hostId) + "/command",
      payload,
      cb,
      extraHeaders
    );
  }

  public setFleetCredential(
    hostId: string,
    credential: string,
    armToken: string,
    cb: (err: Error | null, status: number, data: any) => void
  ): void {
    this.requestJSON(
      "POST",
      "/api/v1/fleet/hosts/" + encodeURIComponent(hostId) + "/credential",
      { credential: credential },
      cb,
      armToken ? { "X-Cyberdeck-Arm-Token": armToken } : undefined
    );
  }

  public deleteFleetCredential(
    hostId: string,
    armToken: string,
    cb: (err: Error | null, status: number, data: any) => void
  ): void {
    this.requestJSON(
      "DELETE",
      "/api/v1/fleet/hosts/" + encodeURIComponent(hostId) + "/credential",
      null,
      cb,
      armToken ? { "X-Cyberdeck-Arm-Token": armToken } : undefined
    );
  }

  public listAudioProfiles(
    cb: (err: Error | null, status: number, data: { profiles: AudioRoutingProfile[]; activeProfile: string } | null) => void
  ): void {
    this.requestJSON("GET", "/api/v1/audio/profiles", null, cb);
  }

  public applyAudioProfile(
    profileId: string,
    cb: (err: Error | null, status: number, data: any) => void
  ): void {
    this.requestJSON("POST", "/api/v1/audio/profiles/" + encodeURIComponent(profileId) + "/apply", {}, cb);
  }

  public saveAudioProfileSnapshot(
    profileId: string,
    payload: { name?: string; clientId?: string },
    cb: (err: Error | null, status: number, data: AudioRoutingProfile | null) => void
  ): void {
    this.requestJSON(
      "POST",
      "/api/v1/audio/profiles/" + encodeURIComponent(profileId) + "/snapshot",
      payload || {},
      cb
    );
  }

  public importStreamDeckPack(
    file: File,
    mode: "merge" | "replace",
    confirmOverwrite: boolean,
    cb: (err: Error | null, status: number, data: { deck?: any; report?: StreamDeckImportReport } | null) => void,
    armToken?: string
  ): void {
    var url = "/api/v1/deck/import/streamdeck?mode=" + encodeURIComponent(mode);
    if (confirmOverwrite) {
      url += "&confirmOverwrite=true";
    }
    var extraHeaders: Record<string, string> | undefined = undefined;
    if (armToken) {
      extraHeaders = { "X-Cyberdeck-Arm-Token": armToken };
    }
    this.uploadFile(url, file, cb, extraHeaders);
  }

  /**
   * Sends a command. When a response callback or armToken is provided, always routes via HTTP POST
   * so callers reliably receive the server JSON payload and never stall the WebSocket keepalive loop.
   */
  public sendCommand(
    action: string,
    target: string,
    params?: Record<string, unknown>,
    cb?: (err: Error | null, data: any) => void,
    armToken?: string
  ): void {
    var payload: any = { id: this.nextCmdId(), action: action, target: target, params: params || {} };
    if (armToken) {
      payload.armToken = armToken;
    }
    if (!cb && !armToken && this.ws && this.ws.readyState === 1) {
      try {
        this.ws.send(JSON.stringify(payload));
        return;
      } catch (_e) {
        // Fallback to HTTP POST.
      }
    }
    var extraHeaders: Record<string, string> | undefined = undefined;
    if (armToken) {
      extraHeaders = { "X-Cyberdeck-Arm-Token": armToken };
    }
    this.requestJSON("POST", "/api/v1/command", payload, function (err, _st, data) {
      if (cb) cb(err, data);
    }, extraHeaders);
  }

  public start(): void {
    this.cleanup();
    this.closed = false;
    this.pollFailures = 0;
    this.tryWebSocket();
  }

  public stop(): void {
    this.closed = true;
    this.cleanup();
    this.onTransport("offline");
  }

  private cleanup(): void {
    if (this.retryTimer !== null) {
      window.clearTimeout(this.retryTimer);
      this.retryTimer = null;
    }
    if (this.pollTimer !== null) {
      window.clearTimeout(this.pollTimer);
      this.pollTimer = null;
    }
    if (this.ws) {
      const w = this.ws;
      this.ws = null;
      w.onopen = null;
      w.onmessage = null;
      w.onerror = null;
      w.onclose = null;
      try {
        w.close();
      } catch (_e) {}
    }
    if (this.sse) {
      const s = this.sse;
      this.sse = null;
      s.onopen = null;
      s.onerror = null;
      try {
        s.close();
      } catch (_e) {}
    }
  }

  private scheduleRetry(fn: () => void): void {
    if (this.closed) return;
    if (this.retryTimer !== null) {
      window.clearTimeout(this.retryTimer);
    }
    this.retryTimer = window.setTimeout(() => {
      this.retryTimer = null;
      fn();
    }, this.backoffDelay());
  }

  private backoffDelay(): number {
    const base = Math.min(8000, 500 * Math.pow(2, this.retries));
    this.retries = Math.min(this.retries + 1, 5);
    return Math.floor(base * (0.7 + Math.random() * 0.6));
  }

  private tryWebSocket(): void {
    if (this.closed) return;
    if (typeof WebSocket === "undefined") {
      this.trySSE();
      return;
    }
    const proto = window.location.protocol === "https:" ? "wss://" : "ws://";
    const url = proto + window.location.host + "/api/v1/ws" + this.authQuery();
    let opened = false;
    let settled = false;
    try {
      const ws = new WebSocket(url);
      this.ws = ws;
      ws.onopen = () => {
        if (this.ws !== ws || this.closed) return;
        opened = true;
        this.retries = 0;
        this.pollFailures = 0;
        this.onTransport("ws");
      };
      ws.onmessage = (ev) => {
        if (this.ws !== ws) return;
        try {
          const env = JSON.parse(String(ev.data)) as WireEnvelope;
          if (env.seq && env.seq > this.seq) this.seq = env.seq;
          this.onEnvelope(env);
        } catch (_e) {}
      };
      ws.onerror = () => {
        if (this.ws !== ws || settled || opened) return;
        settled = true;
        this.ws = null;
        try {
          ws.close();
        } catch (_e) {}
        this.trySSE();
      };
      ws.onclose = () => {
        if (this.closed || settled) return;
        if (this.ws === ws) this.ws = null;
        settled = true;
        if (opened) {
          this.onTransport("offline");
          this.scheduleRetry(() => this.tryWebSocket());
        } else {
          this.trySSE();
        }
      };
    } catch (_e) {
      if (!settled) {
        settled = true;
        this.trySSE();
      }
    }
  }

  private trySSE(): void {
    if (this.closed) return;
    if (typeof EventSource === "undefined") {
      this.startPolling();
      return;
    }
    const url = "/api/v1/events" + this.authQuery();
    let opened = false;
    let settled = false;
    try {
      const sse = new EventSource(url);
      this.sse = sse;
      sse.onopen = () => {
        if (this.sse !== sse || this.closed) return;
        opened = true;
        this.retries = 0;
        this.pollFailures = 0;
        this.onTransport("sse");
      };
      sse.addEventListener("cyberdeck", (ev: any) => {
        if (this.sse !== sse) return;
        try {
          const env = JSON.parse(String(ev.data)) as WireEnvelope;
          if (env.seq && env.seq > this.seq) this.seq = env.seq;
          this.onEnvelope(env);
        } catch (_e) {}
      });
      sse.onerror = () => {
        if (this.sse !== sse || settled) return;
        settled = true;
        try {
          sse.close();
        } catch (_e) {}
        this.sse = null;
        if (!opened) {
          this.startPolling();
        } else if (!this.closed) {
          this.onTransport("offline");
          this.scheduleRetry(() => this.tryWebSocket());
        }
      };
    } catch (_e) {
      if (!settled) {
        settled = true;
        this.startPolling();
      }
    }
  }

  private startPolling(): void {
    if (this.closed) return;
    this.onTransport("xhr");
    const tick = () => {
      if (this.closed) return;
      this.requestJSON("GET", "/api/v1/poll?since=" + this.seq + "&timeout=3000", null, (err, _st, data) => {
        if (this.closed) return;
        if (!err && data) {
          if (this.pollFailures > 0) this.onTransport("xhr");
          this.pollFailures = 0;
          if (typeof data.seq === "number" && data.seq > this.seq) {
            this.seq = data.seq;
          }
          if (Array.isArray(data.events)) {
            for (let i = 0; i < data.events.length; i++) {
              this.onEnvelope(data.events[i]);
            }
          }
          this.retries = 0;
        } else {
          this.pollFailures++;
          if (this.pollFailures >= 2) this.onTransport("offline");
        }
        if (!this.closed) {
          this.pollTimer = window.setTimeout(tick, err ? this.backoffDelay() : 1200);
        }
      });
    };
    tick();
  }
}
