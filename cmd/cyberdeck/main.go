package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/app"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/discovery"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/mcp"
	"github.com/nawaznotnatty/cyberdeck/internal/plugins"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/audio"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/feeds"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/input"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/media"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/mirror"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/pty"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/streamdeck"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/telemetry"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/tray"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/window"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

// version is overridden at release build time via -ldflags "-X main.version=X.Y.Z".
var version = "1.2.0"

func defaultStateDir() string {
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		return filepath.Join(cfg, "cyberdeck")
	}
	return ".cyberdeck"
}

func buildProviders(configDir string, headless bool, logger *slog.Logger, bridgeURL string) providers.Bundle {
	dropDir := filepath.Join(configDir, "drops")
	fp, err := feeds.New(feeds.Config{DropDir: dropDir})
	if err != nil {
		logger.Warn("feeds provider init failed", "error", err)
	}
	var feedsProv providers.FeedsProvider
	if fp != nil {
		feedsProv = fp
	}
	return providers.Bundle{
		Telemetry: telemetry.New(bridgeURL),
		Audio:     audio.New(),
		Media:     media.New(),
		Input:     input.New(),
		Mirror:    mirror.New(),
		PTY:       pty.New(),
		Window:    window.New(),
		Feeds:     feedsProv,
		Tray:      tray.New(headless, logger),
	}
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "install-hooks":
			os.Exit(runInstallHooksCmd(os.Args[2:], os.Stdout, os.Stderr))
		case "hook-event":
			os.Exit(runHookEventCmd(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "status":
			os.Exit(runStatusCmd(os.Args[2:], os.Stdout, os.Stderr))
		case "tui":
			os.Exit(runTUICmd(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "watch":
			os.Exit(runWatchCmd(os.Args[2:], os.Stdout, os.Stderr))
		}
	}
	os.Exit(runDaemonMain())
}

func runDaemonMain() int {
	var (
		safeMode             = flag.Bool("safe", false, "Bypass all plugins and run core host only")
		headless             = flag.Bool("headless", false, "Disable system tray GUI and log to stdout")
		doctor               = flag.Bool("doctor", false, "Run host capability and security diagnostics")
		listPlugins          = flag.Bool("list-plugins", false, "List installed plugins and exit")
		showVersion          = flag.Bool("version", false, "Print version and exit")
		configDir            = flag.String("config", defaultStateDir(), "State and configuration directory")
		adminAddr            = flag.String("bind-admin", "127.0.0.1:9444", "Loopback admin bind address")
		publicAddr           = flag.String("bind-public", "0.0.0.0:9443", "Public LAN/Tailscale/ADB listener address")
		allowLegacyHTTP      = flag.Bool("allow-legacy-http", false, "Opt-in HTTP fallback for legacy Android 4.4 / iOS 9 WebViews (still requires HMAC token)")
		allowRoot            = flag.Bool("allow-root", false, "Explicitly permit running as UID 0 on Unix")
		allowUnsignedPlugins = flag.Bool("allow-unsigned-plugins", false, "Allow unsigned /plugin/v1 plugins to execute macros:exec (local dev only)")
		sensorBridgeURL      = flag.String("sensor-bridge-url", "", "Optional read-only HTTP JSON bridge for user-installed PawnIO LibreHardwareMonitor/HWiNFO")
		emitMCPConfig        = flag.Bool("emit-mcp-config", false, "Print a zero-secret MCP client configuration snippet and exit")
		demoMode             = flag.Bool("demo", false, "Run host daemon with synthetic demo telemetry, agents, and starter widgets")
		openOnboarding       = flag.Bool("open-onboarding", false, "Generate and open single-use loopback onboarding wizard URL on startup")
	)
	flag.Parse()

	configExplicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			configExplicit = true
		}
	})

	if *showVersion {
		fmt.Printf("cyberdeck %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return 0
	}
	if *emitMCPConfig {
		printMCPConfig(*adminAddr)
		return 0
	}
	if err := checkRoot(*allowRoot); err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		return 1
	}

	effectiveConfigDir := *configDir
	if *demoMode && !configExplicit {
		tmpDir, err := createDemoTempDir()
		if err != nil {
			fmt.Fprintln(os.Stderr, "ERROR: create ephemeral demo state dir:", err)
			return 1
		}
		effectiveConfigDir = tmpDir
		defer func() { _ = os.RemoveAll(tmpDir) }()
	}

	logRing := security.NewLogRing(500)
	logger := slog.New(security.NewRedactingHandler(
		security.NewTeeHandler(
			slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}),
			logRing,
		),
	))
	slog.SetDefault(logger)

	var bundle providers.Bundle
	if *demoMode {
		bundle = demoProviderBundle(effectiveConfigDir)
	} else {
		bundle = buildProviders(effectiveConfigDir, *headless, logger, *sensorBridgeURL)
	}
	if *doctor {
		runDoctor(effectiveConfigDir, *allowLegacyHTTP, *safeMode, bundle)
		return 0
	}
	if *listPlugins {
		if *safeMode {
			fmt.Println("safe mode enabled: plugin loading bypassed (0 plugins loaded)")
			return 0
		}
		list, safe, err := fetchAdminPlugins(context.Background(), effectiveConfigDir, *adminAddr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cyberdeck daemon offline or unreachable at %s: %v\n", *adminAddr, err)
			return 1
		}
		if safe {
			fmt.Println("safe mode enabled on running daemon: plugin loading bypassed (0 plugins loaded)")
			return 0
		}
		fmt.Printf("installed plugins: %d\n", len(list))
		for _, p := range list {
			fmt.Printf("  - %s v%s (enabled=%v, verification=%s)\n", p.ID, p.Version, p.Enabled, p.VerificationStatus)
		}
		return 0
	}

	_, deckStatErr := os.Stat(filepath.Join(effectiveConfigDir, "deck.json"))
	isFreshDeck := errors.Is(deckStatErr, os.ErrNotExist)

	st, err := store.New(effectiveConfigDir, 10)
	if err != nil {
		logger.Error("failed to initialize store", "error", err)
		return 1
	}
	if *demoMode && isFreshDeck {
		if err := seedDemoDeckIfFresh(st); err != nil {
			logger.Warn("failed to seed demo starter deck", "error", err)
		}
	}
	ms, err := store.OpenMetricStore(effectiveConfigDir, 300)
	if err != nil {
		logger.Error("failed to open metric store", "error", err)
		return 1
	}
	defer ms.Close()

	esc, _, generated, err := store.OpenSecretEscrow(effectiveConfigDir)
	if err != nil {
		logger.Error("failed to open secret escrow", "error", err)
		return 1
	}
	if generated {
		logger.Info("recovery key initialized; inspect the 0600 key file to export it", "path", filepath.Join(effectiveConfigDir, "recovery.key"), "mode", "0600")
	}

	netInfo := discovery.DetectNetworks()
	id, err := security.LoadOrCreateIdentity(effectiveConfigDir, netInfo.AllAdvertisedIPs())
	if err != nil {
		logger.Error("failed to load host identity", "error", err)
		return 1
	}
	launchSecret, err := security.GenerateLaunchSecret(effectiveConfigDir)
	if err != nil {
		logger.Error("failed to generate launch secret", "error", err)
		return 1
	}
	signer, err := security.NewHMACSigner(esc.HMACKey())
	if err != nil {
		logger.Error("failed to initialize HMAC signer", "error", err)
		return 1
	}

	hub := transport.NewHub(256)
	pluginHost := plugins.NewHost(*safeMode)
	defer pluginHost.Close()

	trustedKeys, err := plugins.NewTrustedKeyStore(effectiveConfigDir)
	if err != nil {
		logger.Error("failed to initialize trusted plugin key store", "error", err)
		return 1
	}
	pluginHost.SetTrustedKeys(trustedKeys)
	pluginHost.SetRequireSignedMacrosExec(!*allowUnsignedPlugins)

	fwStore, err := transport.NewFirmwareStore(effectiveConfigDir, logger)
	if err != nil {
		logger.Error("failed to initialize firmware store", "error", err)
		return 1
	}

	webrtcMgr := mirror.NewWebRTCManager(bundle.Mirror, logger)
	defer func() { _ = webrtcMgr.Close() }()

	sdMgr := streamdeck.NewManager(nil, logger)
	sdMgr.SetIconResolver(makeStreamDeckIconResolver(effectiveConfigDir))

	engine := app.NewEngine(st, ms, hub, bundle, logger)
	engine.SetEscrow(esc)
	if ps, ok := bundle.Feeds.(providers.ServiceProbeSetter); ok && ps != nil {
		engine.SetProbeSyncer(func(probes []domain.ServiceProbe) {
			converted := make([]providers.ServiceProbe, 0, len(probes))
			for _, p := range probes {
				converted = append(converted, providers.ServiceProbe{Name: p.Name, Target: p.Target})
			}
			ps.SetServiceProbes(converted)
		})
	}
	engine.SyncServiceProbes(st.GetDeck().ServiceProbes)
	st.SetDeckUpdateHook(func(d domain.Deck) {
		hub.Publish(transport.Envelope{Type: "deck.updated", Payload: d}, domain.ScopeHUDView)
		engine.SyncServiceProbes(d.ServiceProbes)
		syncActivePageToStreamDeck(sdMgr, d)
	})
	engine.SetPluginInvoker(func(ctx context.Context, pluginID, action, device, page, widgetID string, params map[string]any) (any, error) {
		return pluginHost.Invoke(ctx, pluginID, action, plugins.InvokeContext{
			Device: device, Page: page, WidgetID: widgetID,
		}, params)
	})
	pluginHost.SetEventHook(func(pluginID string, payload map[string]any) {
		hub.Publish(transport.Envelope{Type: "plugin.event", Payload: map[string]any{"pluginId": pluginID, "payload": payload}}, domain.ScopeHUDView)
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	hub.SetLifecycleHooks(
		func(deviceID string) {
			engine.FireEvent(ctx, "on_client_connect", map[string]any{"deviceId": deviceID})
		},
		func(deviceID string) {
			engine.Tracker().Unsubscribe(deviceID)
			engine.FireEvent(ctx, "on_client_disconnect", map[string]any{"deviceId": deviceID})
		},
	)

	srv := transport.NewServer(transport.Config{
		Version:         version,
		AdminAddr:       *adminAddr,
		PublicAddr:      *publicAddr,
		AllowLegacyHTTP: *allowLegacyHTTP,
		SafeMode:        *safeMode,
		PingInterval:    15 * time.Second,
		PongTimeout:     10 * time.Second,
		Logger:          logger,
	}, st, ms, esc, id, launchSecret, signer, hub)

	srv.OnCommand = engine.HandleCommand
	engine.SetArmVerifier(srv.ConsumeArmToken)
	srv.SetFirmwareStore(fwStore)
	srv.SetLogRing(logRing)
	srv.OnDoctor = func(_ context.Context) transport.DoctorReport {
		return buildHostDoctorReport(effectiveConfigDir, *allowLegacyHTTP, *safeMode, bundle, sdMgr.Capability())
	}
	srv.OnTelemetry = func(ctx context.Context) domain.TelemetrySnapshot { return engine.LatestTelemetry() }
	srv.OnHostState = engine.HostState
	srv.OnSummary = func(ctx context.Context) map[string]any { return engine.SummarySnapshot() }
	srv.OnSetBeacon = engine.SetBeacon
	srv.OnAudioPeak = func(ctx context.Context) (providers.AudioPeak, error) { return engine.QueryAudioPeak(ctx), nil }
	srv.OnAgentBudget = engine.DailyAgentBudget
	srv.OnGitStatus = engine.ReadGitStatus
	srv.OnCalendarNext = engine.NextCalendarState
	srv.OnFocusAction = engine.SetFocusAction
	srv.OnSyncIntegrations = engine.SyncIntegrations
	srv.OnRefreshCalendar = func(ctx context.Context) error {
		engine.NotifyCalendarConfigChanged()
		return engine.RefreshCalendar(ctx, time.Now().UTC())
	}
	srv.OnInjectInput = func(ctx context.Context, text string) error {
		if bundle.Input == nil {
			return errors.New("input provider unavailable")
		}
		return bundle.Input.Inject(ctx, providers.InputEvent{Kind: "text", Text: text})
	}
	if bundle.Feeds != nil {
		srv.OnOpenShareFile = bundle.Feeds.OpenFilePath
	}
	srv.OnCapabilities = func(ctx context.Context) domain.CapabilityManifest {
		return domain.CapabilityManifest{
			HostID:           id.HostID,
			Version:          version,
			LegacyHTTPEnable: *allowLegacyHTTP,
			SafeMode:         *safeMode,
			HostState:        engine.HostState(),
			Providers: map[string]any{
				"telemetry":  bundle.Telemetry.Capability(),
				"audio":      bundle.Audio.Capability(),
				"media":      bundle.Media.Capability(),
				"input":      bundle.Input.Capability(),
				"mirror":     bundle.Mirror.Capability(),
				"pty":        bundle.PTY.Capability(),
				"window":     bundle.Window.Capability(),
				"feeds":      capOrNA(bundle.Feeds),
				"tray":       bundle.Tray.Capability(),
				"webrtc":     providers.CapabilityInfo{Available: true, Backend: "pion-webrtc-v4", Detail: "Pure-Go WebRTC DataChannel signaling at /api/v1/mirror/webrtc/offer (MJPEG fallback at /api/v1/mirror/stream)"},
				"streamdeck": sdMgr.Capability(),
			},
		}
	}
	srv.OnListPlugins = func() any {
		return map[string]any{"plugins": pluginHost.List(), "safeMode": pluginHost.SafeMode()}
	}
	srv.OnTogglePlugin = pluginHost.SetEnabled
	srv.OnListPluginKeys = trustedKeys.List
	srv.OnAddPluginKey = trustedKeys.Add
	srv.OnRemovePluginKey = trustedKeys.Remove
	srv.OnListApproval = func() any {
		return map[string]any{"approvals": engine.ListApprovals()}
	}
	srv.OnMirrorFrame = func(ctx context.Context, maxW, quality int) ([]byte, error) {
		return bundle.Mirror.CaptureJPEG(ctx, maxW, quality)
	}
	srv.OnMirrorDisplays = bundle.Mirror.Displays
	srv.OnMirrorStream = func(w http.ResponseWriter, r *http.Request) {
		mirror.StreamMJPEG(bundle.Mirror, w, r)
	}
	srv.OnMirrorOffer = webrtcMgr.HandleOffer
	srv.OnListTemplates = domain.StarterTemplates
	srv.OnDeckUpdated = func(_ domain.Deck) {
		engine.RecomputeCachedState()
	}
	srv.OnListAudioProfiles = engine.ListAudioProfiles
	srv.OnSaveAudioProfile = func(ctx context.Context, profID, name, clientID string, explicit *domain.AudioRoutingProfile) (domain.AudioRoutingProfile, int, error) {
		saved, err := engine.SaveAudioProfileSnapshot(ctx, profID, name, clientID, explicit)
		if err != nil {
			if errors.Is(err, app.ErrAudioProviderUnavailable) {
				return domain.AudioRoutingProfile{}, http.StatusServiceUnavailable, err
			}
			return domain.AudioRoutingProfile{}, http.StatusBadRequest, err
		}
		return saved, http.StatusOK, nil
	}
	srv.OnApplyAudioProfile = func(ctx context.Context, deviceID, profileID string) (any, int, error) {
		stAudio, warnings, err := engine.ApplyAudioProfile(ctx, deviceID, profileID)
		if err != nil {
			if errors.Is(err, app.ErrAudioProfileNotFound) {
				return nil, http.StatusNotFound, err
			}
			if errors.Is(err, app.ErrAudioProviderUnavailable) {
				return nil, http.StatusServiceUnavailable, err
			}
			return nil, http.StatusBadRequest, err
		}
		_, appliedID := engine.ListAudioProfiles(deviceID)
		if appliedID == "" {
			appliedID = profileID
		}
		return map[string]any{
			"profileId":  appliedID,
			"audioState": stAudio,
			"warnings":   warnings,
		}, http.StatusOK, nil
	}
	srv.OnDeleteAudioProfile = func(ctx context.Context, profID string) (int, error) {
		if err := engine.DeleteAudioProfile(ctx, profID); err != nil {
			if errors.Is(err, app.ErrAudioProfileNotFound) {
				return http.StatusNotFound, err
			}
			return http.StatusBadRequest, err
		}
		return http.StatusOK, nil
	}
	srv.OnListStreamDeckDevices = func() ([]streamdeck.DeviceInfo, providers.CapabilityInfo) {
		return sdMgr.Devices(), sdMgr.Capability()
	}
	srv.OnSetStreamDeckBrightness = sdMgr.SetBrightness
	srv.OnPTY = func(w http.ResponseWriter, r *http.Request, dev transport.DeviceContext) {
		transport.ServePTYWS(bundle.PTY, 15*time.Second, 10*time.Second, w, r)
	}
	if bundle.Feeds != nil {
		dropHandler := transport.NewFileDropHandler(bundle.Feeds, feeds.MaxDropFileBytes, logger)
		srv.OnFilesList = dropHandler.ServeList
		srv.OnFilesUpload = dropHandler.ServeUpload
		srv.OnFilesGet = dropHandler.ServeDownload
	}

	einkSvc := transport.NewEInkService(func(r *http.Request) transport.EInkOptions {
		width, height, theme, layout := transport.ParseEInkQuery(r)
		tiles := engine.AgentTiles()
		var activeTile domain.AgentTileStatus
		if t, ok := tiles["agent-1"]; ok {
			activeTile = t
		}
		var svcs []transport.EInkServiceStatus
		var weather map[string]any
		if cr, ok := bundle.Feeds.(providers.FeedCacheReader); ok && cr != nil {
			cached := cr.Cached()
			weather = cached.Weather
			for _, s := range cached.Services {
				svcs = append(svcs, transport.EInkServiceStatus{Name: s.Name, Up: s.Up, LatencyMs: s.LatencyMs})
			}
		}
		mediaTitle := ""
		if bundle.Media != nil {
			mCtx, cancel := context.WithTimeout(r.Context(), 500*time.Millisecond)
			if ms, err := bundle.Media.State(mCtx); err == nil && ms.Title != "" {
				mediaTitle = ms.Title
				if ms.Artist != "" {
					mediaTitle = ms.Artist + " - " + ms.Title
				}
			}
			cancel()
		}
		nextEv, inMeeting, _ := engine.NextCalendarState()
		nextMeetingStr := ""
		if nextEv != nil {
			nextMeetingStr = nextEv.Start.Local().Format("15:04") + " " + nextEv.Summary
		}
		var activeGlyph *domain.GlyphAnimation
		glyphs := engine.Glyphs()
		if g, ok := glyphs["default"]; ok {
			cp := g
			activeGlyph = &cp
		} else if len(glyphs) > 0 {
			keys := make([]string, 0, len(glyphs))
			for k := range glyphs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			cp := glyphs[keys[0]]
			activeGlyph = &cp
		}
		var activeBeacon *domain.BeaconStatus
		beacons := engine.Beacons()
		if b, ok := beacons["default"]; ok {
			cp := b
			activeBeacon = &cp
		} else if len(beacons) > 0 {
			keys := make([]string, 0, len(beacons))
			for k := range beacons {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			cp := beacons[keys[0]]
			activeBeacon = &cp
		}
		var dailyBudget *domain.DailyAgentBudget
		if b, err := engine.DailyAgentBudget(r.Context()); err == nil {
			dailyBudget = &b
		}
		splitFlapRows := buildEInkSplitFlapRows(tiles, activeBeacon, svcs, weather)
		return transport.EInkOptions{
			Width:         width,
			Height:        height,
			Theme:         theme,
			Layout:        layout,
			HostState:     engine.HostState(),
			Now:           time.Now(),
			Telemetry:     engine.LatestTelemetry(),
			AgentTile:     activeTile,
			Tiles:         tiles,
			Approvals:     engine.ListApprovals(),
			Services:      svcs,
			MediaTitle:    mediaTitle,
			InMeeting:     inMeeting,
			NextMeeting:   nextMeetingStr,
			Tally:         engine.Tally(),
			ActiveGlyph:   activeGlyph,
			ActiveBeacon:  activeBeacon,
			SplitFlapRows: splitFlapRows,
			DailyBudget:   dailyBudget,
		}
	}, nil, logger)
	einkSvc.SetFirmwareStore(fwStore)
	srv.OnRenderPNG = einkSvc.ServePNG
	srv.OnDisplayJSON = einkSvc.ServeDisplayJSON
	srv.MountStatic(transport.NewStaticHandler())

	mcpSrv := mcp.NewServer(engine, st)
	mcpSrv.SetVersion(version)
	srv.MountPluginAndMCP(mcpSrv.Handler(), pluginHost.Handler())

	if c, ok := bundle.Audio.(io.Closer); ok && c != nil {
		defer func() { _ = c.Close() }()
	}
	engine.StartBackground(ctx)
	defer func() { _ = engine.Close() }()

	if err := sdMgr.Start(ctx, func(keyIdx int) {
		handleStreamDeckKeyPress(ctx, sdMgr, st, engine, keyIdx, logger)
	}); err != nil {
		logger.Warn("streamdeck start failed", "error", err)
	}
	defer sdMgr.Stop()

	var (
		bgWG     sync.WaitGroup
		waitDemo func()
	)
	// Cancel ctx first, then wait for demo + background goroutines before deferred Stop/Close/RemoveAll run.
	defer func() {
		stop()
		if waitDemo != nil {
			waitDemo()
		}
		bgWG.Wait()
	}()

	syncCtx, syncCancel := context.WithTimeout(ctx, 3*time.Second)
	engine.SyncIntegrations(syncCtx)
	syncCancel()

	if *demoMode {
		waitDemo = startDemoLoop(ctx, engine, logger)
	}

	syncActivePageToStreamDeck(sdMgr, st.GetDeck())

	// Collect initial telemetry immediately so /api/v1/telemetry & e-ink PNG are warm from second 0.
	collectOnce := func() {
		tCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		data, err := bundle.Telemetry.Collect(tCtx)
		if err != nil {
			return
		}
		topProcs := make([]domain.ProcessStat, 0, len(data.TopProcs))
		for _, p := range data.TopProcs {
			topProcs = append(topProcs, domain.ProcessStat{
				PID:    p.PID,
				Name:   p.Name,
				CPUPct: p.CPUPct,
				MemMB:  p.MemMB,
			})
		}
		engine.UpdateTelemetry(tCtx, domain.TelemetrySnapshot{
			Timestamp:     data.Timestamp,
			CPUPercent:    data.CPUPercent,
			CPUCores:      data.CPUCores,
			CPUTempC:      data.CPUTempC,
			MemPercent:    data.MemPercent,
			MemUsedBytes:  data.MemUsedBytes,
			MemTotalBytes: data.MemTotalBytes,
			DiskPercent:   data.DiskPercent,
			DiskUsedBytes: data.DiskUsedBytes,
			DiskTotal:     data.DiskTotal,
			NetRxBps:      data.NetRxBps,
			NetTxBps:      data.NetTxBps,
			GPUPercent:    data.GPUPercent,
			GPUTempC:      data.GPUTempC,
			GPUName:       data.GPUName,
			FanRPM:        data.FanRPM,
			BatteryPct:    data.BatteryPct,
			BatteryCharge: data.BatteryCharge,
			HasBattery:    data.HasBattery,
			UptimeSec:     data.UptimeSec,
			Load1:         data.Load1,
			TopProcs:      topProcs,
			Containers:    data.Containers,
			Source:        data.Source,
		})
	}
	collectOnce()

	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if !srv.IsPaused() {
					collectOnce()
				}
				wait := 2 * time.Second
				if srv.IsPaused() || (hub.Count() == 0 && !engine.Tracker().IsActive("cpu")) {
					wait = 10 * time.Second
				}
				timer.Reset(wait)
			}
		}
	}()

	// Event-driven active-window and host lock/unlock watcher (zero busy polling).
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		evCh := make(chan providers.WindowEvent, 16)
		bgWG.Add(1)
		go func() {
			defer bgWG.Done()
			_ = bundle.Window.Watch(ctx, evCh)
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-evCh:
				switch ev.Kind {
				case "active_window":
					engine.SetActiveWindow(ctx, ev.Window)
				case "lock":
					engine.SetHostState(ctx, "locked")
				case "unlock":
					engine.SetHostState(ctx, "active")
				}
			}
		}
	}()

	hostname, _ := os.Hostname()
	pubPort := 9443
	if _, pubPortStr, err := net.SplitHostPort(*publicAddr); err != nil {
		logger.Warn("failed to parse public bind address for discovery port; defaulting to 9443", "addr", *publicAddr, "error", err)
	} else if parsed, err := strconv.Atoi(pubPortStr); err == nil && parsed > 0 && parsed <= 65535 {
		pubPort = parsed
	}
	adv := discovery.NewAdvertiser(discovery.Announcement{
		HostID:   id.HostID,
		Hostname: hostname,
		Port:     pubPort,
		Version:  version,
		TLS:      !*allowLegacyHTTP,
		CertFP:   id.CertFP,
	}, discovery.BeaconPort)
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		_ = adv.Run(ctx)
	}()

	// Tray runner with automatic headless fallback.
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		_ = bundle.Tray.Run(ctx, providers.TrayCallbacks{
			OnOpenAdmin: func() {
				logger.Info("tray requested admin/pair", "admin_addr", srv.AdminAddr())
			},
			OnCopyPIN: func() {
				win, _, err := srv.OpenPairingWindow(2 * time.Minute)
				if err == nil && bundle.Feeds != nil {
					_ = bundle.Feeds.WriteClipboard(ctx, win.PIN)
				}
			},
			OnTogglePause: func() {
				next := !srv.IsPaused()
				srv.SetPaused(next)
				if next {
					bundle.Tray.SetStatus("paused")
				} else {
					bundle.Tray.SetStatus("active")
				}
			},
			OnQuit: stop,
		})
	}()

	// Scheduled rolling backup every 6 hours.
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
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

	if *openOnboarding {
		bgWG.Add(1)
		go func() {
			defer bgWG.Done()
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if ctx.Err() != nil {
					return
				}
				if srv.AdminAddr() != "" {
					u, exp, err := srv.OpenOnboarding()
					if err != nil {
						logger.Warn("failed to open onboarding url", "error", err)
						return
					}
					fmt.Fprintf(os.Stdout, "Onboarding URL (single-use, expires %s): %s\n", exp.UTC().Format(time.RFC3339), u)
					openBrowserBestEffort(u)
					return
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(25 * time.Millisecond):
				}
			}
		}()
	}

	logger.Info("launch secret written", "path", launchSecret.Path, "mode", "0600")
	if err := srv.Start(ctx); err != nil {
		logger.Error("server exited with error", "error", err)
		return 1
	}
	return 0
}

func openBrowserBestEffort(targetURL string) {
	if strings.TrimSpace(targetURL) == "" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		cmd = exec.Command("xdg-open", targetURL)
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	default:
		return
	}
	if err := cmd.Start(); err == nil && cmd.Process != nil {
		_ = cmd.Process.Release()
	}
}

func adminBaseURL(adminAddr string) (string, error) {
	raw := strings.TrimSpace(adminAddr)
	if raw == "" {
		raw = "127.0.0.1:9444"
	}
	raw = strings.TrimPrefix(raw, "http://")
	if strings.Contains(raw, "://") || strings.Contains(raw, "/") {
		return "", fmt.Errorf("invalid loopback admin address %q", adminAddr)
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return "", fmt.Errorf("invalid loopback admin address %q: %w", adminAddr, err)
	}
	if port == "" {
		return "", fmt.Errorf("missing port in admin address %q", adminAddr)
	}
	if !strings.EqualFold(host, "localhost") {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return "", fmt.Errorf("admin address %q must be loopback", adminAddr)
		}
	}
	return "http://" + net.JoinHostPort(host, port), nil
}

func readLaunchSecret(configDir string) (string, error) {
	dir := strings.TrimSpace(configDir)
	if dir == "" {
		dir = defaultStateDir()
	}
	raw, err := os.ReadFile(filepath.Join(dir, "launch.secret"))
	if err != nil {
		return "", err
	}
	sec := strings.TrimSpace(string(raw))
	if sec == "" {
		return "", errors.New("launch.secret is empty")
	}
	return sec, nil
}

func fetchAdminPlugins(ctx context.Context, configDir, adminAddr string) ([]plugins.Manifest, bool, error) {
	baseURL, err := adminBaseURL(adminAddr)
	if err != nil {
		return nil, false, err
	}
	secret, err := readLaunchSecret(configDir)
	if err != nil {
		return nil, false, fmt.Errorf("launch secret unavailable: %w", err)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL+"/admin/v1/plugins", nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set(security.LaunchSecretHeader, secret)
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, false, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("admin plugins HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var payload struct {
		Plugins  []plugins.Manifest `json:"plugins"`
		SafeMode bool               `json:"safeMode"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, false, fmt.Errorf("decode plugins response: %w", err)
	}
	return payload.Plugins, payload.SafeMode, nil
}

func printMCPConfig(adminAddr string) {
	url := "http://" + strings.TrimSpace(adminAddr) + "/mcp"
	if strings.TrimSpace(adminAddr) == "" {
		url = "http://127.0.0.1:9444/mcp"
	}
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"cyberdeck": map[string]any{
				"command": "./scripts/cyberdeck-mcp-bridge.sh",
				"env": map[string]string{
					"CYBERDECK_MCP_URL": url,
				},
			},
		},
		"httpEndpoint": map[string]any{
			"url":        url,
			"authHeader": security.LaunchSecretHeader,
			"note":       "Read per-launch secret from <configDir>/launch.secret (mode 0600); never embed secrets in config files.",
		},
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(cfg)
}

func capOrNA(f providers.FeedsProvider) providers.CapabilityInfo {
	if f == nil {
		return providers.CapabilityInfo{Available: false, Backend: "none"}
	}
	return f.Capability()
}

func buildHostDoctorReport(configDir string, legacyHTTP, safe bool, b providers.Bundle, sdCap providers.CapabilityInfo) app.DoctorReport {
	netInfo := discovery.DetectNetworks()
	return app.BuildDoctorReport(app.DoctorInput{
		Version:           version,
		ConfigDir:         configDir,
		SafeMode:          safe,
		LegacyHTTPEnabled: legacyHTTP,
		LANIPs:            transport.IPStrings(netInfo.LANIPs),
		TailscaleIPs:      transport.IPStrings(netInfo.TailscaleIPs),
		Capabilities:      app.CapabilitiesFromBundle(b, sdCap),
	})
}

func runDoctor(configDir string, legacyHTTP, safe bool, b providers.Bundle) {
	rep := buildHostDoctorReport(configDir, legacyHTTP, safe, b, streamdeck.NewManager(nil, nil).Capability())
	fmt.Printf("Cyberdeck Doctor v%s (%s/%s)\n", rep.Version, rep.OS, rep.Arch)
	fmt.Printf("  Config Dir     : %s\n", rep.ConfigDir)
	fmt.Printf("  Safe Mode      : %v\n", rep.SafeMode)
	fmt.Printf("  Legacy HTTP    : %v\n", rep.LegacyHTTPEnabled)
	fmt.Printf("  LAN IPv4       : %v\n", rep.LANIPs)
	fmt.Printf("  Tailscale IPv4 : %v\n", rep.TailscaleIPs)
	for _, c := range rep.Capabilities {
		status := "UNAVAILABLE"
		if c.Available {
			status = "OK"
		}
		fmt.Printf("  %-14s : [%s] %s", c.Name, status, c.Backend)
		if c.Detail != "" {
			fmt.Printf(" (%s)", c.Detail)
		}
		fmt.Println()
	}
}

func makeStreamDeckIconResolver(stateDir string) streamdeck.IconResolver {
	return func(w domain.MultiSpanWidget) image.Image {
		if w.Config == nil {
			return nil
		}
		rawURL, _ := w.Config["iconUrl"].(string)
		const prefix = "/api/v1/icons/"
		if !strings.HasPrefix(rawURL, prefix) {
			return nil
		}
		rest := strings.TrimPrefix(rawURL, prefix)
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) != 2 {
			return nil
		}
		pack, err := fsutil.SanitizeName(parts[0], 120)
		if err != nil {
			return nil
		}
		name, err := fsutil.SanitizeName(parts[1], 180)
		if err != nil {
			return nil
		}
		if strings.EqualFold(filepath.Ext(name), ".svg") {
			return nil
		}
		resolved, err := fsutil.NewSandboxDir(filepath.Join(stateDir, "icons", pack)).ResolveRead(name)
		if err != nil {
			return nil
		}
		f, err := os.Open(resolved)
		if err != nil {
			return nil
		}
		defer f.Close()
		img, _, err := image.Decode(f)
		if err != nil {
			return nil
		}
		return img
	}
}

func syncActivePageToStreamDeck(sdMgr *streamdeck.Manager, deck domain.Deck) {
	if sdMgr == nil || len(deck.Pages) == 0 {
		return
	}
	page := deck.Pages[0]
	for _, p := range deck.Pages {
		if p.ID == deck.ActivePageID {
			page = p
			break
		}
	}
	_ = sdMgr.SyncPage(page)
}

func handleStreamDeckKeyPress(ctx context.Context, sdMgr *streamdeck.Manager, st *store.Store, engine *app.Engine, keyIdx int, logger *slog.Logger) {
	w, ok := sdMgr.WidgetAtKey("", keyIdx)
	if !ok || w.Action == nil {
		return
	}
	switch w.Action.Kind {
	case "page":
		if w.Action.Target == "" {
			return
		}
		_, err := st.UpdateDeck(func(d *domain.Deck) error {
			d.ActivePageID = w.Action.Target
			return nil
		})
		if err != nil {
			logger.Debug("streamdeck page switch failed", "target", w.Action.Target, "error", err)
		}
	case "macro", "media", "audio":
		dc := transport.DeviceContext{
			Device: domain.PairedDevice{
				ID:    "streamdeck-hid",
				Name:  "Stream Deck HID",
				Type:  "hardware",
				Owner: true,
			},
			Scopes: []domain.Scope{
				domain.ScopeHUDView,
				domain.ScopeMacrosExec,
				domain.ScopeAudioWrite,
			},
		}
		action := w.Action.Kind + ".exec"
		switch w.Action.Kind {
		case "macro":
			action = "macro.exec"
		case "media":
			action = "media.cmd"
		case "audio":
			action = "audio.set"
		}
		if _, _, err := engine.HandleCommand(ctx, dc, transport.CommandRequest{
			Action: action,
			Target: w.Action.Target,
			Params: w.Action.Params,
		}); err != nil {
			logger.Debug("streamdeck key action failed", "action", action, "target", w.Action.Target, "error", err)
		}
	}
}

func buildEInkSplitFlapRows(tiles map[string]domain.AgentTileStatus, beacon *domain.BeaconStatus, svcs []transport.EInkServiceStatus, weather map[string]any) []string {
	rows := make([]string, 0, 4)
	if len(tiles) > 0 {
		keys := make([]string, 0, len(tiles))
		for k := range tiles {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		chosen := tiles[keys[0]]
		for _, k := range keys {
			t := tiles[k]
			if t.State == "running" || t.State == "blocked" {
				chosen = t
				break
			}
		}
		name := strings.TrimSpace(chosen.AgentName)
		if name == "" {
			name = chosen.TileID
		}
		if name == "" {
			name = "AGENT"
		}
		st := strings.TrimSpace(chosen.State)
		if st == "" {
			st = "idle"
		}
		rows = append(rows, fmt.Sprintf("AGENT %s %s %d%%", strings.ToUpper(name), strings.ToUpper(st), chosen.Progress))
	}
	if beacon != nil {
		st := strings.ToUpper(strings.TrimSpace(beacon.State))
		if st == "" {
			st = "IDLE"
		}
		line := "BEACON " + st
		if cmd := strings.TrimSpace(beacon.Command); cmd != "" {
			line += " " + strings.ToUpper(cmd)
		}
		rows = append(rows, line)
	}
	if len(svcs) > 0 {
		up := 0
		firstDown := ""
		for _, s := range svcs {
			if s.Up {
				up++
			} else if firstDown == "" {
				firstDown = strings.ToUpper(strings.TrimSpace(s.Name))
			}
		}
		line := fmt.Sprintf("RADAR %d/%d UP", up, len(svcs))
		if firstDown != "" {
			line += " DN:" + firstDown
		}
		rows = append(rows, line)
	}
	if wx := formatWeatherSplitFlapRow(weather); wx != "" {
		rows = append(rows, wx)
	}
	if len(rows) > 4 {
		rows = rows[:4]
	}
	return rows
}

func formatWeatherSplitFlapRow(weather map[string]any) string {
	if len(weather) == 0 {
		return ""
	}
	src := weather
	if cw, ok := weather["current_weather"].(map[string]any); ok && cw != nil {
		src = cw
	}
	var temp float64
	hasTemp := false
	for _, k := range []string{"temperature", "temp_c", "tempC"} {
		if v, ok := src[k].(float64); ok {
			temp = v
			hasTemp = true
			break
		}
	}
	if !hasTemp {
		return ""
	}
	if wind, ok := src["windspeed"].(float64); ok {
		return fmt.Sprintf("WEATHER %.0fC WIND %.0f", temp, wind)
	}
	return fmt.Sprintf("WEATHER %.0fC", temp)
}
