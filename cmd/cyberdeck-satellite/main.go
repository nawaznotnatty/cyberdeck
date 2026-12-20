package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// version is overridden at release build time via -ldflags "-X main.version=X.Y.Z".
var version = "1.1.0"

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
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		domain := strings.ToLower(strings.TrimSuffix(fields[len(fields)-1], "."))
		s.blocklist[domain] = true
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

// ParseDNSQuestionName extracts the QNAME from a DNS query packet.
func ParseDNSQuestionName(pkt []byte) string {
	if len(pkt) < 13 {
		return ""
	}
	i := 12
	var labels []string
	for i < len(pkt) {
		l := int(pkt[i])
		if l == 0 {
			break
		}
		i++
		if i+l > len(pkt) {
			return ""
		}
		labels = append(labels, string(pkt[i:i+l]))
		i += l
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
	return resp
}

func (s *DNSSinkhole) Run(ctx context.Context, listenAddr string, logger *slog.Logger) error {
	pc, err := net.ListenPacket("udp", listenAddr)
	if err != nil {
		return err
	}
	defer pc.Close()
	rCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-rCtx.Done()
		_ = pc.Close()
	}()
	logger.Info("dns sinkhole listening", "addr", listenAddr, "upstream", s.upstream)
	sem := make(chan struct{}, 64)
	buf := make([]byte, 1500)
	for {
		n, remote, err := pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		q := append([]byte(nil), buf[:n]...)
		select {
		case sem <- struct{}{}:
		default:
			continue // Drop excess DNS queries when worker pool is saturated.
		}
		go func() {
			defer func() { <-sem }()
			qname := ParseDNSQuestionName(q)
			if qname != "" && s.IsBlocked(qname) {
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

func watchHWKeys(ctx context.Context, devPath string, logger *slog.Logger) {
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
	defer cancel()
	go func() {
		<-wCtx.Done()
		_ = f.Close()
	}()
	var ev [24]byte // Linux 64-bit input_event (on 32-bit ARM input_event is 16B; check header cleanly)
	for {
		n, err := f.Read(ev[:])
		if err != nil {
			return
		}
		if n >= 16 {
			offset := n - 8
			evType := binary.LittleEndian.Uint16(ev[offset : offset+2])
			evCode := binary.LittleEndian.Uint16(ev[offset+2 : offset+4])
			evVal := int32(binary.LittleEndian.Uint32(ev[offset+4 : offset+8]))
			if evType == 1 && evVal == 1 {
				logger.Info("hwkey press detected", "code", evCode, "device", filepath.Base(devPath))
			}
		}
	}
}

func main() {
	var (
		showVersion = flag.Bool("version", false, "Print satellite version and exit")
		inputDev    = flag.String("input-dev", "", "Optional /dev/input/eventX device for hardware buttons")
		batteryPath = flag.String("battery-path", "/sys/class/power_supply/battery/capacity", "Sysfs battery capacity path")
		thermalPath = flag.String("thermal-path", "/sys/class/thermal/thermal_zone0/temp", "Sysfs thermal path")
		guardPath   = flag.String("charge-guard-path", "", "Optional sysfs charge-limit toggle path")
		dnsListen   = flag.String("dns-listen", "", "Optional local UDP DNS sinkhole listen address (e.g. 127.0.0.1:5353)")
		dnsBlock    = flag.String("dns-blocklist", "", "Optional hosts/domain blocklist file for DNS sinkhole")
		dnsUp       = flag.String("dns-upstream", "1.1.1.1:53", "Upstream DNS server")
	)
	flag.Parse()

	if *showVersion {
		fmt.Printf("cyberdeck-satellite %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("cyberdeck-satellite started", "version", version, "arch", runtime.GOARCH)
	go watchHWKeys(ctx, *inputDev, logger)

	if *dnsListen != "" {
		sh, err := NewDNSSinkhole(*dnsBlock, *dnsUp)
		if err != nil {
			logger.Warn("dns blocklist load failed", "error", err)
		} else {
			go func() {
				if err := sh.Run(ctx, *dnsListen, logger); err != nil {
					logger.Error("dns sinkhole stopped", "error", err)
				}
			}()
		}
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		stats := ReadSysfsStats(*batteryPath, *thermalPath, *guardPath)
		logger.Info("satellite telemetry", "battery_pct", stats.BatteryPct, "temp_c", stats.TempC, "charge_guard", stats.ChargeGuard)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
