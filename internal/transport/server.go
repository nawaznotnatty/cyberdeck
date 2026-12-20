package transport

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/discovery"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
)

// IdleReadDeadline computes the mandatory WebSocket keepalive idle read deadline:
// strictly ping_interval + pong_timeout (never pong_timeout alone).
func IdleReadDeadline(pingInterval, pongTimeout time.Duration) time.Duration {
	if pingInterval <= 0 {
		pingInterval = 15 * time.Second
	}
	if pongTimeout <= 0 {
		pongTimeout = 10 * time.Second
	}
	return pingInterval + pongTimeout
}

// Config configures the dual HTTP listener runtime.
type Config struct {
	Version         string
	AdminAddr       string // Must be 127.0.0.1:<port>
	PublicAddr      string // e.g. 0.0.0.0:9443
	AllowLegacyHTTP bool   // Opt-in plaintext HTTP for ancient Android 4.4 / iOS 9 WebViews
	SafeMode        bool
	PingInterval    time.Duration
	PongTimeout     time.Duration
	Logger          *slog.Logger
}

// CommandRequest is submitted via POST /api/v1/command or WebSocket.
type CommandRequest struct {
	ID       string         `json:"id,omitempty"`
	Action   string         `json:"action"`
	Target   string         `json:"target,omitempty"`
	Params   map[string]any `json:"params,omitempty"`
	ArmToken string         `json:"armToken,omitempty"`
}

// DeviceContext is attached to authenticated public requests.
type DeviceContext struct {
	Device domain.PairedDevice
	Scopes []domain.Scope
}

func (d DeviceContext) HasScope(s domain.Scope) bool {
	return slices.Contains(d.Scopes, s)
}

type ctxKey string

const deviceCtxKey ctxKey = "cyberdeck_device"

// DeviceFromRequest extracts authenticated device context.
func DeviceFromRequest(r *http.Request) (DeviceContext, bool) {
	dc, ok := r.Context().Value(deviceCtxKey).(DeviceContext)
	return dc, ok
}

// Server owns the isolated Loopback Admin and Public Network HTTP servers.
type Server struct {
	cfg       Config
	logger    *slog.Logger
	store     *store.Store
	metrics   *store.MetricStore
	escrow    *store.SecretEscrow
	identity  *security.Identity
	secret    *security.LaunchSecret
	signer    *security.HMACSigner
	pairing   *security.PairManager
	arm       *security.ArmManager
	hub       *Hub

	adminMux  *http.ServeMux
	publicMux *http.ServeMux
	adminSrv  *http.Server
	publicSrv *http.Server

	adminListenAddr  string
	publicListenAddr string
	mu               sync.RWMutex
	deckMu           sync.Mutex
	pairMu           sync.Mutex
	idem             *idempotencyStore
	displayTokenHash string
	paused           bool
	autoApproveQR    bool

	// Extension hooks populated by Milestones 2-4.
	OnCommand      func(ctx context.Context, dev DeviceContext, req CommandRequest) (any, int, error)
	OnCapabilities func(ctx context.Context) domain.CapabilityManifest
	OnTelemetry    func(ctx context.Context) domain.TelemetrySnapshot
	OnListPlugins  func() any
	OnTogglePlugin func(id string, enabled bool) error
	OnListApproval func() any
	OnHostState    func() string
	OnSaveNote     func(text string) (domain.NoteEntry, error)
	OnMirrorFrame    func(ctx context.Context, maxW, quality int) ([]byte, error)
	OnMirrorDisplays func() []string
	OnMirrorStream   func(w http.ResponseWriter, r *http.Request)
	OnMirrorOffer  func(w http.ResponseWriter, r *http.Request)
	OnPTY          func(w http.ResponseWriter, r *http.Request, dev DeviceContext)
	OnFilesList    func(w http.ResponseWriter, r *http.Request)
	OnFilesUpload  func(w http.ResponseWriter, r *http.Request)
	OnFilesGet     func(w http.ResponseWriter, r *http.Request, name string)
	OnRenderPNG    func(w http.ResponseWriter, r *http.Request)
	OnDisplayJSON  func(w http.ResponseWriter, r *http.Request)
	OnWebStatic    http.Handler
	OnMCP          http.Handler
	OnPluginV1     http.Handler
	OnAdminExtra   func(mux *http.ServeMux)
}

// NewServer constructs the isolated dual-listener Server.
func NewServer(
	cfg Config,
	st *store.Store,
	ms *store.MetricStore,
	esc *store.SecretEscrow,
	id *security.Identity,
	sec *security.LaunchSecret,
	signer *security.HMACSigner,
	hub *Hub,
) *Server {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = 15 * time.Second
	}
	if cfg.PongTimeout <= 0 {
		cfg.PongTimeout = 10 * time.Second
	}
	if cfg.AdminAddr == "" {
		cfg.AdminAddr = "127.0.0.1:9444"
	}
	if cfg.PublicAddr == "" {
		cfg.PublicAddr = "0.0.0.0:9443"
	}
	s := &Server{
		cfg:           cfg,
		logger:        cfg.Logger,
		store:         st,
		metrics:       ms,
		escrow:        esc,
		identity:      id,
		secret:        sec,
		signer:        signer,
		pairing:       security.NewPairManager(),
		arm:           security.NewArmManager(30 * time.Second),
		hub:           hub,
		idem:          newIdempotencyStore(),
		adminMux:      http.NewServeMux(),
		publicMux:     http.NewServeMux(),
		autoApproveQR: true,
	}
	if rawHash, err := os.ReadFile(filepath.Join(st.Dir(), "display.hash")); err == nil {
		s.displayTokenHash = strings.TrimSpace(string(rawHash))
	}
	s.registerAdminRoutes()
	s.registerPublicRoutes()
	return s
}

// Hub returns the underlying transport Hub.
func (s *Server) Hub() *Hub { return s.hub }

// AdminAddr returns the bound loopback admin address after Start.
func (s *Server) AdminAddr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.adminListenAddr
}

// PublicAddr returns the bound public network address after Start.
func (s *Server) PublicAddr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.publicListenAddr
}

// PublicPort parses and returns the bound public TCP port.
func (s *Server) PublicPort() int {
	addr := s.PublicAddr()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// SetPaused toggles daemon telemetry/control pause state.
func (s *Server) SetPaused(p bool) {
	s.mu.Lock()
	s.paused = p
	s.mu.Unlock()
}

// IsPaused reports pause state.
func (s *Server) IsPaused() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.paused
}

// MountPluginAndMCP wires optional handlers before Start.
func (s *Server) MountPluginAndMCP(mcpHandler, pluginHandler http.Handler) {
	if mcpHandler != nil {
		s.adminMux.Handle("/mcp", mcpHandler)
		s.adminMux.Handle("/mcp/", mcpHandler)
	}
	if pluginHandler != nil {
		s.adminMux.Handle("/plugin/v1/", pluginHandler)
	}
}

// MountStatic wires the embedded web UI static handler on the Public Listener.
func (s *Server) MountStatic(h http.Handler) {
	s.OnWebStatic = h
}

// ArmManager exposes interlock consume/verify hooks for high-risk engine actions.
func (s *Server) ConsumeArmToken(token, deviceID string, scope domain.Scope) bool {
	return s.arm.Consume(token, deviceID, scope)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// Start binds both isolated listeners and begins serving until Shutdown.
func (s *Server) Start(ctx context.Context) error {
	// Guarantee admin listener binds exclusively to loopback.
	adminHost, _, err := net.SplitHostPort(s.cfg.AdminAddr)
	if err != nil {
		return fmt.Errorf("invalid admin addr %q: %w", s.cfg.AdminAddr, err)
	}
	if ip := net.ParseIP(adminHost); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("admin listener must bind to loopback (127.0.0.1/::1), got %q", s.cfg.AdminAddr)
	}

	adminLn, err := net.Listen("tcp", s.cfg.AdminAddr)
	if err != nil {
		return fmt.Errorf("listen admin %s: %w", s.cfg.AdminAddr, err)
	}
	pubLn, err := net.Listen("tcp", s.cfg.PublicAddr)
	if err != nil {
		_ = adminLn.Close()
		return fmt.Errorf("listen public %s: %w", s.cfg.PublicAddr, err)
	}

	s.mu.Lock()
	s.adminListenAddr = adminLn.Addr().String()
	s.publicListenAddr = pubLn.Addr().String()
	s.mu.Unlock()

	s.adminSrv = &http.Server{
		Handler:           securityHeaders(s.secret.Middleware(s.adminMux)),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	s.publicSrv = &http.Server{
		Handler:           securityHeaders(s.publicMux),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	errCh := make(chan error, 2)
	go func() {
		if err := s.adminSrv.Serve(adminLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("admin server: %w", err)
		}
	}()
	go func() {
		var serveErr error
		if s.cfg.AllowLegacyHTTP {
			serveErr = s.publicSrv.Serve(pubLn)
		} else {
			tlsCfg := &tls.Config{
				Certificates: []tls.Certificate{s.identity.TLSCert},
				MinVersion:   tls.VersionTLS12,
			}
			serveErr = s.publicSrv.Serve(tls.NewListener(pubLn, tlsCfg))
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- fmt.Errorf("public server: %w", serveErr)
		}
	}()

	s.logger.Info("listeners started",
		"admin_addr", s.AdminAddr(),
		"public_addr", s.PublicAddr(),
		"tls", !s.cfg.AllowLegacyHTTP,
		"host_id", s.identity.HostID,
	)

	select {
	case err := <-errCh:
		_ = s.Shutdown(context.Background())
		return err
	case <-ctx.Done():
		return s.Shutdown(context.Background())
	}
}

// Shutdown gracefully terminates both HTTP servers.
func (s *Server) Shutdown(ctx context.Context) error {
	sdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var errs []error
	if s.adminSrv != nil {
		if err := s.adminSrv.Shutdown(sdCtx); err != nil {
			errs = append(errs, err)
		}
	}
	if s.publicSrv != nil {
		if err := s.publicSrv.Shutdown(sdCtx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// advertisedHosts returns reachable LAN and Tailscale host:port entries (never 0.0.0.0 or 127.0.0.1).
func (s *Server) advertisedHosts() []string {
	netInfo := discovery.DetectNetworks()
	port := s.PublicPort()
	if port == 0 {
		port = 9443
	}
	hosts := make([]string, 0, len(netInfo.LANIPs)+len(netInfo.TailscaleIPs))
	for _, ip := range netInfo.AllAdvertisedIPs() {
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
			continue
		}
		hosts = append(hosts, fmt.Sprintf("%s:%d", ip.String(), port))
	}
	return hosts
}

// OpenPairingWindow opens a short-lived pairing window programmatically (e.g., from CLI/tray).
func (s *Server) OpenPairingWindow(ttl time.Duration) (security.PairingWindow, string, error) {
	w, err := s.pairing.Open(ttl)
	if err != nil {
		return security.PairingWindow{}, "", err
	}
	hosts := s.advertisedHosts()
	payload, err := discovery.EncodePairQRJSON(discovery.PairQRPayload{
		V:         1,
		HostID:    s.identity.HostID,
		CertFP:    s.identity.CertFP,
		Hosts:     hosts,
		PIN:       w.PIN,
		Token:     w.Token,
		TLS:       !s.cfg.AllowLegacyHTTP,
		ExpiresAt: w.ExpiresAt.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return w, "", err
	}
	return w, payload, nil
}

func (s *Server) registerAdminRoutes() {
	m := s.adminMux
	m.HandleFunc("GET /admin/v1/ui", handleAdminUI)
	m.HandleFunc("GET /admin/v1/status", func(w http.ResponseWriter, r *http.Request) {
		win, winOpen := s.pairing.ActiveWindow()
		writeJSON(w, http.StatusOK, map[string]any{
			"version":           s.cfg.Version,
			"hostId":            s.identity.HostID,
			"certFp":            s.identity.CertFP,
			"adminAddr":         s.AdminAddr(),
			"publicAddr":        s.PublicAddr(),
			"advertisedHosts":   s.advertisedHosts(),
			"legacyHttpEnabled": s.cfg.AllowLegacyHTTP,
			"safeMode":          s.cfg.SafeMode,
			"paused":            s.IsPaused(),
			"deviceCount":       s.store.DeviceCount(),
			"activeSessions":    s.hub.ActiveSessions(),
			"pairingOpen":       winOpen,
			"pairingExpiresAt":  win.ExpiresAt,
		})
	})

	m.HandleFunc("POST /admin/v1/pairing/open", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			TTLSeconds int `json:"ttlSeconds"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		ttl := time.Duration(body.TTLSeconds) * time.Second
		if ttl <= 0 {
			ttl = 2 * time.Minute
		}
		win, qrJSON, err := s.OpenPairingWindow(ttl)
		if err != nil {
			s.logger.Error("open pairing window failed", "error", err)
			writeError(w, http.StatusInternalServerError, "failed to open pairing window")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"pin":       win.PIN,
			"token":     win.Token,
			"expiresAt": win.ExpiresAt,
			"qrPayload": qrJSON,
		})
	})

	m.HandleFunc("GET /admin/v1/pairing/qr.png", func(w http.ResponseWriter, r *http.Request) {
		win, ok := s.pairing.ActiveWindow()
		if !ok {
			writeError(w, http.StatusNotFound, "no active pairing window")
			return
		}
		hosts := s.advertisedHosts()
		if len(hosts) == 0 {
			writeError(w, http.StatusServiceUnavailable, "no reachable LAN or Tailscale IP detected for pairing QR")
			return
		}
		payload, err := discovery.EncodePairQRJSON(discovery.PairQRPayload{
			V: 1, HostID: s.identity.HostID, CertFP: s.identity.CertFP,
			Hosts: hosts, PIN: win.PIN, Token: win.Token, TLS: !s.cfg.AllowLegacyHTTP,
			ExpiresAt: win.ExpiresAt.UTC().Format(time.RFC3339),
		})
		if err != nil {
			s.logger.Error("encode pairing QR payload failed", "error", err)
			writeError(w, http.StatusInternalServerError, "failed to encode pairing QR")
			return
		}
		pngBytes, err := discovery.RenderQRPNG(payload, 256)
		if err != nil {
			s.logger.Error("render pairing QR failed", "error", err)
			writeError(w, http.StatusInternalServerError, "failed to render pairing QR")
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pngBytes)
	})

	m.HandleFunc("GET /admin/v1/pairing/pending", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"pending": s.pairing.ListPending()})
	})

	m.HandleFunc("POST /admin/v1/pairing/approve", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RequestID string         `json:"requestId"`
			Scopes    []domain.Scope `json:"scopes"`
			Owner     *bool          `json:"owner"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		req, ok := s.pairing.GetPending(body.RequestID)
		if !ok {
			writeError(w, http.StatusNotFound, "pairing request not found")
			return
		}
		isOwner := s.store.DeviceCount() == 0
		if body.Owner != nil {
			isOwner = *body.Owner
		}
		effectiveScopes := body.Scopes
		if len(effectiveScopes) == 0 {
			if isOwner {
				effectiveScopes = domain.DefaultOwnerSafeScopes()
			} else {
				effectiveScopes = domain.DefaultNonOwnerScopes()
			}
		}
		res, err := s.issueDevice(req.DeviceName, req.DeviceType, isOwner, effectiveScopes, req.ClientPubKey, req.Fingerprint)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := s.pairing.Resolve(body.RequestID, true, res); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	m.HandleFunc("POST /admin/v1/pairing/deny", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RequestID string `json:"requestId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if _, err := s.pairing.Resolve(body.RequestID, false, nil); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "denied"})
	})

	m.HandleFunc("GET /admin/v1/devices", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"devices": s.store.ListDevices()})
	})

	m.HandleFunc("POST /admin/v1/devices/{id}/scopes", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var body struct {
			Scopes []domain.Scope `json:"scopes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		updated, err := s.store.UpdateDeviceScopes(id, body.Scopes)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.hub.UpdateDeviceScopes(id, updated.Scopes)
		writeJSON(w, http.StatusOK, updated)
	})

	m.HandleFunc("DELETE /admin/v1/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := s.store.RevokeDevice(id); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		s.arm.Disarm(id)
		s.hub.DisconnectDevice(id)
		writeJSON(w, http.StatusOK, map[string]any{"revoked": id})
	})

	m.HandleFunc("GET /admin/v1/backups", func(w http.ResponseWriter, r *http.Request) {
		list, err := s.store.ListBackups()
		if err != nil {
			s.logger.Error("list backups failed", "error", err)
			writeError(w, http.StatusInternalServerError, "failed to list backups")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"backups": list})
	})

	m.HandleFunc("POST /admin/v1/backups/create", func(w http.ResponseWriter, r *http.Request) {
		idemKey, ok := normalizeIdempotencyKey(r.Header.Get(IdempotencyKeyHeader))
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid Idempotency-Key header")
			return
		}
		scopedKey := ""
		if idemKey != "" {
			scopedKey = "admin:backup:" + idemKey
			state, cachedStatus, cachedBody := s.idem.claim(scopedKey, hashRequestBody(nil))
			switch state {
			case idemConflictPayload:
				WriteErrorCode(w, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED", "idempotency key reused with a different payload")
				return
			case idemInFlight:
				WriteErrorCode(w, http.StatusConflict, "IDEMPOTENCY_IN_FLIGHT", "request with this idempotency key is already in progress")
				return
			case idemCompleted:
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Idempotency-Replayed", "true")
				w.WriteHeader(cachedStatus)
				_, _ = w.Write(cachedBody)
				return
			}
		}
		info, err := s.store.CreateBackup()
		if err != nil {
			if scopedKey != "" {
				s.idem.release(scopedKey)
			}
			s.logger.Error("create backup failed", "error", err)
			writeError(w, http.StatusInternalServerError, "failed to create backup")
			return
		}
		if scopedKey != "" {
			raw, _ := json.Marshal(info)
			s.idem.complete(scopedKey, http.StatusOK, raw)
		}
		writeJSON(w, http.StatusOK, info)
	})

	m.HandleFunc("POST /admin/v1/backups/restore", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if err := s.store.RestoreBackup(body.Name); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"restored": body.Name})
	})

	m.HandleFunc("GET /admin/v1/export", func(w http.ResponseWriter, r *http.Request) {
		raw, err := s.store.Export()
		if err != nil {
			s.logger.Error("export failed", "error", err)
			writeError(w, http.StatusInternalServerError, "failed to export state")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="cyberdeck-backup.json"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	})

	m.HandleFunc("POST /admin/v1/import", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			writeError(w, http.StatusBadRequest, "read failed")
			return
		}
		if err := s.store.Import(data); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "imported"})
	})

	m.HandleFunc("POST /admin/v1/recovery-key/rotate", func(w http.ResponseWriter, r *http.Request) {
		newKey, err := s.escrow.Rotate()
		if err != nil {
			s.logger.Error("rotate recovery key failed", "error", err)
			writeError(w, http.StatusInternalServerError, "failed to rotate recovery key")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"recoveryKey": newKey})
	})

	m.HandleFunc("GET /admin/v1/deck", func(w http.ResponseWriter, r *http.Request) {
		deck := s.store.GetDeck()
		if etag := DeckETag(deck); etag != "" {
			w.Header().Set("ETag", etag)
		}
		writeJSON(w, http.StatusOK, deck)
	})

	m.HandleFunc("POST /admin/v1/deck", func(w http.ResponseWriter, r *http.Request) {
		var deck domain.Deck
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&deck); err != nil {
			writeError(w, http.StatusBadRequest, "invalid deck JSON")
			return
		}
		s.deckMu.Lock()
		defer s.deckMu.Unlock()
		if ifMatch := strings.TrimSpace(r.Header.Get("If-Match")); ifMatch != "" {
			if cur := DeckETag(s.store.GetDeck()); cur != "" && !ETagMatches(ifMatch, cur) {
				WriteErrorCode(w, http.StatusPreconditionFailed, "PRECONDITION_FAILED", "deck modified concurrently; reload and retry")
				return
			}
		}
		if err := s.store.SaveDeck(deck); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		saved := s.store.GetDeck()
		if etag := DeckETag(saved); etag != "" {
			w.Header().Set("ETag", etag)
		}
		writeJSON(w, http.StatusOK, saved)
	})

	m.HandleFunc("GET /admin/v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		if s.OnListPlugins != nil {
			writeJSON(w, http.StatusOK, s.OnListPlugins())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"plugins": []any{}, "safeMode": s.cfg.SafeMode})
	})

	m.HandleFunc("POST /admin/v1/plugins/{id}/enable", func(w http.ResponseWriter, r *http.Request) {
		if s.OnTogglePlugin == nil {
			writeError(w, http.StatusNotImplemented, "plugins disabled")
			return
		}
		if err := s.OnTogglePlugin(r.PathValue("id"), true); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": r.PathValue("id")})
	})

	m.HandleFunc("POST /admin/v1/plugins/{id}/disable", func(w http.ResponseWriter, r *http.Request) {
		if s.OnTogglePlugin == nil {
			writeError(w, http.StatusNotImplemented, "plugins disabled")
			return
		}
		if err := s.OnTogglePlugin(r.PathValue("id"), false); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"disabled": r.PathValue("id")})
	})

	m.HandleFunc("GET /admin/v1/approvals", func(w http.ResponseWriter, r *http.Request) {
		if s.OnListApproval != nil {
			writeJSON(w, http.StatusOK, s.OnListApproval())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"approvals": []any{}})
	})

	m.HandleFunc("POST /admin/v1/display-token/rotate", func(w http.ResponseWriter, r *http.Request) {
		tok, err := security.RandomHex(24)
		if err != nil {
			s.logger.Error("generate display token failed", "error", err)
			writeError(w, http.StatusInternalServerError, "failed to rotate display token")
			return
		}
		hash := security.HashToken(tok)
		if err := store.WriteFileAtomic(filepath.Join(s.store.Dir(), "display.hash"), []byte(hash+"\n"), 0o600); err != nil {
			s.logger.Error("persist display token hash failed", "error", err)
			writeError(w, http.StatusInternalServerError, "failed to persist display token")
			return
		}
		s.mu.Lock()
		s.displayTokenHash = hash
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"displayToken": tok})
	})

	m.HandleFunc("DELETE /admin/v1/display-token", func(w http.ResponseWriter, r *http.Request) {
		_ = os.Remove(filepath.Join(s.store.Dir(), "display.hash"))
		s.mu.Lock()
		s.displayTokenHash = ""
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
	})
}

func (s *Server) registerPublicRoutes() {
	m := s.publicMux

	// Minimal unauthenticated liveness & pairing bootstrap endpoints.
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": s.cfg.Version})
	})

	m.HandleFunc("GET /api/v1/pair/info", func(w http.ResponseWriter, r *http.Request) {
		_, winOpen := s.pairing.ActiveWindow()
		writeJSON(w, http.StatusOK, map[string]any{
			"hostId":            s.identity.HostID,
			"certFp":            s.identity.CertFP,
			"version":           s.cfg.Version,
			"tls":               !s.cfg.AllowLegacyHTTP,
			"legacyHttpEnabled": s.cfg.AllowLegacyHTTP,
			"pairingOpen":       winOpen,
		})
	})

	m.HandleFunc("POST /api/v1/pair/request", s.handlePairRequest)

	// Strictly block any admin/mcp path on the public listener.
	m.HandleFunc("/admin/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	m.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	m.HandleFunc("/mcp/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})

	// Authenticated Public API endpoints.
	m.Handle("POST /api/v1/interlock/arm", s.requireAuth(http.HandlerFunc(s.handleArm)))
	m.Handle("POST /api/v1/interlock/lock", s.requireAuth(http.HandlerFunc(s.handleLock)))
	m.Handle("GET /api/v1/capabilities", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleCapabilities)))
	m.Handle("GET /api/v1/deck", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deck := s.store.GetDeck()
		profile := strings.TrimSpace(r.URL.Query().Get("profile"))
		if profile != "" && profile != "default" {
			deck = projectDeckProfile(deck, profile)
		} else if etag := DeckETag(deck); etag != "" {
			w.Header().Set("ETag", etag)
		}
		writeJSON(w, http.StatusOK, deck)
	})))
	m.Handle("GET /api/v1/approvals", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnListApproval != nil {
			writeJSON(w, http.StatusOK, s.OnListApproval())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"approvals": []any{}})
	})))
	m.Handle("PUT /api/v1/deck", s.requireArmedScope(domain.ScopeOpsAdmin, false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var deck domain.Deck
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&deck); err != nil {
			writeError(w, http.StatusBadRequest, "invalid deck JSON")
			return
		}
		s.deckMu.Lock()
		defer s.deckMu.Unlock()
		if ifMatch := strings.TrimSpace(r.Header.Get("If-Match")); ifMatch != "" {
			if cur := DeckETag(s.store.GetDeck()); cur != "" && !ETagMatches(ifMatch, cur) {
				WriteErrorCode(w, http.StatusPreconditionFailed, "PRECONDITION_FAILED", "deck modified concurrently; reload and retry")
				return
			}
		}
		if err := s.store.SaveDeck(deck); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		saved := s.store.GetDeck()
		if etag := DeckETag(saved); etag != "" {
			w.Header().Set("ETag", etag)
		}
		writeJSON(w, http.StatusOK, saved)
	})))
	m.Handle("GET /api/v1/telemetry", s.requireScope(domain.ScopeTelemetryRead, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnTelemetry != nil {
			writeJSON(w, http.StatusOK, s.OnTelemetry(r.Context()))
			return
		}
		recent := s.metrics.Recent(1)
		if len(recent) > 0 {
			writeJSON(w, http.StatusOK, recent[0])
			return
		}
		writeJSON(w, http.StatusOK, domain.TelemetrySnapshot{Timestamp: time.Now().UTC(), Source: "init"})
	})))
	m.Handle("GET /api/v1/telemetry/history", s.requireScope(domain.ScopeTelemetryRead, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 300 {
			limit = 60
		}
		since := time.Now().Add(-1 * time.Hour)
		hist, err := s.metrics.QueryHistory(r.Context(), since, limit)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"points": s.metrics.Recent(limit)})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"points": hist})
	})))
	m.Handle("GET /api/v1/notes", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"notes": s.store.ListNotes()})
	})))
	m.Handle("POST /api/v1/notes", s.requireScope(domain.ScopeMacrosExec, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, 8192))
		if err != nil {
			writeError(w, http.StatusBadRequest, "failed to read body")
			return
		}
		idemKey, ok := normalizeIdempotencyKey(r.Header.Get(IdempotencyKeyHeader))
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid Idempotency-Key header")
			return
		}
		scopedKey := ""
		if idemKey != "" {
			dc, _ := DeviceFromRequest(r)
			scopedKey = "note:" + dc.Device.ID + ":" + idemKey
			state, cachedStatus, cachedBody := s.idem.claim(scopedKey, hashRequestBody(rawBody))
			switch state {
			case idemConflictPayload:
				WriteErrorCode(w, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED", "idempotency key reused with a different payload")
				return
			case idemInFlight:
				WriteErrorCode(w, http.StatusConflict, "IDEMPOTENCY_IN_FLIGHT", "request with this idempotency key is already in progress")
				return
			case idemCompleted:
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Idempotency-Replayed", "true")
				w.WriteHeader(cachedStatus)
				_, _ = w.Write(cachedBody)
				return
			}
		}
		var body struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(rawBody, &body); err != nil {
			if scopedKey != "" {
				s.idem.release(scopedKey)
			}
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		entry, err := s.store.AddNote(body.Text)
		if err != nil {
			if scopedKey != "" {
				s.idem.release(scopedKey)
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.hub.Publish(Envelope{Type: "note.added", Payload: entry}, domain.ScopeHUDView)
		if scopedKey != "" {
			respRaw, _ := json.Marshal(entry)
			s.idem.complete(scopedKey, http.StatusOK, respRaw)
		}
		writeJSON(w, http.StatusOK, entry)
	})))
	m.Handle("GET /api/v1/ws", s.requireScopeQuery(domain.ScopeHUDView, http.HandlerFunc(s.handleWS)))
	m.Handle("GET /api/v1/events", s.requireScopeQuery(domain.ScopeHUDView, http.HandlerFunc(s.handleSSE)))
	m.Handle("GET /api/v1/poll", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handlePoll)))
	m.Handle("POST /api/v1/command", s.requireAuth(http.HandlerFunc(s.handleCommand)))

	// Mirror, PTY, Files, and E-Ink hooks.
	m.Handle("GET /api/v1/mirror/displays", s.requireScope(domain.ScopeMirrorView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var displays []string
		if s.OnMirrorDisplays != nil {
			displays = s.OnMirrorDisplays()
		}
		if displays == nil {
			displays = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"displays": displays})
	})))
	m.Handle("GET /api/v1/mirror/frame.jpg", s.requireScopeQuery(domain.ScopeMirrorView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnMirrorFrame == nil {
			writeError(w, http.StatusNotImplemented, "mirror unavailable")
			return
		}
		_ = r.URL.Query().Get("display") // accepted cleanly for display-aware backends
		maxW, _ := strconv.Atoi(r.URL.Query().Get("w"))
		if maxW <= 0 || maxW > 1920 {
			maxW = 960
		}
		q, _ := strconv.Atoi(r.URL.Query().Get("q"))
		if q <= 0 || q > 95 {
			q = 65
		}
		jpg, err := s.OnMirrorFrame(r.Context(), maxW, q)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(jpg)
	})))
	m.Handle("GET /api/v1/mirror/stream", s.requireScopeQuery(domain.ScopeMirrorView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnMirrorStream == nil {
			writeError(w, http.StatusNotImplemented, "mirror unavailable")
			return
		}
		_ = r.URL.Query().Get("display") // accepted cleanly for display-aware backends
		s.OnMirrorStream(w, r)
	})))
	m.Handle("POST /api/v1/mirror/webrtc/offer", s.requireScope(domain.ScopeMirrorView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnMirrorOffer == nil {
			writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "webrtc disabled; use /api/v1/mirror/stream"})
			return
		}
		s.OnMirrorOffer(w, r)
	})))
	m.Handle("GET /api/v1/pty/ws", s.requireArmedScope(domain.ScopeTerminalPTY, true, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnPTY == nil {
			writeError(w, http.StatusNotImplemented, "pty unavailable")
			return
		}
		dc, _ := DeviceFromRequest(r)
		s.OnPTY(w, r, dc)
	})))
	m.Handle("GET /api/v1/files", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnFilesList == nil {
			writeJSON(w, http.StatusOK, map[string]any{"files": []any{}})
			return
		}
		s.OnFilesList(w, r)
	})))
	m.Handle("POST /api/v1/files/upload", s.requireScope(domain.ScopeMacrosExec, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnFilesUpload == nil {
			writeError(w, http.StatusNotImplemented, "file drop unavailable")
			return
		}
		s.OnFilesUpload(w, r)
	})))
	m.Handle("GET /api/v1/files/download/{name}", s.requireScopeQuery(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnFilesGet == nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		s.OnFilesGet(w, r, r.PathValue("name"))
	})))
	m.Handle("GET /api/v1/render/frame.png", s.requireHUDOrDisplayToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnRenderPNG == nil {
			writeError(w, http.StatusNotImplemented, "e-ink renderer unavailable")
			return
		}
		s.OnRenderPNG(w, r)
	})))
	m.Handle("GET /api/v1/display", s.requireHUDOrDisplayToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnDisplayJSON == nil {
			hostState := "active"
			if s.OnHostState != nil {
				hostState = s.OnHostState()
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"filename":        "cyberdeck-frame.png",
				"image_url":       "/api/v1/render/frame.png?w=800&h=480",
				"refresh_rate":    60,
				"host_state":      hostState,
				"reset_firmware":  false,
				"update_firmware": false,
			})
			return
		}
		s.OnDisplayJSON(w, r)
	})))

	// Reject any unknown /api/* route instead of falling through to static HTML.
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "unknown api endpoint")
	})

	// Static web UI (routed dynamically in Milestone 4).
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if s.OnWebStatic != nil {
			s.OnWebStatic.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<!doctype html><html><body style='background:#0A0A0A;color:#F4F4F4;font-family:monospace;padding:24px'><h1>CYBERDECK</h1><p>Host running. Web assets pending build.</p></body></html>"))
	})
}

func (s *Server) handlePairRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DeviceName      string         `json:"deviceName"`
		DeviceType      string         `json:"deviceType"`
		PIN             string         `json:"pin"`
		PairToken       string         `json:"pairToken"`
		RequestedScopes []domain.Scope `json:"requestedScopes"`
		ClientPubKey    string         `json:"clientPubKey"`
		Fingerprint     string         `json:"fingerprint"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(body.DeviceName) == "" {
		body.DeviceName = "Unnamed Deck"
	}
	if strings.TrimSpace(body.DeviceType) == "" {
		body.DeviceType = "tablet"
	}
	remoteHost, _, splitErr := net.SplitHostPort(r.RemoteAddr)
	if splitErr != nil {
		remoteHost = r.RemoteAddr
	}
	usedQR, ok, rateErr := s.pairing.ValidatePINOrToken(remoteHost, body.PIN, body.PairToken)
	if errors.Is(rateErr, security.ErrPairingRateLimited) {
		w.Header().Set("Retry-After", "30")
		writeError(w, http.StatusTooManyRequests, rateErr.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid or expired pairing code")
		return
	}

	s.pairMu.Lock()
	defer s.pairMu.Unlock()

	isFirst := s.store.DeviceCount() == 0
	var requested []domain.Scope
	if isFirst {
		if len(body.RequestedScopes) > 0 {
			norm, err := domain.NormalizeScopes(body.RequestedScopes)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			requested = norm
		} else {
			requested = domain.DefaultOwnerSafeScopes()
		}
	} else {
		// Subsequent devices STRICTLY default to hud:view + telemetry:read.
		requested = domain.DefaultNonOwnerScopes()
	}

	// QR auto-approve NEVER grants high-risk scopes (input:*, terminal:pty, ops:admin);
	// those strictly require explicit Loopback Admin approval or scope grant.
	if usedQR && s.autoApproveQR {
		autoGranted := domain.DefaultNonOwnerScopes()
		if isFirst {
			autoGranted = domain.DefaultOwnerSafeScopes()
		}
		res, err := s.issueDevice(body.DeviceName, body.DeviceType, isFirst, autoGranted, body.ClientPubKey, body.Fingerprint)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     security.LegacyCookieName,
			Value:    res.LegacySessionToken,
			Path:     "/",
			HttpOnly: true,
			Secure:   !s.cfg.AllowLegacyHTTP,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   7 * 24 * 3600,
		})
		if !s.cfg.AllowLegacyHTTP {
			res.LegacySessionToken = ""
		}
		writeJSON(w, http.StatusOK, res)
		return
	}

	// Otherwise queue for explicit Loopback Admin confirmation.
	pending, err := s.pairing.AddPending(body.DeviceName, body.DeviceType, requested, body.ClientPubKey, body.Fingerprint)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.logger.Info("pairing request pending admin approval", "request_id", pending.ID, "device_name", pending.DeviceName)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":    "pending_approval",
		"requestId": pending.ID,
		"expiresAt": pending.ExpiresAt,
	})
}

func (s *Server) issueDevice(name, devType string, owner bool, scopes []domain.Scope, pubKey, fp string) (*security.PairResult, error) {
	devID, err := security.RandomHex(8)
	if err != nil {
		return nil, err
	}
	cred, err := security.RandomHex(32)
	if err != nil {
		return nil, err
	}
	norm, err := domain.NormalizeScopes(scopes)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	dev := domain.PairedDevice{
		ID:             "dev-" + devID,
		Name:           name,
		Type:           devType,
		Owner:          owner,
		Scopes:         norm,
		CredentialHash: security.HashToken(cred),
		ClientPubKey:   pubKey,
		Fingerprint:    fp,
		PairedAt:       now,
		LastSeenAt:     now,
	}
	if err := s.store.UpsertDevice(dev); err != nil {
		return nil, err
	}
	tokenTTL := 7 * 24 * time.Hour
	if s.cfg.AllowLegacyHTTP {
		tokenTTL = 24 * time.Hour
	}
	tok, err := s.signer.Sign(security.LegacyTokenPayload{
		DeviceID: dev.ID,
		Scopes:   norm,
		IssuedAt: now.Unix(),
		Exp:      now.Add(tokenTTL).Unix(),
	})
	if err != nil {
		return nil, err
	}
	s.logger.Info("device paired", "device_id", dev.ID, "owner", owner, "scopes", norm)
	return &security.PairResult{
		DeviceID:           dev.ID,
		Credential:         cred,
		LegacySessionToken: tok,
		Scopes:             norm,
		Owner:              owner,
		HostID:             s.identity.HostID,
		HostCertFP:         s.identity.CertFP,
	}, nil
}

func (s *Server) authenticateRequest(r *http.Request, allowQuery bool) (DeviceContext, bool) {
	raw := security.ExtractBearerOrCookie(r, allowQuery)
	if raw == "" {
		return DeviceContext{}, false
	}
	// 1. Check opaque revocable device credential hash.
	if dev, ok := s.store.AuthenticateCredential(raw); ok {
		return DeviceContext{Device: dev, Scopes: dev.Scopes}, true
	}
	// 2. Check HMAC-signed legacy session token (cross-checked against live device store for revocation/scope downgrades).
	if payload, err := s.signer.Verify(raw, time.Now()); err == nil {
		dev, ok := s.store.GetDevice(payload.DeviceID)
		if !ok || dev.Revoked {
			return DeviceContext{}, false
		}
		return DeviceContext{Device: dev, Scopes: dev.Scopes}, true
	}
	return DeviceContext{}, false
}

func (s *Server) verifyDisplayToken(tok string) bool {
	if tok == "" {
		return false
	}
	s.mu.RLock()
	want := s.displayTokenHash
	s.mu.RUnlock()
	if want == "" {
		return false
	}
	got := security.HashToken(tok)
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (s *Server) requireHUDOrDisplayToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.verifyDisplayToken(security.ExtractDisplayToken(r)) {
			next.ServeHTTP(w, r)
			return
		}
		dc, ok := s.authenticateRequest(r, true)
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication or valid display token required")
			return
		}
		if !dc.HasScope(domain.ScopeHUDView) {
			writeError(w, http.StatusForbidden, "missing required scope: hud:view")
			return
		}
		ctx := context.WithValue(r.Context(), deviceCtxKey, dc)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return s.requireAuthMode(false, next)
}

func (s *Server) requireAuthMode(allowQuery bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dc, ok := s.authenticateRequest(r, allowQuery)
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		ctx := context.WithValue(r.Context(), deviceCtxKey, dc)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requireScope(scope domain.Scope, next http.Handler) http.Handler {
	return s.requireScopeMode(scope, false, next)
}

func (s *Server) requireScopeQuery(scope domain.Scope, next http.Handler) http.Handler {
	return s.requireScopeMode(scope, true, next)
}

func (s *Server) requireScopeMode(scope domain.Scope, allowQuery bool, next http.Handler) http.Handler {
	return s.requireAuthMode(allowQuery, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dc, _ := DeviceFromRequest(r)
		if !dc.HasScope(scope) {
			writeError(w, http.StatusForbidden, fmt.Sprintf("missing required scope: %s", scope))
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func (s *Server) requireArmedScope(scope domain.Scope, allowQuery bool, next http.Handler) http.Handler {
	return s.requireScopeMode(scope, allowQuery, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dc, _ := DeviceFromRequest(r)
		armTok := r.Header.Get(security.ArmTokenHeader)
		if allowQuery && armTok == "" {
			armTok = r.URL.Query().Get("armToken")
		}
		// Single-use consume ensures an armToken cannot be replayed across requests or shells.
		if !s.arm.Consume(armTok, dc.Device.ID, scope) {
			writeError(w, http.StatusForbidden, fmt.Sprintf("action requires ARMED interlock for scope %s", scope))
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func (s *Server) handleArm(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	var body struct {
		Scope domain.Scope `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Scope == "" {
		writeError(w, http.StatusBadRequest, "scope is required")
		return
	}
	if !dc.HasScope(body.Scope) {
		writeError(w, http.StatusForbidden, fmt.Sprintf("device lacks scope %s", body.Scope))
		return
	}
	tok, exp, err := s.arm.Arm(dc.Device.ID, body.Scope)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"armToken": tok, "scope": body.Scope, "expiresAt": exp})
}

func (s *Server) handleLock(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	s.arm.Disarm(dc.Device.ID)
	writeJSON(w, http.StatusOK, map[string]any{"state": "LOCKED"})
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	if s.OnCapabilities != nil {
		writeJSON(w, http.StatusOK, s.OnCapabilities(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, domain.CapabilityManifest{
		HostID:           s.identity.HostID,
		Version:          s.cfg.Version,
		LegacyHTTPEnable: s.cfg.AllowLegacyHTTP,
		SafeMode:         s.cfg.SafeMode,
		Providers:        map[string]any{},
		HostState:        "active",
	})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(64 * 1024)
	defer conn.Close(websocket.StatusNormalClosure, "bye")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	sessID, _ := security.RandomHex(8)
	idleTimeout := IdleReadDeadline(s.cfg.PingInterval, s.cfg.PongTimeout)
	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())

	sess := s.hub.Register(sessID, dc.Device.ID, "ws", dc.Scopes, cancel)
	defer s.hub.Unregister(sessID)

	// Send initial welcome + deck snapshot.
	hello := Envelope{
		Type: "hello",
		TS:   time.Now().UnixMilli(),
		Payload: map[string]any{
			"deviceId":     dc.Device.ID,
			"scopes":       dc.Scopes,
			"pingInterval": int(s.cfg.PingInterval / time.Millisecond),
			"pongTimeout":  int(s.cfg.PongTimeout / time.Millisecond),
			"idleDeadline": int(idleTimeout / time.Millisecond),
		},
	}
	_ = writeWSJSON(ctx, conn, hello)

	// LIFO defer order guarantees cancel() -> wg.Wait() -> conn.Close().
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()

	// Keepalive ping loop enforcing idle read deadline = ping_interval + pong_timeout.
	wg.Add(1)
	go func() {
		defer wg.Done()
		pingTicker := time.NewTicker(s.cfg.PingInterval)
		defer pingTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-pingTicker.C:
				if time.Since(time.Unix(0, lastActivity.Load())) > idleTimeout {
					cancel()
					return
				}
				pingCtx, pingCancel := context.WithTimeout(ctx, s.cfg.PongTimeout)
				err := conn.Ping(pingCtx)
				pingCancel()
				if err != nil {
					if time.Since(time.Unix(0, lastActivity.Load())) > idleTimeout {
						cancel()
						return
					}
				} else {
					lastActivity.Store(time.Now().UnixNano())
				}
			}
		}
	}()

	// Writer goroutine draining hub outbound queue.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case env, ok := <-sess.send:
				if !ok {
					return
				}
				if err := writeWSJSON(ctx, conn, env); err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// Reader loop with strict idle deadline = ping_interval + pong_timeout.
	for {
		readCtx, readCancel := context.WithTimeout(ctx, idleTimeout)
		_, data, err := conn.Read(readCtx)
		readCancel()
		if err != nil {
			return
		}
		lastActivity.Store(time.Now().UnixNano())
		var req CommandRequest
		if err := json.Unmarshal(data, &req); err != nil {
			_ = writeWSJSON(ctx, conn, Envelope{Type: "error", TS: time.Now().UnixMilli(), Payload: map[string]string{"error": "invalid command JSON"}})
			continue
		}
		if req.Action == "ping" {
			_ = writeWSJSON(ctx, conn, Envelope{Type: "pong", ID: req.ID, TS: time.Now().UnixMilli()})
			continue
		}
		if s.OnCommand != nil {
			res, code, cmdErr := s.OnCommand(ctx, dc, req)
			if cmdErr != nil {
				_ = writeWSJSON(ctx, conn, Envelope{Type: "error", ID: req.ID, TS: time.Now().UnixMilli(), Payload: map[string]any{"code": code, "error": cmdErr.Error()}})
				continue
			}
			_ = writeWSJSON(ctx, conn, Envelope{Type: "cmd.ack", ID: req.ID, TS: time.Now().UnixMilli(), Payload: res})
		}
	}
}

func writeWSJSON(ctx context.Context, conn *websocket.Conn, env Envelope) error {
	wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return conn.Write(wCtx, websocket.MessageText, MarshalEnvelope(env))
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	sessID, _ := security.RandomHex(8)
	sess := s.hub.Register(sessID, dc.Device.ID, "sse", dc.Scopes, cancel)
	defer s.hub.Unregister(sessID)

	hello := Envelope{Type: "hello", TS: time.Now().UnixMilli(), Payload: map[string]any{"deviceId": dc.Device.ID, "scopes": dc.Scopes}}
	fmt.Fprintf(w, "event: cyberdeck\ndata: %s\n\n", MarshalEnvelope(hello))
	flusher.Flush()

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-keepalive.C:
			fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
		case env, ok := <-sess.send:
			if !ok {
				return
			}
			fmt.Fprintf(w, "event: cyberdeck\ndata: %s\n\n", MarshalEnvelope(env))
			flusher.Flush()
		}
	}
}

func (s *Server) handlePoll(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	timeoutMs, _ := strconv.Atoi(r.URL.Query().Get("timeout"))
	if timeoutMs < 0 {
		timeoutMs = 0
	}
	if timeoutMs > 15000 {
		timeoutMs = 15000
	}
	seq, events := s.hub.PollSince(r.Context(), since, dc.Scopes, time.Duration(timeoutMs)*time.Millisecond)
	if events == nil {
		events = []Envelope{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"seq": seq, "events": events})
}

func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	var req CommandRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid command JSON")
		return
	}
	if req.ArmToken == "" {
		req.ArmToken = r.Header.Get(security.ArmTokenHeader)
	}
	if s.OnCommand == nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "noop"})
		return
	}
	res, code, err := s.OnCommand(r.Context(), dc, req)
	if err != nil {
		if code == 0 {
			code = http.StatusBadRequest
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	WriteJSON(w, status, v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	WriteError(w, status, msg)
}

// projectDeckProfile returns a deep-copied Deck with responsive profile overrides applied
// without mutating the canonical stored Deck.
func projectDeckProfile(src domain.Deck, profile string) domain.Deck {
	if profile != "phone" && profile != "tablet" && profile != "desktop" {
		return src
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return src
	}
	var out domain.Deck
	if err := json.Unmarshal(raw, &out); err != nil {
		return src
	}
	apply := func(list []domain.MultiSpanWidget, cols, rows int) []domain.MultiSpanWidget {
		if cols < 1 {
			cols = 6
		}
		if rows < 1 {
			rows = 6
		}
		res := make([]domain.MultiSpanWidget, 0, len(list))
		for _, w := range list {
			if w.ProfileOverrides != nil {
				if ov, ok := w.ProfileOverrides[profile]; ok {
					if ov.Hidden {
						continue
					}
					w.Col = ov.Col
					w.Row = ov.Row
					w.ColSpan = ov.ColSpan
					w.RowSpan = ov.RowSpan
				}
			}
			if w.ColSpan < 1 {
				w.ColSpan = 1
			}
			if w.RowSpan < 1 {
				w.RowSpan = 1
			}
			if w.ColSpan > cols {
				w.ColSpan = cols
			}
			if w.RowSpan > rows {
				w.RowSpan = rows
			}
			if w.Col < 0 {
				w.Col = 0
			}
			if w.Row < 0 {
				w.Row = 0
			}
			if w.Col+w.ColSpan > cols {
				w.Col = cols - w.ColSpan
			}
			if w.Row+w.RowSpan > rows {
				w.Row = rows - w.RowSpan
			}
			res = append(res, w)
		}
		return res
	}
	out.StickyWidgets = apply(out.StickyWidgets, 6, 6)
	for i := range out.Pages {
		cols, rows := out.Pages[i].Columns, out.Pages[i].Rows
		if cols < 1 {
			cols = 6
		}
		if rows < 1 {
			rows = 6
		}
		out.Pages[i].Widgets = apply(out.Pages[i].Widgets, cols, rows)
	}
	return out
}
