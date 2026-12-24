package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/discovery"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/plugins"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/feeds"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/mirror"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/streamdeck"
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

// TemplateApplyResponse is returned by template merge/replace endpoints.
type TemplateApplyResponse struct {
	Deck       domain.Deck       `json:"deck"`
	Backup     *store.BackupInfo `json:"backup"`
	TemplateID string            `json:"templateId"`
	Mode       string            `json:"mode"`
}

// StreamDeckImportResponse is returned by Stream Deck Marketplace archive import endpoints.
type StreamDeckImportResponse struct {
	Deck   domain.Deck             `json:"deck"`
	Report streamdeck.ImportReport `json:"report"`
}

// DoctorCapability describes a single host provider capability in diagnostics reports.
type DoctorCapability struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Backend   string `json:"backend"`
	Detail    string `json:"detail,omitempty"`
}

// DoctorReport summarizes host diagnostics for CLI --doctor, /admin/v1/doctor, and /api/v1/ops/doctor.
type DoctorReport struct {
	Version           string             `json:"version"`
	OS                string             `json:"os"`
	Arch              string             `json:"arch"`
	ConfigDir         string             `json:"configDir,omitempty"`
	SafeMode          bool               `json:"safeMode"`
	LegacyHTTPEnabled bool               `json:"legacyHttpEnabled"`
	LANIPs            []string           `json:"lanIPs"`
	TailscaleIPs      []string           `json:"tailscaleIPs"`
	Capabilities      []DoctorCapability `json:"capabilities"`
	GeneratedAt       time.Time          `json:"generatedAt"`
}

// Server owns the isolated Loopback Admin and Public Network HTTP servers.
type Server struct {
	cfg      Config
	logger   *slog.Logger
	store    *store.Store
	metrics  *store.MetricStore
	escrow   *store.SecretEscrow
	identity *security.Identity
	secret   *security.LaunchSecret
	signer   *security.HMACSigner
	pairing  *security.PairManager
	arm      *security.ArmManager
	hub      *Hub
	firmware *FirmwareStore
	logRing  *security.LogRing

	adminMux  *http.ServeMux
	publicMux *http.ServeMux
	adminSrv  *http.Server
	publicSrv *http.Server

	adminListenAddr  string
	publicListenAddr string
	mu               sync.RWMutex
	pairMu           sync.Mutex
	idem             *idempotencyStore
	onboarding       *OnboardingManager
	shares           *shareStore
	satellites       *SatelliteRegistry
	displayTokenHash string
	paused           bool
	autoApproveQR    bool

	// Runtime extension hooks wired during daemon startup in cmd/cyberdeck.
	OnCommand                 func(ctx context.Context, dev DeviceContext, req CommandRequest) (any, int, error)
	OnCapabilities            func(ctx context.Context) domain.CapabilityManifest
	OnTelemetry               func(ctx context.Context) domain.TelemetrySnapshot
	OnListPlugins             func() any
	OnTogglePlugin            func(id string, enabled bool) error
	OnListPluginKeys          func() []plugins.TrustedKey
	OnAddPluginKey            func(label, publicKey string) (plugins.TrustedKey, error)
	OnRemovePluginKey         func(keyID string) error
	OnListApproval            func() any
	OnHostState               func() string
	OnMirrorFrame             func(ctx context.Context, maxW, quality int) ([]byte, error)
	OnMirrorDisplays          func() []string
	OnMirrorStream            func(w http.ResponseWriter, r *http.Request)
	OnMirrorOffer             func(ctx context.Context, req mirror.WebRTCOfferRequest) (mirror.WebRTCAnswerResponse, error)
	OnPTY                     func(w http.ResponseWriter, r *http.Request, dev DeviceContext)
	OnFilesList               func(w http.ResponseWriter, r *http.Request)
	OnFilesUpload             func(w http.ResponseWriter, r *http.Request)
	OnFilesGet                func(w http.ResponseWriter, r *http.Request, name string)
	OnRenderPNG               func(w http.ResponseWriter, r *http.Request)
	OnDisplayJSON             func(w http.ResponseWriter, r *http.Request)
	OnListTemplates           func() []domain.StarterTemplate
	OnApplyTemplate           func(ctx context.Context, templateID, mode string, confirmOverwrite, backupFirst bool, ifMatch string) (TemplateApplyResponse, int, error)
	OnListAudioProfiles       func(deviceID string) ([]domain.AudioRoutingProfile, string)
	OnSaveAudioProfile        func(ctx context.Context, id, name, clientID string, explicit *domain.AudioRoutingProfile) (domain.AudioRoutingProfile, int, error)
	OnApplyAudioProfile       func(ctx context.Context, deviceID, profileID string) (any, int, error)
	OnDeleteAudioProfile      func(ctx context.Context, id string) (int, error)
	OnListStreamDeckDevices   func() ([]streamdeck.DeviceInfo, providers.CapabilityInfo)
	OnSetStreamDeckBrightness func(devicePath string, brightness int) error
	OnImportStreamDeck        func(ctx context.Context, archiveBytes []byte, mode string, confirmOverwrite bool, ifMatch string) (StreamDeckImportResponse, int, error)
	OnIconsDir                func() string
	OnDeckUpdated             func(deck domain.Deck)
	OnWebStatic               http.Handler

	OnSummary          func(ctx context.Context) map[string]any
	OnSetBeacon        func(status domain.BeaconStatus) (domain.BeaconStatus, error)
	OnAudioPeak        func(ctx context.Context) (providers.AudioPeak, error)
	OnAgentBudget      func(ctx context.Context) (domain.DailyAgentBudget, error)
	OnGitStatus        func(ctx context.Context, widgetID string) (feeds.GitStatus, error)
	OnCalendarNext     func() (*domain.CalendarEvent, bool, domain.FocusState)
	OnFocusAction      func(ctx context.Context, action string, params map[string]any) (domain.FocusState, error)
	OnSyncIntegrations func(ctx context.Context)
	OnRefreshCalendar  func(ctx context.Context) error
	OnInjectInput      func(ctx context.Context, text string) error
	OnOpenShareFile    func(name string) (string, error)
	OnDoctor           func(ctx context.Context) DoctorReport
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
		onboarding:    NewOnboardingManager(),
		shares:        newShareStore(),
		satellites:    newSatelliteRegistry(),
		adminMux:      http.NewServeMux(),
		publicMux:     http.NewServeMux(),
		autoApproveQR: true,
	}
	if rawHash, err := os.ReadFile(filepath.Join(st.Dir(), "display.hash")); err == nil {
		s.displayTokenHash = strings.TrimSpace(string(rawHash))
	}
	s.registerAdminRoutes()
	s.registerAdminExtRoutes()
	s.registerPublicRoutes()
	s.registerPublicExtRoutes()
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

// SetFirmwareStore attaches a local TRMNL OTA FirmwareStore to the server.
func (s *Server) SetFirmwareStore(fw *FirmwareStore) {
	s.mu.Lock()
	s.firmware = fw
	s.mu.Unlock()
}

// FirmwareStore returns the configured FirmwareStore, if any.
func (s *Server) FirmwareStore() *FirmwareStore {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.firmware
}

// SetLogRing attaches a bounded redacted audit LogRing to the server.
func (s *Server) SetLogRing(ring *security.LogRing) {
	s.mu.Lock()
	s.logRing = ring
	s.mu.Unlock()
}

// LogRing returns the configured LogRing, if any.
func (s *Server) LogRing() *security.LogRing {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.logRing
}

// IPStrings formats non-nil net.IP entries into a non-nil string slice.
func IPStrings(ips []net.IP) []string {
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		if ip != nil {
			out = append(out, ip.String())
		}
	}
	return out
}

// NormalizeDoctorReport fills runtime defaults and replaces nil slices with empty slices.
func NormalizeDoctorReport(rep DoctorReport) DoctorReport {
	if rep.OS == "" {
		rep.OS = runtime.GOOS
	}
	if rep.Arch == "" {
		rep.Arch = runtime.GOARCH
	}
	if rep.GeneratedAt.IsZero() {
		rep.GeneratedAt = time.Now().UTC()
	}
	if rep.LANIPs == nil {
		rep.LANIPs = []string{}
	}
	if rep.TailscaleIPs == nil {
		rep.TailscaleIPs = []string{}
	}
	if rep.Capabilities == nil {
		rep.Capabilities = []DoctorCapability{}
	}
	return rep
}

func (s *Server) buildDoctorReport(ctx context.Context, includeConfigDir bool) DoctorReport {
	var rep DoctorReport
	if s.OnDoctor != nil {
		rep = s.OnDoctor(ctx)
	} else {
		netInfo := discovery.DetectNetworks()
		var caps []DoctorCapability
		if s.OnCapabilities != nil {
			manifest := s.OnCapabilities(ctx)
			keys := make([]string, 0, len(manifest.Providers))
			for k := range manifest.Providers {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			caps = make([]DoctorCapability, 0, len(keys))
			for _, k := range keys {
				dc := DoctorCapability{Name: k}
				switch v := manifest.Providers[k].(type) {
				case providers.CapabilityInfo:
					dc.Available = v.Available
					dc.Backend = v.Backend
					dc.Detail = v.Detail
				case *providers.CapabilityInfo:
					if v != nil {
						dc.Available = v.Available
						dc.Backend = v.Backend
						dc.Detail = v.Detail
					}
				case map[string]any:
					if av, ok := v["available"].(bool); ok {
						dc.Available = av
					}
					if b, ok := v["backend"].(string); ok {
						dc.Backend = b
					}
					if d, ok := v["detail"].(string); ok {
						dc.Detail = d
					}
				}
				caps = append(caps, dc)
			}
		}
		rep = DoctorReport{
			Version:           s.cfg.Version,
			ConfigDir:         s.store.Dir(),
			SafeMode:          s.cfg.SafeMode,
			LegacyHTTPEnabled: s.cfg.AllowLegacyHTTP,
			LANIPs:            IPStrings(netInfo.LANIPs),
			TailscaleIPs:      IPStrings(netInfo.TailscaleIPs),
			Capabilities:      caps,
		}
	}
	rep = NormalizeDoctorReport(rep)
	if !includeConfigDir {
		stateDir := strings.TrimSpace(s.store.Dir())
		rep.ConfigDir = ""
		for i := range rep.Capabilities {
			if stateDir != "" && strings.Contains(rep.Capabilities[i].Detail, stateDir) {
				rep.Capabilities[i].Detail = strings.ReplaceAll(rep.Capabilities[i].Detail, stateDir, "<state-dir>")
			}
		}
	}
	return rep
}

func (s *Server) iconsBaseDir() string {
	if s.OnIconsDir != nil {
		if dir := strings.TrimSpace(s.OnIconsDir()); dir != "" {
			return dir
		}
	}
	return filepath.Join(s.store.Dir(), "icons")
}

// IconsSandbox returns a traversal-safe SandboxDir for <stateDir>/icons/<pack>.
func (s *Server) IconsSandbox(pack string) (fsutil.SandboxDir, error) {
	cleanPack, err := fsutil.SanitizeName(strings.TrimSpace(pack), 120)
	if err != nil {
		return fsutil.SandboxDir{}, err
	}
	return fsutil.NewSandboxDir(filepath.Join(s.iconsBaseDir(), cleanPack)), nil
}

// ConsumeArmToken exposes interlock consume/verify hooks for high-risk engine actions.
func (s *Server) ConsumeArmToken(token, deviceID string, scope domain.Scope) bool {
	return s.arm.Consume(token, deviceID, scope)
}

const (
	publicCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self' ws: wss:; font-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
	adminCSP  = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
)

func securityHeaders(csp string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "geolocation=(), camera=(), microphone=(), payment=(), usb=()")
		if csp != "" {
			w.Header().Set("Content-Security-Policy", csp)
		}
		next.ServeHTTP(w, r)
	})
}

// Start binds both isolated listeners and begins serving until Shutdown.
func isStreamingOrUploadRoute(path string) bool {
	switch path {
	case "/api/v1/ws",
		"/api/v1/events",
		"/api/v1/poll",
		"/api/v1/mirror/stream",
		"/api/v1/pty/ws",
		"/api/v1/files/upload",
		"/api/v1/deck/import/streamdeck",
		"/admin/v1/firmware/upload",
		"/admin/v1/streamdeck/import":
		return true
	default:
		return false
	}
}

func nonStreamingDeadlines(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isStreamingOrUploadRoute(r.URL.Path) {
			rc := http.NewResponseController(w)
			now := time.Now()
			_ = rc.SetReadDeadline(now.Add(15 * time.Second))
			_ = rc.SetWriteDeadline(now.Add(30 * time.Second))
		}
		next.ServeHTTP(w, r)
	})
}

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
		Handler:           securityHeaders(adminCSP, nonStreamingDeadlines(s.onboarding.Middleware(s.secret.Middleware)(s.adminMux))),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	s.publicSrv = &http.Server{
		Handler:           securityHeaders(publicCSP, nonStreamingDeadlines(s.publicMux)),
		BaseContext:       func(net.Listener) context.Context { return ctx },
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
