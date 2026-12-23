import { strict as assert } from "node:assert";
import { test } from "node:test";
import { CyberdeckClient } from "../runtime/client";
import { formatBytesPerSec, parseISODateMs, safeStorageGet, safeStorageSet } from "../runtime/format";
import { assembleCMChunkBytes } from "../runtime/mirror-frame";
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
