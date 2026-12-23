package plugins

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPluginQueuesAndContextAuth(t *testing.T) {
	t.Parallel()
	h := NewHost(false)
	defer h.Close()

	// Missing Context must fail immediately.
	if _, err := h.Invoke(context.Background(), "obs", "toggle_rec", InvokeContext{Device: "dev-1"}, nil); err == nil {
		t.Fatal("expected missing page/widgetId context to fail")
	}

	// Invoke before registration buffers inside PLUGIN_QUEUES.
	res, err := h.Invoke(context.Background(), "obs", "toggle_rec", InvokeContext{Device: "dev-1", Page: "main", WidgetID: "w-1"}, map[string]any{"scene": "A"})
	if err != nil {
		t.Fatalf("pre-reg invoke failed: %v", err)
	}
	if m, ok := res.(map[string]any); !ok || m["status"] != "queued" {
		t.Fatalf("expected queued response, got %#v", res)
	}
	if h.QueuedCount("obs") != 1 {
		t.Fatalf("expected queue depth 1, got %d", h.QueuedCount("obs"))
	}

	done := make(chan QueuedMessage, 2)
	h.SetDispatchHandler(func(ctx context.Context, pluginID string, msg QueuedMessage) (any, error) {
		done <- msg
		return "ok", nil
	})

	if err := h.Register(context.Background(), Manifest{
		ID:          "obs",
		Name:        "OBS Bridge",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{"toggle_rec"},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	select {
	case msg := <-done:
		if msg.Action != "toggle_rec" || msg.Context.WidgetID != "w-1" {
			t.Fatalf("unexpected flushed message: %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for PLUGIN_QUEUES flush")
	}

	if err := h.SetEnabled("obs", false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	if _, err := h.Invoke(context.Background(), "obs", "toggle_rec", InvokeContext{Device: "dev-1", Page: "main", WidgetID: "w-1"}, nil); err == nil {
		t.Fatal("expected disabled plugin invocation to fail")
	}
}

func TestSafeModeBypassesPlugins(t *testing.T) {
	t.Parallel()
	h := NewHost(true)
	if err := h.Register(context.Background(), Manifest{ID: "x", MinProtocol: ProtocolVersion}); err == nil {
		t.Fatal("expected Register to be blocked in safe mode")
	}
	if len(h.List()) != 0 {
		t.Fatal("expected empty plugin list in safe mode")
	}
}

func TestPluginHandlerJSONEscapingAndBodyLimit(t *testing.T) {
	t.Parallel()
	h := NewHost(false)
	defer h.Close()

	// Special quotes in protocol error must still emit valid JSON with application/json content-type.
	req := httptest.NewRequest("POST", "/plugin/v1/register", strings.NewReader(`{"id":"p1","minProtocol":"bad\"proto\nline"}`))
	rec := httptest.NewRecorder()
	h.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("expected application/json, got %q", ct)
	}
	var parsed map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil || parsed["error"] == "" {
		t.Fatalf("invalid error JSON %q: %v", rec.Body.String(), err)
	}

	// Oversized payload (> 256 KiB) must be rejected cleanly.
	big := `{"id":"` + strings.Repeat("a", 300*1024) + `"}`
	recBig := httptest.NewRecorder()
	h.Handler().ServeHTTP(recBig, httptest.NewRequest("POST", "/plugin/v1/register", strings.NewReader(big)))
	if recBig.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on oversized plugin manifest, got %d", recBig.Code)
	}
}

func TestCanonicalManifestBytesNormalization(t *testing.T) {
	t.Parallel()
	mNil := Manifest{
		ID:          "obs",
		Name:        "OBS",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
	}
	mEmpty := Manifest{
		ID:          "obs",
		Name:        "OBS",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{},
		Feedbacks:   []string{},
		Variables:   []string{},
	}
	b1, err := CanonicalManifestBytes(mNil)
	if err != nil {
		t.Fatalf("CanonicalManifestBytes(mNil): %v", err)
	}
	b2, err := CanonicalManifestBytes(mEmpty)
	if err != nil {
		t.Fatalf("CanonicalManifestBytes(mEmpty): %v", err)
	}
	if !strings.HasPrefix(string(b1), CanonicalManifestPrefix) {
		t.Fatalf("expected canonical prefix, got %q", string(b1))
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("nil slices and empty slices produced different canonical bytes:\n%s\nvs\n%s", b1, b2)
	}
}

func TestParseEd25519KeyAndSignatureEncodings(t *testing.T) {
	t.Parallel()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey: %v", err)
	}
	pemBlock := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	pubVariants := []string{
		base64.StdEncoding.EncodeToString(pub),
		base64.RawStdEncoding.EncodeToString(pub),
		hex.EncodeToString(pub),
		strings.ToUpper(hex.EncodeToString(pub)),
		pemBlock,
	}
	for i, raw := range pubVariants {
		got, err := ParseEd25519PublicKey(raw)
		if err != nil {
			t.Fatalf("pub variant %d failed: %v", i, err)
		}
		if !bytes.Equal(got, pub) {
			t.Fatalf("pub variant %d decoded mismatch", i)
		}
	}
	wrongTypePEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte{0, 0, 0}}))
	for _, bad := range []string{"", "not-a-key", hex.EncodeToString(pub[:16]), wrongTypePEM} {
		if _, err := ParseEd25519PublicKey(bad); err == nil {
			t.Fatalf("expected error for invalid public key %q", bad)
		}
	}

	sig := ed25519.Sign(priv, []byte("payload"))
	sigVariants := []string{
		base64.StdEncoding.EncodeToString(sig),
		base64.RawStdEncoding.EncodeToString(sig),
		hex.EncodeToString(sig),
		strings.ToUpper(hex.EncodeToString(sig)),
	}
	for i, raw := range sigVariants {
		got, err := ParseEd25519Signature(raw)
		if err != nil {
			t.Fatalf("sig variant %d failed: %v", i, err)
		}
		if !bytes.Equal(got, sig) {
			t.Fatalf("sig variant %d decoded mismatch", i)
		}
	}
	for _, bad := range []string{"", "bad-sig", hex.EncodeToString(sig[:32])} {
		if _, err := ParseEd25519Signature(bad); err == nil {
			t.Fatalf("expected error for invalid signature %q", bad)
		}
	}
}

func TestTrustedKeyStorePersistenceAndConcurrency(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewTrustedKeyStore(dir)
	if err != nil {
		t.Fatalf("NewTrustedKeyStore: %v", err)
	}

	pub1, _, _ := ed25519.GenerateKey(rand.Reader)
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)
	der2, _ := x509.MarshalPKIXPublicKey(pub2)
	pem2 := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der2}))

	tk1, err := store.Add("OBS Studio", hex.EncodeToString(pub1))
	if err != nil {
		t.Fatalf("Add key1: %v", err)
	}
	tk2, err := store.Add("Stream Bridge", pem2)
	if err != nil {
		t.Fatalf("Add key2: %v", err)
	}
	if tk1.KeyID != ComputeKeyID(pub1) || len(tk1.KeyID) != 16 {
		t.Fatalf("unexpected keyID %q", tk1.KeyID)
	}

	info, err := os.Stat(filepath.Join(dir, TrustedKeysFilename))
	if err != nil {
		t.Fatalf("stat trusted_plugin_keys.json: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}

	reloaded, err := NewTrustedKeyStore(dir)
	if err != nil {
		t.Fatalf("reload NewTrustedKeyStore: %v", err)
	}
	if len(reloaded.List()) != 2 {
		t.Fatalf("expected 2 reloaded keys, got %d", len(reloaded.List()))
	}
	if got, ok := reloaded.LookupByID(strings.ToUpper(tk1.KeyID)); !ok || got.Label != "OBS Studio" {
		t.Fatalf("LookupByID failed: %+v ok=%v", got, ok)
	}
	if got, ok := reloaded.LookupByPublicKey(pub2); !ok || got.KeyID != tk2.KeyID {
		t.Fatalf("LookupByPublicKey failed: %+v ok=%v", got, ok)
	}

	// Concurrent readers/writers should be race-free.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = reloaded.List()
			_, _ = reloaded.LookupByPublicKey(pub1)
			_, _ = reloaded.LookupByID(tk2.KeyID)
		}()
	}
	wg.Wait()

	if err := reloaded.Remove(tk1.KeyID); err != nil {
		t.Fatalf("Remove key1: %v", err)
	}
	if _, ok := reloaded.LookupByID(tk1.KeyID); ok {
		t.Fatal("expected removed key1 to be absent")
	}
	if err := reloaded.Remove("nonexistent"); err == nil {
		t.Fatal("expected error removing unknown key")
	}
}

func TestSignedManifestRegistrationAndHTTPHandler(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewTrustedKeyStore(dir)
	if err != nil {
		t.Fatalf("NewTrustedKeyStore: %v", err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tk, err := store.Add("Trusted Dev", base64.StdEncoding.EncodeToString(pub))
	if err != nil {
		t.Fatalf("store.Add: %v", err)
	}

	h := NewHost(false)
	defer h.Close()
	h.SetTrustedKeys(store)

	done := make(chan QueuedMessage, 2)
	h.SetDispatchHandler(func(ctx context.Context, pluginID string, msg QueuedMessage) (any, error) {
		done <- msg
		return "ok", nil
	})
	if _, err := h.Invoke(context.Background(), "obs", "toggle_rec", InvokeContext{Device: "d1", Page: "p1", WidgetID: "w1"}, nil); err != nil {
		t.Fatalf("pre-reg invoke failed: %v", err)
	}

	m := Manifest{
		ID:          "obs",
		Name:        "OBS Bridge",
		Version:     "2.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{"toggle_rec"},
	}
	if err := SignManifest(priv, &m); err != nil {
		t.Fatalf("SignManifest: %v", err)
	}

	body, _ := json.Marshal(m)
	rec := httptest.NewRecorder()
	h.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/plugin/v1/register", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["verificationStatus"] != VerificationStatusVerified || resp["verified"] != true || resp["trustedMacrosExec"] != true || resp["signerKeyId"] != tk.KeyID {
		t.Fatalf("unexpected register response: %+v", resp)
	}

	select {
	case msg := <-done:
		if msg.Action != "toggle_rec" {
			t.Fatalf("unexpected flushed msg: %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for queued message flush")
	}

	// Register another plugin omitting PublicKey and specifying only KeyID + Signature.
	m2 := Manifest{
		ID:          "midi",
		Name:        "MIDI Pad",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{"send_cc"},
	}
	if err := SignManifest(priv, &m2); err != nil {
		t.Fatalf("SignManifest m2: %v", err)
	}
	m2.PublicKey = ""
	if err := h.Register(context.Background(), m2); err != nil {
		t.Fatalf("Register by KeyID only failed: %v", err)
	}

	listed := h.List()
	if len(listed) != 2 {
		t.Fatalf("expected 2 listed plugins, got %d", len(listed))
	}
	for _, item := range listed {
		if !item.Verified || !item.TrustedMacrosExec || item.VerificationStatus != VerificationStatusVerified || item.SignerKeyID != tk.KeyID {
			t.Fatalf("listed plugin missing verified metadata: %+v", item)
		}
	}
}

func TestSignedManifestRejectionDoesNotRegisterOrFlushQueue(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewTrustedKeyStore(dir)
	if err != nil {
		t.Fatalf("NewTrustedKeyStore: %v", err)
	}
	trustedPub, trustedPriv, _ := ed25519.GenerateKey(rand.Reader)
	untrustedPub, untrustedPriv, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := store.Add("Trusted", base64.StdEncoding.EncodeToString(trustedPub)); err != nil {
		t.Fatalf("store.Add: %v", err)
	}

	h := NewHost(false)
	defer h.Close()
	h.SetTrustedKeys(store)

	flushed := make(chan QueuedMessage, 4)
	h.SetDispatchHandler(func(ctx context.Context, pluginID string, msg QueuedMessage) (any, error) {
		flushed <- msg
		return "ok", nil
	})
	if _, err := h.Invoke(context.Background(), "obs", "toggle_rec", InvokeContext{Device: "d1", Page: "p1", WidgetID: "w1"}, nil); err != nil {
		t.Fatalf("pre-reg invoke failed: %v", err)
	}

	base := Manifest{
		ID:          "obs",
		Name:        "OBS Bridge",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{"toggle_rec"},
	}

	// 1. Tampered signature.
	tampered := base
	_ = SignManifest(trustedPriv, &tampered)
	tampered.Version = "9.9.9"

	// 2. Untrusted signing key.
	untrusted := base
	_ = SignManifest(untrustedPriv, &untrusted)

	// 3. KeyID / PublicKey mismatch.
	mismatch := base
	_ = SignManifest(trustedPriv, &mismatch)
	mismatch.KeyID = ComputeKeyID(untrustedPub)

	// 4. Unknown KeyID with omitted PublicKey.
	unknownID := base
	_ = SignManifest(untrustedPriv, &unknownID)
	unknownID.PublicKey = ""

	// 5. Missing signature when PublicKey present.
	missingSig := base
	missingSig.PublicKey = base64.StdEncoding.EncodeToString(trustedPub)

	// 6. Missing PublicKey and KeyID when Signature present.
	missingKey := base
	_ = SignManifest(trustedPriv, &missingKey)
	missingKey.PublicKey = ""
	missingKey.KeyID = ""

	// 7. Malformed encodings.
	badSig := base
	_ = SignManifest(trustedPriv, &badSig)
	badSig.Signature = "not-base64-or-hex"

	cases := []struct {
		name string
		m    Manifest
	}{
		{"tampered_signature", tampered},
		{"untrusted_key", untrusted},
		{"keyid_pubkey_mismatch", mismatch},
		{"unknown_keyid", unknownID},
		{"missing_signature", missingSig},
		{"missing_key", missingKey},
		{"malformed_signature", badSig},
	}

	for _, tc := range cases {
		body, _ := json.Marshal(tc.m)
		rec := httptest.NewRecorder()
		h.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/plugin/v1/register", bytes.NewReader(body)))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d (%s)", tc.name, rec.Code, rec.Body.String())
		}
		if len(h.List()) != 0 {
			t.Fatalf("%s: rejected manifest must not be registered", tc.name)
		}
		if h.QueuedCount("obs") != 1 {
			t.Fatalf("%s: expected PLUGIN_QUEUES to remain buffered (1), got %d", tc.name, h.QueuedCount("obs"))
		}
		select {
		case msg := <-flushed:
			t.Fatalf("%s: rejected manifest flushed queued message: %+v", tc.name, msg)
		default:
		}
	}

	// Subsequent valid trusted registration should still flush the preserved queue.
	valid := base
	_ = SignManifest(trustedPriv, &valid)
	if err := h.Register(context.Background(), valid); err != nil {
		t.Fatalf("valid Register after rejections failed: %v", err)
	}
	select {
	case <-flushed:
	case <-time.After(2 * time.Second):
		t.Fatal("expected preserved queue to flush after valid registration")
	}
}

func TestUnsignedManifestLoadsUnverifiedAndClearsPriorVerifiedState(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewTrustedKeyStore(dir)
	if err != nil {
		t.Fatalf("NewTrustedKeyStore: %v", err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := store.Add("Trusted", base64.StdEncoding.EncodeToString(pub)); err != nil {
		t.Fatalf("store.Add: %v", err)
	}

	h := NewHost(false)
	defer h.Close()
	h.SetTrustedKeys(store)

	// Step 1: Register verified plugin.
	signed := Manifest{
		ID:          "obs",
		Name:        "OBS",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{"toggle_rec"},
	}
	if err := SignManifest(priv, &signed); err != nil {
		t.Fatalf("SignManifest: %v", err)
	}
	if err := h.Register(context.Background(), signed); err != nil {
		t.Fatalf("Register signed: %v", err)
	}

	// Step 2: Re-register same plugin ID as unsigned (even with spoofed verified fields).
	unsignedPayload := `{
		"id":"obs",
		"name":"OBS",
		"version":"1.0.1",
		"minProtocol":"plugin/v1",
		"actions":["toggle_rec"],
		"verificationStatus":"verified",
		"verified":true,
		"trustedMacrosExec":true,
		"signerKeyId":"spoofedkeyid"
	}`
	rec := httptest.NewRecorder()
	h.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/plugin/v1/register", strings.NewReader(unsignedPayload)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on unsigned re-register, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["verificationStatus"] != VerificationStatusUnverified || resp["verified"] != false || resp["trustedMacrosExec"] != false || resp["signerKeyId"] != "" {
		t.Fatalf("expected unverified status and cleared signerKeyId, got %+v", resp)
	}

	listed := h.List()
	if len(listed) != 1 {
		t.Fatalf("expected 1 plugin, got %d", len(listed))
	}
	got := listed[0]
	if got.Verified || got.TrustedMacrosExec || got.VerificationStatus != VerificationStatusUnverified {
		t.Fatalf("expected unverified flags in List(), got %+v", got)
	}
	if got.PublicKey != "" || got.KeyID != "" || got.Signature != "" || got.SignerKeyID != "" {
		t.Fatalf("expected prior verified metadata cleared on unsigned re-register, got %+v", got)
	}
}

func TestRequireSignedMacrosExecBlocksUnverifiedInvoke(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewTrustedKeyStore(dir)
	if err != nil {
		t.Fatalf("NewTrustedKeyStore: %v", err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := store.Add("Trusted", base64.StdEncoding.EncodeToString(pub)); err != nil {
		t.Fatalf("store.Add: %v", err)
	}

	h := NewHost(false)
	defer h.Close()
	h.SetTrustedKeys(store)
	h.SetRequireSignedMacrosExec(true)

	dispatched := make(chan string, 4)
	h.SetDispatchHandler(func(ctx context.Context, pluginID string, msg QueuedMessage) (any, error) {
		dispatched <- pluginID
		return "ok", nil
	})

	// Pre-reg buffered invocation for unsigned plugin must not flush under strict mode.
	if _, err := h.Invoke(context.Background(), "unsigned", "ping", InvokeContext{Device: "d1", Page: "p1", WidgetID: "w1"}, nil); err != nil {
		t.Fatalf("pre-reg invoke failed: %v", err)
	}
	if err := h.Register(context.Background(), Manifest{
		ID:          "unsigned",
		Name:        "Unsigned Plugin",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{"ping"},
	}); err != nil {
		t.Fatalf("Register unsigned: %v", err)
	}

	select {
	case id := <-dispatched:
		t.Fatalf("unverified plugin %q flushed queued invocation under RequireSignedMacrosExec", id)
	case <-time.After(50 * time.Millisecond):
	}

	if _, err := h.Invoke(context.Background(), "unsigned", "ping", InvokeContext{Device: "d1", Page: "p1", WidgetID: "w1"}, nil); err == nil || !strings.Contains(err.Error(), "requires verified Ed25519 manifest for macros:exec") {
		t.Fatalf("expected verified manifest error, got %v", err)
	}

	// Verified plugin executes cleanly.
	signed := Manifest{
		ID:          "verified-plug",
		Name:        "Verified Plugin",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{"ping"},
	}
	if err := SignManifest(priv, &signed); err != nil {
		t.Fatalf("SignManifest: %v", err)
	}
	if err := h.Register(context.Background(), signed); err != nil {
		t.Fatalf("Register signed: %v", err)
	}
	if _, err := h.Invoke(context.Background(), "verified-plug", "ping", InvokeContext{Device: "d1", Page: "p1", WidgetID: "w1"}, nil); err != nil {
		t.Fatalf("Invoke verified plugin failed: %v", err)
	}
	select {
	case id := <-dispatched:
		if id != "verified-plug" {
			t.Fatalf("unexpected plugin dispatched: %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for verified plugin dispatch")
	}
}

func TestEmptyOrWhitespacePluginIDRejected(t *testing.T) {
	t.Parallel()
	h := NewHost(false)
	defer h.Close()

	invCtx := InvokeContext{Device: "dev-1", Page: "main", WidgetID: "w-1"}
	for _, badID := range []string{"", "   ", "\t\n"} {
		if err := h.Register(context.Background(), Manifest{
			ID:          badID,
			Name:        "Bad",
			Version:     "1.0.0",
			MinProtocol: ProtocolVersion,
		}); err == nil {
			t.Fatalf("expected Register(%q) to fail", badID)
		}
		if _, err := h.Invoke(context.Background(), badID, "ping", invCtx, nil); err == nil {
			t.Fatalf("expected Invoke(%q) to fail", badID)
		}
		if q := h.QueuedCount(badID); q != 0 {
			t.Fatalf("expected zero queue entry for rejected pluginID %q, got %d", badID, q)
		}
	}

	h.mu.RLock()
	entries := len(h.plugins)
	h.mu.RUnlock()
	if entries != 0 {
		t.Fatalf("expected no plugin entries created for empty/whitespace IDs, got %d", entries)
	}
	if len(h.List()) != 0 {
		t.Fatalf("expected empty plugin list, got %+v", h.List())
	}

	// Whitespace-padded valid ID should be trimmed on Register and matched on Invoke.
	if err := h.Register(context.Background(), Manifest{
		ID:          "  obs-trim  ",
		Name:        "OBS Trim",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{"ping"},
	}); err != nil {
		t.Fatalf("Register trimmed ID failed: %v", err)
	}
	listed := h.List()
	if len(listed) != 1 || listed[0].ID != "obs-trim" {
		t.Fatalf("expected trimmed plugin ID 'obs-trim', got %+v", listed)
	}
	if _, err := h.Invoke(context.Background(), "  obs-trim  ", "ping", invCtx, nil); err != nil {
		t.Fatalf("Invoke trimmed ID failed: %v", err)
	}
}

func TestPluginEmptyActionsEventsReregisterAndClose(t *testing.T) {
	t.Parallel()
	h := NewHost(false)
	invCtx := InvokeContext{Device: "d1", Page: "p1", WidgetID: "w1"}

	// Empty Actions manifest must deny all invocations.
	if err := h.Register(context.Background(), Manifest{
		ID:          "no-actions",
		Name:        "No Actions",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
	}); err != nil {
		t.Fatalf("Register no-actions: %v", err)
	}
	if _, err := h.Invoke(context.Background(), "no-actions", "anything", invCtx, nil); err == nil {
		t.Fatal("expected Invoke on plugin with empty Actions to be denied")
	}

	// /plugin/v1/events validates empty (400), unregistered (404), disabled (403), enabled (200).
	eventsCalled := 0
	h.SetEventHook(func(pluginID string, payload map[string]any) { eventsCalled++ })
	postEv := func(body string) int {
		rec := httptest.NewRecorder()
		h.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/plugin/v1/events", strings.NewReader(body)))
		return rec.Code
	}
	if code := postEv(`{"pluginId":"  ","payload":{}}`); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty pluginId event, got %d", code)
	}
	if code := postEv(`{"pluginId":"ghost","payload":{}}`); code != http.StatusNotFound {
		t.Fatalf("expected 404 for unregistered plugin event, got %d", code)
	}
	if err := h.SetEnabled("  no-actions  ", false); err != nil {
		t.Fatalf("SetEnabled trimmed: %v", err)
	}
	if code := postEv(`{"pluginId":"no-actions","payload":{}}`); code != http.StatusForbidden {
		t.Fatalf("expected 403 for disabled plugin event, got %d", code)
	}
	// Re-registering must preserve Enabled=false.
	if err := h.Register(context.Background(), Manifest{
		ID:          "no-actions",
		Name:        "No Actions",
		Version:     "2.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{"ping"},
	}); err != nil {
		t.Fatalf("Re-register no-actions: %v", err)
	}
	if code := postEv(`{"pluginId":"no-actions","payload":{}}`); code != http.StatusForbidden {
		t.Fatalf("expected disabled state preserved on re-register (403), got %d", code)
	}
	if err := h.SetEnabled("no-actions", true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	if code := postEv(`{"pluginId":"no-actions","payload":{"k":"v"}}`); code != http.StatusOK || eventsCalled != 1 {
		t.Fatalf("expected 200 for enabled plugin event, got code=%d called=%d", code, eventsCalled)
	}

	// Unregistered placeholder cap.
	for i := 0; i < MaxUnregisteredEntries; i++ {
		if _, err := h.Invoke(context.Background(), "unreg-"+strings.Repeat("x", 1)+string(rune('a'+(i%26)))+string(rune('0'+(i/26))), "ping", invCtx, nil); err != nil {
			t.Fatalf("Invoke unreg #%d failed: %v", i, err)
		}
	}
	if _, err := h.Invoke(context.Background(), "unreg-overflow", "ping", invCtx, nil); err == nil {
		t.Fatal("expected Invoke beyond MaxUnregisteredEntries to fail")
	}

	// Close waits for workers and blocks subsequent Register/Invoke.
	h.Close()
	if err := h.Register(context.Background(), Manifest{ID: "after-close", MinProtocol: ProtocolVersion, Actions: []string{"ping"}}); err == nil {
		t.Fatal("expected Register after Close to fail")
	}
	if _, err := h.Invoke(context.Background(), "no-actions", "ping", invCtx, nil); err == nil {
		t.Fatal("expected Invoke after Close to fail")
	}
}
