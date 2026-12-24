package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/bits"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/satellite"
)

// version is overridden at release build time via -ldflags "-X main.version=X.Y.Z".
var version = "1.2.0"

var (
	showVersion     = flag.Bool("version", false, "Print satellite version and exit")
	doctorFlag      = flag.Bool("doctor", false, "Run satellite diagnostic health checks and exit")
	allowRoot       = flag.Bool("allow-root", false, "Explicitly permit running as UID 0 on Unix")
	hostFlag        = flag.String("host", "", "Cyberdeck host public URL (e.g. https://192.168.1.10:9443)")
	pinFlag         = flag.String("pin", "", "One-time 6-digit pairing PIN from the Cyberdeck host")
	pairTokenFlag   = flag.String("pair-token", "", "One-time QR/admin pairing token from the Cyberdeck host")
	tokenFlag       = flag.String("token", "", "Existing device bearer credential (optional when pairing or using saved pairing.json)")
	hostFPFlag      = flag.String("host-fp", "", "Expected 64-hex SHA-256 fingerprint of host leaf TLS certificate")
	tierFlag        = flag.String("tier", "eink", "Client tier to advertise during pairing (modern|legacy|eink)")
	nameFlag        = flag.String("name", "", "Friendly device name for this satellite node")
	stateDirFlag    = flag.String("state-dir", "", "Satellite state directory (defaults to ~/.config/cyberdeck-satellite)")
	allowLegacyHTTP = flag.Bool("allow-legacy-http", false, "Allow plaintext http:// host URL (explicit opt-out of TLS)")
	hardwareFlag    = flag.Bool("satellite-hardware", false, "Explicitly opt in to optional SBC/edge hardware hooks (/dev/uinput, GPIO, backlight)")
	inputDev        = flag.String("input-dev", "", "Optional /dev/input/eventX device for hardware buttons")
	batteryPath     = flag.String("battery-path", "/sys/class/power_supply/battery/capacity", "Sysfs battery capacity path")
	thermalPath     = flag.String("thermal-path", "/sys/class/thermal/thermal_zone0/temp", "Sysfs thermal path")
	guardPath       = flag.String("charge-guard-path", "", "Optional sysfs charge-limit toggle path")
	dnsListen       = flag.String("dns-listen", "", "Optional local UDP DNS sinkhole listen address (e.g. 127.0.0.1:5353)")
	dnsBlock        = flag.String("dns-blocklist", "", "Optional hosts/domain blocklist file for DNS sinkhole")
	dnsUp           = flag.String("dns-upstream", "1.1.1.1:53", "Upstream DNS server")
)

type doctorCheck struct {
	Name   string
	OK     bool
	Detail string
}

// SatelliteStats reports edge battery/thermal telemetry read from sysfs.
type SatelliteStats struct {
	BatteryPct  int     `json:"batteryPct"`
	TempC       float64 `json:"tempC"`
	ChargeGuard string  `json:"chargeGuard,omitempty"`
}

// ReadSysfsStats reads battery capacity and thermal zone readings cleanly without root assumptions.
func ReadSysfsStats(batteryPath, thermalPath, guardPath string) SatelliteStats {
	st := SatelliteStats{BatteryPct: -1}
	if b, err := os.ReadFile(batteryPath); err == nil {
		fmt.Sscanf(strings.TrimSpace(string(b)), "%d", &st.BatteryPct)
	}
	if b, err := os.ReadFile(thermalPath); err == nil {
		var mc float64
		if _, err := fmt.Sscanf(strings.TrimSpace(string(b)), "%f", &mc); err == nil {
			if mc > 1000 {
				st.TempC = mc / 1000.0
			} else {
				st.TempC = mc
			}
		}
	}
	if guardPath != "" {
		if b, err := os.ReadFile(guardPath); err == nil {
			st.ChargeGuard = strings.TrimSpace(string(b))
		}
	}
	return st
}

// DNSSinkhole serves a lightweight local UDP DNS responder returning NXDOMAIN for blocklisted domains.
type DNSSinkhole struct {
	mu        sync.RWMutex
	blocklist map[string]bool
	upstream  string
	blocked   atomic.Uint64
}

// BlockedCount returns the total number of queries blocked by the sinkhole.
func (s *DNSSinkhole) BlockedCount() uint64 {
	if s == nil {
		return 0
	}
	return s.blocked.Load()
}

// NewDNSSinkhole parses a hosts/domain blocklist file.
func NewDNSSinkhole(listPath, upstream string) (*DNSSinkhole, error) {
	if upstream == "" {
		upstream = "1.1.1.1:53"
	}
	s := &DNSSinkhole{blocklist: make(map[string]bool), upstream: upstream}
	if listPath == "" {
		return s, nil
	}
	f, err := os.Open(listPath)
	if err != nil {
		return s, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if net.ParseIP(fields[0]) != nil {
			fields = fields[1:]
		}
		for _, f := range fields {
			domain := strings.ToLower(strings.TrimSuffix(f, "."))
			if domain != "" {
				s.blocklist[domain] = true
			}
		}
	}
	return s, sc.Err()
}

// IsBlocked checks domain and parent suffixes against the sinkhole blocklist.
func (s *DNSSinkhole) IsBlocked(name string) bool {
	n := strings.ToLower(strings.TrimSuffix(name, "."))
	s.mu.RLock()
	defer s.mu.RUnlock()
	for n != "" {
		if s.blocklist[n] {
			return true
		}
		idx := strings.IndexByte(n, '.')
		if idx < 0 {
			break
		}
		n = n[idx+1:]
	}
	return false
}

// ParseDNSQuestionName extracts the QNAME from a single-question DNS query packet.
func ParseDNSQuestionName(pkt []byte) string {
	if len(pkt) < 13 {
		return ""
	}
	// Reject non-queries (QR != 0) and invalid QDCOUNT.
	flags := binary.BigEndian.Uint16(pkt[2:4])
	if flags&0x8000 != 0 {
		return ""
	}
	qdCount := binary.BigEndian.Uint16(pkt[4:6])
	if qdCount != 1 {
		return ""
	}
	i := 12
	var labels []string
	for i < len(pkt) {
		l := int(pkt[i])
		if l == 0 {
			break
		}
		// Reject DNS compression pointers and invalid label lengths (>63).
		if l&0xC0 != 0 {
			return ""
		}
		i++
		if i+l > len(pkt) {
			return ""
		}
		labels = append(labels, string(pkt[i:i+l]))
		i += l
	}
	if i >= len(pkt) {
		return ""
	}
	return strings.ToLower(strings.Join(labels, "."))
}

// BuildNXDomain crafts a minimal DNS NXDOMAIN response for blocked queries.
func BuildNXDomain(query []byte) []byte {
	if len(query) < 12 {
		return nil
	}
	resp := make([]byte, len(query))
	copy(resp, query)
	// QR=1, AA=0, RD copied, RA=1, RCODE=3 (NXDOMAIN)
	flags := binary.BigEndian.Uint16(resp[2:4])
	flags |= 0x8080
	flags = (flags & 0xFFF0) | 0x0003
	binary.BigEndian.PutUint16(resp[2:4], flags)
	// Zero ANCOUNT, NSCOUNT, ARCOUNT so NXDOMAIN never echoes bogus/injected records.
	binary.BigEndian.PutUint16(resp[6:8], 0)
	binary.BigEndian.PutUint16(resp[8:10], 0)
	binary.BigEndian.PutUint16(resp[10:12], 0)
	return resp
}

func (s *DNSSinkhole) Run(ctx context.Context, listenAddr string, logger *slog.Logger) error {
	pc, err := net.ListenPacket("udp", listenAddr)
	if err != nil {
		return err
	}
	defer pc.Close()
	rCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		_ = pc.Close()
		wg.Wait()
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-rCtx.Done()
		_ = pc.Close()
	}()
	logger.Info("dns sinkhole listening", "addr", listenAddr, "upstream", s.upstream)
	sem := make(chan struct{}, 64)
	buf := make([]byte, 1500)
	for {
		n, remote, err := pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			timer := time.NewTimer(50 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			continue
		}
		q := append([]byte(nil), buf[:n]...)
		select {
		case sem <- struct{}{}:
		default:
			continue // Drop excess DNS queries when worker pool is saturated.
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			qname := ParseDNSQuestionName(q)
			if qname != "" && s.IsBlocked(qname) {
				s.blocked.Add(1)
				if nx := BuildNXDomain(q); nx != nil {
					_, _ = pc.WriteTo(nx, remote)
				}
				return
			}
			up, err := net.DialTimeout("udp", s.upstream, 2*time.Second)
			if err != nil {
				return
			}
			defer up.Close()
			_ = up.SetDeadline(time.Now().Add(2 * time.Second))
			if _, err := up.Write(q); err != nil {
				return
			}
			ans := make([]byte, 1500)
			an, err := up.Read(ans)
			if err != nil {
				return
			}
			_, _ = pc.WriteTo(ans[:an], remote)
		}()
	}
}

func watchHWKeys(ctx context.Context, devPath string, logger *slog.Logger, outbound chan<- satellite.OutboundCommand) {
	if devPath == "" {
		return
	}
	f, err := os.Open(devPath)
	if err != nil {
		logger.Warn("hwkey input device unavailable", "path", devPath, "error", err)
		return
	}
	defer f.Close()
	wCtx, cancel := context.WithCancel(ctx)
	var closeWG sync.WaitGroup
	closeWG.Add(1)
	go func() {
		defer closeWG.Done()
		<-wCtx.Done()
		_ = f.Close()
	}()
	defer func() {
		cancel()
		closeWG.Wait()
	}()
	// Linux input_event is 16 bytes on 32-bit architectures and 24 bytes on 64-bit architectures.
	evSize := 24
	if bits.UintSize == 32 {
		evSize = 16
	}
	ev := make([]byte, evSize)
	for {
		if _, err := io.ReadFull(f, ev); err != nil {
			return
		}
		offset := evSize - 8
		evType := binary.LittleEndian.Uint16(ev[offset : offset+2])
		evCode := binary.LittleEndian.Uint16(ev[offset+2 : offset+4])
		evVal := int32(binary.LittleEndian.Uint32(ev[offset+4 : offset+8]))
		if evType == 1 && evVal == 1 {
			logger.Info("hwkey press detected", "code", evCode, "device", filepath.Base(devPath))
			if outbound != nil {
				select {
				case outbound <- satellite.OutboundCommand{
					Action: "satellite.event",
					Target: fmt.Sprintf("key:%d", evCode),
					Params: map[string]any{
						"kind":    "button",
						"control": fmt.Sprintf("key:%d", evCode),
						"value":   int(evVal),
					},
				}:
				default:
				}
			}
		} else if evType == 2 && evVal != 0 {
			logger.Info("rotary encoder event", "code", evCode, "delta", evVal, "device", filepath.Base(devPath))
			if outbound != nil {
				select {
				case outbound <- satellite.OutboundCommand{
					Action: "satellite.event",
					Target: fmt.Sprintf("rel:%d", evCode),
					Params: map[string]any{
						"kind":    "encoder",
						"control": fmt.Sprintf("rel:%d", evCode),
						"value":   int(evVal),
					},
				}:
				default:
				}
			}
		}
	}
}

func defaultStateDir() (string, error) {
	if base := os.Getenv("XDG_CONFIG_HOME"); base != "" {
		return filepath.Join(base, "cyberdeck-satellite"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "cyberdeck-satellite"), nil
}

func runDoctor(dir, hostURL string, allowLegacyHTTPFlag, hwOptIn bool) []doctorCheck {
	checks := []doctorCheck{
		{
			Name:   "Privilege Boundary",
			OK:     true,
			Detail: fmt.Sprintf("verified non-root or explicit --allow-root (%s/%s)", runtime.GOOS, runtime.GOARCH),
		},
	}

	id, err := satellite.LoadOrCreateIdentity(dir)
	if err != nil {
		checks = append(checks, doctorCheck{
			Name:   "Satellite Identity",
			OK:     false,
			Detail: err.Error(),
		})
	} else {
		checks = append(checks, doctorCheck{
			Name:   "Satellite Identity",
			OK:     true,
			Detail: fmt.Sprintf("device_id=%s key=%s (0600)", id.DeviceID, filepath.Join(dir, satellite.IdentityKeyFileName)),
		})
	}

	hw := satellite.ProbeHardware(hwOptIn)
	if !hw.Enabled {
		checks = append(checks, doctorCheck{
			Name:   "SBC Hardware Hooks",
			OK:     true,
			Detail: fmt.Sprintf("disabled (%s)", hw.Reason),
		})
	} else {
		checks = append(checks, doctorCheck{
			Name:   "SBC Hardware Hooks",
			OK:     true,
			Detail: fmt.Sprintf("enabled (uinput=%v gpio=%v backlight=%v)", hw.UInputAvailable, hw.GPIOAvailable, hw.BacklightAvailable),
		})
	}

	if strings.TrimSpace(hostURL) != "" {
		if err := satellite.ValidateHostURL(hostURL, allowLegacyHTTPFlag); err != nil {
			checks = append(checks, doctorCheck{
				Name:   "Host URL Policy",
				OK:     false,
				Detail: err.Error(),
			})
		} else {
			checks = append(checks, doctorCheck{
				Name:   "Host URL Policy",
				OK:     true,
				Detail: fmt.Sprintf("validated %s", hostURL),
			})
		}
	}

	if fp := strings.TrimSpace(*hostFPFlag); fp != "" {
		if norm, _, err := satellite.NormalizeCertFP(fp); err != nil {
			checks = append(checks, doctorCheck{
				Name:   "Host TLS Pin",
				OK:     false,
				Detail: err.Error(),
			})
		} else {
			checks = append(checks, doctorCheck{
				Name:   "Host TLS Pin",
				OK:     true,
				Detail: fmt.Sprintf("sha256=%s", norm),
			})
		}
	}

	return checks
}

func runSysfsLoop(ctx context.Context, batPath, thmPath, grdPath string, logger *slog.Logger, reportFn func(SatelliteStats)) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		stats := ReadSysfsStats(batPath, thmPath, grdPath)
		logger.Info("satellite telemetry", "battery_pct", stats.BatteryPct, "temp_c", stats.TempC, "charge_guard", stats.ChargeGuard)
		if reportFn != nil {
			reportFn(stats)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func run() error {
	flag.Parse()

	if *showVersion {
		fmt.Printf("cyberdeck-satellite %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	}

	if err := verifyExecutionPrivileges(*allowRoot); err != nil {
		return err
	}

	dir := strings.TrimSpace(*stateDirFlag)
	if dir == "" {
		var err error
		dir, err = defaultStateDir()
		if err != nil {
			return fmt.Errorf("resolve state directory: %w", err)
		}
	}

	if *doctorFlag {
		checks := runDoctor(dir, *hostFlag, *allowLegacyHTTP, *hardwareFlag)
		failed := 0
		for _, c := range checks {
			tag := "[OK]"
			if !c.OK {
				tag = "[FAIL]"
				failed++
			}
			fmt.Printf("%s %s: %s\n", tag, c.Name, c.Detail)
		}
		if failed > 0 {
			return fmt.Errorf("%d satellite doctor check(s) failed", failed)
		}
		return nil
	}

	logger := slog.New(security.NewRedactingHandler(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	var bgWG sync.WaitGroup
	defer func() {
		stop()
		bgWG.Wait()
	}()

	outbound := make(chan satellite.OutboundCommand, 32)
	hw := satellite.ProbeHardware(*hardwareFlag)
	logger.Info("cyberdeck-satellite started", "version", version, "arch", runtime.GOARCH, "hardware_enabled", hw.Enabled)
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		watchHWKeys(ctx, *inputDev, logger, outbound)
	}()

	var activeSinkhole *DNSSinkhole
	if *dnsListen != "" {
		sh, err := NewDNSSinkhole(*dnsBlock, *dnsUp)
		if err != nil {
			logger.Warn("dns blocklist load failed", "error", err)
		} else {
			activeSinkhole = sh
			bgWG.Add(1)
			go func() {
				defer bgWG.Done()
				if err := sh.Run(ctx, *dnsListen, logger); err != nil {
					logger.Error("dns sinkhole stopped", "error", err)
				}
			}()
		}
	}

	// Standalone mode when --host is omitted.
	if strings.TrimSpace(*hostFlag) == "" {
		runSysfsLoop(ctx, *batteryPath, *thermalPath, *guardPath, logger, nil)
		return nil
	}

	if err := satellite.ValidateHostURL(*hostFlag, *allowLegacyHTTP); err != nil {
		return err
	}
	if _, _, err := satellite.NormalizeCertFP(*hostFPFlag); err != nil {
		return err
	}

	id, err := satellite.LoadOrCreateIdentity(dir)
	if err != nil {
		return err
	}

	devName := strings.TrimSpace(*nameFlag)
	if devName == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			devName = "satellite-" + h
		} else {
			devName = "cyberdeck-satellite"
		}
	}

	pinnedFP := strings.TrimSpace(*hostFPFlag)
	token := strings.TrimSpace(*tokenFlag)
	if token == "" && strings.TrimSpace(*pairTokenFlag) == "" && strings.TrimSpace(*pinFlag) == "" {
		if saved, err := satellite.LoadPairingRecord(dir); err == nil {
			token = saved.Credential
			if pinnedFP == "" && saved.HostCertFP != "" {
				pinnedFP = saved.HostCertFP
			}
		}
	}

	client := satellite.NewClient(satellite.ClientConfig{
		HostURL:      *hostFlag,
		Identity:     id,
		Tier:         *tierFlag,
		DeviceName:   devName,
		PinnedCertFP: pinnedFP,
	})

	if token == "" && (strings.TrimSpace(*pairTokenFlag) != "" || strings.TrimSpace(*pinFlag) != "") {
		pairRes, err := client.Pair(ctx, satellite.PairOptions{
			PIN:       *pinFlag,
			PairToken: *pairTokenFlag,
		})
		if err != nil {
			return err
		}
		token = pairRes.Token()
		if err := satellite.SavePairingRecord(dir, satellite.PairingRecord{
			DeviceID:   pairRes.DeviceID,
			HostID:     pairRes.HostID,
			HostCertFP: pairRes.HostCertFP,
			Credential: token,
		}); err != nil {
			logger.Warn("failed to persist pairing state", "error", err)
		}
		logger.Info("satellite paired", "device_id", pairRes.DeviceID, "host_id", pairRes.HostID, "owner", pairRes.Owner)
	}
	if token == "" {
		return errors.New("missing session credential: pass --pair-token <qr-token>, --pin <6-digit-pin>, or --token <bearer-credential>")
	}

	var buttons []string
	if strings.TrimSpace(*inputDev) != "" {
		buttons = []string{filepath.Base(strings.TrimSpace(*inputDev))}
	}
	reportFn := func(stats SatelliteStats) {
		params := map[string]any{
			"nodeId":            id.DeviceID,
			"name":              devName,
			"arch":              runtime.GOOS + "/" + runtime.GOARCH,
			"batteryPct":        stats.BatteryPct,
			"tempC":             stats.TempC,
			"chargeGuard":       stats.ChargeGuard,
			"dnsSinkholeActive": activeSinkhole != nil,
			"dnsBlockedCount":   activeSinkhole.BlockedCount(),
			"buttons":           buttons,
		}
		select {
		case outbound <- satellite.OutboundCommand{Action: "satellite.report", Params: params}:
		default:
		}
	}
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		runSysfsLoop(ctx, *batteryPath, *thermalPath, *guardPath, logger, reportFn)
	}()

	logger.Info("satellite streaming", "host", *hostFlag, "device_id", id.DeviceID, "tier", *tierFlag, "hardware", hw.Enabled)
	err = client.StreamBidirectional(ctx, token, outbound, func(ev satellite.StreamEvent) {
		logger.Info("satellite event", "seq", ev.Seq, "type", ev.Type)
	})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cyberdeck-satellite:", err)
		os.Exit(1)
	}
}
