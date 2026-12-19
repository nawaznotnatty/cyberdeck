package security

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/store"
)

func generateClientKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, string, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	pubB64 := base64.RawURLEncoding.EncodeToString(pub)
	deviceID, err := DeviceIDFromPubKey(pubB64)
	if err != nil {
		t.Fatalf("DeviceIDFromPubKey: %v", err)
	}
	return pub, priv, pubB64, deviceID
}

func openTestStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	return st, dir
}

func TestPairingValidFlow(t *testing.T) {
	st, dir := openTestStore(t)
	_, _, pubB64, id := generateClientKey(t)

	pm := NewPairingManager(st)
	pin, err := pm.StartPairing()
	if err != nil {
		t.Fatalf("StartPairing: %v", err)
	}
	if len(pin) != 6 {
		t.Fatalf("pin len = %d, want 6", len(pin))
	}

	active, expiresAt := pm.Status()
	if !active {
		t.Fatal("expected pairing manager to be active")
	}
	if expiresAt.Before(time.Now()) {
		t.Fatal("expected expiresAt to be in the future")
	}

	req := PairingRequest{
		DeviceID:        id,
		DeviceName:      "test-device",
		PubKey:          pubB64,
		PIN:             pin,
		RequestedScopes: nil,
	}
	dev, err := pm.Exchange(req)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	if !dev.IsOwner {
		t.Error("expected first paired device to be owner")
	}
	if len(dev.GrantedScopes) != len(domain.DefaultNonOwnerScopes) {
		t.Fatalf("got %d granted scopes, want %d", len(dev.GrantedScopes), len(domain.DefaultNonOwnerScopes))
	}
	for i, s := range domain.DefaultNonOwnerScopes {
		if dev.GrantedScopes[i] != s {
			t.Errorf("scope[%d] = %s, want %s", i, dev.GrantedScopes[i], s)
		}
	}

	stored, ok := st.Device(id)
	if !ok {
		t.Fatal("device not found in store")
	}
	if stored.DeviceID != id {
		t.Errorf("stored device ID = %q, want %q", stored.DeviceID, id)
	}
	if stored.ClientTier != "modern" {
		t.Errorf("stored client tier = %q, want modern", stored.ClientTier)
	}

	pairingFile := filepath.Join(dir, "pairing.json")
	info, err := os.Stat(pairingFile)
	if err != nil {
		t.Fatalf("stat pairing.json: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("pairing.json perm = %o, want 0600", perm)
	}
}

func TestPairingRequestedScopesFiltered(t *testing.T) {
	st, _ := openTestStore(t)
	_, _, pubB64, id := generateClientKey(t)

	pm := NewPairingManager(st)
	pin, err := pm.StartPairing()
	if err != nil {
		t.Fatalf("StartPairing: %v", err)
	}

	req := PairingRequest{
		DeviceID:        id,
		DeviceName:      "scoped-device",
		PubKey:          pubB64,
		PIN:             pin,
		RequestedScopes: []domain.Scope{domain.ScopeOpsAdmin, domain.Scope("bogus:scope")},
	}
	dev, err := pm.Exchange(req)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	// Requested scopes are ignored: newly paired devices always start with
	// the default non-owner scope set. Elevated scopes are granted only via
	// the Loopback Admin scope endpoint after pairing, never at Exchange time.
	want := append([]domain.Scope(nil), domain.DefaultNonOwnerScopes...)
	if !slices.Equal(dev.GrantedScopes, want) {
		t.Fatalf("granted scopes = %v, want %v", dev.GrantedScopes, want)
	}
	for _, s := range dev.GrantedScopes {
		if s == domain.ScopeOpsAdmin {
			t.Errorf("granted scopes contain self-requested %s", domain.ScopeOpsAdmin)
		}
	}
}

func TestPairingWrongPINAndRateLimit(t *testing.T) {
	st, _ := openTestStore(t)
	_, _, pubB64, id := generateClientKey(t)

	pm := NewPairingManager(st)
	pin, err := pm.StartPairing()
	if err != nil {
		t.Fatalf("StartPairing: %v", err)
	}

	wrongPIN := "000000"
	if pin == wrongPIN {
		wrongPIN = "111111"
	}

	req := PairingRequest{
		DeviceID:   id,
		DeviceName: "rate-limit-test",
		PubKey:     pubB64,
		PIN:        wrongPIN,
	}

	for i := 0; i < MaxPairingAttempts-1; i++ {
		_, err := pm.Exchange(req)
		if err == nil || err.Error() != "invalid_pin" {
			t.Fatalf("attempt %d: got err %v, want invalid_pin", i, err)
		}
	}

	_, err = pm.Exchange(req)
	if err == nil || err.Error() != "pairing_rate_limited" {
		t.Fatalf("max attempts reached: got err %v, want pairing_rate_limited", err)
	}

	active, _ := pm.Status()
	if active {
		t.Fatal("expected pairing manager to be inactive after rate limit lockout")
	}

	// Any subsequent attempt with valid pin fails due to closed window
	req.PIN = pin
	_, err = pm.Exchange(req)
	if err == nil || err.Error() != "pairing_window_closed" {
		t.Fatalf("attempt on closed window: got err %v, want pairing_window_closed", err)
	}
}

func TestPairingExpiredPIN(t *testing.T) {
	st, _ := openTestStore(t)
	_, _, pubB64, id := generateClientKey(t)

	currentTime := time.Now()
	pm := NewPairingManager(st)
	pm.now = func() time.Time { return currentTime }

	pin, err := pm.StartPairing()
	if err != nil {
		t.Fatalf("StartPairing: %v", err)
	}

	currentTime = currentTime.Add(181 * time.Second)

	req := PairingRequest{
		DeviceID:   id,
		DeviceName: "expired-test",
		PubKey:     pubB64,
		PIN:        pin,
	}
	_, err = pm.Exchange(req)
	if err == nil || err.Error() != "pairing_window_closed" {
		t.Fatalf("got err %v, want pairing_window_closed", err)
	}
}

func TestPairingSingleUse(t *testing.T) {
	st, _ := openTestStore(t)
	_, _, pubB64, id := generateClientKey(t)

	pm := NewPairingManager(st)
	pin, err := pm.StartPairing()
	if err != nil {
		t.Fatalf("StartPairing: %v", err)
	}

	req := PairingRequest{
		DeviceID:   id,
		DeviceName: "single-use-test",
		PubKey:     pubB64,
		PIN:        pin,
	}
	_, err = pm.Exchange(req)
	if err != nil {
		t.Fatalf("Exchange #1: %v", err)
	}

	_, err = pm.Exchange(req)
	if err == nil || err.Error() != "pairing_window_closed" {
		t.Fatalf("Exchange #2: got err %v, want pairing_window_closed", err)
	}
}

func TestPairingDeviceIDMismatch(t *testing.T) {
	st, _ := openTestStore(t)
	_, _, pubB64, _ := generateClientKey(t)

	pm := NewPairingManager(st)
	pin, err := pm.StartPairing()
	if err != nil {
		t.Fatalf("StartPairing: %v", err)
	}

	req := PairingRequest{
		DeviceID:   "deadbeefdeadbeef",
		DeviceName: "mismatch-test",
		PubKey:     pubB64,
		PIN:        pin,
	}
	_, err = pm.Exchange(req)
	if err == nil || err.Error() != "device_id_mismatch" {
		t.Fatalf("got err %v, want device_id_mismatch", err)
	}
}

func TestPairingPubkeySwapRejected(t *testing.T) {
	st, _ := openTestStore(t)
	_, _, pub1B64, id1 := generateClientKey(t)
	_, _, pub2B64, _ := generateClientKey(t)

	pm := NewPairingManager(st)
	pin1, err := pm.StartPairing()
	if err != nil {
		t.Fatalf("StartPairing: %v", err)
	}

	req1 := PairingRequest{
		DeviceID:   id1,
		DeviceName: "device-1",
		PubKey:     pub1B64,
		PIN:        pin1,
	}
	dev1, err := pm.Exchange(req1)
	if err != nil {
		t.Fatalf("Exchange 1: %v", err)
	}

	// Tamper store: change stored device's public key to key2
	dev1.PublicKey = pub2B64
	if err := st.UpsertDevice(dev1); err != nil {
		t.Fatalf("UpsertDevice tamper: %v", err)
	}

	pin2, err := pm.StartPairing()
	if err != nil {
		t.Fatalf("StartPairing 2: %v", err)
	}

	// Try to pair with key1 and id1 again
	req2 := PairingRequest{
		DeviceID:   id1,
		DeviceName: "device-1-retry",
		PubKey:     pub1B64,
		PIN:        pin2,
	}
	_, err = pm.Exchange(req2)
	if err == nil || err.Error() != "pubkey_mismatch_repin_required" {
		t.Fatalf("got err %v, want pubkey_mismatch_repin_required", err)
	}
}

func TestIdentityLoadCreate(t *testing.T) {
	dir := t.TempDir()

	id1, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity 1: %v", err)
	}

	id2, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity 2: %v", err)
	}

	if id1.Fingerprint() != id2.Fingerprint() {
		t.Errorf("fingerprints differ: %q vs %q", id1.Fingerprint(), id2.Fingerprint())
	}
	if id1.HostID() != id2.HostID() {
		t.Errorf("host IDs differ: %q vs %q", id1.HostID(), id2.HostID())
	}

	keyPath := filepath.Join(dir, hostKeyFileName)
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat host.key: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("host.key perm = %o, want 0600", perm)
	}

	tlsKeyPath := filepath.Join(dir, tlsKeyFileName)
	tlsInfo, err := os.Stat(tlsKeyPath)
	if err != nil {
		t.Fatalf("stat tls.key: %v", err)
	}
	if perm := tlsInfo.Mode().Perm(); perm != 0o600 {
		t.Errorf("tls.key perm = %o, want 0600", perm)
	}

	cert := id1.TLSCertificate()
	if len(cert.Certificate) != 1 {
		t.Fatalf("cert certificates len = %d, want 1", len(cert.Certificate))
	}
	if _, ok := cert.PrivateKey.(*ecdsa.PrivateKey); !ok {
		t.Fatalf("cert PrivateKey is %T, want *ecdsa.PrivateKey (browser-compatible TLS)", cert.PrivateKey)
	}
	parsedCert, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	if parsedCert.SignatureAlgorithm != x509.ECDSAWithSHA256 {
		t.Fatalf("cert SignatureAlgorithm = %v, want ECDSAWithSHA256", parsedCert.SignatureAlgorithm)
	}

	// Verify real TLS 1.3/1.2 handshake succeeds with browser-compatible cert.
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	defer ln.Close()

	done := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		done <- conn.(*tls.Conn).Handshake()
	}()

	clientConn, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS12,
	})
	if err != nil {
		t.Fatalf("tls.Dial: %v", err)
	}
	clientConn.Close()
	if srvErr := <-done; srvErr != nil {
		t.Fatalf("server TLS handshake failed: %v", srvErr)
	}

	if len(id1.Fingerprint()) != 64 {
		t.Errorf("fingerprint len = %d, want 64", len(id1.Fingerprint()))
	}
	if _, err := hex.DecodeString(id1.Fingerprint()); err != nil {
		t.Errorf("fingerprint is not valid hex: %v", err)
	}

	if !strings.HasPrefix(id1.HostID(), "cd_") {
		t.Errorf("hostID %q missing prefix cd_", id1.HostID())
	}
	if len(id1.HostID()) != 11 {
		t.Errorf("hostID %q len = %d, want 11", id1.HostID(), len(id1.HostID()))
	}
}
