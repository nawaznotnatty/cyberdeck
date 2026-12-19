package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cyberdeck/internal/engine"
	"cyberdeck/internal/infra/discovery"
	"cyberdeck/internal/infra/security"
	"cyberdeck/internal/infra/store"
	"cyberdeck/internal/mcp"
	"cyberdeck/internal/plugins"
	"cyberdeck/internal/render"
	"cyberdeck/internal/transport"
	"cyberdeck/internal/ui/legacy"
	"cyberdeck/internal/ui/modern"
)

// Version and BuildDate are overridable at link time with
// -ldflags "-X main.Version=... -X main.BuildDate=...".
var (
	Version   = "0.1.0-dev"
	BuildDate = "dev"
)

var (
	safeFlag            = flag.Bool("safe", false, "Run in safe mode: third-party plugins disabled and armed-class actions denied (runtime only, not persisted)")
	headlessFlag        = flag.Bool("headless", false, "Run in headless mode without local browser or UI window")
	doctorFlag          = flag.Bool("doctor", false, "Run diagnostic health checks and verify system compatibility")
	listPluginsFlag     = flag.Bool("list-plugins", false, "List discovered plugins and their registered capability scopes")
	versionFlag         = flag.Bool("version", false, "Print Cyberdeck version and build information")
	configFlag          = flag.String("config", "", "Path to cyberdeck.json configuration file")
	bindPublicFlag      = flag.String("bind-public", "", "public network listener address (LAN/Tailscale/ADB)")
	bindAdminFlag       = flag.String("bind-admin", "", "loopback admin listener address")
	allowLegacyHTTPFlag = flag.Bool("allow-legacy-http", false, "Allow plaintext HTTP on public listener (explicit opt-out)")
	allowRootFlag       = flag.Bool("allow-root", false, "Allow execution as root/superuser (Linux/Unix only)")
)

type configOverride struct {
	DeckName   *string `json:"deck_name"`
	SafeMode   *bool   `json:"safe_mode"`
	PublicBind *string `json:"public_bind"`
	AdminBind  *string `json:"admin_bind"`
}

type doctorCheck struct {
	Name   string
	OK     bool
	Detail string
}

type pluginInfo struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Scopes  []string `json:"scopes"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cyberdeck:", err)
		os.Exit(1)
	}
}

func run() error {
	flag.Parse()

	// Invariant 8: Refuse direct root execution on Unix/Linux without explicit flag.
	if err := verifyExecutionPrivileges(*allowRootFlag); err != nil {
		return err
	}

	if *versionFlag {
		fmt.Printf("cyberdeck %s (built %s, %s/%s, pure Go)\n", Version, BuildDate, runtime.GOOS, runtime.GOARCH)
		return nil
	}

	dir, err := store.DefaultDir()
	if err != nil {
		return fmt.Errorf("resolve default state dir: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create state directory %s: %w", dir, err)
	}

	st, err := store.Open(dir)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}

	if *configFlag != "" {
		if err := applyConfigFile(*configFlag, st); err != nil {
			return err
		}
	}

	cfg := st.Config()
	if *safeFlag {
		// Runtime-only mode: applied in memory, never persisted as a side
		// effect of a CLI invocation. Persistent safe mode goes through the
		// --config file (safe_mode key).
		cfg.SafeMode = true
	}

	pubBind, adminBind := resolveBinds(*bindPublicFlag, *bindAdminFlag, cfg)
	cfg.PublicBind, cfg.AdminBind = pubBind, adminBind

	if *doctorFlag {
		checks := runDoctorChecks(dir, cfg)
		failed := 0
		for _, c := range checks {
			status := "[OK]"
			if !c.OK {
				status = "[FAIL]"
				failed++
			}
			fmt.Printf("%s %s: %s\n", status, c.Name, c.Detail)
		}
		if failed > 0 {
			return fmt.Errorf("%d doctor check(s) failed", failed)
		}
		return nil
	}

	if *listPluginsFlag {
		plugins, err := loadPlugins(dir)
		if err != nil {
			return err
		}
		if len(plugins) == 0 {
			fmt.Println("no plugins installed")
			return nil
		}
		for _, p := range plugins {
			scopesStr := strings.Join(p.Scopes, " ")
			if scopesStr != "" {
				fmt.Printf("%s %s %s\n", p.Name, p.Version, scopesStr)
			} else {
				fmt.Printf("%s %s\n", p.Name, p.Version)
			}
		}
		return nil
	}

	identity, err := security.LoadOrCreateIdentity(dir)
	if err != nil {
		return fmt.Errorf("load or create identity: %w", err)
	}

	launchSecret, secretPath, err := security.SaveLaunchSecret(dir)
	if err != nil {
		return fmt.Errorf("generate launch secret: %w", err)
	}

	redactor := security.NewRedactor()
	redactor.AddSecret(launchSecret)
	logger := slog.New(security.NewRedactingHandler(slog.NewTextHandler(os.Stderr, nil), redactor))

	sessions, err := security.NewSessionManager(st)
	if err != nil {
		return fmt.Errorf("initialize session manager: %w", err)
	}
	sessions.AllowCookieAuth = *allowLegacyHTTPFlag
	pairing := security.NewPairingManager(st)

	if err := requireLoopbackAdminBind(adminBind); err != nil {
		return err
	}

	safeMode := *safeFlag || cfg.SafeMode
	eng := engine.NewEngine(st)
	plugMgr := plugins.NewManager(dir, safeMode)
	if err := plugMgr.Discover(); err != nil {
		logger.Warn("failed to discover plugins", "err", err)
	}
	plugIPC := plugins.NewPluginIPC(nil)
	plugIPC.SetSafeMode(safeMode)

	provReg := newPlatformProviders()
	actionDisp := &providerActionDispatcher{ops: provReg.Ops}
	eng.SetActionDispatcher(actionDisp)
	mcpSrv := mcp.NewServer(mcp.Config{
		Store:      st,
		Providers:  provReg,
		Dispatcher: actionDisp,
		SafeMode:   safeMode,
	})

	displayMgr := render.NewDisplayManager()
	ss := transport.NewServerSet(transport.ServerConfig{
		Store:        st,
		Sessions:     sessions,
		Pairing:      pairing,
		Providers:    provReg,
		LaunchSecret: launchSecret,
		Logger:       logger,
		SafeMode:     safeMode,
		Plugins:      plugMgr,
		PluginIPC:    plugIPC,
		MCP:          mcpSrv,
		ModernUI:     modern.Handler(),
		LegacyUI:     legacy.Handler(),
		Displays:     displayMgr,
	})
	mcpSrv.SetHub(ss.Hub)

	adminSrv := &http.Server{
		Addr:              adminBind,
		Handler:           ss.AdminHandler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	publicSrv := &http.Server{
		Addr:              pubBind,
		Handler:           ss.PublicHandler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	if !*allowLegacyHTTPFlag {
		publicSrv.TLSConfig = &tls.Config{
			Certificates: []tls.Certificate{identity.TLSCertificate()},
			MinVersion:   tls.VersionTLS12,
		}
	}

	endpointIP, publicPort, err := detectEndpoint(pubBind)
	if err != nil {
		logger.Warn("could not determine endpoint for discovery", "err", err)
	}

	var endpointURL string
	scheme := "https"
	if *allowLegacyHTTPFlag {
		scheme = "http"
	}
	if endpointIP != nil {
		endpointURL = fmt.Sprintf("%s://%s:%d", scheme, endpointIP.String(), publicPort)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var mdnsSvc *discovery.MDNSService
	if publicPort > 0 {
		mCfg := discovery.MDNSConfig{
			HostInfo: discovery.HostInfo{
				HostID:      identity.HostID(),
				Port:        publicPort,
				Fingerprint: identity.Fingerprint(),
				Version:     Version,
				Tiers:       discovery.DefaultTiers,
			},
			Instance: cfg.DeckName,
			HostName: sanitizeHostName(cfg.DeckName),
			IPs:      discovery.EligibleLANIPs(),
			LANOnly:  true,
		}
		mdnsSvc, err = discovery.StartMDNS(mCfg)
		if err != nil {
			logger.Warn("failed to start mDNS advertiser", "err", err)
		}
	}

	var beaconAdv *discovery.BeaconAdvertiser
	if publicPort > 0 {
		bCfg := discovery.BeaconConfig{
			Port:          8445,
			BroadcastAddr: "255.255.255.255:8445",
			Interval:      5 * time.Second,
			HostID:        identity.HostID(),
			PublicPort:    publicPort,
			Fingerprint:   identity.Fingerprint(),
		}
		beaconAdv, err = discovery.StartBeacon(ctx, bCfg)
		if err != nil {
			logger.Warn("failed to start UDP beacon", "err", err)
		}
	}

	shortFingerprint := identity.Fingerprint()
	if len(shortFingerprint) > 16 {
		shortFingerprint = shortFingerprint[:16]
	}

	if *headlessFlag {
		logger.Info("cyberdeck started",
			"public_bind", pubBind,
			"admin_bind", adminBind,
			"host_id", identity.HostID(),
		)
	} else {
		fmt.Fprintf(os.Stderr, "=== Cyberdeck Host ===\n")
		fmt.Fprintf(os.Stderr, "Deck Name:     %s\n", cfg.DeckName)
		fmt.Fprintf(os.Stderr, "Host ID:       %s\n", identity.HostID())
		fmt.Fprintf(os.Stderr, "Fingerprint:   %s...\n", shortFingerprint)
		fmt.Fprintf(os.Stderr, "Public URL:    %s (bind: %s)\n", endpointURL, pubBind)
		fmt.Fprintf(os.Stderr, "Admin URL:     http://%s\n", adminBind)
		fmt.Fprintf(os.Stderr, "Launch Secret: %s\n", secretPath)
		if endpointURL != "" {
			qr, err := discovery.GeneratePairingQRASCII(endpointURL, identity.HostID(), identity.Fingerprint())
			if err == nil {
				fmt.Fprintln(os.Stderr, "\nPairing QR Code:")
				fmt.Fprintln(os.Stderr, qr)
			} else {
				logger.Warn("failed to render pairing QR", "err", err)
			}
			fmt.Fprintf(os.Stderr, "Pairing URI: %s\n\n", discovery.BuildPairingURI(endpointURL, identity.HostID(), identity.Fingerprint()))
		}
	}

	errCh := make(chan error, 2)
	go func() {
		if *allowLegacyHTTPFlag {
			if err := publicSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("public listener: %w", err)
			}
		} else {
			if err := publicSrv.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("public TLS listener: %w", err)
			}
		}
	}()

	go func() {
		if err := adminSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("admin listener: %w", err)
		}
	}()

	var serveErr error
	select {
	case <-ctx.Done():
		logger.Info("shutting down servers...")
	case err := <-errCh:
		serveErr = err
		logger.Error("server error", "err", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := adminSrv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("admin server shutdown error", "err", err)
	}
	if err := publicSrv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("public server shutdown error", "err", err)
	}

	ss.Close()
	eng.Close()

	if mdnsSvc != nil {
		if err := mdnsSvc.Shutdown(); err != nil {
			logger.Warn("mdns shutdown error", "err", err)
		}
	}
	if beaconAdv != nil {
		if err := beaconAdv.Stop(); err != nil {
			logger.Warn("beacon stop error", "err", err)
		}
	}

	return serveErr
}

func resolveBinds(cliPublic, cliAdmin string, cfg store.Config) (public, admin string) {
	def := store.DefaultConfig()

	if cliPublic != "" {
		public = cliPublic
	} else if cfg.PublicBind != "" {
		public = cfg.PublicBind
	} else {
		public = def.PublicBind
	}

	if cliAdmin != "" {
		admin = cliAdmin
	} else if cfg.AdminBind != "" {
		admin = cfg.AdminBind
	} else {
		admin = def.AdminBind
	}

	return public, admin
}

func requireLoopbackAdminBind(admin string) error {
	host, _, err := net.SplitHostPort(admin)
	if err != nil {
		return fmt.Errorf("invalid admin bind address %q: %w", admin, err)
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("admin bind %q must be loopback (127.0.0.1, ::1, or localhost)", admin)
}

func applyConfigFile(path string, st *store.Store) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config file %s: %w", path, err)
	}
	var override configOverride
	if err := json.Unmarshal(data, &override); err != nil {
		return fmt.Errorf("decode config file %s: %w", path, err)
	}
	return st.UpdateConfig(func(c *store.Config) error {
		if override.DeckName != nil {
			c.DeckName = *override.DeckName
		}
		if override.SafeMode != nil {
			c.SafeMode = *override.SafeMode
		}
		if override.PublicBind != nil {
			c.PublicBind = *override.PublicBind
		}
		if override.AdminBind != nil {
			c.AdminBind = *override.AdminBind
		}
		return nil
	})
}

func sanitizeHostName(name string) string {
	reg := regexp.MustCompile(`[^a-zA-Z0-9-]+`)
	cleaned := reg.ReplaceAllString(name, "-")
	cleaned = strings.Trim(cleaned, "-")
	cleaned = strings.ToLower(cleaned)
	if cleaned == "" {
		cleaned = "cyberdeck"
	}
	return cleaned
}

func detectEndpoint(pubBind string) (net.IP, int, error) {
	_, portStr, err := net.SplitHostPort(pubBind)
	if err != nil {
		return nil, 0, fmt.Errorf("split host port: %w", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, 0, fmt.Errorf("parse port: %w", err)
	}

	tsIPs, _ := discovery.DetectTailscaleIPs()
	if len(tsIPs) > 0 {
		return tsIPs[0], port, nil
	}

	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip != nil && !ip.IsLoopback() && ip.To4() != nil {
				return ip, port, nil
			}
		}
	}

	return nil, port, errors.New("no non-loopback IP address detected")
}

func loadPlugins(dir string) ([]pluginInfo, error) {
	pluginsDir := filepath.Join(dir, "plugins")
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read plugins dir: %w", err)
	}

	var plugins []pluginInfo
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		manifestPath := filepath.Join(pluginsDir, entry.Name(), "manifest.json")
		data, err := os.ReadFile(manifestPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("read plugin manifest %s: %w", manifestPath, err)
		}
		var p pluginInfo
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("decode plugin manifest %s: %w", manifestPath, err)
		}
		plugins = append(plugins, p)
	}

	sort.Slice(plugins, func(i, j int) bool {
		return plugins[i].Name < plugins[j].Name
	})

	return plugins, nil
}

func runDoctorChecks(dir string, cfg store.Config) []doctorCheck {
	var checks []doctorCheck

	// (a) public + admin bind ports bindable
	pubListener, pubErr := net.Listen("tcp", cfg.PublicBind)
	if pubErr != nil {
		checks = append(checks, doctorCheck{
			Name:   "Public Bind Port",
			OK:     false,
			Detail: fmt.Sprintf("failed to bind %s: %v", cfg.PublicBind, pubErr),
		})
	} else {
		_ = pubListener.Close()
		checks = append(checks, doctorCheck{
			Name:   "Public Bind Port",
			OK:     true,
			Detail: fmt.Sprintf("successfully bound %s", cfg.PublicBind),
		})
	}

	adminErr := requireLoopbackAdminBind(cfg.AdminBind)
	if adminErr != nil {
		checks = append(checks, doctorCheck{
			Name:   "Admin Bind Port",
			OK:     false,
			Detail: adminErr.Error(),
		})
	} else {
		admListener, err := net.Listen("tcp", cfg.AdminBind)
		if err != nil {
			checks = append(checks, doctorCheck{
				Name:   "Admin Bind Port",
				OK:     false,
				Detail: fmt.Sprintf("failed to bind %s: %v", cfg.AdminBind, err),
			})
		} else {
			_ = admListener.Close()
			checks = append(checks, doctorCheck{
				Name:   "Admin Bind Port",
				OK:     true,
				Detail: fmt.Sprintf("successfully bound %s (loopback verified)", cfg.AdminBind),
			})
		}
	}

	// (b) Tailscale IP presence via DetectTailscaleIPs (informational)
	tsIPs, tsErr := discovery.DetectTailscaleIPs()
	if tsErr != nil {
		checks = append(checks, doctorCheck{
			Name:   "Tailscale Interface",
			OK:     false,
			Detail: fmt.Sprintf("error detecting Tailscale: %v", tsErr),
		})
	} else if len(tsIPs) > 0 {
		checks = append(checks, doctorCheck{
			Name:   "Tailscale Interface",
			OK:     true,
			Detail: fmt.Sprintf("detected %d Tailscale address(es): %v", len(tsIPs), tsIPs),
		})
	} else {
		checks = append(checks, doctorCheck{
			Name:   "Tailscale Interface",
			OK:     true,
			Detail: "no Tailscale interface found (optional for LAN/standalone operation)",
		})
	}

	// (c) mDNS-capable interfaces: count interfaces that are Up AND multicast-capable, OK if >= 1
	mcount := 0
	ifaces, ifErr := net.Interfaces()
	if ifErr == nil {
		for i := range ifaces {
			if ifaces[i].Flags&net.FlagUp != 0 && ifaces[i].Flags&net.FlagMulticast != 0 {
				mcount++
			}
		}
	}
	if ifErr != nil {
		checks = append(checks, doctorCheck{
			Name:   "Multicast / mDNS",
			OK:     false,
			Detail: fmt.Sprintf("failed to enumerate interfaces: %v", ifErr),
		})
	} else if mcount >= 1 {
		checks = append(checks, doctorCheck{
			Name:   "Multicast / mDNS",
			OK:     true,
			Detail: fmt.Sprintf("%d multicast-capable network interface(s) available", mcount),
		})
	} else {
		checks = append(checks, doctorCheck{
			Name:   "Multicast / mDNS",
			OK:     false,
			Detail: "no active multicast-capable network interface detected",
		})
	}

	// (d) state dir mode == 0700
	dirInfo, statErr := os.Stat(dir)
	if statErr != nil {
		checks = append(checks, doctorCheck{
			Name:   "State Directory Permissions",
			OK:     false,
			Detail: fmt.Sprintf("cannot stat %s: %v", dir, statErr),
		})
	} else {
		perm := dirInfo.Mode().Perm()
		if perm != 0o700 && runtime.GOOS != "windows" {
			checks = append(checks, doctorCheck{
				Name:   "State Directory Permissions",
				OK:     false,
				Detail: fmt.Sprintf("%s has permissions %04o, expected 0700", dir, perm),
			})
		} else {
			checks = append(checks, doctorCheck{
				Name:   "State Directory Permissions",
				OK:     true,
				Detail: fmt.Sprintf("%s permissions verified (%04o)", dir, perm),
			})
		}
	}

	// (e) identity loadable via LoadOrCreateIdentity(dir); runs before the
	// secret-file checks so a fresh directory self-creates host.key first.
	id, idErr := security.LoadOrCreateIdentity(dir)
	if idErr != nil {
		checks = append(checks, doctorCheck{
			Name:   "Host Identity",
			OK:     false,
			Detail: fmt.Sprintf("failed to load host identity: %v", idErr),
		})
	} else {
		fp := id.Fingerprint()
		if len(fp) > 16 {
			fp = fp[:16]
		}
		checks = append(checks, doctorCheck{
			Name:   "Host Identity",
			OK:     true,
			Detail: fmt.Sprintf("loaded identity %s (fingerprint: %s...)", id.HostID(), fp),
		})
	}

	// (f) launch secret: absence is expected on a fresh install (it is
	// regenerated on every daemon start); a present file must be owner-only.
	launchSecretPath := filepath.Join(dir, security.LaunchSecretFileName)
	lsInfo, lsErr := os.Stat(launchSecretPath)
	switch {
	case lsErr != nil && errors.Is(lsErr, fs.ErrNotExist):
		checks = append(checks, doctorCheck{
			Name:   fmt.Sprintf("Secret File Permissions (%s)", security.LaunchSecretFileName),
			OK:     true,
			Detail: "not yet created (generated on daemon start)",
		})
	case lsErr != nil:
		checks = append(checks, doctorCheck{
			Name:   fmt.Sprintf("Secret File Permissions (%s)", security.LaunchSecretFileName),
			OK:     false,
			Detail: fmt.Sprintf("missing or unreadable %s: %v", security.LaunchSecretFileName, lsErr),
		})
	default:
		perm := lsInfo.Mode().Perm()
		if perm&0o077 != 0 && runtime.GOOS != "windows" {
			checks = append(checks, doctorCheck{
				Name:   fmt.Sprintf("Secret File Permissions (%s)", security.LaunchSecretFileName),
				OK:     false,
				Detail: fmt.Sprintf("%s has permissions %04o, expected owner-only 0600", security.LaunchSecretFileName, perm),
			})
		} else {
			checks = append(checks, doctorCheck{
				Name:   fmt.Sprintf("Secret File Permissions (%s)", security.LaunchSecretFileName),
				OK:     true,
				Detail: fmt.Sprintf("%s permissions verified (%04o)", security.LaunchSecretFileName, perm),
			})
		}
	}

	// (g) host key must exist and be owner-only.
	hostKeyPath := filepath.Join(dir, "host.key")
	hkInfo, hkErr := os.Stat(hostKeyPath)
	if hkErr != nil {
		checks = append(checks, doctorCheck{
			Name:   "Secret File Permissions (host.key)",
			OK:     false,
			Detail: fmt.Sprintf("missing or unreadable host.key: %v", hkErr),
		})
	} else {
		perm := hkInfo.Mode().Perm()
		if perm != 0o600 && runtime.GOOS != "windows" {
			checks = append(checks, doctorCheck{
				Name:   "Secret File Permissions (host.key)",
				OK:     false,
				Detail: fmt.Sprintf("host.key has permissions %04o, expected 0600", perm),
			})
		} else {
			checks = append(checks, doctorCheck{
				Name:   "Secret File Permissions (host.key)",
				OK:     true,
				Detail: fmt.Sprintf("host.key permissions verified (%04o)", perm),
			})
		}
	}

	// (h) OS display: WAYLAND_DISPLAY or DISPLAY env non-empty (OK) else fail on linux
	if runtime.GOOS == "linux" {
		wayland := os.Getenv("WAYLAND_DISPLAY")
		x11 := os.Getenv("DISPLAY")
		if wayland != "" {
			checks = append(checks, doctorCheck{
				Name:   "Display Server",
				OK:     true,
				Detail: fmt.Sprintf("Wayland compositor detected (%s)", wayland),
			})
		} else if x11 != "" {
			checks = append(checks, doctorCheck{
				Name:   "Display Server",
				OK:     true,
				Detail: fmt.Sprintf("X11 display server detected (%s)", x11),
			})
		} else {
			checks = append(checks, doctorCheck{
				Name:   "Display Server",
				OK:     false,
				Detail: "no display server detected (WAYLAND_DISPLAY and DISPLAY are both unset)",
			})
		}
	} else {
		checks = append(checks, doctorCheck{
			Name:   "Display Server",
			OK:     true,
			Detail: fmt.Sprintf("native window management supported on %s", runtime.GOOS),
		})
	}

	// (i) Platform provider compliance checks (ADR 0006)
	checks = append(checks, platformDoctorChecks()...)

	return checks
}
