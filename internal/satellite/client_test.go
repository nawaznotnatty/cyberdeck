package satellite_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/satellite"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

func startTLSServerForSatellite(t *testing.T) (*transport.Server, *security.Identity, *security.LaunchSecret, *transport.Hub, func()) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.New(dir, 3)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	ms, err := store.OpenMetricStore(dir, 20)
	if err != nil {
		t.Fatalf("OpenMetricStore: %v", err)
	}
	esc, _, _, err := store.OpenSecretEscrow(dir)
	if err != nil {
		t.Fatalf("OpenSecretEscrow: %v", err)
	}
	id, err := security.LoadOrCreateIdentity(dir, nil)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity: %v", err)
	}
	sec, err := security.GenerateLaunchSecret(dir)
	if err != nil {
		t.Fatalf("GenerateLaunchSecret: %v", err)
	}
	signer, err := security.NewHMACSigner(esc.HMACKey())
	if err != nil {
		t.Fatalf("NewHMACSigner: %v", err)
	}
	hub := transport.NewHub(64)
	srv := transport.NewServer(transport.Config{
		Version:         "test-sat",
		AdminAddr:       "127.0.0.1:0",
		PublicAddr:      "127.0.0.1:0",
		AllowLegacyHTTP: false,
		PingInterval:    2 * time.Second,
		PongTimeout:     1 * time.Second,
	}, st, ms, esc, id, sec, signer, hub)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Start(ctx)
	}()

	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if srv.AdminAddr() != "" && srv.PublicAddr() != "" {
			break
		}
		<-poll.C
	}
	if srv.AdminAddr() == "" || srv.PublicAddr() == "" {
		cancel()
		t.Fatal("transport server listeners failed to start")
	}

	cleanup := func() {
		cancel()
		<-done
		_ = ms.Close()
	}
	return srv, id, sec, hub, cleanup
}

func TestSatelliteIdentityAndPairingPersistence(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	id1, err := satellite.LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity #1: %v", err)
	}
	if id1.DeviceID == "" || len(id1.PublicKey) != ed25519.PublicKeySize || len(id1.PrivateKey) != ed25519.PrivateKeySize {
		t.Fatalf("invalid satellite identity: %+v", id1)
	}
	id2, err := satellite.LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity #2: %v", err)
	}
	if id1.DeviceID != id2.DeviceID || id1.PublicKeyBase64() != id2.PublicKeyBase64() {
		t.Fatalf("reloaded identity mismatch: %s vs %s", id1.DeviceID, id2.DeviceID)
	}

	rec := satellite.PairingRecord{
		DeviceID:   "dev-sat-1",
		HostID:     "host-abc",
		HostCertFP: strings.Repeat("a", 64),
		Credential: "tok-secret-123",
	}
	if err := satellite.SavePairingRecord(dir, rec); err != nil {
		t.Fatalf("SavePairingRecord: %v", err)
	}
	loaded, err := satellite.LoadPairingRecord(dir)
	if err != nil {
		t.Fatalf("LoadPairingRecord: %v", err)
	}
	if *loaded != rec {
		t.Fatalf("loaded pairing record = %+v, want %+v", *loaded, rec)
	}

	if runtime.GOOS != "windows" {
		for _, name := range []string{satellite.IdentityKeyFileName, satellite.PairingStateFileName} {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatalf("stat %s: %v", name, err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Fatalf("%s permissions = %04o, want 0600", name, perm)
			}
		}
	}
}

func TestSatellitePairPINAndTokenAndWSStreamAgainstServer(t *testing.T) {
	t.Parallel()
	srv, hostID, sec, hub, cleanup := startTLSServerForSatellite(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "https://" + srv.PublicAddr()

	// Open pairing window via Loopback Admin.
	req, _ := http.NewRequest(http.MethodPost, adminBase+"/admin/v1/pairing/open", bytes.NewReader([]byte(`{}`)))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("open pairing: %v", err)
	}
	var openRes struct {
		PIN   string `json:"pin"`
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&openRes); err != nil {
		resp.Body.Close()
		t.Fatalf("decode open pairing: %v", err)
	}
	resp.Body.Close()

	satDir := t.TempDir()
	satID, err := satellite.LoadOrCreateIdentity(satDir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Omitting --host-fp against self-signed TLS host must fail with actionable hint.
	unpinned := satellite.NewClient(satellite.ClientConfig{
		HostURL:    pubBase,
		Identity:   satID,
		DeviceName: "Sat Unpinned",
	})
	if _, err := unpinned.Pair(ctx, satellite.PairOptions{PairToken: openRes.Token}); err == nil || !strings.Contains(err.Error(), "--host-fp") {
		t.Fatalf("expected untrusted self-signed TLS error with --host-fp hint, got %v", err)
	}

	// 2. Mismatched --host-fp must fail TOFU pinning.
	wrongPin := satellite.NewClient(satellite.ClientConfig{
		HostURL:      pubBase,
		Identity:     satID,
		DeviceName:   "Sat WrongPin",
		PinnedCertFP: strings.Repeat("f", 64),
	})
	if _, err := wrongPin.Pair(ctx, satellite.PairOptions{PairToken: openRes.Token}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "fingerprint mismatch") {
		t.Fatalf("expected TLS fingerprint mismatch error, got %v", err)
	}

	// 3. Matching --host-fp: PIN pairing returns HTTP 202 ErrPairingPendingApproval.
	client := satellite.NewClient(satellite.ClientConfig{
		HostURL:      pubBase,
		Identity:     satID,
		Tier:         "eink",
		DeviceName:   "Sat Edge",
		PinnedCertFP: hostID.CertFP,
	})
	_, err = client.Pair(ctx, satellite.PairOptions{PIN: openRes.PIN})
	var pendingErr *satellite.ErrPairingPendingApproval
	if !errors.As(err, &pendingErr) || pendingErr.RequestID == "" {
		t.Fatalf("expected ErrPairingPendingApproval with RequestID for PIN pair, got %v", err)
	}

	// 4. Matching --host-fp: pairToken pairing succeeds with HTTP 200.
	pairRes, err := client.Pair(ctx, satellite.PairOptions{PairToken: openRes.Token})
	if err != nil {
		t.Fatalf("Pair(pairToken): %v", err)
	}
	if pairRes.Token() == "" || pairRes.HostID != hostID.HostID || pairRes.HostCertFP != hostID.CertFP {
		t.Fatalf("unexpected PairResponse: %+v (want hostID=%s fp=%s)", pairRes, hostID.HostID, hostID.CertFP)
	}
	if err := satellite.SavePairingRecord(satDir, satellite.PairingRecord{
		DeviceID:   pairRes.DeviceID,
		HostID:     pairRes.HostID,
		HostCertFP: pairRes.HostCertFP,
		Credential: pairRes.Token(),
	}); err != nil {
		t.Fatalf("SavePairingRecord: %v", err)
	}

	// 5. Stream WS connects to /api/v1/ws and receives hub.Envelope ts/payload events.
	events := make(chan satellite.StreamEvent, 8)
	streamCtx, stopStream := context.WithCancel(ctx)
	errCh := make(chan error, 1)
	go func() {
		errCh <- client.Stream(streamCtx, pairRes.Token(), func(ev satellite.StreamEvent) {
			select {
			case events <- ev:
			default:
			}
		})
	}()

	// Wait for initial "hello" envelope from transport.Server.
	select {
	case ev := <-events:
		if ev.Type != "hello" || ev.TS == 0 || len(ev.Payload) == 0 {
			t.Fatalf("unexpected initial WS envelope: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		stopStream()
		t.Fatal("timed out waiting for initial hello WS event")
	}

	// Broadcast a live hub.Envelope and verify satellite receives it.
	hub.Publish(transport.Envelope{
		Type:    "agent.status",
		Payload: map[string]any{"tileId": "agent-1", "state": "running"},
	}, domain.ScopeHUDView)

	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Type == "agent.status" {
				if ev.TS == 0 || !strings.Contains(string(ev.Payload), `"tileId":"agent-1"`) {
					t.Fatalf("unexpected agent.status payload: %+v", ev)
				}
				stopStream()
				select {
				case <-errCh:
				case <-time.After(2 * time.Second):
					t.Fatal("Stream did not exit promptly after context cancel")
				}
				return
			}
		case <-deadline:
			stopStream()
			t.Fatal("timed out waiting for hub broadcast agent.status over WS")
		}
	}
}

func TestSatelliteStreamPollFallbackAndTLSPin(t *testing.T) {
	t.Parallel()
	var pollCalls atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/ws", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "ws upgrade disabled", http.StatusUpgradeRequired)
	})
	mux.HandleFunc("GET /api/v1/poll", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer poll-tok-1" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if pollCalls.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"seq": 7,
				"events": []map[string]any{
					{
						"type":    "notify",
						"ts":      1700000000,
						"seq":     7,
						"payload": map[string]any{"title": "FALLBACK_OK"},
					},
				},
			})
			return
		}
		<-r.Context().Done()
	})

	ts := httptest.NewTLSServer(mux)
	defer ts.Close()

	fpBytes := sha256.Sum256(ts.Certificate().Raw)
	fpHex := hex.EncodeToString(fpBytes[:])

	client := satellite.NewClient(satellite.ClientConfig{
		HostURL:      ts.URL,
		PinnedCertFP: fpHex,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	gotCh := make(chan satellite.StreamEvent, 2)
	errCh := make(chan error, 1)
	go func() {
		errCh <- client.Stream(ctx, "poll-tok-1", func(ev satellite.StreamEvent) {
			gotCh <- ev
		})
	}()

	select {
	case ev := <-gotCh:
		if ev.Type != "notify" || ev.Seq != 7 || ev.TS != 1700000000 || !strings.Contains(string(ev.Payload), "FALLBACK_OK") {
			t.Fatalf("unexpected poll fallback event: %+v", ev)
		}
		cancel()
		<-errCh
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for /api/v1/poll fallback event")
	}
}

func TestSatelliteValidateHostURLHardwareAndPrivilege(t *testing.T) {
	t.Parallel()
	if err := satellite.ValidateHostURL("http://192.168.1.50:9443", false); err == nil {
		t.Fatal("expected http:// rejected when allowLegacyHTTP=false")
	}
	if err := satellite.ValidateHostURL("http://192.168.1.50:9443", true); err != nil {
		t.Fatalf("expected http:// allowed when allowLegacyHTTP=true: %v", err)
	}
	if err := satellite.ValidateHostURL("https://192.168.1.50:9443", false); err != nil {
		t.Fatalf("expected https:// allowed: %v", err)
	}
	for _, bad := range []string{"", "ftp://192.168.1.50:9443", "https://"} {
		if err := satellite.ValidateHostURL(bad, true); err == nil {
			t.Fatalf("expected ValidateHostURL(%q, true) to fail", bad)
		}
	}

	hwOff := satellite.ProbeHardware(false)
	if hwOff.Enabled || hwOff.Reason == "" {
		t.Fatalf("expected ProbeHardware(false) disabled with reason, got %+v", hwOff)
	}
	hwOn := satellite.ProbeHardware(true)
	if !hwOn.Enabled {
		t.Fatalf("expected ProbeHardware(true).Enabled=true, got %+v", hwOn)
	}

	if err := satellite.VerifyPrivilegePolicy(0, false); err == nil {
		t.Fatal("expected VerifyPrivilegePolicy(0, false) to fail")
	}
	if err := satellite.VerifyPrivilegePolicy(0, true); err != nil {
		t.Fatalf("expected VerifyPrivilegePolicy(0, true) to succeed: %v", err)
	}
	if err := satellite.VerifyPrivilegePolicy(1000, false); err != nil {
		t.Fatalf("expected VerifyPrivilegePolicy(1000, false) to succeed: %v", err)
	}
}

type stubRoundTripper struct{}

func (stubRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, errors.New("should not be called")
}

func TestSatelliteClientRejectsNonHTTPTransportWithTLSPin(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	id, err := satellite.LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity: %v", err)
	}
	c := satellite.NewClient(satellite.ClientConfig{
		HostURL:      "https://127.0.0.1:9443",
		Identity:     id,
		PinnedCertFP: strings.Repeat("a", 64),
		HTTPClient:   &http.Client{Transport: stubRoundTripper{}},
	})
	if _, err := c.Pair(context.Background(), satellite.PairOptions{PairToken: "tok"}); err == nil || !strings.Contains(err.Error(), "non-*http.Transport") {
		t.Fatalf("expected non-*http.Transport pin failure, got %v", err)
	}
	if err := c.Stream(context.Background(), "tok", nil); err == nil || !strings.Contains(err.Error(), "non-*http.Transport") {
		t.Fatalf("expected Stream non-*http.Transport pin failure, got %v", err)
	}
}
