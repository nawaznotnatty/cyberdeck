package security

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestLogRingWrapFilterClampAndClone(t *testing.T) {
	t.Parallel()

	var nilRing *LogRing
	nilRing.Record(LogEntry{Message: "ignored"})
	if got := nilRing.Entries(10, ""); len(got) != 0 {
		t.Fatalf("expected empty entries from nil ring, got %d", len(got))
	}

	ring := NewLogRing(3)
	rawBytes := []byte("Authorization: Bearer rawbytesecret")
	strMap := map[string]string{
		"token": "map-tok-secret",
		"note":  "hello",
	}
	nested := map[string]any{
		"pin":   "123456",
		"label": "alpha",
	}
	baseTime := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	ring.Record(LogEntry{Time: baseTime, Level: "info", Message: "first"})
	ring.Record(LogEntry{Time: baseTime.Add(time.Second), Level: "warn", Message: "second token=inline-secret", Attrs: map[string]any{
		"raw":    rawBytes,
		"strMap": strMap,
		"nested": nested,
	}})
	ring.Record(LogEntry{Time: baseTime.Add(2 * time.Second), Level: "error", Message: "third"})
	ring.Record(LogEntry{Time: baseTime.Add(3 * time.Second), Level: "info", Message: "fourth"})

	// Mutating caller-owned values after Record must not affect stored entries.
	rawBytes[0] = 'X'
	strMap["note"] = "mutated"
	nested["label"] = "mutated"

	entries := ring.Entries(999, "ALL")
	if len(entries) != 3 {
		t.Fatalf("expected ring capacity 3 entries, got %d", len(entries))
	}
	if entries[0].Message != "fourth" || entries[1].Message != "third" || entries[2].Message != "second token=[REDACTED]" {
		t.Fatalf("unexpected ring order/redaction: %+v", entries)
	}

	warnOnly := ring.Entries(0, "warn")
	if len(warnOnly) != 1 {
		t.Fatalf("expected 1 WARN entry, got %d", len(warnOnly))
	}
	attrs := warnOnly[0].Attrs
	if got, ok := attrs["raw"].(string); !ok || strings.Contains(got, "rawbytesecret") || !strings.Contains(got, redactedValue) {
		t.Fatalf("expected redacted []byte string, got %#v", attrs["raw"])
	}
	gotStrMap, ok := attrs["strMap"].(map[string]string)
	if !ok {
		t.Fatalf("expected map[string]string clone, got %T", attrs["strMap"])
	}
	if gotStrMap["token"] != redactedValue || gotStrMap["note"] != "hello" {
		t.Fatalf("unexpected strMap clone: %+v", gotStrMap)
	}
	gotNested, ok := attrs["nested"].(map[string]any)
	if !ok || gotNested["pin"] != redactedValue || gotNested["label"] != "alpha" {
		t.Fatalf("unexpected nested clone: %+v", attrs["nested"])
	}

	// Mutating returned slice/map must not corrupt ring state.
	gotStrMap["note"] = "caller-edited"
	reRead := ring.Entries(10, "WARN")[0].Attrs["strMap"].(map[string]string)
	if reRead["note"] != "hello" {
		t.Fatalf("ring state mutated via returned map: %q", reRead["note"])
	}
	if entries := ring.Entries(1, ""); len(entries) != 1 || entries[0].Message != "fourth" {
		t.Fatalf("limit=1 failed: %+v", entries)
	}
}

func TestTeeHandlerWithAttrsAndGroups(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	ring := NewLogRing(10)
	primary := slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})
	logger := slog.New(NewRedactingHandler(NewTeeHandler(primary, ring))).
		With("component", "api", "secret", "top-secret").
		WithGroup("req").
		With("method", "GET")

	logger.Warn("request failed", "authorization", "Bearer headersecret", "path", "/healthz")

	entries := ring.Entries(10, "")
	if len(entries) != 1 {
		t.Fatalf("expected 1 ring entry, got %d", len(entries))
	}
	ent := entries[0]
	if ent.Level != "WARN" || ent.Message != "request failed" {
		t.Fatalf("unexpected entry metadata: %+v", ent)
	}
	if ent.Attrs["component"] != "api" || ent.Attrs["secret"] != redactedValue {
		t.Fatalf("unexpected top-level attrs: %+v", ent.Attrs)
	}
	reqGrp, ok := ent.Attrs["req"].(map[string]any)
	if !ok {
		t.Fatalf("expected req group map, got %T (%+v)", ent.Attrs["req"], ent.Attrs)
	}
	if reqGrp["method"] != "GET" || reqGrp["path"] != "/healthz" || reqGrp["authorization"] != redactedValue {
		t.Fatalf("unexpected req group attrs: %+v", reqGrp)
	}
	if strings.Contains(buf.String(), "top-secret") || strings.Contains(buf.String(), "headersecret") {
		t.Fatalf("primary log leaked secret: %s", buf.String())
	}
}
