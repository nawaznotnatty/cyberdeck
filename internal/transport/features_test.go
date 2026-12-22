package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/mirror"
)

func issuePairedTestDevice(t *testing.T, srv *Server, name string, owner bool, scopes []domain.Scope) (devID, cred string) {
	t.Helper()
	res, err := srv.issueDevice(name, "tablet", owner, scopes, "", "")
	if err != nil {
		t.Fatalf("issueDevice: %v", err)
	}
	return res.DeviceID, res.Credential
}

func armTestDevice(t *testing.T, client *http.Client, pubBase, cred string, scope domain.Scope) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"scope": scope})
	req, _ := http.NewRequest("POST", pubBase+"/api/v1/interlock/arm", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+cred)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("arm request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("arm failed status=%d body=%s", resp.StatusCode, string(raw))
	}
	var out struct {
		ArmToken string `json:"armToken"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.ArmToken == "" {
		t.Fatalf("decode armToken: %v", err)
	}
	return out.ArmToken
}

func TestSnippetsAndWoLInterlock(t *testing.T) {
	t.Parallel()
	srv, _, cleanup := startTestServer(t)
	defer cleanup()

	var injected []string
	srv.OnInjectInput = func(_ context.Context, text string) error {
		injected = append(injected, text)
		return nil
	}

	// Start loopback UDP socket for WoL.
	udpConn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("udp listen: %v", err)
	}
	defer udpConn.Close()
	udpPort := udpConn.LocalAddr().(*net.UDPAddr).Port

	if _, err := srv.store.UpdateDeck(func(d *domain.Deck) error {
		d.Snippets = []domain.SnippetDef{
			{ID: "plain", Title: "Plain", Body: "git status"},
			{ID: "shell-flag", Title: "ShellFlag", Body: "rm -rf /tmp/x", Shell: true},
			{ID: "shell-tag", Title: "ShellTag", Body: "sudo reboot", Tags: []string{"ops", "shell"}},
		}
		d.FleetHosts = []domain.FleetHostRef{
			{ID: "workstation", Name: "Workstation", Origin: "https://127.0.0.1:9443", CertFP: strings.Repeat("b", 64), TLS: true, MAC: "AA:BB:CC:DD:EE:FF", Broadcast: "127.0.0.1"},
		}
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck: %v", err)
	}

	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}
	_, kbCred := issuePairedTestDevice(t, srv, "kb-only", false, []domain.Scope{domain.ScopeInputKeyboard, domain.ScopeHUDView})
	_, admCred := issuePairedTestDevice(t, srv, "owner", true, domain.AllScopes())

	doReq := func(method, path, cred, armTok string, body any) *http.Response {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, pubBase+path, rdr)
		req.Header.Set("Authorization", "Bearer "+cred)
		req.Header.Set("Content-Type", "application/json")
		if armTok != "" {
			req.Header.Set(security.ArmTokenHeader, armTok)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp
	}

	// Non-shell snippet succeeds with input:keyboard.
	r := doReq("POST", "/api/v1/snippets/plain/inject", kbCred, "", map[string]any{})
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for plain snippet, got %d", r.StatusCode)
	}
	if len(injected) != 1 || injected[0] != "git status" {
		t.Fatalf("unexpected injected list: %+v", injected)
	}

	// Missing snippet returns 404.
	r = doReq("POST", "/api/v1/snippets/nope/inject", kbCred, "", map[string]any{})
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for missing snippet, got %d", r.StatusCode)
	}

	// Shell snippet without ops:admin or armToken returns 403.
	r = doReq("POST", "/api/v1/snippets/shell-flag/inject", kbCred, "", map[string]any{})
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for kb-only shell snippet, got %d", r.StatusCode)
	}
	r = doReq("POST", "/api/v1/snippets/shell-tag/inject", admCred, "", map[string]any{})
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unarmed shell-tag snippet, got %d", r.StatusCode)
	}

	// Armed shell snippet -> 200; replay -> 403.
	armTok := armTestDevice(t, client, pubBase, admCred, domain.ScopeOpsAdmin)
	r = doReq("POST", "/api/v1/snippets/shell-tag/inject", admCred, armTok, map[string]any{})
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for armed shell snippet, got %d", r.StatusCode)
	}
	r = doReq("POST", "/api/v1/snippets/shell-tag/inject", admCred, armTok, map[string]any{})
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on replay of armToken, got %d", r.StatusCode)
	}

	// WoL wake requires ops:admin + ARMED.
	r = doReq("POST", "/api/v1/wol/wake", admCred, "", map[string]any{"hostId": "workstation", "port": udpPort})
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unarmed wol/wake, got %d", r.StatusCode)
	}
	wolTok := armTestDevice(t, client, pubBase, admCred, domain.ScopeOpsAdmin)
	r = doReq("POST", "/api/v1/wol/wake", admCred, wolTok, map[string]any{"hostId": "workstation", "port": udpPort})
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for armed wol/wake, got %d", r.StatusCode)
	}
	buf := make([]byte, 256)
	_ = udpConn.SetReadDeadline(time.Now().Add(time.Second))
	n, _, err := udpConn.ReadFrom(buf)
	if err != nil || n != 102 {
		t.Fatalf("expected 102-byte magic packet, got n=%d err=%v", n, err)
	}
}

func TestFleetTOFUProxyAndCredentialIsolation(t *testing.T) {
	t.Parallel()
	srv, _, cleanup := startTestServer(t)
	defer cleanup()

	// Spin up a peer TLS server ("Host B").
	var gotAuth string
	var gotArm string
	peerSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotArm = r.Header.Get(security.ArmTokenHeader)
		switch r.URL.Path {
		case "/api/v1/telemetry":
			WriteJSON(w, http.StatusOK, map[string]any{"cpuPercent": 77.7, "source": "host-b"})
		case "/api/v1/deck":
			WriteJSON(w, http.StatusOK, map[string]any{"name": "Host B Deck"})
		case "/api/v1/command":
			WriteJSON(w, http.StatusOK, map[string]any{"proxied": true})
		default:
			WriteError(w, http.StatusNotFound, "not found")
		}
	}))
	defer peerSrv.Close()

	leafSum := sha256.Sum256(peerSrv.Certificate().Raw)
	peerFP := hex.EncodeToString(leafSum[:])
	wrongFP := strings.Repeat("0", 64)

	if _, err := srv.store.UpdateDeck(func(d *domain.Deck) error {
		d.FleetHosts = []domain.FleetHostRef{
			{ID: "peer-ok", Name: "Peer OK", Origin: peerSrv.URL, CertFP: peerFP, TLS: true},
			{ID: "peer-bad", Name: "Peer Bad", Origin: peerSrv.URL, CertFP: wrongFP, TLS: true},
		}
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck fleet: %v", err)
	}

	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}
	_, admCred := issuePairedTestDevice(t, srv, "owner", true, domain.AllScopes())

	const secretCred = "super-secret-host-b-token"

	// Store credentials for both peers (requires ARMED ops:admin).
	for _, hid := range []string{"peer-ok", "peer-bad"} {
		tok := armTestDevice(t, client, pubBase, admCred, domain.ScopeOpsAdmin)
		b, _ := json.Marshal(map[string]string{"credential": secretCred})
		req, _ := http.NewRequest("POST", pubBase+"/api/v1/fleet/hosts/"+hid+"/credential", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+admCred)
		req.Header.Set(security.ArmTokenHeader, tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("store credential %s failed: err=%v resp=%v", hid, err, resp)
		}
		resp.Body.Close()
	}

	// Verify publicCSP preserves connect-src 'self' and credentials never leak in /deck or /fleet/hosts.
	for _, p := range []string{"/api/v1/deck", "/api/v1/fleet/hosts"} {
		req, _ := http.NewRequest("GET", pubBase+p, nil)
		req.Header.Set("Authorization", "Bearer "+admCred)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "connect-src 'self'") {
			t.Fatalf("expected connect-src 'self' in CSP on %s, got %q", p, resp.Header.Get("Content-Security-Policy"))
		}
		if strings.Contains(string(raw), secretCred) {
			t.Fatalf("credential leaked in %s response!", p)
		}
	}

	// Valid TOFU pin succeeds for telemetry, deck, and allowlisted command.
	req, _ := http.NewRequest("GET", pubBase+"/api/v1/fleet/peer-ok/telemetry", nil)
	req.Header.Set("Authorization", "Bearer "+admCred)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("fleet telemetry failed: err=%v resp=%v", err, resp)
	}
	rawTel, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(rawTel), "77.7") || gotAuth != "Bearer "+secretCred {
		t.Fatalf("unexpected fleet telemetry: body=%s auth=%q", string(rawTel), gotAuth)
	}

	req, _ = http.NewRequest("GET", pubBase+"/api/v1/fleet/peer-ok/deck", nil)
	req.Header.Set("Authorization", "Bearer "+admCred)
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("fleet deck failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	// Command proxy forwards armToken & rejects non-allowlisted commands.
	cmdBody, _ := json.Marshal(CommandRequest{Action: "media.cmd", Target: "PlayPause"})
	req, _ = http.NewRequest("POST", pubBase+"/api/v1/fleet/peer-ok/command", bytes.NewReader(cmdBody))
	req.Header.Set("Authorization", "Bearer "+admCred)
	req.Header.Set(security.ArmTokenHeader, "forward-me")
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK || gotArm != "forward-me" {
		t.Fatalf("fleet command failed: err=%v status=%d arm=%q", err, resp.StatusCode, gotArm)
	}
	resp.Body.Close()

	badCmdBody, _ := json.Marshal(CommandRequest{Action: "snippet.exec", Target: "x"})
	req, _ = http.NewRequest("POST", pubBase+"/api/v1/fleet/peer-ok/command", bytes.NewReader(badCmdBody))
	req.Header.Set("Authorization", "Bearer "+admCred)
	resp, _ = client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-allowlisted fleet command, got %d", resp.StatusCode)
	}

	// Mismatched CertFP MUST fail TOFU verification.
	req, _ = http.NewRequest("GET", pubBase+"/api/v1/fleet/peer-bad/telemetry", nil)
	req.Header.Set("Authorization", "Bearer "+admCred)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("peer-bad request error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 on TOFU CertFP mismatch, got %d", resp.StatusCode)
	}

	// Delete credential removes it.
	delTok := armTestDevice(t, client, pubBase, admCred, domain.ScopeOpsAdmin)
	req, _ = http.NewRequest("DELETE", pubBase+"/api/v1/fleet/hosts/peer-ok/credential", nil)
	req.Header.Set("Authorization", "Bearer "+admCred)
	req.Header.Set(security.ArmTokenHeader, delTok)
	resp, _ = client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete fleet credential failed: %d", resp.StatusCode)
	}
}

func TestDeckValidateRejectionAcrossAdminPublicAndImport(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}
	_, admCred := issuePairedTestDevice(t, srv, "owner", true, domain.AllScopes())

	baseDeck := srv.store.GetDeck()
	makeBadDecks := []struct {
		name   string
		mutate func(*domain.Deck)
	}{
		{"invalid_themepack", func(d *domain.Deck) {
			d.ThemePack = &domain.ThemePack{SchemaVersion: 1, ID: "bad", Name: "Bad", BaseTheme: "dark", AccentPreset: "signal_red", AccentHex: "not-hex", DotDensity: "normal", CornerRadiusScale: 1, FontScale: 1}
		}},
		{"oversized_snippet", func(d *domain.Deck) {
			d.Snippets = []domain.SnippetDef{{ID: "big", Title: "Big", Body: strings.Repeat("x", 4097)}}
		}},
		{"public_mqtt_broker", func(d *domain.Deck) {
			d.Integrations = &domain.IntegrationConfig{MQTT: &domain.MQTTConfig{Enabled: true, Broker: "broker.hivemq.com:1883"}}
		}},
		{"invalid_mac", func(d *domain.Deck) {
			d.FleetHosts = []domain.FleetHostRef{{ID: "h1", Name: "H1", Origin: "http://127.0.0.1:9443", MAC: "not-a-mac"}}
		}},
		{"malformed_caldav_url", func(d *domain.Deck) {
			d.Calendar = &domain.CalendarConfig{CalDAVURL: "http://169.254.169.254/latest"}
		}},
	}

	for _, tc := range makeBadDecks {
		bad := baseDeck
		tc.mutate(&bad)
		rawDeck, _ := json.Marshal(bad)

		// PUT /api/v1/deck
		armTok := armTestDevice(t, client, pubBase, admCred, domain.ScopeOpsAdmin)
		req, _ := http.NewRequest("PUT", pubBase+"/api/v1/deck", bytes.NewReader(rawDeck))
		req.Header.Set("Authorization", "Bearer "+admCred)
		req.Header.Set(security.ArmTokenHeader, armTok)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s PUT /api/v1/deck: %v", tc.name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s PUT /api/v1/deck got %d, want 400", tc.name, resp.StatusCode)
		}

		// POST /admin/v1/deck
		req, _ = http.NewRequest("POST", adminBase+"/admin/v1/deck", bytes.NewReader(rawDeck))
		req.Header.Set(security.LaunchSecretHeader, sec.Hex)
		resp, err = client.Do(req)
		if err != nil {
			t.Fatalf("%s POST /admin/v1/deck: %v", tc.name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s POST /admin/v1/deck got %d, want 400", tc.name, resp.StatusCode)
		}

		// POST /admin/v1/import
		bundleRaw, _ := json.Marshal(store.ExportBundle{Version: 1, Deck: bad})
		req, _ = http.NewRequest("POST", adminBase+"/admin/v1/import", bytes.NewReader(bundleRaw))
		req.Header.Set(security.LaunchSecretHeader, sec.Hex)
		resp, err = client.Do(req)
		if err != nil {
			t.Fatalf("%s POST /admin/v1/import: %v", tc.name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s POST /admin/v1/import got %d, want 400", tc.name, resp.StatusCode)
		}
	}
}

func TestOnboardingDualListenerIsolationAndSingleUseBootstrap(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	// Open ephemeral onboarding URL via Loopback Admin.
	req, _ := http.NewRequest("POST", adminBase+"/admin/v1/onboarding/open", nil)
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("onboarding/open failed: err=%v resp=%v", err, resp)
	}
	var openRes struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&openRes)
	resp.Body.Close()

	parts := strings.SplitN(openRes.URL, "bootstrap=", 2)
	if len(parts) != 2 || parts[1] == "" {
		t.Fatalf("unexpected onboarding URL: %q", openRes.URL)
	}
	bootstrapTok := parts[1]

	// Public listener MUST return 404 for /admin/v1/onboard*.
	for _, p := range []string{"/admin/v1/onboard?bootstrap=" + bootstrapTok, "/admin/v1/onboard/state"} {
		r, err := client.Get(pubBase + p)
		if err != nil {
			t.Fatalf("public GET %s: %v", p, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 on public listener %s, got %d", p, r.StatusCode)
		}
	}

	// Admin /admin/v1/status & /admin/v1/ui with ?bootstrap= MUST return 401.
	for _, p := range []string{"/admin/v1/status?bootstrap=" + bootstrapTok, "/admin/v1/ui?bootstrap=" + bootstrapTok} {
		r, _ := client.Get(adminBase + p)
		r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 on %s without launch secret, got %d", p, r.StatusCode)
		}
	}

	// First GET /admin/v1/onboard?bootstrap=<tok> succeeds, contains zero launch.secret, and burns token.
	r, err := client.Get(openRes.URL)
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("first GET onboard failed: err=%v resp=%v", err, r)
	}
	htmlBytes, _ := io.ReadAll(r.Body)
	r.Body.Close()
	htmlStr := string(htmlBytes)
	if strings.Contains(htmlStr, sec.Hex) {
		t.Fatal("onboarding HTML leaked launch.secret!")
	}
	re := regexp.MustCompile(`var TOK = "([0-9a-f]+)";`)
	m := re.FindStringSubmatch(htmlStr)
	if len(m) != 2 {
		t.Fatalf("missing scoped onboard session token in HTML")
	}
	sessTok := m[1]

	// Second GET with same bootstrap token MUST fail (401).
	r2, _ := client.Get(openRes.URL)
	r2.Body.Close()
	if r2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on reused bootstrap token, got %d", r2.StatusCode)
	}

	// Using X-Cyberdeck-Onboard-Token on /admin/v1/status MUST still return 401.
	req, _ = http.NewRequest("GET", adminBase+"/admin/v1/status", nil)
	req.Header.Set(onboardHeader, sessTok)
	rStatus, _ := client.Do(req)
	rStatus.Body.Close()
	if rStatus.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 using onboard token on /admin/v1/status, got %d", rStatus.StatusCode)
	}

	// Unnormalized traversal path /admin/v1/onboard/../status MUST be routed through LaunchSecret
	// and return 401 immediately (never 307 redirect).
	noRedirectClient := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, _ = http.NewRequest("GET", adminBase+"/admin/v1/onboard/../status", nil)
	req.Header.Set(onboardHeader, sessTok)
	rTrav, err := noRedirectClient.Do(req)
	if err != nil {
		t.Fatalf("GET /admin/v1/onboard/../status: %v", err)
	}
	rTrav.Body.Close()
	if rTrav.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected immediate 401 on /admin/v1/onboard/../status, got %d (location=%q)", rTrav.StatusCode, rTrav.Header.Get("Location"))
	}

	// Onboard endpoints work with X-Cyberdeck-Onboard-Token.
	req, _ = http.NewRequest("GET", adminBase+"/admin/v1/onboard/state", nil)
	req.Header.Set(onboardHeader, sessTok)
	rState, _ := client.Do(req)
	rState.Body.Close()
	if rState.StatusCode != http.StatusOK {
		t.Fatalf("onboard/state failed: %d", rState.StatusCode)
	}

	tplBody, _ := json.Marshal(map[string]string{"templateId": "ai-coding-fleet", "mode": "merge"})
	req, _ = http.NewRequest("POST", adminBase+"/admin/v1/onboard/template", bytes.NewReader(tplBody))
	req.Header.Set(onboardHeader, sessTok)
	rTpl, _ := client.Do(req)
	rTpl.Body.Close()
	if rTpl.StatusCode != http.StatusOK {
		t.Fatalf("onboard/template failed: %d", rTpl.StatusCode)
	}

	req, _ = http.NewRequest("POST", adminBase+"/admin/v1/onboard/pair-open", bytes.NewReader([]byte(`{}`)))
	req.Header.Set(onboardHeader, sessTok)
	rPair, _ := client.Do(req)
	rawPair, _ := io.ReadAll(rPair.Body)
	rPair.Body.Close()
	if rPair.StatusCode != http.StatusOK || !strings.Contains(string(rawPair), "data:image/png;base64,") {
		t.Fatalf("onboard/pair-open failed: status=%d body=%s", rPair.StatusCode, string(rawPair))
	}

	targetHome := t.TempDir()
	hookBody, _ := json.Marshal(map[string]any{"agent": "claude", "targetDir": targetHome})
	req, _ = http.NewRequest("POST", adminBase+"/admin/v1/onboard/install-hooks", bytes.NewReader(hookBody))
	req.Header.Set(onboardHeader, sessTok)
	rHook, _ := client.Do(req)
	rawHook, _ := io.ReadAll(rHook.Body)
	rHook.Body.Close()
	if rHook.StatusCode != http.StatusOK {
		t.Fatalf("onboard/install-hooks failed: status=%d body=%s", rHook.StatusCode, string(rawHook))
	}
	if strings.Contains(string(rawHook), sec.Hex) {
		t.Fatal("install-hooks leaked launch.secret!")
	}
}

func TestDeckCardRedactionAndQRShareAndMirrorCrop(t *testing.T) {
	t.Parallel()
	srv, _, cleanup := startTestServer(t)
	defer cleanup()

	// Create test 320x240 JPEG for mirror crop tests.
	var jpgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			img.Set(x, y, color.RGBA{R: 20, G: 20, B: 20, A: 255})
		}
	}
	_ = jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 85})
	sampleJPG := jpgBuf.Bytes()

	fakeMir := struct{ providers.MirrorProvider }{}
	_ = fakeMir
	srv.OnMirrorFrame = func(_ context.Context, _ int, _ int) ([]byte, error) {
		return sampleJPG, nil
	}
	srv.OnMirrorStream = func(w http.ResponseWriter, r *http.Request) {
		mirror.StreamMJPEG(staticMirror{jpg: sampleJPG}, w, r)
	}
	webrtcMgr := mirror.NewWebRTCManager(staticMirror{jpg: sampleJPG}, nil)
	defer func() { _ = webrtcMgr.Close() }()
	srv.OnMirrorOffer = webrtcMgr.HandleOffer

	// Sandboxed drop dir for file share test.
	dropDir := filepath.Join(srv.store.Dir(), "drops")
	_ = os.MkdirAll(dropDir, 0o700)
	_ = os.WriteFile(filepath.Join(dropDir, "hello.txt"), []byte("shared-file-payload"), 0o600)
	srv.OnOpenShareFile = func(name string) (string, error) {
		clean := filepath.Base(name)
		if clean != name || strings.Contains(name, "..") {
			return "", os.ErrPermission
		}
		p := filepath.Join(dropDir, clean)
		if _, err := os.Stat(p); err != nil {
			return "", err
		}
		return p, nil
	}

	if _, err := srv.store.UpdateDeck(func(d *domain.Deck) error {
		d.Name = "Rig 192.168.1.44 [fe80::1] ::1 workstation.local AA:BB:CC:DD:EE:FF ghp_AbCdEfGhIjKlMnOpQrStUvWxYz"
		d.Theme = "https://alice:pw123@192.168.55.66/caldav sk-proj-secret123456"
		d.ThemePack = nil
		if len(d.Pages) > 0 {
			d.Pages[0].Title = "Node fd00:10::42 github_pat_11ABC_xyz123 xoxb-12345-abcde AKIA" + "IOSFODNN7EXAMPLE"
		}
		d.Calendar = &domain.CalendarConfig{CalDAVURL: "https://cal.example.com/dav/secret"}
		d.Integrations = &domain.IntegrationConfig{
			OBS:  &domain.OBSConfig{Enabled: true, URL: "ws://10.0.0.5:4455"},
			MQTT: &domain.MQTTConfig{Enabled: true, Broker: "192.168.1.99:1883"},
		}
		d.FleetHosts = []domain.FleetHostRef{
			{ID: "box2", Name: "Box2", Origin: "https://10.0.0.8:9443", CertFP: strings.Repeat("c", 64), TLS: true, MAC: "11:22:33:44:55:66"},
		}
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck: %v", err)
	}

	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}
	_, admCred := issuePairedTestDevice(t, srv, "owner", true, domain.AllScopes())

	// 1. Deck Card SVG & PNG strip hostnames, IPs (IPv4 & IPv6), MACs, Theme URLs, CalDAV URLs, and tokens.
	req, _ := http.NewRequest("GET", pubBase+"/api/v1/deck/card.svg", nil)
	req.Header.Set("Authorization", "Bearer "+admCred)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("card.svg failed: err=%v resp=%v", err, resp)
	}
	svgBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	svgStr := string(svgBytes)
	svgUpper := strings.ToUpper(svgStr)
	for _, sensitive := range []string{
		"192.168.1.44", "192.168.1.99", "192.168.55.66", "10.0.0.5", "10.0.0.8",
		"fe80::1", "fd00:10::42", "::1",
		"alice", "pw123", "caldav",
		"workstation.local", "AA:BB:CC:DD:EE:FF", "11:22:33:44:55:66", "cal.example.com",
		strings.Repeat("c", 64),
		"ghp_AbCdEfGhIjKlMnOpQrStUvWxYz", "github_pat_11ABC_xyz123",
		"sk-proj-secret123456", "xoxb-12345-abcde", "AKIA" + "IOSFODNN7EXAMPLE",
	} {
		if strings.Contains(svgUpper, strings.ToUpper(sensitive)) {
			t.Fatalf("card.svg leaked sensitive value %q:\n%s", sensitive, svgStr)
		}
	}

	req, _ = http.NewRequest("GET", pubBase+"/api/v1/deck/card.png", nil)
	req.Header.Set("Authorization", "Bearer "+admCred)
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("card.png failed: err=%v resp=%v", err, resp)
	}
	pngBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.HasPrefix(pngBytes, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatal("card.png invalid PNG signature")
	}

	// 2. Mirror crop validation on frame.jpg, stream, and webrtc/offer.
	req, _ = http.NewRequest("GET", pubBase+"/api/v1/mirror/stream?crop=bad", nil)
	req.Header.Set("Authorization", "Bearer "+admCred)
	resp, _ = client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || strings.HasPrefix(resp.Header.Get("Content-Type"), "multipart/") {
		t.Fatalf("expected 400 before multipart headers on bad stream crop, got status=%d ct=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	req, _ = http.NewRequest("GET", pubBase+"/api/v1/mirror/frame.jpg?crop=10,20,80,64", nil)
	req.Header.Set("Authorization", "Bearer "+admCred)
	resp, _ = client.Do(req)
	croppedJPG, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid frame crop failed: %d", resp.StatusCode)
	}
	decImg, err := jpeg.Decode(bytes.NewReader(croppedJPG))
	if err != nil || decImg.Bounds().Dx() != 80 || decImg.Bounds().Dy() != 64 {
		t.Fatalf("unexpected cropped frame dimensions: %v err=%v", decImg.Bounds(), err)
	}

	req, _ = http.NewRequest("POST", pubBase+"/api/v1/mirror/webrtc/offer", strings.NewReader(`{"type":"offer","sdp":"v=0","crop":{"x":0,"y":0,"w":8,"h":8}}`))
	req.Header.Set("Authorization", "Bearer "+admCred)
	resp, _ = client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid webrtc offer crop, got %d", resp.StatusCode)
	}

	// 3. Share QR store + sandboxed retrieval + cap + unauthenticated token gating.
	req, _ = http.NewRequest("POST", pubBase+"/api/v1/share/qr", strings.NewReader(`{"file":"../../etc/passwd"}`))
	req.Header.Set("Authorization", "Bearer "+admCred)
	resp, _ = client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on traversal share file, got %d", resp.StatusCode)
	}

	hosts := srv.advertisedHosts()
	if len(hosts) > 0 {
		req, _ = http.NewRequest("POST", pubBase+"/api/v1/share/qr", strings.NewReader(`{"text":"hello qr"}`))
		req.Header.Set("Authorization", "Bearer "+admCred)
		resp, _ = client.Do(req)
		var qrRes struct {
			Token string `json:"token"`
			URL   string `json:"url"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&qrRes)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(qrRes.Token) != 64 {
			t.Fatalf("share/qr create failed: status=%d res=%+v", resp.StatusCode, qrRes)
		}
		if strings.Contains(qrRes.URL, "0.0.0.0") || strings.Contains(qrRes.URL, "127.0.0.1") {
			t.Fatalf("share URL used non-routable IP: %q", qrRes.URL)
		}
		// Unauthenticated fetch with exact 64-hex token succeeds with nosniff + CSP: sandbox.
		rGet, _ := client.Get(pubBase + "/api/v1/share/" + qrRes.Token)
		bodyGet, _ := io.ReadAll(rGet.Body)
		rGet.Body.Close()
		if rGet.StatusCode != http.StatusOK || string(bodyGet) != "hello qr" ||
			rGet.Header.Get("X-Content-Type-Options") != "nosniff" ||
			rGet.Header.Get("Content-Security-Policy") != "sandbox" {
			t.Fatalf("share GET failed: status=%d body=%q headers=%v", rGet.StatusCode, string(bodyGet), rGet.Header)
		}
		// Unauthenticated fetch with wrong token fails 401.
		rBad, _ := client.Get(pubBase + "/api/v1/share/bad-token")
		rBad.Body.Close()
		if rBad.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 on bad unauthenticated share token, got %d", rBad.StatusCode)
		}
	}

	// Verify shareStore caps at 64 entries and expires TTL.
	ss := newShareStore()
	for i := 0; i < 80; i++ {
		tok, _ := security.RandomHex(32)
		ss.put(shareEntry{token: tok, text: "x", createdAt: time.Now().UTC(), expiresAt: time.Now().UTC().Add(time.Minute)})
	}
	if len(ss.entries) != maxShareEntries {
		t.Fatalf("expected shareStore bounded at %d, got %d", maxShareEntries, len(ss.entries))
	}
}

func TestAdminExtAndPublicExtEndpoints(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}
	_, admCred := issuePairedTestDevice(t, srv, "owner", true, domain.AllScopes())

	// Wire minimal handlers for summary/beacon/focus/budget.
	srv.OnSetBeacon = func(b domain.BeaconStatus) (domain.BeaconStatus, error) {
		if b.TileID == "" {
			b.TileID = "default"
		}
		return b, nil
	}
	srv.OnFocusAction = func(_ context.Context, action string, _ map[string]any) (domain.FocusState, error) {
		return domain.FocusState{Mode: action, WorkSec: 1500, BreakSec: 300}, nil
	}

	// Admin summary & beacon & calendar & integrations.
	req, _ := http.NewRequest("GET", adminBase+"/admin/v1/summary", nil)
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, _ := client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin summary failed: %d", resp.StatusCode)
	}

	req, _ = http.NewRequest("POST", adminBase+"/admin/v1/beacon", strings.NewReader(`{"state":"pass","command":"go test"}`))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, _ = client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin beacon failed: %d", resp.StatusCode)
	}

	req, _ = http.NewRequest("POST", adminBase+"/admin/v1/integrations/obs", strings.NewReader(`{"enabled":true,"url":"ws://127.0.0.1:4455","password":"obs-pw"}`))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, _ = client.Do(req)
	rawOBS, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.Contains(string(rawOBS), "obs-pw") {
		t.Fatalf("admin integrations/obs failed or leaked password: status=%d body=%s", resp.StatusCode, string(rawOBS))
	}

	// Public extensions: audio/peak, agents/budget, git/status, calendar/next, focus/pomodoro, theme/validate.
	for _, p := range []string{"/api/v1/audio/peak", "/api/v1/agents/budget", "/api/v1/git/status", "/api/v1/calendar/next"} {
		r, _ := http.NewRequest("GET", pubBase+p, nil)
		r.Header.Set("Authorization", "Bearer "+admCred)
		res, err := client.Do(r)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s failed: err=%v res=%v", p, err, res)
		}
		res.Body.Close()
	}

	r, _ := http.NewRequest("POST", pubBase+"/api/v1/focus/pomodoro", strings.NewReader(`{"action":"work"}`))
	r.Header.Set("Authorization", "Bearer "+admCred)
	res, _ := client.Do(r)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("focus/pomodoro failed: %d", res.StatusCode)
	}

	validTheme, _ := json.Marshal(domain.DefaultThemePack())
	r, _ = http.NewRequest("POST", pubBase+"/api/v1/theme/validate", bytes.NewReader(validTheme))
	r.Header.Set("Authorization", "Bearer "+admCred)
	res, _ = client.Do(r)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("theme/validate valid failed: %d", res.StatusCode)
	}

	r, _ = http.NewRequest("POST", pubBase+"/api/v1/theme/validate", strings.NewReader(`{"schemaVersion":99}`))
	r.Header.Set("Authorization", "Bearer "+admCred)
	res, _ = client.Do(r)
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("theme/validate invalid expected 400, got %d", res.StatusCode)
	}
}

type staticMirror struct {
	jpg []byte
}

func (m staticMirror) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "test"}
}
func (m staticMirror) CaptureJPEG(_ context.Context, _, _ int) ([]byte, error) {
	return m.jpg, nil
}
func (m staticMirror) Displays() []string { return []string{"test-0"} }

func TestHighRiskMacroInterlockSurvivesOpsAdminRevocation(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	if _, err := srv.store.UpdateDeck(func(d *domain.Deck) error {
		d.Macros = append(d.Macros, domain.MacroDef{
			ID:       "hr-macro",
			Label:    "High Risk Macro",
			Command:  "echo",
			Args:     []string{"boom"},
			HighRisk: true,
		})
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck: %v", err)
	}

	srv.OnCommand = func(_ context.Context, dev DeviceContext, req CommandRequest) (any, int, error) {
		if req.Action != "macro.exec" {
			return nil, http.StatusBadRequest, nil
		}
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, io.EOF
		}
		deck := srv.store.GetDeck()
		if m, ok := deck.MacroIndex()[req.Target]; ok && m.HighRisk {
			if !dev.HasScope(domain.ScopeOpsAdmin) {
				return nil, http.StatusForbidden, os.ErrPermission
			}
			if !srv.ConsumeArmToken(req.ArmToken, dev.Device.ID, domain.ScopeOpsAdmin) {
				return nil, http.StatusForbidden, os.ErrPermission
			}
		}
		return map[string]any{"output": "executed:" + req.Target}, http.StatusOK, nil
	}

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	devID, cred := issuePairedTestDevice(t, srv, "ops-dev", true, []domain.Scope{
		domain.ScopeHUDView,
		domain.ScopeMacrosExec,
		domain.ScopeOpsAdmin,
	})

	// 1. Pre-mint an ARMED ops:admin token before downgrade.
	armTok := armTestDevice(t, client, pubBase, cred, domain.ScopeOpsAdmin)
	if !srv.arm.Verify(armTok, devID, domain.ScopeOpsAdmin) {
		t.Fatal("expected pre-minted armToken to be valid before scope downgrade")
	}

	// 2. Downgrade device scopes via Loopback Admin (revoking ops:admin).
	downgradeBody, _ := json.Marshal(map[string]any{
		"scopes": []domain.Scope{domain.ScopeHUDView, domain.ScopeMacrosExec},
	})
	req, _ := http.NewRequest("POST", adminBase+"/admin/v1/devices/"+devID+"/scopes", bytes.NewReader(downgradeBody))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("scope downgrade failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	// Scope update MUST disarm all active armTokens for the device.
	if srv.arm.Verify(armTok, devID, domain.ScopeOpsAdmin) {
		t.Fatal("expected POST /admin/v1/devices/{id}/scopes to disarm active armToken")
	}

	// 3. Downgraded device with pre-minted armToken MUST get 403 on highRisk macro.exec.
	cmdBody, _ := json.Marshal(CommandRequest{
		Action:   "macro.exec",
		Target:   "hr-macro",
		ArmToken: armTok,
	})
	req, _ = http.NewRequest("POST", pubBase+"/api/v1/command", bytes.NewReader(cmdBody))
	req.Header.Set("Authorization", "Bearer "+cred)
	req.Header.Set(security.ArmTokenHeader, armTok)
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("macro.exec request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for downgraded device executing highRisk macro with pre-minted armToken, got %d", resp.StatusCode)
	}

	// 4. Even if an armToken remained in ArmManager, lack of ops:admin scope MUST still yield 403.
	strayTok, _, err := srv.arm.Arm(devID, domain.ScopeOpsAdmin)
	if err != nil {
		t.Fatalf("srv.arm.Arm: %v", err)
	}
	cmdBody2, _ := json.Marshal(CommandRequest{
		Action:   "macro.exec",
		Target:   "hr-macro",
		ArmToken: strayTok,
	})
	req, _ = http.NewRequest("POST", pubBase+"/api/v1/command", bytes.NewReader(cmdBody2))
	req.Header.Set("Authorization", "Bearer "+cred)
	req.Header.Set(security.ArmTokenHeader, strayTok)
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("macro.exec stray token request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for downgraded device even with active armToken, got %d", resp.StatusCode)
	}
}
