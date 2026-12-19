package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"cyberdeck/internal/satellite"
)

// Version and BuildDate are overridable at link time with
// -ldflags "-X main.Version=... -X main.BuildDate=...".
var (
	Version   = "0.1.0-dev"
	BuildDate = "dev"
)

func main() {
	var (
		hostURL         = flag.String("host", "", "Host URL (e.g. https://192.168.1.50:8443)")
		dataDir         = flag.String("data-dir", defaultDataDir(), "Data directory for identity and state")
		deviceName      = flag.String("device-name", "", "Device name for pairing (default: hostname)")
		tier            = flag.String("tier", "eink", "Client tier: eink, touch, terminal")
		pin             = flag.String("pin", "", "Pairing PIN (required for initial pairing)")
		enableHardware  = flag.Bool("enable-hardware", false, "Enable hardware probing (uinput, gpio, backlight)")
		allowRoot       = flag.Bool("allow-root", false, "Allow running as root (EUID 0)")
		allowLegacyHTTP = flag.Bool("allow-legacy-http", false, "Allow plaintext HTTP host URLs (not recommended)")
		printVersion    = flag.Bool("version", false, "Print version and exit")
	)

	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Cyberdeck Satellite %s (%s)\n\n", Version, BuildDate)
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [flags]\n\n", os.Args[0])
		fmt.Fprintf(flag.CommandLine.Output(), "Flags:\n")
		flag.PrintDefaults()
		fmt.Fprintf(flag.CommandLine.Output(), "\nExamples:\n")
		fmt.Fprintf(flag.CommandLine.Output(), "  %s --host https://192.168.1.50:8443 --pin 123456\n", os.Args[0])
		fmt.Fprintf(flag.CommandLine.Output(), "  %s --host https://deck.local:8443 --device-name edge-1 --enable-hardware\n", os.Args[0])
	}

	flag.Parse()

	if *printVersion {
		fmt.Printf("cyberdeck-satellite %s (%s)\n", Version, BuildDate)
		return
	}

	// Verify execution privileges (Invariant 8)
	if err := verifyExecutionPrivileges(*allowRoot); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}

	if *hostURL == "" {
		fmt.Fprintln(os.Stderr, "error: --host is required")
		flag.Usage()
		os.Exit(1)
	}

	// Validate host URL
	if err := satellite.ValidateHostURL(*hostURL, *allowLegacyHTTP); err != nil {
		fmt.Fprintf(os.Stderr, "error: invalid host URL: %v\n", err)
		os.Exit(1)
	}

	// Probe hardware capabilities
	hwStatus := satellite.ProbeHardware(*enableHardware)
	if hwStatus.Enabled {
		slog.Info("hardware probing enabled", "capabilities", hwStatus.Capabilities)
	} else {
		slog.Info("hardware probing disabled", "reason", hwStatus.Reason)
	}

	// Ensure data directory exists
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "error: create data dir: %v\n", err)
		os.Exit(1)
	}

	// Load or create identity
	identity, err := satellite.LoadOrCreateIdentity(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: load identity: %v\n", err)
		os.Exit(1)
	}
	slog.Info("satellite identity loaded", "device_id", identity.DeviceID)

	// Set device name default
	if *deviceName == "" {
		hostname, _ := os.Hostname()
		*deviceName = hostname
	}

	// Create client
	client := satellite.NewClient(satellite.ClientConfig{
		HostURL:    *hostURL,
		Identity:   identity,
		Tier:       *tier,
		DeviceName: *deviceName,
	})

	// Pair if needed
	ctx := context.Background()
	token := ""

	if *pin != "" {
		slog.Info("pairing with host", "host", *hostURL)
		token, err = client.Pair(ctx, *pin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: pairing failed: %v\n", err)
			os.Exit(1)
		}
		slog.Info("pairing successful")
	} else {
		// Try to load existing token from data dir
		tokenPath := filepath.Join(*dataDir, "satellite.token")
		if data, err := os.ReadFile(tokenPath); err == nil {
			token = strings.TrimSpace(string(data))
			slog.Info("loaded existing pairing token")
		} else {
			fmt.Fprintln(os.Stderr, "error: no pairing token found; run with --pin for initial pairing")
			os.Exit(1)
		}
	}

	// Save token for future runs
	tokenPath := filepath.Join(*dataDir, "satellite.token")
	if err := os.WriteFile(tokenPath, []byte(token), 0o600); err != nil {
		slog.Warn("failed to save token", "error", err)
	}

	// Start streaming with reconnect logic
	slog.Info("starting satellite stream", "host", *hostURL)

	ctx, cancel := context.WithCancel(ctx)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		slog.Info("shutdown signal received")
		cancel()
	}()

	// Run stream with exponential backoff reconnect
	backoff := time.Second
	maxBackoff := 30 * time.Second

	for {
		select {
		case <-ctx.Done():
			slog.Info("satellite stopped")
			return
		default:
			err := client.Stream(ctx, token, func(ev satellite.StreamEvent) {
				// Handle stream events - for now just log
				slog.Debug("stream event", "type", ev.Type, "seq", ev.Seq)
			})

			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				slog.Warn("stream error, reconnecting", "error", err, "backoff", backoff)
				select {
				case <-ctx.Done():
					return
				case <-time.After(backoff):
					backoff = min(backoff*2, maxBackoff)
				}
			} else {
				backoff = time.Second
			}
		}
	}
}

func defaultDataDir() string {
	if runtime.GOOS == "windows" {
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			return filepath.Join(localAppData, "cyberdeck-satellite")
		}
		return filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Local", "cyberdeck-satellite")
	}
	return filepath.Join(os.Getenv("HOME"), ".local", "share", "cyberdeck-satellite")
}

func min(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
