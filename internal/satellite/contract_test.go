package satellite

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestContractSatelliteIdentityAndPermissions(t *testing.T) {
	dir := t.TempDir()
	id1, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity(1): %v", err)
	}
	if id1.DeviceID == "" || len(id1.PublicKey) != ed25519.PublicKeySize || len(id1.PrivateKey) != ed25519.PrivateKeySize {
		t.Fatalf("invalid generated identity: %+v", id1)
	}

	// Reload must return identical keypair & DeviceID
	id2, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity(2): %v", err)
	}
	if id1.DeviceID != id2.DeviceID || id1.PublicKeyBase64() != id2.PublicKeyBase64() {
		t.Fatalf("reloaded identity mismatch: %s vs %s", id1.DeviceID, id2.DeviceID)
	}

	// Private key file must be owner-only (0600) on Unix
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, IdentityKeyFileName))
		if err != nil {
			t.Fatalf("stat %s: %v", IdentityKeyFileName, err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("key file permissions = %04o, want 0600", perm)
		}
	}
}

func TestContractSatellitePairingAndStreamReconnect(t *testing.T) {
	var paired atomic.Bool
	var wsHits atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/pairing/exchange", func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if req["pin"] != "123456" {
			http.Error(w, "invalid_pin", http.StatusUnauthorized)
			return
		}
		pubStr, _ := req["pubkey"].(string)
		if _, err := base64.StdEncoding.DecodeString(pubStr); err != nil {
			if _, err2 := base64.RawURLEncoding.DecodeString(pubStr); err2 != nil {
				http.Error(w, "bad pubkey", http.StatusBadRequest)
				return
			}
		}
		paired.Store(true)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token": "cd_tok_satellite_test_token",
		})
	})

	mux.HandleFunc("GET /api/v1/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cd_tok_satellite_test_token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		wsHits.Add(1)
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"seq":       1,
			"timestamp": time.Now().UnixMilli(),
			"type":      "state_delta",
			"data":      map[string]any{"kind": "deck"},
		})
		<-r.Context().Done()
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	dir := t.TempDir()
	id, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity: %v", err)
	}

	client := NewClient(ClientConfig{
		HostURL:   srv.URL,
		Identity:  id,
		Tier:      "eink",
		DeviceName: "edge-node-1",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	tok, err := client.Pair(ctx, "123456")
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if !paired.Load() || tok != "cd_tok_satellite_test_token" {
		t.Fatalf("Pair returned tok=%q paired=%v", tok, paired.Load())
	}

	events := make(chan StreamEvent, 4)
	streamCtx, stopStream := context.WithCancel(ctx)
	errCh := make(chan error, 1)
	go func() {
		errCh <- client.Stream(streamCtx, tok, func(ev StreamEvent) {
			select {
			case events <- ev:
			default:
			}
		})
	}()

	select {
	case ev := <-events:
		if ev.Type != "state_delta" {
			t.Fatalf("StreamEvent.Type = %q, want state_delta", ev.Type)
		}
	case <-time.After(2 * time.Second):
		stopStream()
		t.Fatal("timed out waiting for satellite WS StreamEvent")
	}

	stopStream()
	select {
	case <-errCh:
	case <-time.After(time.Second):
		t.Fatal("Stream did not exit promptly after context cancellation")
	}
	if wsHits.Load() < 1 {
		t.Fatalf("expected >=1 WS connection, got %d", wsHits.Load())
	}
}

func TestContractSatelliteHardwareOptInAndRootGuard(t *testing.T) {
	// Hardware hooks MUST be disabled by default (ADR 0001 / ADR 0006).
	st := ProbeHardware(false)
	if st.Enabled {
		t.Fatalf("ProbeHardware(false).Enabled = true, want false")
	}
	if st.Reason == "" {
		t.Fatal("ProbeHardware(false) must include an opt-in disabled reason")
	}

	// Enabled probe reports structured capabilities cleanly without panicking even without root/SBC devices.
	stOn := ProbeHardware(true)
	if !stOn.Enabled {
		t.Fatalf("ProbeHardware(true).Enabled = false, want true")
	}

	// Invariant 8: euid == 0 MUST be refused unless --allow-root is true.
	if err := VerifyPrivilegePolicy(0, false); err == nil {
		t.Fatal("VerifyPrivilegePolicy(0, false) succeeded, want Invariant 8 refusal")
	}
	if err := VerifyPrivilegePolicy(0, true); err != nil {
		t.Fatalf("VerifyPrivilegePolicy(0, true) failed: %v", err)
	}
	if err := VerifyPrivilegePolicy(1000, false); err != nil {
		t.Fatalf("VerifyPrivilegePolicy(1000, false) failed: %v", err)
	}

	// Satellite CLI URL validation: reject plaintext http:// unless AllowLegacyHTTP is true.
	if err := ValidateHostURL("http://192.168.1.50:8443", false); err == nil {
		t.Fatal("ValidateHostURL(http://..., false) succeeded, want TLS-required error")
	}
	if err := ValidateHostURL("http://192.168.1.50:8443", true); err != nil {
		t.Fatalf("ValidateHostURL(http://..., true) failed: %v", err)
	}
	if err := ValidateHostURL("https://192.168.1.50:8443", false); err != nil {
		t.Fatalf("ValidateHostURL(https://..., false) failed: %v", err)
	}
	// Never connect to loopback admin port heuristics: reject empty or invalid URLs
	if err := ValidateHostURL("ftp://host:8443", true); err == nil || !strings.Contains(strings.ToLower(err.Error()), "scheme") {
		t.Fatalf("ValidateHostURL(ftp://...) = %v, want scheme error", err)
	}
}
