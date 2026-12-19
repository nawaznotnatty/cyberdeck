package transport

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/engine"
	"cyberdeck/internal/infra/security"
	"cyberdeck/internal/infra/store"
	"cyberdeck/internal/plugins"
	"cyberdeck/internal/providers"
	"cyberdeck/internal/render"
)

// ServerConfig configures the dual HTTP listener set for Cyberdeck.
type ServerConfig struct {
	Store        *store.Store
	Sessions     *security.SessionManager
	Pairing      *security.PairingManager
	Providers    *providers.ProviderRegistry
	LaunchSecret string
	Logger       *slog.Logger
	// SafeMode, when true, rejects armed-class interactive actions
	// (pty/terminal/ops/system) on the public listener with 403
	// safe_mode_denied.
	SafeMode bool
	// Loopback-only Phase 2 handlers (NEVER mounted on PublicHandler).
	Plugins   *plugins.Manager
	PluginIPC http.Handler
	MCP       http.Handler
	// Phase 4 three-tier client handlers & ambient E-Ink display manager.
	ModernUI http.Handler
	LegacyUI http.Handler
	Displays *render.DisplayManager
}

// ServerSet encapsulates the dual listeners (admin and public) and the shared session Hub.
type ServerSet struct {
	AdminHandler  http.Handler
	PublicHandler http.Handler
	Hub           *Hub
	config        ServerConfig
}

// NewServerSet constructs the adminMux and publicMux handlers and attaches them
// with the necessary route endpoints and security wrappers.
func NewServerSet(cfg ServerConfig) *ServerSet {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	hub := NewHub(cfg.Store, logger)

	adminMux := http.NewServeMux()

	// 1. /api/v1/pairing/start (POST)
	adminMux.HandleFunc("POST /api/v1/pairing/start", func(w http.ResponseWriter, r *http.Request) {
		pin, err := cfg.Pairing.StartPairing()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		_, expiresAt := cfg.Pairing.Status()
		writeJSON(w, http.StatusOK, map[string]any{
			"pin":        pin,
			"expires_at": expiresAt,
		})
	})

	// 2. /api/v1/pairing/status (GET)
	adminMux.HandleFunc("GET /api/v1/pairing/status", func(w http.ResponseWriter, r *http.Request) {
		active, expiresAt := cfg.Pairing.Status()
		writeJSON(w, http.StatusOK, map[string]any{
			"active":     active,
			"expires_at": expiresAt,
		})
	})

	// 3. /api/v1/devices (GET)
	adminMux.HandleFunc("GET /api/v1/devices", func(w http.ResponseWriter, r *http.Request) {
		devices := cfg.Store.Devices()
		writeJSON(w, http.StatusOK, map[string]any{
			"devices": devices,
		})
	})

	// 4. /api/v1/devices/scope (POST)
	adminMux.HandleFunc("POST /api/v1/devices/scope", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			DeviceID      string         `json:"device_id"`
			GrantedScopes []domain.Scope `json:"granted_scopes"`
			Scopes        []domain.Scope `json:"scopes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
		scopes := req.GrantedScopes
		if len(scopes) == 0 {
			scopes = req.Scopes
		}
		dev, ok := cfg.Store.Device(req.DeviceID)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "device_not_found"})
			return
		}
		valid := make([]domain.Scope, 0, len(scopes))
		for _, s := range scopes {
			if _, ok := domain.ValidScopes[s]; ok {
				valid = append(valid, s)
			}
		}
		dev.GrantedScopes = valid
		if err := cfg.Store.UpsertDevice(dev); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"device": dev})
	})

	// 5. /api/v1/devices/revoke (POST)
	adminMux.HandleFunc("POST /api/v1/devices/revoke", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			DeviceID string `json:"device_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
		if _, ok := cfg.Store.Device(req.DeviceID); !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "device_not_found"})
			return
		}
		if err := cfg.Store.RevokeDevice(req.DeviceID, time.Now()); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		cfg.Sessions.RevokeDeviceSessions(req.DeviceID)
		writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
	})

	// 6. /api/v1/backup/export (POST)
	adminMux.HandleFunc("POST /api/v1/backup/export", func(w http.ResponseWriter, r *http.Request) {
		path, err := cfg.Store.ExportBackup()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"path": path})
	})

	// 7. /api/v1/backup/list (GET)
	adminMux.HandleFunc("GET /api/v1/backup/list", func(w http.ResponseWriter, r *http.Request) {
		backups, err := cfg.Store.ListBackups()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"backups": backups})
	})

	// 8. /api/v1/backup/restore (POST)
	adminMux.HandleFunc("POST /api/v1/backup/restore", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
		if err := cfg.Store.RestoreBackup(req.Path); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "restored"})
	})

	// 9. /api/v1/backup/import (POST)
	adminMux.HandleFunc("POST /api/v1/backup/import", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
		if req.Path == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty_path"})
			return
		}
		if err := cfg.Store.RestoreBackup(req.Path); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "imported"})
	})

	// 10. /api/v1/recovery-key/status (GET)
	adminMux.HandleFunc("GET /api/v1/recovery-key/status", func(w http.ResponseWriter, r *http.Request) {
		wrapped := filepath.Join(cfg.Store.Dir(), "recovery.key.wrapped")
		if _, err := os.Stat(wrapped); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"escrowed": true, "key_size": 32})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"escrowed": false, "key_size": 0})
	})

	// 11. /api/v1/plugins (GET) — loopback admin only
	adminMux.HandleFunc("GET /api/v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		if cfg.Plugins == nil {
			writeJSON(w, http.StatusOK, map[string]any{"plugins": []*plugins.Plugin{}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"plugins": cfg.Plugins.Plugins()})
	})

	// 12. /plugin/v1 (GET WebSocket upgrade) — loopback admin only
	adminMux.HandleFunc("GET /plugin/v1", func(w http.ResponseWriter, r *http.Request) {
		if cfg.PluginIPC == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "plugin_ipc_unavailable"})
			return
		}
		cfg.PluginIPC.ServeHTTP(w, r)
	})

	// 13. /mcp/v1 (POST JSON-RPC 2.0) — loopback admin only
	adminMux.HandleFunc("POST /mcp/v1", func(w http.ResponseWriter, r *http.Request) {
		if cfg.MCP == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "mcp_unavailable"})
			return
		}
		cfg.MCP.ServeHTTP(w, r)
	})

	// 14. /api/v1/devices/tier (POST) — explicit client tier promotion (ADR 0005)
	adminMux.HandleFunc("POST /api/v1/devices/tier", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			DeviceID   string `json:"device_id"`
			ClientTier string `json:"client_tier"`
			Tier       string `json:"tier"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
		tier := strings.ToLower(strings.TrimSpace(req.ClientTier))
		if tier == "" {
			tier = strings.ToLower(strings.TrimSpace(req.Tier))
		}
		if tier != "modern" && tier != "legacy" && tier != "eink" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_tier"})
			return
		}
		dev, ok := cfg.Store.Device(req.DeviceID)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "device_not_found"})
			return
		}
		dev.ClientTier = tier
		if err := cfg.Store.UpsertDevice(dev); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"device": dev})
	})

	// 15. /api/display/schedule (POST) — loopback admin only (PROTOCOL.md §7.2)
	adminMux.HandleFunc("POST /api/display/schedule", func(w http.ResponseWriter, r *http.Request) {
		if cfg.Displays == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "display_unavailable"})
			return
		}
		var sched render.DisplaySchedule
		if err := json.NewDecoder(r.Body).Decode(&sched); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
		if err := cfg.Displays.SetSchedule(sched); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "display_id": sched.DisplayID})
	})

	// 16-18. /api/display/{lock,sleep,unlock}/{display_id} (POST) — loopback admin only (PROTOCOL.md §7.3)
	adminMux.HandleFunc("POST /api/display/lock/{display_id}", func(w http.ResponseWriter, r *http.Request) {
		if cfg.Displays == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "display_unavailable"})
			return
		}
		cfg.Displays.HandleLock(w, r, r.PathValue("display_id"))
	})
	adminMux.HandleFunc("POST /api/display/sleep/{display_id}", func(w http.ResponseWriter, r *http.Request) {
		if cfg.Displays == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "display_unavailable"})
			return
		}
		cfg.Displays.HandleSleep(w, r, r.PathValue("display_id"))
	})
	adminMux.HandleFunc("POST /api/display/unlock/{display_id}", func(w http.ResponseWriter, r *http.Request) {
		if cfg.Displays == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "display_unavailable"})
			return
		}
		st := cfg.Displays.Unlock(r.PathValue("display_id"))
		writeJSON(w, http.StatusOK, st)
	})

	// Wrap adminMux with launch secret requirement middleware
	adminHandler := security.RequireLaunchSecret(cfg.LaunchSecret)(adminMux)

	publicMux := http.NewServeMux()

	// Unpaired route 1: /api/v1/health (GET)
	publicMux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Unpaired route 2: /api/v1/pairing/exchange (POST)
	publicMux.HandleFunc("POST /api/v1/pairing/exchange", func(w http.ResponseWriter, r *http.Request) {
		var req security.PairingRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
		device, err := cfg.Pairing.Exchange(req)
		if err != nil {
			switch err.Error() {
			case "pairing_window_closed":
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "pairing_window_closed"})
			case "pairing_rate_limited":
				writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "pairing_rate_limited"})
			case "invalid_pin":
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_pin"})
			case "device_id_mismatch":
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "device_id_mismatch"})
			case "pubkey_mismatch_repin_required":
				writeJSON(w, http.StatusConflict, map[string]string{"error": "pubkey_mismatch_repin_required"})
			case "device_revoked":
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "device_revoked"})
			default:
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			}
			return
		}
		token, sess, err := cfg.Sessions.Issue(device.DeviceID, device.GrantedScopes, 0)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		cfg.Sessions.SetSessionCookie(w, token, sess.ExpiresAt)
		writeJSON(w, http.StatusOK, map[string]any{
			"token":   token,
			"session": sess,
			"device":  device,
		})
	})

	// Paired route 1: /api/v1/manifest (GET)
	publicMux.Handle("GET /api/v1/manifest", security.RequireScope(cfg.Sessions, domain.ScopeHUDView)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := cfg.Sessions.TokenFromRequest(r)
		if token == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if _, err := cfg.Sessions.Validate(token); err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		hostMeta := domain.HostMetadata{
			OS:       runtime.GOOS,
			Arch:     runtime.GOARCH,
			Hostname: "cyberdeck-host",
			CGO:      false,
		}
		var manifest *domain.CapabilityManifest
		if cfg.Providers != nil {
			manifest = cfg.Providers.BuildManifest(hostMeta)
		} else {
			manifest = &domain.CapabilityManifest{
				Host:        hostMeta,
				Providers:   []domain.ProviderStatus{},
				ClientTiers: map[string][]string{},
			}
		}
		writeJSON(w, http.StatusOK, manifest)
	})))

	// Progressive client web shells (static assets; all API/stream routes remain scope-gated)
	publicMux.HandleFunc("GET /app/", func(w http.ResponseWriter, r *http.Request) {
		if cfg.ModernUI == nil {
			http.NotFound(w, r)
			return
		}
		cfg.ModernUI.ServeHTTP(w, r)
	})
	publicMux.HandleFunc("GET /legacy/", func(w http.ResponseWriter, r *http.Request) {
		if cfg.LegacyUI == nil {
			http.NotFound(w, r)
			return
		}
		cfg.LegacyUI.ServeHTTP(w, r)
	})

	// Paired Tier 3 E-Ink routes (PROTOCOL.md §7)
	publicMux.Handle("GET /api/render/frame.png", security.RequireScope(cfg.Sessions, domain.ScopeHUDView)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		pageID := q.Get("page")
		deck := cfg.Store.Deck()
		var page domain.Page
		found := false
		if pageID != "" {
			for _, p := range deck.Pages {
				if p.ID == pageID {
					page = p
					found = true
					break
				}
			}
		}
		if !found && deck.ActivePage != "" {
			for _, p := range deck.Pages {
				if p.ID == deck.ActivePage {
					page = p
					found = true
					break
				}
			}
		}
		if !found && len(deck.Pages) > 0 {
			page = deck.Pages[0]
			found = true
		}
		if !found {
			page = domain.Page{ID: "default", Title: "Cyberdeck", GridCols: 4, GridRows: 2}
		}

		opts := render.RenderOptions{
			Palette:     q.Get("palette"),
			Orientation: q.Get("orientation"),
		}
		if wStr := q.Get("width"); wStr != "" {
			if v, err := strconv.Atoi(wStr); err == nil {
				opts.Width = v
			}
		}
		if hStr := q.Get("height"); hStr != "" {
			if v, err := strconv.Atoi(hStr); err == nil {
				opts.Height = v
			}
		}

		var snap *domain.TelemetrySnapshot
		if cfg.Providers != nil && cfg.Providers.Telemetry != nil {
			if s, err := cfg.Providers.Telemetry.GetSnapshot(r.Context()); err == nil {
				snap = s
			}
		}

		pngBytes, err := render.RenderFrame(page, snap, opts)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pngBytes)
	})))

	publicMux.Handle("GET /api/display", security.RequireScope(cfg.Sessions, domain.ScopeHUDView)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.Displays == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "display_unavailable"})
			return
		}
		cfg.Displays.HandleGetDisplay(w, r)
	})))

	// Paired routes: streams
	publicMux.Handle("GET /api/v1/ws", security.RequireScope(cfg.Sessions, domain.ScopeHUDView)(&WSHandler{Hub: hub, Sessions: cfg.Sessions, Logger: logger}))
	publicMux.Handle("GET /api/v1/events", security.RequireScope(cfg.Sessions, domain.ScopeHUDView)(&SSEHandler{Hub: hub, Sessions: cfg.Sessions, Logger: logger}))
	publicMux.Handle("GET /api/v1/poll", security.RequireScope(cfg.Sessions, domain.ScopeHUDView)(&PollHandler{Hub: hub, Sessions: cfg.Sessions, Logger: logger}))

	// Paired route: /api/v1/actions (POST)
	publicMux.HandleFunc("POST /api/v1/actions", func(w http.ResponseWriter, r *http.Request) {
		token := cfg.Sessions.TokenFromRequest(r)
		if token == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		sess, err := cfg.Sessions.Validate(token)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		dev, ok := cfg.Store.Device(sess.DeviceID)
		if !ok || dev.RevokedAt != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}

		var req struct {
			Type   string          `json:"type"`
			Action string          `json:"action"`
			Armed  bool            `json:"armed"`
			Params json.RawMessage `json:"params,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}

		var requiredScope domain.Scope
		actType := strings.ToLower(req.Type)
		switch actType {
		case "pty", "terminal":
			requiredScope = domain.ScopeTerminalPTY
		case "ops", "system":
			requiredScope = domain.ScopeOpsAdmin
		case "macro", "macros":
			requiredScope = domain.ScopeMacrosExec
		case "audio":
			requiredScope = domain.ScopeAudioWrite
		case "pointer", "mouse":
			requiredScope = domain.ScopeInputPointer
		case "keyboard", "key":
			requiredScope = domain.ScopeInputKeyboard
		case "hud":
			requiredScope = domain.ScopeHUDView
		case "telemetry":
			requiredScope = domain.ScopeTelemetryRead
		case "mirror":
			requiredScope = domain.ScopeMirrorView
		default:
			actAction := strings.ToLower(req.Action)
			if _, ok := domain.ValidScopes[domain.Scope(actType)]; ok {
				requiredScope = domain.Scope(actType)
			} else if _, ok := domain.ValidScopes[domain.Scope(actAction)]; ok {
				requiredScope = domain.Scope(actAction)
			}
		}

		if requiredScope == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown_action_type"})
			return
		}

		if requiredScope != "" {
			sessHas := false
			for _, s := range sess.Scopes {
				if s == requiredScope {
					sessHas = true
					break
				}
			}
			devHas := false
			for _, s := range dev.GrantedScopes {
				if s == requiredScope {
					devHas = true
					break
				}
			}
			if !sessHas || !devHas {
				writeJSON(w, http.StatusForbidden, map[string]string{
					"error":          "scope_denied",
					"reason":         "missing_required_scope",
					"required_scope": string(requiredScope),
				})
				return
			}
		}

		if cfg.SafeMode && engine.IsArmedScope(requiredScope) {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error":  "safe_mode_denied",
				"reason": "safe mode blocks armed-class actions",
			})
			return
		}

		if engine.IsArmedScope(requiredScope) {
			if !req.Armed {
				writeJSON(w, http.StatusForbidden, map[string]string{
					"error":  "armed_interlock",
					"reason": "action requires armed: true",
				})
				return
			}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"action": req.Action,
		})
	})

	return &ServerSet{
		AdminHandler:  adminHandler,
		PublicHandler: publicMux,
		Hub:           hub,
		config:        cfg,
	}
}

// Close closes the underlying hub subscription and evicts all live client sessions.
func (s *ServerSet) Close() {
	if s.Hub != nil {
		s.Hub.Close()
	}
}
