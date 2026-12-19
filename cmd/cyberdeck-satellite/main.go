package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"runtime"
)

// Version and BuildDate are overridable at link time with
// -ldflags "-X main.Version=... -X main.BuildDate=...".
var (
	Version   = "0.1.0-dev"
	BuildDate = "dev"
)

var (
	hostFlag          = flag.String("host", "", "Host address to connect to (host:port)")
	pinFlag           = flag.String("pin", "", "Pairing PIN for initial TOFU pairing")
	satelliteHardware = flag.Bool("satellite-hardware", false, "Enable hardware-specific hooks (GPIO, uinput, etc.)")
	allowRootFlag     = flag.Bool("allow-root", false, "Allow execution as root/superuser (Linux/Unix only)")
	versionFlag       = flag.Bool("version", false, "Print Cyberdeck Satellite version and build information")
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cyberdeck-satellite:", err)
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
		fmt.Printf("cyberdeck-satellite %s (built %s, %s/%s, pure Go)\n", Version, BuildDate, runtime.GOOS, runtime.GOARCH)
		return nil
	}

	if *hostFlag == "" {
		return fmt.Errorf("--host is required (e.g., --host host.example.com:8443)")
	}

	if *pinFlag == "" {
		return fmt.Errorf("--pin is required for initial TOFU pairing")
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// Establish WebSocket connection to host public listener with TLS and mutual auth
	_ = logger

	// Hardware hooks (explicit opt-in via --satellite-hardware)
	if *satelliteHardware {
		logger.Info("hardware hooks initialized (placeholder)")
	}

	// Main loop: handle messages from host
	// Placeholder - actual implementation would handle the protocol
	return nil
}

func verifyExecutionPrivileges(allowRoot bool) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	if os.Geteuid() == 0 && !allowRoot {
		return fmt.Errorf("refusing to run as root (euid=0). Pass --allow-root to override (Invariant 8)")
	}
	return nil
}
