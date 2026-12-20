package feeds

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const MaxDropFileBytes = 50 << 20 // 50 MB hard cap per LAN file drop

const (
	defaultOpenMeteoBaseURL = "https://api.open-meteo.com"
	defaultHNBaseURL        = "https://hacker-news.firebaseio.com"
)

// ServiceProbe aliases providers.ServiceProbe for backwards compatibility.
type ServiceProbe = providers.ServiceProbe

// Config configures optional feed integrations.
type Config struct {
	DropDir          string
	Latitude         float64
	Longitude        float64
	MoonrakerURL     string
	OpenMeteoBaseURL string
	HNBaseURL        string
	HTTPClient       *http.Client
	Services         []ServiceProbe
}

// Provider implements FeedsProvider (weather, HN, markets, Service Radar, Moonraker, clipboard, sandboxed file drop, macros).
type Provider struct {
	mu       sync.Mutex
	cfg      Config
	client   *http.Client
	cached   providers.FeedSnapshot
	fetched  time.Time
	probeGen uint64
}

// New creates a Feeds provider with a strict sandboxed drop directory.
func New(cfg Config) (*Provider, error) {
	if cfg.DropDir == "" {
		cfg.DropDir = filepath.Join(os.TempDir(), "cyberdeck-drop")
	}
	abs, err := filepath.Abs(cfg.DropDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, fmt.Errorf("create drop dir: %w", err)
	}
	cfg.DropDir = abs
	if cfg.OpenMeteoBaseURL == "" {
		cfg.OpenMeteoBaseURL = defaultOpenMeteoBaseURL
	}
	if cfg.HNBaseURL == "" {
		cfg.HNBaseURL = defaultHNBaseURL
	}
	if len(cfg.Services) == 0 {
		cfg.Services = []ServiceProbe{
			{Name: "Local DNS", Target: "tcp://127.0.0.1:53"},
		}
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout:       4 * time.Second,
			CheckRedirect: safeRedirectPolicy,
		}
	}
	return &Provider{
		cfg:    cfg,
		client: client,
	}, nil
}

// safeRedirectPolicy blocks SSRF redirect hops to non-HTTP(S) schemes, loopback,
// link-local/metadata ranges (e.g. 169.254.169.254), and chains deeper than 5 hops.
func safeRedirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("redirect to disallowed scheme %q", req.URL.Scheme)
	}
	host := req.URL.Hostname()
	if strings.EqualFold(host, "localhost") {
		return errors.New("redirect to loopback blocked")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("redirect to restricted IP %s blocked", ip)
		}
	}
	return nil
}

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "pure-go-http+sandbox", Detail: p.cfg.DropDir}
}

// SetServiceProbes atomically replaces configured Service Radar probes and invalidates the feed cache.
// If probes is empty, it falls back to the default Local DNS probe.
func (p *Provider) SetServiceProbes(probes []ServiceProbe) {
	p.mu.Lock()
	if len(probes) == 0 {
		p.cfg.Services = []ServiceProbe{
			{Name: "Local DNS", Target: "tcp://127.0.0.1:53"},
		}
	} else {
		cp := make([]ServiceProbe, len(probes))
		copy(cp, probes)
		p.cfg.Services = cp
	}
	p.fetched = time.Time{}
	p.probeGen++
	p.mu.Unlock()
}

// Cached returns the latest cached FeedSnapshot without blocking on network I/O.
func (p *Provider) Cached() providers.FeedSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneFeedSnapshot(p.cached)
}

func cloneFeedSnapshot(in providers.FeedSnapshot) providers.FeedSnapshot {
	out := in
	if in.HN != nil {
		out.HN = append([]providers.FeedItem(nil), in.HN...)
	}
	if in.Markets != nil {
		out.Markets = append([]providers.MarketQuote(nil), in.Markets...)
	}
	if in.Services != nil {
		out.Services = append([]providers.ServiceStatus(nil), in.Services...)
	}
	return out
}

func (p *Provider) Fetch(ctx context.Context) (providers.FeedSnapshot, error) {
	p.mu.Lock()
	if !p.fetched.IsZero() && time.Since(p.fetched) < 30*time.Second {
		snap := cloneFeedSnapshot(p.cached)
		p.mu.Unlock()
		return snap, nil
	}
	services := append([]ServiceProbe(nil), p.cfg.Services...)
	moonrakerURL := p.cfg.MoonrakerURL
	openMeteoBase := p.cfg.OpenMeteoBaseURL
	hnBase := p.cfg.HNBaseURL
	lat := p.cfg.Latitude
	lon := p.cfg.Longitude
	gen := p.probeGen
	p.mu.Unlock()

	snap := providers.FeedSnapshot{UpdatedAt: time.Now().UTC()}

	for _, sp := range services {
		snap.Services = append(snap.Services, p.probeService(ctx, sp))
	}
	if moonrakerURL != "" {
		if pr, err := p.fetchJSON(ctx, strings.TrimRight(moonrakerURL, "/")+"/printer/objects/query?print_stats&extruder&heater_bed"); err == nil {
			snap.Printer = pr
		}
	}
	if lat != 0 || lon != 0 {
		u := fmt.Sprintf("%s/v1/forecast?latitude=%.4f&longitude=%.4f&current_weather=true", strings.TrimRight(openMeteoBase, "/"), lat, lon)
		if w, err := p.fetchJSON(ctx, u); err == nil {
			snap.Weather = w
		}
	}
	if items, err := p.fetchHN(ctx, hnBase, 5); err == nil {
		snap.HN = items
	}

	p.mu.Lock()
	if p.probeGen == gen {
		p.cached = cloneFeedSnapshot(snap)
		p.fetched = time.Now()
	}
	p.mu.Unlock()
	return snap, nil
}

func (p *Provider) RunMacro(ctx context.Context, macro providers.MacroAction) (string, error) {
	if strings.TrimSpace(macro.Command) == "" {
		return "", errors.New("macro command is empty")
	}
	// Never invoke implicit shell string evaluation; execute binary + explicit args only.
	execCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(execCtx, macro.Command, macro.Args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	out := buf.String()
	if len(out) > 4096 {
		out = out[:4096]
	}
	return strings.TrimSpace(out), err
}
