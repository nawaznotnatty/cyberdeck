import { CyberdeckClient } from "../runtime/client";
import { clearImageSrc, parseISODateMs } from "../runtime/format";
import {
  drawCoreMatrix,
  drawDotText5x7,
  drawGlyphDialClock,
  drawGlyphMatrix,
  drawVUMeter,
  pad2,
} from "../runtime/dotmatrix";
import { ACCENT_PRESETS, ThemePalette, defaultThemePack } from "../runtime/theme";
import { GlyphFrame, ThemePack } from "../runtime/types";

export interface LegacyBridge {
  client: CyberdeckClient;
  byId: (id: string) => any;
  palette: () => ThemePalette;
  theme: () => string;
  isHidden: () => boolean;
  vibrate: () => void;
  notify: (title: string, msg: string, level: string) => void;
  getArmToken: () => string;
  resetArm: () => void;
  getTelemetry: () => any;
  getAgentTiles: () => Record<string, any>;
  getAudioMuted: () => boolean;
  setAudioMuted: (muted: boolean) => void;
  getAudioVolume: () => number;
  setAudioVolume: (vol: number) => void;
}

var THEME_PACK_KEY = "cyberdeck_theme_pack";
var DIAL_MODES = ["volume", "timeline", "zoom", "brightness", "windows"];
var CONTEXT_PACK_ORDER = ["auto", "code", "creative", "media", "browser"];

var CONTEXT_ACTIONS: Record<string, Array<{ label: string; action: string; target: string; params: any }>> = {
  code: [
    { label: "PALETTE", action: "input.keyboard", target: "", params: { key: "Ctrl+Shift+p" } },
    { label: "TERM", action: "input.keyboard", target: "", params: { key: "Ctrl+grave" } },
    { label: "FORMAT", action: "input.keyboard", target: "", params: { key: "Ctrl+Shift+i" } },
    { label: "SAVE", action: "input.keyboard", target: "", params: { key: "Ctrl+s" } },
    { label: "BUILD", action: "input.keyboard", target: "", params: { key: "Ctrl+Shift+b" } },
  ],
  creative: [
    { label: "UNDO", action: "input.keyboard", target: "", params: { key: "Ctrl+z" } },
    { label: "REDO", action: "input.keyboard", target: "", params: { key: "Ctrl+Shift+z" } },
    { label: "ZOOM +", action: "input.keyboard", target: "", params: { key: "Ctrl+plus" } },
    { label: "ZOOM -", action: "input.keyboard", target: "", params: { key: "Ctrl+minus" } },
    { label: "SAVE", action: "input.keyboard", target: "", params: { key: "Ctrl+s" } },
  ],
  media: [
    { label: "-10S", action: "media.cmd", target: "Seek", params: { value: -10 } },
    { label: "PLAY/PAUSE", action: "media.cmd", target: "PlayPause", params: {} },
    { label: "+10S", action: "media.cmd", target: "Seek", params: { value: 10 } },
    { label: "OBS REC", action: "obs.cmd", target: "record.toggle", params: {} },
    { label: "MUTE", action: "audio.set", target: "master", params: { muted: true } },
  ],
  browser: [
    { label: "BACK", action: "input.keyboard", target: "", params: { key: "Alt+Left" } },
    { label: "RELOAD", action: "input.keyboard", target: "", params: { key: "Ctrl+r" } },
    { label: "FIND", action: "input.keyboard", target: "", params: { key: "Ctrl+f" } },
    { label: "NEW TAB", action: "input.keyboard", target: "", params: { key: "Ctrl+t" } },
    { label: "CLOSE", action: "input.keyboard", target: "", params: { key: "Ctrl+w" } },
  ],
};

var DEFAULT_GLYPH_FRAME: GlyphFrame = {
  pixels: [
    "................",
    "......####......",
    "....##....##....",
    "...#........#...",
    "..#...RRRR...#..",
    "..#..R....R..#..",
    ".#..R..##..R..#.",
    ".#..R.####.R..#.",
    ".#..R.####.R..#.",
    ".#..R..##..R..#.",
    "..#..R....R..#..",
    "..#...RRRR...#..",
    "...#........#...",
    "....##....##....",
    "......####......",
    "................",
  ],
  durationMs: 500,
};

function hasOwn(obj: any, k: string): boolean {
  return Boolean(obj && Object.prototype.hasOwnProperty.call(obj, k));
}

function padRight(str: string, len: number): string {
  var s = String(str || "");
  while (s.length < len) s += " ";
  return s.slice(0, len);
}

function fmtCompactTokens(n: number): string {
  var v = Number(n) || 0;
  if (v >= 1000000) return (v / 1000000).toFixed(1) + "M";
  if (v >= 1000) return (v / 1000).toFixed(1) + "K";
  return String(Math.round(v));
}

function detectContextPack(win: any): string {
  var hay = [
    win && win.appId ? String(win.appId) : "",
    win && win.class ? String(win.class) : "",
    win && win.title ? String(win.title) : "",
  ].join(" ").toLowerCase();
  if (/(blender|krita|photoshop|gimp|inkscape|figma|aseprite|darktable)/.test(hay)) return "creative";
  if (/(davinci|resolve|premiere|kdenlive|youtube|obs|vlc|mpv|spotify|audacity|timeline|media)/.test(hay)) return "media";
  if (/(firefox|chrome|chromium|brave|safari|edge|docs|notion|slack|thunderbird|mail)/.test(hay)) return "browser";
  return "code";
}

function parseCropString(raw: string): string | null {
  var parts = String(raw || "").split(",");
  if (parts.length !== 4) return null;
  var nums: number[] = [];
  for (var i = 0; i < 4; i++) {
    var trimmed = parts[i].replace(/^\s+|\s+$/g, "");
    if (!/^\d+$/.test(trimmed)) return null;
    nums.push(parseInt(trimmed, 10));
  }
  if (nums[0] < 0 || nums[1] < 0 || nums[2] < 16 || nums[3] < 16 || nums[2] > 3840 || nums[3] > 2160) {
    return null;
  }
  return nums.join(",");
}

function isShellSnippet(s: any): boolean {
  if (!s) return false;
  if (s.shell) return true;
  if (s.tags && s.tags.length) {
    for (var i = 0; i < s.tags.length; i++) {
      if (s.tags[i] === "shell") return true;
    }
  }
  return false;
}

export class LegacyExtController {
  private bridge: LegacyBridge;
  private deck: any = null;
  private activePack: ThemePack = defaultThemePack("dark");
  private accentIdx = 0;

  private dialModeIdx = 0;
  private dialVal01 = 0.5;

  private tally: any = { onAir: false, onCall: false, muted: false, pendingApprovals: 0, agentsRunning: 0 };
  private audioPeak: any = { peak: 0, rms: 0, available: false };
  private focus: any = { mode: "idle", workSec: 1500, breakSec: 300, remainingSec: 0, batchLowPriority: false, bufferedCount: 0, inMeeting: false, nextMeeting: null };
  private agentBudget: any = null;
  private gitStatus: any = null;
  private gitWidgetId = "";
  private beacons: Record<string, any> = {};
  private glyphs: Record<string, any> = {};
  private glyphFrameIdx = 0;
  private glyphTimer: any = null;
  private obs: any = { connected: false, currentScene: "", scenes: [], streaming: false, recording: false, inputs: [] };
  private mqtt: any = { connected: false, broker: "", lastScene: "" };
  private activeWindow: any = {};

  private safetyCoverOpen = false;
  private wolCoverOpen = false;
  private contextOverride = "auto";
  private watchStreaming = false;
  private watchCrop = "0,0,480,320";
  private aodOpen = false;
  private aodDim = false;

  private lastCoreKey = "";
  private lastVuKey = "";
  private lastGlyphKey = "";
  private lastFlapKey = "";

  constructor(bridge: LegacyBridge) {
    this.bridge = bridge;
    this.loadSavedPack();
  }

  public getThemePack(): ThemePack {
    return this.activePack;
  }

  private loadSavedPack(): void {
    try {
      var raw = window.localStorage.getItem(THEME_PACK_KEY);
      if (raw) {
        var parsed = JSON.parse(raw);
        if (parsed && typeof parsed.accentPreset === "string") {
          for (var i = 0; i < ACCENT_PRESETS.length; i++) {
            if (ACCENT_PRESETS[i].id === parsed.accentPreset) {
              this.accentIdx = i;
              this.activePack.accentPreset = ACCENT_PRESETS[i].id;
              this.activePack.accentHex = ACCENT_PRESETS[i].hex;
              this.activePack.name = ACCENT_PRESETS[i].label;
              break;
            }
          }
        }
      }
    } catch (_e) {}
  }

  private savePack(): void {
    try {
      window.localStorage.setItem(THEME_PACK_KEY, JSON.stringify(this.activePack));
    } catch (_e) {}
  }

  public syncAccentClass(baseTheme: string): void {
    this.activePack.baseTheme = baseTheme;
    var preset = ACCENT_PRESETS[this.accentIdx] || ACCENT_PRESETS[0];
    this.activePack.accentPreset = preset.id;
    this.activePack.accentHex = preset.hex;
    this.activePack.name = preset.label;
    var body = document.body;
    if (body) {
      var cls = body.className.replace(/\baccent-[a-z0-9_]+\b/g, "").replace(/\s+/g, " ").replace(/^\s+|\s+$/g, "");
      body.className = (cls ? cls + " " : "") + "accent-" + preset.id;
    }
    var btn = this.bridge.byId("l-accent-btn");
    if (btn) btn.textContent = preset.label.toUpperCase();
  }

  public cycleAccentPreset(): void {
    this.accentIdx = (this.accentIdx + 1) % ACCENT_PRESETS.length;
    this.syncAccentClass(this.bridge.theme());
    this.savePack();
    this.invalidateCaches();
    this.renderAll();
  }

  public invalidateCaches(): void {
    this.lastCoreKey = "";
    this.lastVuKey = "";
    this.lastGlyphKey = "";
    this.lastFlapKey = "";
  }

  public initBindings(): void {
    var self = this;
    var b = this.bridge;

    var accentBtn = b.byId("l-accent-btn");
    if (accentBtn) {
      accentBtn.onclick = function () {
        b.vibrate();
        self.cycleAccentPreset();
      };
    }

    var aodBtn = b.byId("l-aod-btn");
    if (aodBtn) {
      aodBtn.onclick = function () {
        b.vibrate();
        self.openAOD();
      };
    }
    var aodClose = b.byId("l-oled-close");
    if (aodClose) {
      aodClose.onclick = function () {
        b.vibrate();
        self.closeAOD();
      };
    }
    var aodDimBtn = b.byId("l-oled-dim");
    if (aodDimBtn) {
      aodDimBtn.onclick = function () {
        b.vibrate();
        self.aodDim = !self.aodDim;
        var scr = b.byId("l-oled");
        if (scr) {
          scr.className = self.aodOpen ? (self.aodDim ? "l-oled l-oled-dim" : "l-oled") : "l-oled hidden";
        }
        aodDimBtn.textContent = self.aodDim ? "DIM: ON (42%)" : "DIM: OFF";
        self.renderAOD();
      };
    }

    if (typeof document.addEventListener === "function") {
      document.addEventListener("keydown", function (ev: any) {
        if (self.aodOpen && (ev.key === "Escape" || ev.keyCode === 27)) {
          self.closeAOD();
        }
      }, false);
    }

    // Dial controls
    var dialModeBtn = b.byId("l-dial-mode");
    if (dialModeBtn) {
      dialModeBtn.onclick = function () {
        b.vibrate();
        self.dialModeIdx = (self.dialModeIdx + 1) % DIAL_MODES.length;
        self.renderDial();
      };
    }
    var dialDec = b.byId("l-dial-dec");
    if (dialDec) dialDec.onclick = function () { self.stepDial(-1); };
    var dialInc = b.byId("l-dial-inc");
    if (dialInc) dialInc.onclick = function () { self.stepDial(1); };

    // Tally controls
    var airBtn = b.byId("l-tally-air-btn");
    if (airBtn) {
      airBtn.onclick = function () {
        b.vibrate();
        b.client.sendCommand("tally.set", "", { onAir: !self.tally.onAir }, function (err, res) {
          if (err) { b.notify("TALLY", err.message, "alert"); return; }
          if (res) { self.tally = res; self.renderTallyAndVU(); self.syncTopbarStatus(); }
        });
      };
    }
    var tallyMuteBtn = b.byId("l-tally-mute-btn");
    if (tallyMuteBtn) {
      tallyMuteBtn.onclick = function () {
        b.vibrate();
        var nextMuted = !(self.tally.muted || b.getAudioMuted());
        b.client.sendCommand("audio.set", "master", { muted: nextMuted }, function (err) {
          if (err) { b.notify("AUDIO", err.message, "alert"); return; }
          b.setAudioMuted(nextMuted);
          self.tally.muted = nextMuted;
          self.renderTallyAndVU();
          self.syncTopbarStatus();
        });
      };
    }

    // Safety switch 2-step
    var safetyCoverBtn = b.byId("l-safety-cover");
    if (safetyCoverBtn) {
      safetyCoverBtn.onclick = function () {
        b.vibrate();
        self.safetyCoverOpen = !self.safetyCoverOpen;
        self.renderSafetyAndWoL();
      };
    }
    var safetyFireBtn = b.byId("l-safety-fire");
    if (safetyFireBtn) {
      safetyFireBtn.onclick = function () {
        self.fireSafetySwitch();
      };
    }

    // WoL 2-step
    var wolCoverBtn = b.byId("l-wol-cover");
    if (wolCoverBtn) {
      wolCoverBtn.onclick = function () {
        b.vibrate();
        self.wolCoverOpen = !self.wolCoverOpen;
        self.renderSafetyAndWoL();
      };
    }
    var wolFireBtn = b.byId("l-wol-fire");
    if (wolFireBtn) {
      wolFireBtn.onclick = function () {
        self.fireWoL();
      };
    }

    // Meeting / Focus bar
    var focusStart = b.byId("l-focus-start");
    if (focusStart) {
      focusStart.onclick = function () {
        self.sendFocus(self.focus.mode === "work" ? "pause" : "start", null);
      };
    }
    var focusReset = b.byId("l-focus-reset");
    if (focusReset) {
      focusReset.onclick = function () { self.sendFocus("reset", null); };
    }
    var focusCall = b.byId("l-focus-call");
    if (focusCall) {
      focusCall.onclick = function () {
        self.sendFocus("call_mode", { inMeeting: !self.focus.inMeeting });
      };
    }
    var focusBatch = b.byId("l-focus-batch");
    if (focusBatch) {
      focusBatch.onclick = function () { self.sendFocus("toggle_batch", null); };
    }

    // Git refresh
    var gitSyncBtn = b.byId("l-git-sync");
    if (gitSyncBtn) {
      gitSyncBtn.onclick = function () {
        b.vibrate();
        self.fetchGitStatus();
      };
    }

    // QR Share close + trigger
    var qrClose = b.byId("l-qr-close");
    if (qrClose) {
      qrClose.onclick = function () {
        var box = b.byId("l-qr-box");
        if (box) box.className = "l-qr-box hidden";
      };
    }
    var qrTrigger = b.byId("l-snippet-qr-btn");
    if (qrTrigger) {
      qrTrigger.onclick = function () {
        b.vibrate();
        var kbd = b.byId("l-kbd-input");
        var txt = kbd && kbd.value ? String(kbd.value) : "Cyberdeck Legacy Share";
        self.openQRShare(txt);
      };
    }

    // Mirror Watch (cropped MJPEG)
    var watchBtn = b.byId("l-watch-btn");
    if (watchBtn) {
      watchBtn.onclick = function () {
        b.vibrate();
        var inp = b.byId("l-watch-crop");
        var parsed = parseCropString(inp ? inp.value : self.watchCrop);
        if (!parsed) {
          b.notify("WATCH", "Crop must be x,y,w,h (w>=16, h>=16)", "alert");
          return;
        }
        self.watchCrop = parsed;
        self.watchStreaming = !self.watchStreaming;
        self.applyWatchSource(false);
      };
    }
    var watchSnap = b.byId("l-watch-snap");
    if (watchSnap) {
      watchSnap.onclick = function () {
        b.vibrate();
        var inp = b.byId("l-watch-crop");
        var parsed = parseCropString(inp ? inp.value : self.watchCrop);
        if (!parsed) {
          b.notify("WATCH", "Crop must be x,y,w,h (w>=16, h>=16)", "alert");
          return;
        }
        self.watchCrop = parsed;
        self.watchStreaming = false;
        self.applyWatchSource(true);
      };
    }
    var watchImg = b.byId("l-watch-img");
    if (watchImg) {
      watchImg.onerror = function () {
        if (!self.watchStreaming) return;
        self.watchStreaming = false;
        clearImageSrc(watchImg);
        watchImg.className = "l-mirror hidden";
        var idle = b.byId("l-watch-idle");
        if (idle) {
          idle.className = "l-muted";
          idle.textContent = "Watch stream unavailable. Check ?crop= bounds or mirror:view scope.";
        }
        var btn = b.byId("l-watch-btn");
        if (btn) {
          btn.textContent = "WATCH";
          btn.className = "l-btn";
        }
      };
    }

    // Export Deck Card buttons
    var cardSvg = b.byId("l-card-svg");
    if (cardSvg) {
      cardSvg.onclick = function () {
        window.open("/api/v1/deck/card.svg" + b.client.authQuery(), "_blank", "noopener,noreferrer");
      };
    }
    var cardPng = b.byId("l-card-png");
    if (cardPng) {
      cardPng.onclick = function () {
        window.open("/api/v1/deck/card.png" + b.client.authQuery(), "_blank", "noopener,noreferrer");
      };
    }

    this.syncAccentClass(b.theme());
    this.renderAll();
  }

  public onDeckLoaded(deck: any): void {
    this.deck = deck;
    this.scanDeckWidgets();
    this.renderAll();
  }

  public onBootSession(): void {
    var self = this;
    this.bridge.client.getAudioPeak(function (err, _s, pk) {
      if (!err && pk) {
        self.audioPeak = pk;
        self.renderTallyAndVU();
      }
    });
    this.bridge.client.getAgentBudget(function (err, _s, bd) {
      if (!err && bd) {
        self.agentBudget = bd;
        self.renderFleetSwimlane();
      }
    });
    this.fetchGitStatus();
    this.bridge.client.getCalendarNext(function (err, _s, cal) {
      if (!err && cal && cal.focus) {
        self.focus = cal.focus;
        self.renderMeetingBar();
        self.syncTopbarStatus();
      }
    });
  }

  public onStateSync(s: any): void {
    if (!s) return;
    if (s.glyphs) this.glyphs = s.glyphs;
    if (s.beacons) this.beacons = s.beacons;
    if (s.tally) this.tally = s.tally;
    if (s.focus) this.focus = s.focus;
    if (s.audioPeak) this.audioPeak = s.audioPeak;
    if (s.agentBudget) this.agentBudget = s.agentBudget;
    if (s.obs) this.obs = s.obs;
    if (s.mqtt) this.mqtt = s.mqtt;
    if (s.window) this.activeWindow = s.window;
    this.renderAll();
  }

  public handleEnvelope(env: any): boolean {
    if (!env || !env.type) return false;
    var t = env.type;
    var p = env.payload;
    if (t === "deck.updated" && p) {
      this.onDeckLoaded(p);
      return true;
    }
    if (t === "audio.peak" && p) {
      this.audioPeak = p;
      this.renderTallyAndVU();
      return true;
    }
    if (t === "tally.updated" && p) {
      this.tally = p;
      this.renderTallyAndVU();
      this.syncTopbarStatus();
      return true;
    }
    if (t === "focus.update" && p) {
      this.focus = p;
      this.renderMeetingBar();
      this.syncTopbarStatus();
      this.renderSplitFlap();
      return true;
    }
    if (t === "glyph.updated" && p && p.tileId) {
      this.glyphs[p.tileId] = p;
      this.glyphFrameIdx = 0;
      this.renderGlyphMatrix(true);
      return true;
    }
    if (t === "beacon.updated" && p) {
      var tid = p.tileId ? String(p.tileId) : "default";
      this.beacons[tid] = p;
      this.renderBeacon();
      this.syncTopbarStatus();
      return true;
    }
    if (t === "obs.updated" && p) {
      this.obs = p;
      this.renderOBS();
      this.syncTopbarStatus();
      return true;
    }
    if (t === "mqtt.updated" && p) {
      this.mqtt = p;
      this.renderMQTT();
      return true;
    }
    if (t === "git.updated" && p) {
      this.gitStatus = p;
      this.renderGitStatus();
      this.renderSplitFlap();
      return true;
    }
    if (t === "budget.updated" && p) {
      this.agentBudget = p;
      this.renderFleetSwimlane();
      return true;
    }
    if (t === "window.active" && p) {
      this.activeWindow = p;
      this.renderControlStrip();
      return true;
    }
    return false;
  }

  public onTick(): void {
    if (this.aodOpen && !this.bridge.isHidden()) {
      this.renderAOD();
    }
    if (this.focus && (this.focus.mode === "work" || this.focus.mode === "break")) {
      if (this.focus.endsAt) {
        var ms = parseISODateMs(this.focus.endsAt) - new Date().getTime();
        if (!isNaN(ms)) {
          this.focus.remainingSec = Math.max(0, Math.ceil(ms / 1000));
        }
      }
      this.renderMeetingBar();
    } else if (this.focus && this.focus.nextMeeting && this.focus.nextMeeting.start) {
      this.renderMeetingBar();
    }
  }

  public renderAll(): void {
    this.syncTopbarStatus();
    this.renderDial();
    this.renderTallyAndVU();
    this.renderSafetyAndWoL();
    this.renderControlStrip();
    this.renderFleetSwimlane();
    this.renderGitStatus();
    this.renderMeetingBar();
    this.renderSnippets();
    this.renderBeacon();
    this.renderSplitFlap();
    this.renderCoreMatrix();
    this.renderGlyphMatrix(true);
    this.renderOBS();
    this.renderMQTT();
    if (this.aodOpen) this.renderAOD();
  }

  private findFirstWidget(type: string): any {
    if (!this.deck) return null;
    var sticky = this.deck.stickyWidgets || [];
    for (var i = 0; i < sticky.length; i++) {
      if (sticky[i] && sticky[i].type === type) return sticky[i];
    }
    var pages = this.deck.pages || [];
    for (var p = 0; p < pages.length; p++) {
      var ws = pages[p].widgets || [];
      for (var j = 0; j < ws.length; j++) {
        if (ws[j] && ws[j].type === type) return ws[j];
      }
    }
    return null;
  }

  private scanDeckWidgets(): void {
    var gw = this.findFirstWidget("git_status");
    this.gitWidgetId = gw && gw.id ? String(gw.id) : "";

    var mw = this.findFirstWidget("mirror_watch");
    if (mw && mw.config && typeof mw.config.crop === "string") {
      var parsed = parseCropString(mw.config.crop);
      if (parsed) {
        this.watchCrop = parsed;
        var inp = this.bridge.byId("l-watch-crop");
        if (inp) inp.value = parsed;
      }
    }

    var dw = this.findFirstWidget("dial");
    if (dw && dw.config && typeof dw.config.mode === "string") {
      var idx = DIAL_MODES.indexOf(String(dw.config.mode).toLowerCase());
      if (idx >= 0) this.dialModeIdx = idx;
    }
  }

  private fetchGitStatus(): void {
    if (!this.gitWidgetId) return;
    var self = this;
    this.bridge.client.getGitStatus(this.gitWidgetId, function (err, _s, st) {
      if (err) {
        self.bridge.notify("GIT", err.message, "alert");
        return;
      }
      if (st) {
        self.gitStatus = st;
        self.renderGitStatus();
        self.renderSplitFlap();
      }
    });
  }

  public syncTopbarStatus(): void {
    var b = this.bridge;
    var bar = b.byId("l-tally-bar");
    var muted = Boolean(this.tally.muted || b.getAudioMuted());
    var onCall = Boolean(this.tally.onCall || this.focus.inMeeting);
    var onAir = Boolean(this.tally.onAir || this.obs.streaming || this.obs.recording);

    if (bar) {
      bar.innerHTML = "";
      var items: Array<{ label: string; hot: boolean }> = [];
      if (onAir) items.push({ label: "ON AIR", hot: true });
      if (onCall) items.push({ label: this.focus.inMeeting ? "IN MEETING" : "ON CALL", hot: true });
      if (muted) items.push({ label: "MUTED", hot: false });
      for (var i = 0; i < items.length; i++) {
        var tag = document.createElement("span");
        tag.className = items[i].hot ? "l-tag l-tag-hot" : "l-tag";
        tag.textContent = items[i].label;
        bar.appendChild(tag);
      }
    }

    var topbar = b.byId("l-topbar");
    if (topbar) {
      var hasBeaconFail = false;
      for (var bk in this.beacons) {
        if (hasOwn(this.beacons, bk) && this.beacons[bk] && this.beacons[bk].state === "fail") {
          hasBeaconFail = true;
          break;
        }
      }
      var hasAgentAlert = false;
      var tiles = b.getAgentTiles();
      for (var ak in tiles) {
        if (hasOwn(tiles, ak) && tiles[ak]) {
          var st = String(tiles[ak].state || "").toLowerCase();
          if (st === "blocked" || st === "error") {
            hasAgentAlert = true;
            break;
          }
        }
      }
      var hot = onAir || hasBeaconFail || hasAgentAlert;
      topbar.className = hot ? "l-topbar l-topbar-hot" : "l-topbar";
    }
  }

  private renderDial(): void {
    var mode = DIAL_MODES[this.dialModeIdx] || "volume";
    var val01 = mode === "volume" ? this.bridge.getAudioVolume() : this.dialVal01;
    var modeBtn = this.bridge.byId("l-dial-mode");
    if (modeBtn) modeBtn.textContent = mode.toUpperCase();
    var valEl = this.bridge.byId("l-dial-val");
    if (valEl) {
      if (mode === "volume" || mode === "brightness") {
        valEl.textContent = Math.round(val01 * 100) + "%";
      } else if (mode === "timeline") {
        var sec = Math.round((val01 - 0.5) * 60);
        valEl.textContent = (sec >= 0 ? "+" : "") + sec + "S";
      } else if (mode === "zoom") {
        valEl.textContent = Math.round(50 + val01 * 150) + "%";
      } else {
        valEl.textContent = "WIN " + (Math.round(val01 * 9) + 1);
      }
    }
  }

  private stepDial(delta: number): void {
    var b = this.bridge;
    b.vibrate();
    var mode = DIAL_MODES[this.dialModeIdx] || "volume";
    var cur = mode === "volume" ? b.getAudioVolume() : this.dialVal01;
    var next = Math.max(0, Math.min(1, cur + delta * 0.05));
    this.dialVal01 = next;
    if (mode === "volume") {
      b.setAudioVolume(next);
      b.client.sendCommand("audio.set", "master", { volume: Number(next.toFixed(2)) }, function (err) {
        if (err) b.notify("DIAL", err.message, "alert");
      });
    } else if (mode === "timeline") {
      b.client.sendCommand("media.cmd", "Seek", { value: delta > 0 ? 5 : -5 }, function (err) {
        if (err) b.notify("DIAL", err.message, "alert");
      });
    } else if (mode === "zoom") {
      b.client.sendCommand("input.keyboard", "", { key: delta > 0 ? "Ctrl+plus" : "Ctrl+minus" }, function (err) {
        if (err) b.notify("DIAL", err.message, "alert");
      });
    } else if (mode === "brightness") {
      b.client.requestJSON("POST", "/api/v1/streamdeck/brightness", { brightness: Math.round(next * 100) }, function (err) {
        if (err) b.notify("DIAL", err.message, "alert");
      });
    } else if (mode === "windows") {
      b.client.sendCommand("window.cmd", "cycle", { direction: delta > 0 ? 1 : -1 }, function (err) {
        if (err) b.client.sendCommand("input.keyboard", "", { key: "Alt+Tab" });
      });
    }
    this.renderDial();
  }

  public renderTallyAndVU(): void {
    var b = this.bridge;
    var muted = Boolean(this.tally.muted || b.getAudioMuted());
    var onCall = Boolean(this.tally.onCall || this.focus.inMeeting);
    var onAir = Boolean(this.tally.onAir || this.obs.streaming || this.obs.recording);

    var airBadge = b.byId("l-badge-air");
    var callBadge = b.byId("l-badge-call");
    var muteBadge = b.byId("l-badge-mute");
    if (airBadge) airBadge.className = onAir ? "l-tag l-tag-hot" : "l-tag l-tag-off";
    if (callBadge) callBadge.className = onCall ? "l-tag l-tag-hot" : "l-tag l-tag-off";
    if (muteBadge) muteBadge.className = muted ? "l-tag l-tag-hot" : "l-tag l-tag-off";

    var airBtn = b.byId("l-tally-air-btn");
    if (airBtn) {
      airBtn.textContent = onAir ? "OFF AIR" : "GO ON AIR";
      airBtn.className = onAir ? "l-btn l-btn-accent" : "l-btn";
    }
    var muteBtn = b.byId("l-tally-mute-btn");
    if (muteBtn) {
      muteBtn.textContent = muted ? "UNMUTE" : "MUTE";
      muteBtn.className = muted ? "l-btn l-btn-accent" : "l-btn";
    }

    if (b.isHidden()) return;
    var cv = b.byId("l-vu-meter");
    if (!cv) return;
    var peak = Number(this.audioPeak.peak) || 0;
    var rms = Number(this.audioPeak.rms) || 0;
    var vuKey = b.theme() + "|" + this.activePack.accentPreset + "|" + peak.toFixed(2) + "|" + rms.toFixed(2) + "|" + (muted ? "1" : "0");
    if (vuKey !== this.lastVuKey) {
      this.lastVuKey = vuKey;
      var p = b.palette();
      drawVUMeter(cv, peak, rms, muted, p.fg, p.dim, p.accent, p.shape, 20);
    }
  }

  public renderSafetyAndWoL(): void {
    var b = this.bridge;
    var armed = Boolean(b.getArmToken());
    var sw = this.findFirstWidget("safety_switch");
    var ww = this.findFirstWidget("wol");

    var sState = b.byId("l-safety-state");
    var sCover = b.byId("l-safety-cover");
    var sFire = b.byId("l-safety-fire");
    if (sState) {
      sState.textContent = !this.safetyCoverOpen ? "COVER LOCKED" : armed ? "ARMED // READY" : "NEEDS ARMED";
      sState.className = this.safetyCoverOpen && armed ? "l-tag l-tag-hot" : "l-tag";
    }
    if (sCover) {
      sCover.textContent = this.safetyCoverOpen ? "CLOSE COVER" : "UNCOVER";
      sCover.className = this.safetyCoverOpen ? "l-btn l-btn-accent" : "l-btn";
    }
    if (sFire) {
      sFire.disabled = !this.safetyCoverOpen;
      sFire.textContent = sw && sw.title ? "FIRE: " + String(sw.title).toUpperCase().slice(0, 14) : (armed ? "ARM & FIRE" : "ARM TO FIRE");
      sFire.className = !this.safetyCoverOpen ? "l-btn" : (armed ? "l-btn l-btn-armed" : "l-btn l-btn-accent");
    }

    var wState = b.byId("l-wol-state");
    var wCover = b.byId("l-wol-cover");
    var wFire = b.byId("l-wol-fire");
    var hosts = (this.deck && this.deck.fleetHosts) || [];
    var hostLabel = ww && ww.config && ww.config.mac ? String(ww.config.mac) : (hosts.length && hosts[0].name ? String(hosts[0].name).toUpperCase() : "LAN HOST");
    if (wState) {
      wState.textContent = !this.wolCoverOpen ? hostLabel : armed ? "ARMED // READY" : "NEEDS ARMED";
      wState.className = this.wolCoverOpen && armed ? "l-tag l-tag-hot" : "l-tag";
    }
    if (wCover) {
      wCover.textContent = this.wolCoverOpen ? "CLOSE COVER" : "UNCOVER";
      wCover.className = this.wolCoverOpen ? "l-btn l-btn-accent" : "l-btn";
    }
    if (wFire) {
      wFire.disabled = !this.wolCoverOpen;
      wFire.textContent = armed ? "WAKE HOST" : "ARM TO WAKE";
      wFire.className = !this.wolCoverOpen ? "l-btn" : (armed ? "l-btn l-btn-armed" : "l-btn l-btn-accent");
    }
  }

  private fireSafetySwitch(): void {
    var b = this.bridge;
    var self = this;
    if (!this.safetyCoverOpen) return;
    var armTok = b.getArmToken();
    if (!armTok) {
      b.notify("SAFETY", "Switch topbar LOCKED -> ARMED first", "alert");
      return;
    }
    b.vibrate();
    var sw = this.findFirstWidget("safety_switch");
    var target = sw && sw.action && sw.action.target ? String(sw.action.target) : (sw && sw.config && sw.config.target ? String(sw.config.target) : "safety-1");
    var kind = sw && sw.action && sw.action.kind ? String(sw.action.kind) : "macro";
    b.client.sendCommand("safety.exec", target, { kind: kind, safetySwitch: true }, function (err) {
      b.resetArm();
      self.safetyCoverOpen = false;
      self.renderSafetyAndWoL();
      if (err) b.notify("SAFETY", err.message, "alert");
      else b.notify("SAFETY", "Safety switch fired", "ok");
    }, armTok);
  }

  private fireWoL(): void {
    var b = this.bridge;
    var self = this;
    if (!this.wolCoverOpen) return;
    var armTok = b.getArmToken();
    if (!armTok) {
      b.notify("WOL", "Switch topbar LOCKED -> ARMED first", "alert");
      return;
    }
    b.vibrate();
    var ww = this.findFirstWidget("wol");
    var hosts = (this.deck && this.deck.fleetHosts) || [];
    var hostId = ww && ww.config && ww.config.hostId ? String(ww.config.hostId) : (hosts.length && hosts[0].id ? String(hosts[0].id) : "");
    var mac = ww && ww.config && ww.config.mac ? String(ww.config.mac) : "";
    var broadcast = ww && ww.config && ww.config.broadcast ? String(ww.config.broadcast) : "";
    if (!hostId && !mac) {
      b.notify("WOL", "No fleetHost or MAC configured", "alert");
      return;
    }
    b.client.wakeHost({ hostId: hostId || undefined, mac: mac || undefined, broadcast: broadcast || undefined }, armTok, function (err) {
      b.resetArm();
      self.wolCoverOpen = false;
      self.renderSafetyAndWoL();
      if (err) b.notify("WOL", err.message, "alert");
      else b.notify("WOL", "Magic packet sent", "ok");
    });
  }

  private renderControlStrip(): void {
    var b = this.bridge;
    var self = this;
    var packId = this.contextOverride !== "auto" ? this.contextOverride : detectContextPack(this.activeWindow);
    var lbl = b.byId("l-cstrip-meta");
    if (lbl) {
      var winName = (this.activeWindow && (this.activeWindow.appId || this.activeWindow.title)) || packId;
      lbl.textContent = packId.toUpperCase() + " // " + String(winName).slice(0, 24).toUpperCase();
    }

    var modesHost = b.byId("l-cstrip-modes");
    if (modesHost) {
      modesHost.innerHTML = "";
      for (var i = 0; i < CONTEXT_PACK_ORDER.length; i++) {
        (function (id: string) {
          var btn = document.createElement("button");
          btn.type = "button";
          var active = self.contextOverride === id;
          btn.className = active ? "l-btn l-btn-accent" : "l-btn";
          btn.textContent = id.toUpperCase();
          btn.onclick = function () {
            b.vibrate();
            self.contextOverride = id;
            self.renderControlStrip();
          };
          modesHost.appendChild(btn);
        })(CONTEXT_PACK_ORDER[i]);
      }
    }

    var actsHost = b.byId("l-cstrip-actions");
    if (actsHost) {
      actsHost.innerHTML = "";
      var acts = CONTEXT_ACTIONS[packId] || CONTEXT_ACTIONS.code;
      for (var j = 0; j < acts.length; j++) {
        (function (act: { label: string; action: string; target: string; params: any }) {
          var btn = document.createElement("button");
          btn.type = "button";
          btn.className = "l-btn";
          btn.textContent = act.label;
          btn.onclick = function () {
            b.vibrate();
            var params = act.params;
            if (act.action === "audio.set" && act.target === "master") {
              params = { muted: !b.getAudioMuted() };
            }
            b.client.sendCommand(act.action, act.target, params, function (err) {
              if (err) b.notify("STRIP", err.message, "alert");
              else b.notify("STRIP", act.label + " sent", "ok");
            });
          };
          actsHost.appendChild(btn);
        })(acts[j]);
      }
    }
  }

  public renderFleetSwimlane(): void {
    var b = this.bridge;
    var bdgEl = b.byId("l-fleet-budget");
    if (bdgEl) {
      var tok = this.agentBudget ? Number(this.agentBudget.totalTokens) || 0 : 0;
      var usd = this.agentBudget ? Number(this.agentBudget.totalCostUsd) || 0 : 0;
      bdgEl.textContent = "BURN: " + fmtCompactTokens(tok) + " TOK / $" + usd.toFixed(2);
    }

    var listEl = b.byId("l-fleet-lanes");
    if (!listEl) return;
    var tiles = b.getAgentTiles();
    var arr: any[] = [];
    for (var k in tiles) {
      if (hasOwn(tiles, k) && tiles[k]) arr.push(tiles[k]);
    }
    arr.sort(function (a, c) {
      var rank = function (st: string): number {
        var low = String(st || "idle").toLowerCase();
        if (low === "blocked" || low === "error") return 0;
        if (low === "running") return 1;
        if (low === "idle") return 2;
        return 3;
      };
      return rank(a.state) - rank(c.state);
    });

    listEl.innerHTML = "";
    if (!arr.length) {
      var emp = document.createElement("div");
      emp.className = "l-muted";
      emp.textContent = "No active AI agent lanes reporting.";
      listEl.appendChild(emp);
      return;
    }

    var maxN = arr.length < 5 ? arr.length : 5;
    for (var i = 0; i < maxN; i++) {
      var a = arr[i];
      var stLow = String(a.state || "idle").toLowerCase();
      var hot = stLow === "blocked" || stLow === "error";
      var row = document.createElement("div");
      row.className = "l-proc-row";
      var left = document.createElement("span");
      left.className = "l-proc-name";
      var nm = String(a.agentName || a.tileId || "AGENT").toUpperCase();
      var meta = a.branch ? " (" + String(a.repo || "") + "@" + String(a.branch) + ")" : (a.model ? " (" + String(a.model) + ")" : "");
      left.textContent = nm + meta;
      var right = document.createElement("span");
      right.className = hot ? "l-proc-val l-sub-hot" : "l-proc-val";
      right.textContent = stLow.toUpperCase() + " " + Math.round(Number(a.progress) || 0) + "%";
      row.appendChild(left);
      row.appendChild(right);
      listEl.appendChild(row);
    }
  }

  private renderGitStatus(): void {
    var b = this.bridge;
    var g = this.gitStatus;
    var head = b.byId("l-git-head");
    var meta = b.byId("l-git-meta");
    if (head) {
      head.textContent = g && g.available ? (String(g.repo || "REPO") + " // " + String(g.branch || "HEAD")) : "GIT // OFFLINE";
    }
    if (meta) {
      if (g && g.available) {
        var line = "UP " + (g.ahead || 0) + " DN " + (g.behind || 0) + " | +" + (g.insertions || 0) + " -" + (g.deletions || 0) + " | DIRTY " + (g.dirtyFiles || 0);
        if (g.lastCommit || g.lastSubject) {
          line += " | " + String(g.lastCommit || "") + " " + String(g.lastSubject || "");
        }
        meta.textContent = line;
      } else {
        meta.textContent = (g && g.error) ? String(g.error) : "Awaiting read-only git status";
      }
    }
  }

  private sendFocus(action: string, params: any): void {
    var b = this.bridge;
    var self = this;
    b.vibrate();
    b.client.focusPomodoro(action, params, function (err, _s, next) {
      if (err) { b.notify("FOCUS", err.message, "alert"); return; }
      if (next) {
        self.focus = next;
        self.renderMeetingBar();
        self.syncTopbarStatus();
      }
    });
  }

  private renderMeetingBar(): void {
    var b = this.bridge;
    var f = this.focus || {};
    var bannerText = "FOCUS IDLE";
    if (f.inMeeting) {
      bannerText = "IN MEETING";
    } else if (f.mode === "work" || f.mode === "break") {
      var rem = Math.max(0, Math.round(Number(f.remainingSec) || 0));
      bannerText = (f.mode === "work" ? "WORK " : "BRK ") + pad2(Math.floor(rem / 60)) + ":" + pad2(rem % 60);
    } else if (f.nextMeeting && f.nextMeeting.start) {
      var ms = parseISODateMs(f.nextMeeting.start) - new Date().getTime();
      if (!isNaN(ms) && ms > 0) {
        var mins = Math.min(99, Math.floor(ms / 60000));
        var secs = Math.floor((ms % 60000) / 1000);
        bannerText = "NEXT: " + pad2(mins) + ":" + pad2(secs);
      } else {
        bannerText = "NEXT: NOW";
      }
    }

    var stateEl = b.byId("l-meeting-state");
    if (stateEl) {
      stateEl.textContent = bannerText;
      stateEl.className = f.inMeeting ? "l-big-sm l-sub-hot" : "l-big-sm";
    }
    var sumEl = b.byId("l-meeting-summary");
    if (sumEl) {
      if (f.inMeeting) {
        sumEl.textContent = f.nextMeeting && f.nextMeeting.summary ? "IN CALL // " + f.nextMeeting.summary : "CALL MODE ACTIVE";
      } else if (f.nextMeeting && f.nextMeeting.summary) {
        sumEl.textContent = "NEXT: " + f.nextMeeting.summary;
      } else if (f.bufferedCount > 0) {
        sumEl.textContent = f.bufferedCount + " LOW-PRI NOTIFS BUFFERED";
      } else {
        sumEl.textContent = "CALENDAR CLEAR // POMODORO READY";
      }
    }

    var startBtn = b.byId("l-focus-start");
    if (startBtn) {
      startBtn.textContent = f.mode === "work" ? "PAUSE" : "WORK 25M";
      startBtn.className = f.mode === "work" ? "l-btn l-btn-accent" : "l-btn";
    }
    var callBtn = b.byId("l-focus-call");
    if (callBtn) {
      callBtn.textContent = f.inMeeting ? "END CALL" : "CALL MODE";
      callBtn.className = f.inMeeting ? "l-btn l-btn-accent" : "l-btn";
    }
    var batchBtn = b.byId("l-focus-batch");
    if (batchBtn) {
      batchBtn.textContent = f.batchLowPriority ? ("BATCH (" + (f.bufferedCount || 0) + ")") : "BATCH: OFF";
      batchBtn.className = f.batchLowPriority ? "l-btn l-btn-accent" : "l-btn";
    }
  }

  private openQRShare(text: string): void {
    var b = this.bridge;
    b.client.createShareQR({ text: text }, function (err, _s, data) {
      if (err || !data) {
        b.notify("QR SHARE", err ? err.message : "Failed to create QR", "alert");
        return;
      }
      var box = b.byId("l-qr-box");
      var img = b.byId("l-qr-img");
      var urlEl = b.byId("l-qr-url");
      if (img && typeof data.qrPngDataUri === "string" && data.qrPngDataUri.indexOf("data:image/png;base64,") === 0) {
        img.src = data.qrPngDataUri;
      }
      if (urlEl) urlEl.textContent = data.url || "";
      if (box) box.className = "l-qr-box";
    });
  }

  private renderSnippets(): void {
    var b = this.bridge;
    var self = this;
    var host = b.byId("l-snippet-list");
    var cnt = b.byId("l-snippet-count");
    if (!host) return;
    var sw = this.findFirstWidget("snippet_vault");
    var snippets = (this.deck && this.deck.snippets && this.deck.snippets.length)
      ? this.deck.snippets
      : (sw && sw.config && sw.config.snippets ? sw.config.snippets : []);
    if (cnt) cnt.textContent = snippets.length + " SNIPPETS";
    host.innerHTML = "";
    if (!snippets.length) {
      var emp = document.createElement("div");
      emp.className = "l-muted";
      emp.textContent = "No pinned snippets configured in deck.snippets.";
      host.appendChild(emp);
      return;
    }
    var maxN = snippets.length < 6 ? snippets.length : 6;
    for (var i = 0; i < maxN; i++) {
      (function (sn: any) {
        var shell = isShellSnippet(sn);
        var row = document.createElement("div");
        row.className = "l-proc-row";

        var info = document.createElement("span");
        info.className = "l-proc-name";
        info.textContent = String(sn.title || sn.id) + (shell ? " [SHELL]" : "");

        var acts = document.createElement("span");
        acts.className = "l-proc-val";

        var injBtn = document.createElement("button");
        injBtn.type = "button";
        injBtn.className = shell ? "l-btn l-btn-accent" : "l-btn";
        injBtn.textContent = shell ? "ARM RUN" : "INJECT";
        injBtn.onclick = function () {
          b.vibrate();
          var armTok = b.getArmToken();
          if (shell && !armTok) {
            b.notify("SNIPPET", "Shell snippet requires LOCKED -> ARMED first", "alert");
            return;
          }
          b.client.injectSnippet(sn.id, shell ? armTok : undefined, function (err) {
            if (shell && armTok) {
              b.resetArm();
              self.renderSafetyAndWoL();
            }
            if (err) b.notify("SNIPPET", err.message, "alert");
            else b.notify("SNIPPET", "Injected " + sn.title, "ok");
          });
        };

        var qrBtn = document.createElement("button");
        qrBtn.type = "button";
        qrBtn.className = "l-btn";
        qrBtn.textContent = "QR";
        qrBtn.onclick = function () {
          b.vibrate();
          self.openQRShare(String(sn.body || ""));
        };

        acts.appendChild(injBtn);
        acts.appendChild(qrBtn);
        row.appendChild(info);
        row.appendChild(acts);
        host.appendChild(row);
      })(snippets[i]);
    }
  }

  private renderBeacon(): void {
    var b = this.bridge;
    var active: any = null;
    if (hasOwn(this.beacons, "default")) active = this.beacons["default"];
    else {
      for (var k in this.beacons) {
        if (hasOwn(this.beacons, k)) { active = this.beacons[k]; break; }
      }
    }
    if (!active) active = { state: "idle", command: "cyberdeck watch -- <cmd>", exitCode: 0, lastLine: "Awaiting watch event" };
    var st = String(active.state || "idle").toLowerCase();
    var card = b.byId("l-beacon-card");
    if (card) {
      card.className = st === "fail" ? "l-card l-card-fail" : "l-card";
    }
    var stEl = b.byId("l-beacon-state");
    if (stEl) stEl.textContent = st.toUpperCase();
    var metaEl = b.byId("l-beacon-meta");
    if (metaEl) {
      if (st === "fail") metaEl.textContent = "EXIT " + (active.exitCode !== undefined ? active.exitCode : 1);
      else if (active.durationMs) metaEl.textContent = (Number(active.durationMs) / 1000).toFixed(1) + "S";
      else metaEl.textContent = st.toUpperCase();
    }
    var cmdEl = b.byId("l-beacon-cmd");
    if (cmdEl) cmdEl.textContent = String(active.command || "cyberdeck watch -- <cmd>");
    var lineEl = b.byId("l-beacon-line");
    if (lineEl) lineEl.textContent = String(active.lastLine || "Awaiting watch event");
  }

  private applyWatchSource(snapshotOnly: boolean): void {
    var b = this.bridge;
    var img = b.byId("l-watch-img");
    var idle = b.byId("l-watch-idle");
    var btn = b.byId("l-watch-btn");
    if (!img) return;
    var q = b.client.authQuery();
    var sep = q ? "&" : "?";
    if (snapshotOnly) {
      if (idle) idle.className = "hidden";
      img.className = "l-mirror";
      img.src = "/api/v1/mirror/frame.jpg" + q + sep + "w=640&q=70&crop=" + encodeURIComponent(this.watchCrop) + "&ts=" + new Date().getTime();
      if (btn) { btn.textContent = "WATCH"; btn.className = "l-btn"; }
      return;
    }
    if (this.watchStreaming) {
      if (idle) idle.className = "hidden";
      img.className = "l-mirror";
      img.src = "/api/v1/mirror/stream" + q + sep + "w=640&fps=2&q=65&crop=" + encodeURIComponent(this.watchCrop);
      if (btn) { btn.textContent = "STOP"; btn.className = "l-btn l-btn-accent"; }
    } else {
      clearImageSrc(img);
      img.className = "l-mirror hidden";
      if (idle) {
        idle.className = "l-muted";
        idle.textContent = "Watch crop standby (" + this.watchCrop + ").";
      }
      if (btn) { btn.textContent = "WATCH"; btn.className = "l-btn"; }
    }
  }

  public renderSplitFlap(): void {
    var b = this.bridge;
    var host = b.byId("l-split-flap");
    if (!host) return;
    var sw = this.findFirstWidget("split_flap");
    var rows: string[] = [];
    if (sw && sw.config && sw.config.rows && sw.config.rows.length) {
      for (var i = 0; i < sw.config.rows.length && i < 4; i++) {
        rows.push(padRight(String(sw.config.rows[i]).toUpperCase(), 20));
      }
    } else {
      var t = b.getTelemetry() || {};
      var tiles = b.getAgentTiles() || {};
      var activeAgent: any = null;
      for (var k in tiles) {
        if (hasOwn(tiles, k) && tiles[k]) {
          activeAgent = tiles[k];
          if (tiles[k].state === "running" || tiles[k].state === "blocked") break;
        }
      }
      rows.push(padRight("CPU " + Math.round(Number(t.cpuPercent) || 0) + "% MEM " + Math.round(Number(t.memPercent) || 0) + "%", 20));
      rows.push(activeAgent ? padRight(String(activeAgent.agentName || activeAgent.tileId).toUpperCase() + " " + String(activeAgent.state).toUpperCase(), 20) : "FLEET: STANDBY      ");
      rows.push(this.focus.inMeeting ? "STATUS: IN MEETING  " : (this.tally.onAir ? "STATUS: ON AIR      " : "STATUS: NOMINAL     "));
      rows.push(this.gitStatus && this.gitStatus.available
        ? padRight(String(this.gitStatus.branch).slice(0, 10) + " +" + (this.gitStatus.insertions || 0) + "/-" + (this.gitStatus.deletions || 0), 20)
        : padRight("TALLY: " + (this.tally.agentsRunning || 0) + " RUNNING", 20));
    }

    var key = rows.join("\n");
    if (key === this.lastFlapKey) return;
    this.lastFlapKey = key;
    host.innerHTML = "";
    for (var r = 0; r < rows.length; r++) {
      var rowEl = document.createElement("div");
      rowEl.className = "l-flap-row";
      rowEl.textContent = rows[r];
      host.appendChild(rowEl);
    }
  }

  public renderCoreMatrix(): void {
    var b = this.bridge;
    if (b.isHidden()) return;
    var cv = b.byId("l-core-matrix");
    if (!cv) return;
    var t = b.getTelemetry() || {};
    var cores: number[] = t.cpuCores && t.cpuCores.length ? t.cpuCores : [];
    var peak = Math.round(Number(t.cpuPercent) || 0);
    for (var i = 0; i < cores.length; i++) {
      if (Math.round(Number(cores[i]) || 0) > peak) peak = Math.round(Number(cores[i]) || 0);
    }
    var lbl = b.byId("l-core-meta");
    if (lbl) {
      lbl.textContent = (cores.length || 8) + " CORES // PEAK " + peak + "%" + (peak >= 90 ? " HIGH" : "");
      lbl.className = peak >= 90 ? "l-head-right l-sub-hot" : "l-head-right";
    }
    var key = b.theme() + "|" + this.activePack.accentPreset + "|" + cores.join(",");
    if (key !== this.lastCoreKey) {
      this.lastCoreKey = key;
      var p = b.palette();
      drawCoreMatrix(cv, cores, p.fg, p.dim, p.accent, p.shape);
    }
  }

  public renderGlyphMatrix(restartTimer: boolean): void {
    var b = this.bridge;
    var self = this;
    if (b.isHidden()) return;
    var cv = b.byId("l-glyph-matrix");
    if (!cv) return;
    var anim: any = null;
    if (hasOwn(this.glyphs, "default")) anim = this.glyphs["default"];
    else {
      for (var k in this.glyphs) {
        if (hasOwn(this.glyphs, k)) { anim = this.glyphs[k]; break; }
      }
    }
    var frames: GlyphFrame[] = anim && anim.frames && anim.frames.length ? anim.frames : [DEFAULT_GLYPH_FRAME];
    var idx = this.glyphFrameIdx % frames.length;
    var meta = b.byId("l-glyph-meta");
    if (meta) meta.textContent = anim && anim.name ? String(anim.name).toUpperCase() : "16X16 LED";
    var key = b.theme() + "|" + this.activePack.accentPreset + "|" + (anim ? String(anim.updatedAt || "") : "def") + "|" + idx;
    if (key !== this.lastGlyphKey) {
      this.lastGlyphKey = key;
      var p = b.palette();
      drawGlyphMatrix(cv, frames[idx], p.fg, p.dim, p.accent, p.shape);
    }
    if (restartTimer) {
      if (this.glyphTimer) {
        window.clearTimeout(this.glyphTimer);
        this.glyphTimer = null;
      }
      if (frames.length > 1 && b.theme() !== "eink") {
        var dur = Math.max(80, Math.min(5000, Number(frames[idx].durationMs) || 250));
        this.glyphTimer = window.setTimeout(function () {
          self.glyphFrameIdx = (self.glyphFrameIdx + 1) % frames.length;
          self.renderGlyphMatrix(true);
        }, dur);
      }
    }
  }

  private renderOBS(): void {
    var b = this.bridge;
    var self = this;
    var obs = this.obs || {};
    var stEl = b.byId("l-obs-state");
    if (stEl) {
      stEl.textContent = obs.connected ? ("OBS // " + (obs.currentScene || "CONNECTED")) : (obs.error ? "OBS // ERR" : "OBS // OFFLINE");
    }
    var scHost = b.byId("l-obs-scenes");
    if (scHost) {
      scHost.innerHTML = "";
      var scenes = obs.scenes && obs.scenes.length ? obs.scenes : ["Main", "Code", "BRB"];
      for (var i = 0; i < scenes.length && i < 6; i++) {
        (function (sc: string) {
          var btn = document.createElement("button");
          btn.type = "button";
          btn.className = obs.currentScene === sc ? "l-btn l-btn-accent" : "l-btn";
          btn.textContent = sc.toUpperCase();
          btn.onclick = function () {
            b.vibrate();
            b.client.sendCommand("obs.cmd", "scene", { scene: sc }, function (err, res) {
              if (err) { b.notify("OBS", err.message, "alert"); return; }
              if (res) { self.obs = res; self.renderOBS(); self.syncTopbarStatus(); }
            });
          };
          scHost.appendChild(btn);
        })(scenes[i]);
      }
    }
    var trHost = b.byId("l-obs-transport");
    if (trHost) {
      trHost.innerHTML = "";
      var toggles: Array<{ cmd: string; lbl: string; hot: boolean }> = [
        { cmd: "stream.toggle", lbl: obs.streaming ? "STOP STREAM" : "STREAM", hot: Boolean(obs.streaming) },
        { cmd: "record.toggle", lbl: obs.recording ? "STOP REC" : "REC", hot: Boolean(obs.recording) },
        { cmd: "replay.save", lbl: "REPLAY", hot: false },
      ];
      for (var j = 0; j < toggles.length; j++) {
        (function (tg: { cmd: string; lbl: string; hot: boolean }) {
          var btn = document.createElement("button");
          btn.type = "button";
          btn.className = tg.hot ? "l-btn l-btn-accent" : "l-btn";
          btn.textContent = tg.lbl;
          btn.onclick = function () {
            b.vibrate();
            b.client.sendCommand("obs.cmd", tg.cmd, {}, function (err, res) {
              if (err) { b.notify("OBS", err.message, "alert"); return; }
              if (res) { self.obs = res; self.renderOBS(); self.syncTopbarStatus(); }
              b.notify("OBS", tg.lbl + " OK", "ok");
            });
          };
          trHost.appendChild(btn);
        })(toggles[j]);
      }
    }
    var inHost = b.byId("l-obs-inputs");
    if (!inHost && trHost && trHost.parentNode) {
      inHost = document.createElement("div");
      inHost.id = "l-obs-inputs";
      inHost.className = "l-btn-row";
      trHost.parentNode.insertBefore(inHost, trHost.nextSibling);
    }
    if (inHost) {
      inHost.innerHTML = "";
      var inputs = obs.inputs && obs.inputs.length ? obs.inputs : [];
      for (var k = 0; k < inputs.length && k < 4; k++) {
        (function (inp: any) {
          if (!inp || !inp.name) return;
          var inputName = String(inp.name);
          var muted = Boolean(inp.muted);
          var btn = document.createElement("button");
          btn.type = "button";
          btn.className = muted ? "l-btn l-btn-accent" : "l-btn";
          btn.textContent = inputName.toUpperCase() + ": " + (muted ? "MUTED" : "LIVE");
          btn.onclick = function () {
            b.vibrate();
            b.client.sendCommand("obs.cmd", "input.mute", { inputName: inputName, muted: !muted }, function (err, res) {
              if (err) { b.notify("OBS", err.message, "alert"); return; }
              if (res) { self.obs = res; self.renderOBS(); self.syncTopbarStatus(); }
            });
          };
          inHost.appendChild(btn);
        })(inputs[k]);
      }
    }
  }

  private renderMQTT(): void {
    var b = this.bridge;
    var self = this;
    var mq = this.mqtt || {};
    var stEl = b.byId("l-mqtt-state");
    if (stEl) {
      stEl.textContent = mq.connected ? ("MQTT // " + (mq.broker || "LAN")) : (mq.error ? "MQTT // ERR" : "MQTT // STANDBY");
    }
    var host = b.byId("l-mqtt-scenes");
    if (!host) return;
    host.innerHTML = "";
    var scenes = (this.deck && this.deck.integrations && this.deck.integrations.mqtt && this.deck.integrations.mqtt.scenes) || [];
    if (!scenes.length) {
      var emp = document.createElement("div");
      emp.className = "l-muted";
      emp.textContent = "No LAN MQTT scenes configured in deck.integrations.mqtt.scenes.";
      host.appendChild(emp);
      return;
    }
    for (var i = 0; i < scenes.length && i < 6; i++) {
      (function (sc: any) {
        var btn = document.createElement("button");
        btn.type = "button";
        btn.className = mq.lastScene === sc.id ? "l-btn l-btn-accent" : "l-btn";
        btn.textContent = String(sc.label || sc.id).toUpperCase();
        btn.onclick = function () {
          b.vibrate();
          b.client.sendCommand("mqtt.scene", sc.id, {}, function (err, res) {
            if (err) { b.notify("MQTT", err.message, "alert"); return; }
            if (res) { self.mqtt = res; self.renderMQTT(); }
            b.notify("MQTT", "Scene " + sc.label + " triggered", "ok");
          });
        };
        host.appendChild(btn);
      })(scenes[i]);
    }
  }

  private openAOD(): void {
    var b = this.bridge;
    this.aodOpen = true;
    var appEl = b.byId("l-app");
    var aprEl = b.byId("l-approval");
    if (appEl) {
      appEl.setAttribute("aria-hidden", "true");
      appEl.setAttribute("inert", "");
    }
    if (aprEl) {
      aprEl.setAttribute("aria-hidden", "true");
      aprEl.setAttribute("inert", "");
    }
    var scr = b.byId("l-oled");
    if (scr) scr.className = this.aodDim ? "l-oled l-oled-dim" : "l-oled";
    this.renderAOD();
  }

  private closeAOD(): void {
    this.aodOpen = false;
    var b = this.bridge;
    var appEl = b.byId("l-app");
    var aprEl = b.byId("l-approval");
    if (appEl) {
      appEl.removeAttribute("aria-hidden");
      appEl.removeAttribute("inert");
    }
    if (aprEl) {
      aprEl.removeAttribute("aria-hidden");
      aprEl.removeAttribute("inert");
    }
    var scr = b.byId("l-oled");
    if (scr) scr.className = "l-oled hidden";
  }

  private renderAOD(): void {
    var b = this.bridge;
    var now = new Date();
    var cv = b.byId("l-oled-clock");
    var p = b.palette();
    if (cv) {
      drawGlyphDialClock(cv, now, "#F4F4F4", "#1F1F1F", p.accent);
      cv.setAttribute("aria-label", "Ambient clock " + pad2(now.getHours()) + ":" + pad2(now.getMinutes()));
    }
    var clbl = b.byId("l-oled-clock-label");
    if (clbl) clbl.textContent = pad2(now.getHours()) + ":" + pad2(now.getMinutes());
    var sub = b.byId("l-oled-sub");
    if (sub) {
      var t = b.getTelemetry() || {};
      var parts: string[] = ["CPU " + Math.round(Number(t.cpuPercent) || 0) + "%", "MEM " + Math.round(Number(t.memPercent) || 0) + "%"];
      if (this.tally.onAir) parts.push("ON AIR");
      if (this.focus.inMeeting) parts.push("IN MEETING");
      parts.push("PIXEL SHIFT: ON // DIM: " + (this.aodDim ? "42%" : "OFF"));
      sub.textContent = parts.join(" · ");
    }
    var banner = b.byId("l-oled-banner");
    if (banner && this.focus && this.focus.inMeeting) {
      drawDotText5x7(banner, "IN MEETING", p.accent, "transparent", { shape: "circle" });
      banner.setAttribute("aria-label", "In meeting");
    } else if (banner) {
      var ctx = banner.getContext("2d");
      if (ctx) ctx.clearRect(0, 0, banner.width, banner.height);
      banner.setAttribute("aria-label", "");
    }
  }
}
