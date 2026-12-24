package transport

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/discovery"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/hooks"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

const (
	onboardTokenTTL   = 10 * time.Minute
	onboardHeader     = "X-Cyberdeck-Onboard-Token"
	maxOnboardEntries = 16
)

type onboardCtxKeyType string

const onboardSessionCtxKey onboardCtxKeyType = "cyberdeck_onboard_session"

type onboardTokenEntry struct {
	token     string
	expiresAt time.Time
}

// OnboardingManager manages ephemeral single-use bootstrap tokens and scoped
// onboarding session tokens strictly for /admin/v1/onboard* on the Loopback Admin listener.
type OnboardingManager struct {
	mu        sync.Mutex
	bootstrap map[string]onboardTokenEntry
	sessions  map[string]onboardTokenEntry
}

// NewOnboardingManager creates an OnboardingManager.
func NewOnboardingManager() *OnboardingManager {
	return &OnboardingManager{
		bootstrap: make(map[string]onboardTokenEntry),
		sessions:  make(map[string]onboardTokenEntry),
	}
}

// Open mints a cryptographically random 32-byte single-use bootstrap token with 10m TTL.
func (m *OnboardingManager) Open() (string, time.Time, error) {
	tok, err := security.RandomHex(32)
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now().UTC()
	exp := now.Add(onboardTokenTTL)

	m.mu.Lock()
	m.gcLocked(now)
	evictOldestIfFull(m.bootstrap, maxOnboardEntries)
	m.bootstrap[tok] = onboardTokenEntry{token: tok, expiresAt: exp}
	m.mu.Unlock()
	return tok, exp, nil
}

func (m *OnboardingManager) consumeBootstrapAndMintSession(candidate string) (string, bool) {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return "", false
	}
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gcLocked(now)

	var matchedKey string
	for k, entry := range m.bootstrap {
		if subtle.ConstantTimeCompare([]byte(candidate), []byte(entry.token)) == 1 && now.Before(entry.expiresAt) {
			matchedKey = k
		}
	}
	if matchedKey == "" {
		return "", false
	}
	delete(m.bootstrap, matchedKey)

	sessTok, err := security.RandomHex(32)
	if err != nil {
		return "", false
	}
	evictOldestIfFull(m.sessions, maxOnboardEntries)
	m.sessions[sessTok] = onboardTokenEntry{
		token:     sessTok,
		expiresAt: now.Add(onboardTokenTTL),
	}
	return sessTok, true
}

func (m *OnboardingManager) verifySession(candidate string) bool {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return false
	}
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gcLocked(now)

	valid := false
	for _, entry := range m.sessions {
		if subtle.ConstantTimeCompare([]byte(candidate), []byte(entry.token)) == 1 && now.Before(entry.expiresAt) {
			valid = true
		}
	}
	return valid
}

func (m *OnboardingManager) gcLocked(now time.Time) {
	for k, v := range m.bootstrap {
		if !now.Before(v.expiresAt) {
			delete(m.bootstrap, k)
		}
	}
	for k, v := range m.sessions {
		if !now.Before(v.expiresAt) {
			delete(m.sessions, k)
		}
	}
}

func evictOldestIfFull(m map[string]onboardTokenEntry, max int) {
	for len(m) >= max {
		var oldestKey string
		var oldestExp time.Time
		for k, v := range m {
			if oldestKey == "" || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(m, oldestKey)
	}
}

// Middleware wraps launchSecretMiddleware ONLY for /admin/v1/onboard* paths
// and the secret-free static assets at GET/HEAD /admin/v1/ui(.js) and /admin/v1/onboard.js.
// All other paths and methods unconditionally enforce launchSecretMiddleware.
func (m *OnboardingManager) Middleware(launchSecretMiddleware func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		protected := launchSecretMiddleware(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawPath := r.URL.Path
			for _, seg := range strings.Split(rawPath, "/") {
				if seg == ".." {
					protected.ServeHTTP(w, r)
					return
				}
			}
			cleanPath := path.Clean(rawPath)
			if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
				(cleanPath == "/admin/v1/ui" || cleanPath == "/admin/v1/ui.js" || cleanPath == "/admin/v1/onboard.js") {
				next.ServeHTTP(w, r)
				return
			}
			if cleanPath != "/admin/v1/onboard" && !strings.HasPrefix(cleanPath, "/admin/v1/onboard/") {
				protected.ServeHTTP(w, r)
				return
			}

			if cleanPath == "/admin/v1/onboard" && r.Method == http.MethodGet {
				if bootstrap := r.URL.Query().Get("bootstrap"); bootstrap != "" {
					sessTok, ok := m.consumeBootstrapAndMintSession(bootstrap)
					if !ok {
						WriteError(w, http.StatusUnauthorized, "invalid or expired onboarding bootstrap token")
						return
					}
					ctx := context.WithValue(r.Context(), onboardSessionCtxKey, sessTok)
					next.ServeHTTP(w, r.WithContext(ctx))
					return
				}
				if tok := r.Header.Get(onboardHeader); tok != "" && m.verifySession(tok) {
					ctx := context.WithValue(r.Context(), onboardSessionCtxKey, tok)
					next.ServeHTTP(w, r.WithContext(ctx))
					return
				}
				// Allow Loopback Admin launch secret as fallback.
				protected.ServeHTTP(w, r)
				return
			}

			if tok := r.Header.Get(onboardHeader); tok != "" {
				if !m.verifySession(tok) {
					WriteError(w, http.StatusUnauthorized, "invalid or expired onboarding session token")
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			// Require LaunchSecret if no valid onboard session token was supplied.
			protected.ServeHTTP(w, r)
		})
	}
}

// OpenOnboarding mints a single-use bootstrap token and returns the full loopback onboarding URL.
func (s *Server) OpenOnboarding() (string, time.Time, error) {
	tok, exp, err := s.onboarding.Open()
	if err != nil {
		return "", time.Time{}, err
	}
	addr := s.AdminAddr()
	if addr == "" {
		addr = s.cfg.AdminAddr
	}
	url := fmt.Sprintf("http://%s/admin/v1/onboard?bootstrap=%s", addr, tok)
	return url, exp, nil
}

func (s *Server) registerOnboardingRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /admin/v1/onboard", s.handleOnboardPage)
	m.HandleFunc("GET /admin/v1/onboard.js", handleOnboardJS)
	m.HandleFunc("GET /admin/v1/onboard/state", s.handleOnboardState)
	m.HandleFunc("POST /admin/v1/onboard/template", s.handleOnboardTemplate)
	m.HandleFunc("POST /admin/v1/onboard/pair-open", s.handleOnboardPairOpen)
	m.HandleFunc("POST /admin/v1/onboard/install-hooks", s.handleOnboardInstallHooks)
}

func (s *Server) handleOnboardPage(w http.ResponseWriter, r *http.Request) {
	sessTok, _ := r.Context().Value(onboardSessionCtxKey).(string)
	if sessTok == "" {
		// If accessed via LaunchSecret directly, mint a scoped session token for the wizard JS.
		if tok, ok := func() (string, bool) {
			raw, exp, err := s.onboarding.Open()
			if err != nil {
				return "", false
			}
			_ = exp
			return s.onboarding.consumeBootstrapAndMintSession(raw)
		}(); ok {
			sessTok = tok
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(renderOnboardingHTML(sessTok)))
}

func (s *Server) handleOnboardState(w http.ResponseWriter, _ *http.Request) {
	_, winOpen := s.pairing.ActiveWindow()
	hosts := s.advertisedHosts()
	scheme := "https"
	if s.cfg.AllowLegacyHTTP {
		scheme = "http"
	}
	publicURL := ""
	if len(hosts) > 0 {
		publicURL = scheme + "://" + hosts[0]
	}
	tpls := domain.StarterTemplates()
	tplMeta := make([]map[string]any, 0, len(tpls))
	for _, t := range tpls {
		tplMeta = append(tplMeta, map[string]any{
			"id":          t.ID,
			"name":        t.Name,
			"category":    t.Category,
			"description": t.Description,
			"pageCount":   t.PageCount,
			"widgetCount": t.WidgetCount,
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"hostId":          s.identity.HostID,
		"deviceCount":     s.store.DeviceCount(),
		"pairingOpen":     winOpen,
		"advertisedHosts": hosts,
		"publicUrl":       publicURL,
		"templates":       tplMeta,
		"supportedAgents": hooks.SupportedAgents(),
	})
}

func (s *Server) handleOnboardTemplate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TemplateID string `json:"templateId"`
		Mode       string `json:"mode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	tplID := strings.TrimSpace(body.TemplateID)
	tpl, ok := domain.FindStarterTemplate(tplID)
	if !ok {
		WriteError(w, http.StatusNotFound, "template not found")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "merge"
	}
	if mode != "merge" && mode != "replace" {
		WriteError(w, http.StatusBadRequest, "mode must be merge or replace")
		return
	}

	errBackupFailed := errors.New("failed to create backup")
	saved, err := s.store.UpdateDeckWithPrecheck(
		func(_ domain.Deck) error {
			if mode == "replace" {
				if _, bErr := s.store.CreateBackup(); bErr != nil {
					return errBackupFailed
				}
			}
			return nil
		},
		func(cur *domain.Deck) error {
			if mode == "replace" {
				*cur = tpl.Deck
			} else {
				*cur = domain.MergeDeckWithTemplate(*cur, tpl.Deck)
			}
			return nil
		},
	)
	if err != nil {
		if errors.Is(err, errBackupFailed) {
			WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.OnDeckUpdated != nil {
		s.OnDeckUpdated(saved)
	} else if s.hub != nil {
		s.hub.Publish(Envelope{Type: "deck.updated", Payload: saved}, domain.ScopeHUDView)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"applied":    true,
		"templateId": tpl.ID,
		"mode":       mode,
		"deckName":   saved.Name,
		"pageCount":  len(saved.Pages),
	})
}

func (s *Server) handleOnboardPairOpen(w http.ResponseWriter, _ *http.Request) {
	if len(s.advertisedHosts()) == 0 {
		WriteError(w, http.StatusServiceUnavailable, "no reachable LAN or Tailscale IP detected for pairing QR")
		return
	}
	win, qrPayload, err := s.OpenPairingWindow(2 * time.Minute)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to open pairing window")
		return
	}
	pngBytes, err := discovery.RenderQRPNG(qrPayload, 256)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to render pairing QR")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"pin":          win.PIN,
		"token":        win.Token,
		"expiresAt":    win.ExpiresAt,
		"qrPayload":    qrPayload,
		"qrPngDataUri": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
	})
}

func (s *Server) handleOnboardInstallHooks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Agent  string `json:"agent"`
		DryRun bool   `json:"dryRun"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	adminAddr := s.AdminAddr()
	if adminAddr == "" {
		adminAddr = s.cfg.AdminAddr
	}
	exePath, err := os.Executable()
	if err != nil || strings.TrimSpace(exePath) == "" {
		exePath = "cyberdeck"
	}
	// Never accept TargetDir over HTTP; confine hook installs to the default ~/.<agent> directory.
	res, err := hooks.Install(hooks.Options{
		Agent:     body.Agent,
		ConfigDir: s.store.Dir(),
		AdminAddr: adminAddr,
		ExePath:   exePath,
		DryRun:    body.DryRun,
	})
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func renderOnboardingHTML(sessionToken string) string {
	tokAttr := html.EscapeString(sessionToken)
	return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>CYBERDECK // ONBOARDING WIZARD</title>
<style>
  *{box-sizing:border-box}
  body{margin:0;padding:24px;background:#0A0A0A;color:#F4F4F4;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;line-height:1.5}
  .wrap{max-width:780px;margin:0 auto}
  .hdr{display:flex;justify-content:space-between;align-items:center;border-bottom:1px solid #2A2A2A;padding-bottom:16px;margin-bottom:24px}
  .dot{display:inline-block;width:10px;height:10px;border-radius:50%;background:#D71921;margin-right:10px}
  h1{font-size:18px;letter-spacing:0.12em;margin:0}
  .card{background:#141414;border:1px solid #2A2A2A;border-radius:14px;padding:18px;margin-bottom:16px}
  .step{font-size:12px;color:#8E8E8E;letter-spacing:0.1em;text-transform:uppercase;margin-bottom:8px}
  .row{display:flex;flex-wrap:wrap;gap:10px;margin-top:10px}
  .btn{min-height:48px;padding:0 18px;border:1px solid #2A2A2A;border-radius:999px;background:#1C1C1C;color:#F4F4F4;font-family:inherit;font-size:13px;cursor:pointer;letter-spacing:0.06em}
  .btn:hover{border-color:#F4F4F4}
  .btn-accent{background:#D71921;border-color:#D71921;color:#F4F4F4;font-weight:700}
  .status{margin-top:10px;font-size:12px;color:#A8A8A8}
  .qr-box{margin-top:12px;display:flex;gap:16px;align-items:center;flex-wrap:wrap}
  .qr-box img{background:#FFF;padding:8px;border-radius:8px;width:180px;height:180px}
  .pin{font-size:24px;font-weight:700;letter-spacing:0.2em;color:#F4F4F4}
  a.btn{display:inline-flex;align-items:center;text-decoration:none}
</style>
</head>
<body>
<div id="onboard-root" class="wrap" data-onboard-token="` + tokAttr + `">
  <div class="hdr">
    <h1><span class="dot"></span>CYBERDECK // FIRST-RUN WIZARD</h1>
    <span class="step">LOOPBACK ONLY</span>
  </div>

  <div class="card">
    <div class="step">STEP 1 // PICK STARTER TEMPLATE</div>
    <div id="tpl-list" class="row"></div>
    <div id="tpl-status" class="status">Select a starter deck layout to merge into your deck.</div>
  </div>

  <div class="card">
    <div class="step">STEP 2 // PAIR PHONE OR TABLET (SCAN QR)</div>
    <button type="button" id="btn-pair" class="btn btn-accent">OPEN 2M PAIRING WINDOW &amp; QR</button>
    <div id="pair-out" class="qr-box"></div>
  </div>

  <div class="card">
    <div class="step">STEP 3 // INSTALL AGENT HOOKS</div>
    <div class="row">
      <button type="button" class="btn hook-btn" data-agent="claude">INSTALL CLAUDE HOOKS</button>
      <button type="button" class="btn hook-btn" data-agent="codex">INSTALL CODEX HOOKS</button>
      <button type="button" class="btn hook-btn" data-agent="gemini">INSTALL GEMINI HOOKS</button>
    </div>
    <div id="hook-status" class="status">Zero secrets are written into agent hook configs.</div>
  </div>

  <div class="card">
    <div class="step">STEP 4 // OPEN LIVE HUD</div>
    <div id="hud-links" class="row"></div>
    <div id="hud-status" class="status">Loading host network status...</div>
  </div>
</div>
<script src="/admin/v1/onboard.js"></script>
</body>
</html>`
}

const onboardPageJS = `(function(){
  var root = document.getElementById("onboard-root");
  var TOK = (root && root.getAttribute("data-onboard-token")) || "";
  function api(method, path, body, cb){
    var xhr = new XMLHttpRequest();
    xhr.open(method, path, true);
    xhr.setRequestHeader("Content-Type", "application/json");
    if (TOK) xhr.setRequestHeader("X-Cyberdeck-Onboard-Token", TOK);
    xhr.onreadystatechange = function(){
      if (xhr.readyState !== 4) return;
      var data = null;
      try { data = JSON.parse(xhr.responseText); } catch (_e) {}
      if (xhr.status >= 200 && xhr.status < 300) cb(null, data);
      else cb(new Error((data && data.error) || ("HTTP " + xhr.status)));
    };
    xhr.send(body ? JSON.stringify(body) : null);
  }
  api("GET", "/admin/v1/onboard/state", null, function(err, st){
    if (err || !st) {
      document.getElementById("hud-status").textContent = "Session error: " + (err ? err.message : "unknown");
      return;
    }
    var tplHost = document.getElementById("tpl-list");
    tplHost.innerHTML = "";
    (st.templates || []).forEach(function(t){
      var b = document.createElement("button");
      b.type = "button";
      b.className = "btn";
      b.textContent = t.name.toUpperCase();
      b.onclick = function(){
        api("POST", "/admin/v1/onboard/template", {templateId: t.id, mode: "merge"}, function(e, res){
          document.getElementById("tpl-status").textContent = e ? ("Error: " + e.message) : ("Applied " + res.templateId + " (" + res.pageCount + " pages)");
        });
      };
      tplHost.appendChild(b);
    });
    var hudLinks = document.getElementById("hud-links");
    hudLinks.innerHTML = "";
    if (st.publicUrl) {
      var a = document.createElement("a");
      a.className = "btn btn-accent";
      a.href = st.publicUrl;
      a.target = "_blank";
      a.rel = "noopener noreferrer";
      a.textContent = "OPEN HUD // " + st.publicUrl;
      hudLinks.appendChild(a);
      document.getElementById("hud-status").textContent = "Paired devices: " + (st.deviceCount || 0);
    } else {
      document.getElementById("hud-status").textContent = "No LAN/Tailscale IP detected yet; bind public listener or use adb reverse.";
    }
  });
  document.getElementById("btn-pair").onclick = function(){
    api("POST", "/admin/v1/onboard/pair-open", {}, function(err, res){
      var host = document.getElementById("pair-out");
      if (err || !res) { host.textContent = "Pairing error: " + (err ? err.message : "failed"); return; }
      host.innerHTML = "";
      var img = document.createElement("img");
      img.src = res.qrPngDataUri;
      img.alt = "Pairing QR";
      var info = document.createElement("div");
      var pinEl = document.createElement("div");
      pinEl.className = "pin";
      pinEl.textContent = "PIN: " + res.pin;
      var expEl = document.createElement("div");
      expEl.className = "status";
      expEl.textContent = "Expires: " + res.expiresAt;
      info.appendChild(pinEl);
      info.appendChild(expEl);
      host.appendChild(img);
      host.appendChild(info);
    });
  };
  var hookBtns = document.querySelectorAll(".hook-btn");
  for (var i = 0; i < hookBtns.length; i++) {
    (function(btn){
      btn.onclick = function(){
        var agent = btn.getAttribute("data-agent");
        api("POST", "/admin/v1/onboard/install-hooks", {agent: agent}, function(err, res){
          document.getElementById("hook-status").textContent = err ? ("Error: " + err.message) : ("Installed " + res.agent + " hooks -> " + res.configPath);
        });
      };
    })(hookBtns[i]);
  }
})();`

func handleOnboardJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(onboardPageJS))
}
