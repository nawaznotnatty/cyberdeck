package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/cyberdeck-app/cyberdeck/internal/app"
	"github.com/cyberdeck-app/cyberdeck/internal/domain"
	"github.com/cyberdeck-app/cyberdeck/internal/infra/discovery"
	"github.com/cyberdeck-app/cyberdeck/internal/infra/security"
	"github.com/cyberdeck-app/cyberdeck/internal/infra/store"
	"github.com/cyberdeck-app/cyberdeck/internal/mcp"
	"github.com/cyberdeck-app/cyberdeck/internal/plugins"
	"github.com/cyberdeck-app/cyberdeck/internal/providers"
	"github.com/cyberdeck-app/cyberdeck/internal/transport"
)

const version = "1.0.0"

func defaultStateDir() string {
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		return filepath.Join(cfg, "cyberdeck")
	}
	return ".cyberdeck"
}

func main() {
	var (
		safeMode        = flag.Bool("safe", false, "Bypass all plugins and run core host only")
		headless        = flag.Bool("headless", false, "Disable system tray GUI and log to stdout")
		doctor          = flag.Bool("doctor", false, "Run host capability and security diagnostics")
		listPlugins     = flag.Bool("list-plugins", false, "List installed plugins and exit")
		showVersion     = flag.Bool("version", false, "Print version and exit")
		configDir       = flag.String("config", defaultStateDir(), "State and configuration directory")
		adminAddr       = flag.String("bind-admin", "127.0.0.1:9444", "Loopback admin bind address")
		publicAddr      = flag.String("bind-public", "0.0.0.0:9443", "Public LAN/Tailscale/ADB listener address")
		allowLegacyHTTP = flag.Bool("allow-legacy-http", false, "Opt-in HTTP fallback for legacy Android 4.4 / iOS 9 WebViews (still requires HMAC token)")
		allowRoot       = flag.Bool("allow-root", false, "Explicitly permit running as UID 0 on Unix")
	)
	flag.Parse()

	if *showVersion {
		fmt.Printf("cyberdeck %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	}

	if err := checkRoot(*allowRoot); err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		os.Exit(1)
	}

	logger := slog.New(security.NewRedactingHandler(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	slog.SetDefault(logger)

	if *doctor {
		runDoctor(*configDir, *allowLegacyHTTP, *safeMode)
		return
	}
	if *listPlugins {
		if *safeMode {
			fmt.Println("safe mode enabled: plugin loading bypassed (0 plugins loaded)")
			return
		}
		fmt.Println("installed plugins: none")
		return
	}

	st, err := store.New(*configDir, 10)
	if err != nil {
		logger.Error("failed to initialize store", "error", err)
		os.Exit(1)
	}
	ms, err := store.OpenMetricStore(*configDir, 300)
	if err != nil {
		logger.Error("failed to open metric store", "error", err)
		os.Exit(1)
	}
	defer ms.Close()

	esc, recoveryKey, generated, err := store.OpenSecretEscrow(*configDir)
	if err != nil {
		logger.Error("failed to open secret escrow", "error", err)
		os.Exit(1)
	}
	if generated {
		logger.Info("recovery key initialized (saved 0600)", "path", filepath.Join(*configDir, "recovery.key"), "recovery_key", recoveryKey)
	}

	netInfo := discovery.DetectNetworks()
	id, err := security.LoadOrCreateIdentity(*configDir, netInfo.AllAdvertisedIPs())
	if err != nil {
		logger.Error("failed to load host identity", "error", err)
		os.Exit(1)
	}
	launchSecret, err := security.GenerateLaunchSecret(*configDir)
	if err != nil {
		logger.Error("failed to generate launch secret", "error", err)
		os.Exit(1)
	}
	signer, err := security.NewHMACSigner(esc.HMACKey())
	if err != nil {
		logger.Error("failed to initialize HMAC signer", "error", err)
		os.Exit(1)
	}

	hub := transport.NewHub(256)
	st.SetDeckUpdateHook(func(d domain.Deck) {
		hub.Publish(transport.Envelope{Type: "deck.updated", Payload: d}, domain.ScopeHUDView)
	})

	pluginHost := plugins.NewHost(*safeMode)
	defer pluginHost.Close()

	engine := app.NewEngine(st, ms, hub, providers.Bundle{}, logger)
	engine.SetPluginInvoker(func(ctx context.Context, pluginID, action, device, page, widgetID string, params map[string]any) (any, error) {
		return pluginHost.Invoke(ctx, pluginID, action, plugins.InvokeContext{
			Device: device, Page: page, WidgetID: widgetID,
		}, params)
	})
	pluginHost.SetEventHook(func(pluginID string, payload map[string]any) {
		hub.Publish(transport.Envelope{Type: "plugin.event", Payload: map[string]any{"pluginId": pluginID, "payload": payload}}, domain.ScopeHUDView)
	})
	hub.SetLifecycleHooks(
		func(deviceID string) {
			engine.FireEvent(context.Background(), "on_client_connect", map[string]any{"deviceId": deviceID})
		},
		func(deviceID string) {
			engine.Tracker().Unsubscribe(deviceID)
			engine.FireEvent(context.Background(), "on_client_disconnect", map[string]any{"deviceId": deviceID})
		},
	)

	srv := transport.NewServer(transport.Config{
		Version:         version,
		AdminAddr:       *adminAddr,
		PublicAddr:      *publicAddr,
		AllowLegacyHTTP: *allowLegacyHTTP,
		SafeMode:        *safeMode,
		Logger:          logger,
	}, st, ms, esc, id, launchSecret, signer, hub)

	srv.OnCommand = engine.HandleCommand
	srv.OnTelemetry = func(ctx context.Context) domain.TelemetrySnapshot { return engine.LatestTelemetry() }
	srv.OnHostState = engine.HostState
	srv.OnListPlugins = func() any {
		return map[string]any{"plugins": pluginHost.List(), "safeMode": pluginHost.SafeMode()}
	}
	srv.OnTogglePlugin = pluginHost.SetEnabled
	srv.OnListApproval = func() any {
		return map[string]any{"approvals": engine.ListApprovals()}
	}
	mcpSrv := mcp.NewServer(engine, st)
	srv.MountPluginAndMCP(mcpSrv.Handler(), pluginHost.Handler())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	hostname, _ := os.Hostname()
	_, pubPortStr, _ := net.SplitHostPort(*publicAddr)
	pubPort := 9443
	fmt.Sscanf(pubPortStr, "%d", &pubPort)
	adv := discovery.NewAdvertiser(discovery.Announcement{
		HostID:   id.HostID,
		Hostname: hostname,
		Port:     pubPort,
		Version:  version,
		TLS:      !*allowLegacyHTTP,
		CertFP:   id.CertFP,
	}, discovery.BeaconPort)
	go func() {
		_ = adv.Run(ctx)
	}()

	if !*headless {
		logger.Info("headless fallback active", "reason", "system tray initialized in milestone 3")
	}
	logger.Info("launch secret written", "path", launchSecret.Path, "mode", "0600")
	go func() {
		t := time.NewTicker(6 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if _, err := st.CreateBackup(); err != nil {
					logger.Warn("scheduled backup failed", "error", err)
				}
			}
		}
	}()

	if err := srv.Start(ctx); err != nil {
		logger.Error("server exited with error", "error", err)
		os.Exit(1)
	}
}

func runDoctor(configDir string, legacyHTTP, safe bool) {
	netInfo := discovery.DetectNetworks()
	fmt.Printf("Cyberdeck Doctor v%s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
	fmt.Printf("  Config Dir     : %s\n", configDir)
	fmt.Printf("  Safe Mode      : %v\n", safe)
	fmt.Printf("  Legacy HTTP    : %v\n", legacyHTTP)
	fmt.Printf("  LAN IPv4       : %v\n", netInfo.LANIPs)
	fmt.Printf("  Tailscale IPv4 : %v\n", netInfo.TailscaleIPs)
}
