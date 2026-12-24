package telemetry

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func TestTelemetryCollect(t *testing.T) {
	t.Parallel()
	p := New("")
	capInfo := p.Capability()
	if !capInfo.Available {
		t.Fatalf("expected telemetry available, got %+v", capInfo)
	}
	snap, err := p.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if snap.MemTotalBytes == 0 {
		t.Fatalf("expected non-zero MemTotalBytes, got %+v", snap)
	}
}

func TestQueryReadOnlyBridgeLimitsAndRedirects(t *testing.T) {
	t.Parallel()

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer okSrv.Close()

	var out providers.TelemetryData
	New(okSrv.URL).queryReadOnlyBridge(context.Background(), &out)
	if out.Extra["externalBridge"] != "connected" {
		t.Fatalf("expected connected bridge, got %+v", out.Extra)
	}

	bigSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"pad":"`))
		_, _ = w.Write(bytes.Repeat([]byte("a"), maxBridgeResponseBytes+16))
		_, _ = w.Write([]byte(`"}`))
	}))
	defer bigSrv.Close()

	var bigOut providers.TelemetryData
	New(bigSrv.URL).queryReadOnlyBridge(context.Background(), &bigOut)
	if bigOut.Extra != nil {
		t.Fatalf("expected oversized bridge payload rejected, got %+v", bigOut.Extra)
	}

	badJSONSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{not-json`))
	}))
	defer badJSONSrv.Close()

	var badOut providers.TelemetryData
	New(badJSONSrv.URL).queryReadOnlyBridge(context.Background(), &badOut)
	if badOut.Extra != nil {
		t.Fatalf("expected invalid JSON bridge payload rejected, got %+v", badOut.Extra)
	}

	for _, raw := range []string{
		"http://127.0.0.1:9444/admin",
		"http://169.254.169.254/latest/meta-data/",
		"http://localhost./",
		"file:///etc/passwd",
	} {
		req, _ := http.NewRequest("GET", raw, nil)
		if err := bridgeRedirectPolicy(req, []*http.Request{{}}); err == nil {
			t.Errorf("expected bridge redirect to %q blocked", raw)
		}
	}
}
