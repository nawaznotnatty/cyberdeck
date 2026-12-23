import { strict as assert } from "node:assert";
import { test } from "node:test";
import { CyberdeckClient } from "../runtime/client";
import { formatBytesPerSec, parseISODateMs, safeStorageGet, safeStorageSet } from "../runtime/format";
import { assembleCMChunkBytes } from "../runtime/mirror-frame";
import {
  compareSatelliteNodes,
  formatSatelliteEvent,
  formatSatelliteTooltip,
  formatSatelliteVitals,
  isSatelliteAlert,
  isSatelliteStale,
} from "../runtime/satellites";
import { sanitizeWidget } from "../runtime/types";

test("sanitizeWidget validates known types, falls back on unknown, and clamps spans", () => {
  const valid = sanitizeWidget({
    id: "w1",
    type: "gauge",
    title: "CPU",
    col: -2,
    row: -1,
    colSpan: 99,
    rowSpan: 0,
  });
  assert.equal(valid.type, "gauge");
  assert.equal(valid.col, 0);
  assert.equal(valid.row, 0);
  assert.equal(valid.colSpan >= 1 && valid.colSpan <= 12, true);
  assert.equal(valid.rowSpan >= 1, true);

  const fallback = sanitizeWidget({ id: "w2", type: "not_a_real_type", title: "X" });
  assert.equal(fallback.type, "unknown");
});

test("satellite runtime helpers sort by name, format events cleanly, flag stale/low-bat, and build tooltip", () => {
  const now = Date.UTC(2026, 11, 23, 3, 0, 0);
  const alpha = {
    deviceId: "z-dev",
    name: "Alpha Node",
    connected: true,
    lastSeenAt: new Date(now - 60_000).toISOString(),
    report: {
      arch: "linux/arm64",
      batteryPct: 15,
      chargeGuard: "cap-80",
      tempC: 41.4,
      dnsSinkholeActive: true,
      dnsBlockedCount: 9,
      buttons: ["KEY_1"],
      encoders: ["REL_8"],
    },
    recentEvents: [
      { kind: "button", control: "button:key:1", macroId: "obs-mute", timestamp: new Date(now - 12_000).toISOString() },
      { kind: "encoder", control: "rel:8", value: 1, timestamp: new Date(now - 5_000).toISOString() },
    ],
  };
  const beta = {
    deviceId: "a-dev",
    name: "Beta Node",
    connected: false,
    lastSeenAt: new Date(now - 180_000).toISOString(),
    report: { batteryPct: 88, tempC: 83 },
    recentEvents: [{ kind: "heartbeat", control: "" }],
  };

  assert.deepEqual([beta, alpha].sort(compareSatelliteNodes).map((n) => n.deviceId), ["z-dev", "a-dev"]);
  assert.equal(formatSatelliteEvent({ kind: "button", control: "button:key:1" }), "BTN KEY 1");
  assert.equal(formatSatelliteEvent({ kind: "encoder", control: "rel:8", value: 1 }), "ENC REL 8 +1");
  assert.equal(formatSatelliteEvent({ kind: "heartbeat", control: "" }), "HEARTBEAT");
  assert.equal(isSatelliteStale(alpha, now), true);
  assert.equal(isSatelliteStale(beta, now), false);
  assert.equal(isSatelliteAlert(alpha), true);
  assert.equal(isSatelliteAlert(beta), true);

  const info = formatSatelliteVitals(alpha, now);
  assert.equal(info.statusText, "STALE");
  assert.equal(info.isLowBat, true);
  assert.equal(info.metrics.some((m) => m.text === "BAT 15% LOW" && m.hot), true);
  assert.equal(info.metrics.some((m) => m.text === "CG CAP-80"), true);
  assert.equal(info.metrics.some((m) => m.text === "TEMP 41C"), true);
  assert.equal(info.metrics.some((m) => m.text === "DNS BLK 9"), true);
  assert.equal(info.metrics.some((m) => m.text === "1M AGO"), true);
  assert.equal(info.eventText, "ENC REL 8 +1");

  const tip = formatSatelliteTooltip(alpha, now);
  assert.equal(tip.includes("linux/arm64"), true);
  assert.equal(tip.includes("cap-80"), true);
  assert.equal(tip.includes("obs-mute"), true);
});

test("parseISODateMs and formatBytesPerSec handle valid and malformed inputs", () => {
  const ms = parseISODateMs("2026-12-23T02:00:00Z");
  assert.equal(ms, Date.UTC(2026, 11, 23, 2, 0, 0, 0));
  assert.equal(Number.isNaN(parseISODateMs("2026-13-45T00:00:00Z")), true);
  assert.equal(Number.isNaN(parseISODateMs("")), true);

  assert.equal(formatBytesPerSec(512), "512 B/s");
  assert.equal(formatBytesPerSec(2048), "2 KB/s");
  assert.equal(formatBytesPerSec(2 * 1024 * 1024), "2.0 MB/s");
  assert.equal(formatBytesPerSec(2 * 1024 * 1024, true), "2.0M");
});

test("safeStorageGet and safeStorageSet recover gracefully when localStorage throws", () => {
  const g = globalThis as unknown as { window?: unknown };
  const prevWindow = g.window;
  g.window = {
    localStorage: {
      getItem() {
        throw new Error("SecurityError: corrupted storage");
      },
      setItem() {
        throw new Error("QuotaExceededError");
      },
    },
  };
  try {
    assert.equal(safeStorageGet("cyberdeck_theme"), "");
    safeStorageSet("cyberdeck_theme", "dark"); // must not throw
  } finally {
    if (prevWindow === undefined) {
      delete g.window;
    } else {
      g.window = prevWindow;
    }
  }
});

test("assembleCMChunkBytes reassembles out-of-order chunks and ignores invalid magic", () => {
  const makeChunk = (frameId: number, idx: number, count: number, payload: number[], magic = [0x43, 0x4d]): ArrayBuffer => {
    const ab = new ArrayBuffer(12 + payload.length);
    const dv = new DataView(ab);
    dv.setUint8(0, magic[0]);
    dv.setUint8(1, magic[1]);
    dv.setUint32(2, frameId, false);
    dv.setUint16(6, idx, false);
    dv.setUint16(8, count, false);
    dv.setUint16(10, 0, false);
    const bytes = new Uint8Array(ab, 12);
    bytes.set(payload);
    return ab;
  };

  const badMagic = assembleCMChunkBytes(null, makeChunk(1, 0, 1, [0xff, 0xd8], [0x00, 0x00]));
  assert.equal(badMagic.jpegBytes, null);

  // Send chunk 1 before chunk 0.
  const r1 = assembleCMChunkBytes(null, makeChunk(7, 1, 2, [0x03, 0x04]));
  assert.equal(r1.jpegBytes, null);
  assert.ok(r1.nextAssembly);

  const r2 = assembleCMChunkBytes(r1.nextAssembly, makeChunk(7, 0, 2, [0x01, 0x02]));
  assert.equal(r2.nextAssembly, null);
  assert.deepEqual(Array.from(r2.jpegBytes || []), [0x01, 0x02, 0x03, 0x04]);
});

test("CyberdeckClient negotiates 3-tier WS -> SSE -> XHR fallback", () => {
  const g = globalThis as unknown as {
    window?: unknown;
    WebSocket?: unknown;
    EventSource?: unknown;
    XMLHttpRequest?: unknown;
  };
  const prev = {
    window: g.window,
    WebSocket: g.WebSocket,
    EventSource: g.EventSource,
    XMLHttpRequest: g.XMLHttpRequest,
  };
  const attempts: string[] = [];
  const transports: string[] = [];

  class FailingWS {
    onclose: (() => void) | null = null;
    onerror: (() => void) | null = null;
    onopen: (() => void) | null = null;
    onmessage: ((e: { data: string }) => void) | null = null;
    constructor(_url: string) {
      attempts.push("ws");
      queueMicrotask(() => {
        if (this.onerror) this.onerror();
      });
    }
    close() {}
  }

  class FailingES {
    onopen: (() => void) | null = null;
    onerror: (() => void) | null = null;
    addEventListener() {}
    constructor(_url: string) {
      attempts.push("sse");
      queueMicrotask(() => {
        if (this.onerror) this.onerror();
      });
    }
    close() {}
  }

  class StubXHR {
    readyState = 4;
    status = 200;
    responseText = '{"seq":1,"events":[]}';
    timeout = 0;
    onreadystatechange: (() => void) | null = null;
    onerror: (() => void) | null = null;
    ontimeout: (() => void) | null = null;
    open() {
      attempts.push("xhr");
    }
    setRequestHeader() {}
    send() {
      // Leave transport in xhr state without infinite polling.
    }
  }

  g.window = {
    location: { protocol: "https:", host: "127.0.0.1:9443" },
    WebSocket: FailingWS,
    EventSource: FailingES,
    setTimeout,
    clearTimeout,
  };
  g.WebSocket = FailingWS;
  g.EventSource = FailingES;
  g.XMLHttpRequest = StubXHR;

  return new Promise<void>((resolve, reject) => {
    const guard = setTimeout(() => reject(new Error("fallback test timed out")), 3000);
    const client = new CyberdeckClient({
      token: "tok",
      onEnvelope() {},
      onUnauthorized() {},
      onTransport(kind) {
        transports.push(kind);
        if (kind === "xhr") {
          queueMicrotask(() => {
            try {
              clearTimeout(guard);
              client.stop();
              assert.deepEqual(attempts, ["ws", "sse", "xhr"]);
              assert.equal(transports.includes("xhr"), true);
              resolve();
            } catch (err) {
              clearTimeout(guard);
              client.stop();
              reject(err);
            } finally {
              g.window = prev.window;
              g.WebSocket = prev.WebSocket;
              g.EventSource = prev.EventSource;
              g.XMLHttpRequest = prev.XMLHttpRequest;
            }
          });
        }
      },
    });
    client.start();
  });
});
