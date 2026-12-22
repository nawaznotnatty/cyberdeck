package feeds

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const MaxDropFileBytes = 50 << 20 // 50 MB hard cap per LAN file drop

const (
	defaultOpenMeteoBaseURL = "https://api.open-meteo.com"
	defaultHNBaseURL        = "https://hacker-news.firebaseio.com"
	maxMacroOutputBytes     = 4096
	feedDialTimeout         = 1500 * time.Millisecond
	feedHTTPTimeout         = 4 * time.Second
	feedWorkerLimit         = 4
)

type ipAddrResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

type fetchCall struct {
	done chan struct{}
	gen  uint64
	snap providers.FeedSnapshot
	err  error
}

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
	mu          sync.Mutex
	cfg         Config
	client      *http.Client
	dialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	cached      providers.FeedSnapshot
	fetched     time.Time
	probeGen    uint64
	inFlight    *fetchCall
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
	if len(cfg.Services) > 0 {
		cp := make([]ServiceProbe, len(cfg.Services))
		copy(cp, cfg.Services)
		cfg.Services = cp
	}
	safeDial := newSafeDialContext(net.DefaultResolver, feedDialTimeout)
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout:       feedHTTPTimeout,
			CheckRedirect: safeRedirectPolicy,
			Transport:     newSafeTransport(net.DefaultResolver),
		}
	}
	return &Provider{
		cfg:         cfg,
		client:      client,
		dialContext: safeDial,
	}, nil
}

func newSafeTransport(resolver ipAddrResolver) *http.Transport {
	return &http.Transport{
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: feedHTTPTimeout,
		DialContext:         newSafeDialContext(resolver, feedHTTPTimeout),
	}
}

// newSafeDialContext resolves host once, validates every returned IP against SSRF rules,
// and dials the validated IP directly to prevent DNS rebinding while keeping TLS ServerName intact.
func newSafeDialContext(resolver ipAddrResolver, timeout time.Duration) func(context.Context, string, string) (net.Conn, error) {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	dialer := &net.Dialer{Timeout: timeout}
	return func(dctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("invalid dial addr %q: %w", addr, err)
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			if err := validateFeedIP(ip); err != nil {
				return nil, err
			}
			return dialer.DialContext(dctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}
		if err := validateFeedHost(host); err != nil {
			return nil, err
		}
		ips, err := resolver.LookupIPAddr(dctx, host)
		if err != nil {
			return nil, fmt.Errorf("resolve host %q: %w", host, err)
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("resolve host %q: no addresses returned", host)
		}
		validated := make([]netip.Addr, 0, len(ips))
		for _, ipAddr := range ips {
			ip, ok := netip.AddrFromSlice(ipAddr.IP)
			if !ok {
				return nil, fmt.Errorf("host %q resolved invalid address", host)
			}
			ip = ip.Unmap()
			if err := validateFeedIP(ip); err != nil {
				return nil, fmt.Errorf("host %q resolved disallowed IP %s: %w", host, ip.String(), err)
			}
			validated = append(validated, ip)
		}
		ordered := make([]netip.Addr, 0, len(validated))
		for _, ip := range validated {
			if ip.Is4() {
				ordered = append(ordered, ip)
			}
		}
		for _, ip := range validated {
			if !ip.Is4() {
				ordered = append(ordered, ip)
			}
		}
		var lastErr error
		for _, ip := range ordered {
			conn, err := dialer.DialContext(dctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
			if dctx.Err() != nil {
				break
			}
		}
		return nil, lastErr
	}
}

func validateFeedHost(host string) error {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" {
		return errors.New("empty host rejected")
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return errors.New("loopback host blocked")
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return validateFeedIP(ip)
	}
	if isNonCanonicalNumericIP(h) {
		return fmt.Errorf("non-canonical numeric host %q blocked", host)
	}
	return nil
}

func validateFeedIP(addr netip.Addr) error {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return errors.New("invalid IP address")
	}
	if addr.IsLoopback() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return fmt.Errorf("restricted IP %s blocked", addr.String())
	}
	return nil
}

func isNonCanonicalNumericIP(host string) bool {
	h := strings.TrimSuffix(strings.TrimSpace(host), ".")
	if h == "" {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" {
			return false
		}
		if strings.HasPrefix(label, "0x") || strings.HasPrefix(label, "0X") {
			hexPart := label[2:]
			if hexPart == "" {
				return false
			}
			for i := 0; i < len(hexPart); i++ {
				c := hexPart[i]
				if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
					return false
				}
			}
			continue
		}
		for i := 0; i < len(label); i++ {
			if label[i] < '0' || label[i] > '9' {
				return false
			}
		}
	}
	return true
}

// safeRedirectPolicy blocks SSRF redirect hops to non-HTTP(S) schemes, loopback,
// link-local/metadata ranges (e.g. 169.254.169.254), non-canonical numeric hosts,
// multicast/unspecified IPs, and chains deeper than 5 hops.
func safeRedirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("redirect to disallowed scheme %q", req.URL.Scheme)
	}
	if err := validateFeedHost(req.URL.Hostname()); err != nil {
		return fmt.Errorf("redirect blocked: %w", err)
	}
	return nil
}

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "pure-go-http+sandbox", Detail: p.cfg.DropDir}
}

// SetServiceProbes atomically replaces configured Service Radar probes and invalidates the feed cache.
func (p *Provider) SetServiceProbes(probes []ServiceProbe) {
	p.mu.Lock()
	if len(probes) == 0 {
		p.cfg.Services = nil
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
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		p.mu.Lock()
		if !p.fetched.IsZero() && time.Since(p.fetched) < 30*time.Second {
			snap := cloneFeedSnapshot(p.cached)
			p.mu.Unlock()
			return snap, nil
		}
		if call := p.inFlight; call != nil && call.gen == p.probeGen {
			p.mu.Unlock()
			select {
			case <-call.done:
				return cloneFeedSnapshot(call.snap), call.err
			case <-ctx.Done():
				return providers.FeedSnapshot{}, ctx.Err()
			}
		}
		services := append([]ServiceProbe(nil), p.cfg.Services...)
		moonrakerURL := p.cfg.MoonrakerURL
		openMeteoBase := p.cfg.OpenMeteoBaseURL
		hnBase := p.cfg.HNBaseURL
		lat := p.cfg.Latitude
		lon := p.cfg.Longitude
		gen := p.probeGen
		call := &fetchCall{done: make(chan struct{}), gen: gen}
		p.inFlight = call
		p.mu.Unlock()

		snap := providers.FeedSnapshot{UpdatedAt: time.Now().UTC()}
		sem := make(chan struct{}, feedWorkerLimit)
		var wg sync.WaitGroup
		var resMu sync.Mutex

		if len(services) > 0 {
			snap.Services = make([]providers.ServiceStatus, len(services))
			for i, sp := range services {
				i, sp := i, sp
				wg.Add(1)
				go func() {
					defer wg.Done()
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-ctx.Done():
						snap.Services[i] = providers.ServiceStatus{Name: sp.Name, Target: sp.Target, Detail: ctx.Err().Error()}
						return
					}
					st := p.probeService(ctx, sp)
					resMu.Lock()
					snap.Services[i] = st
					resMu.Unlock()
				}()
			}
		}
		if moonrakerURL != "" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				if pr, err := p.fetchJSON(ctx, strings.TrimRight(moonrakerURL, "/")+"/printer/objects/query?print_stats&extruder&heater_bed"); err == nil {
					resMu.Lock()
					snap.Printer = pr
					resMu.Unlock()
				}
			}()
		}
		if lat != 0 || lon != 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				u := fmt.Sprintf("%s/v1/forecast?latitude=%.4f&longitude=%.4f&current_weather=true", strings.TrimRight(openMeteoBase, "/"), lat, lon)
				if w, err := p.fetchJSON(ctx, u); err == nil {
					resMu.Lock()
					snap.Weather = w
					resMu.Unlock()
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if items, err := p.fetchHN(ctx, hnBase, 5); err == nil {
				resMu.Lock()
				snap.HN = items
				resMu.Unlock()
			}
		}()

		wg.Wait()

		err := ctx.Err()
		call.snap = cloneFeedSnapshot(snap)
		call.err = err

		p.mu.Lock()
		if p.inFlight == call {
			p.inFlight = nil
		}
		if err == nil && p.probeGen == gen {
			p.cached = cloneFeedSnapshot(snap)
			p.fetched = time.Now()
		}
		p.mu.Unlock()
		close(call.done)
		return snap, err
	}
}

func (p *Provider) RunMacro(ctx context.Context, macro providers.MacroAction) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(macro.Command) == "" {
		return "", errors.New("macro command is empty")
	}
	// Never invoke implicit shell string evaluation; execute binary + explicit args only.
	execCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(execCtx, macro.Command, macro.Args...)
	configureMacroCmd(cmd)
	buf := newLimitedBuffer(maxMacroOutputBytes)
	cmd.Stdout = buf
	cmd.Stderr = buf
	err := cmd.Run()
	return strings.TrimSpace(buf.String()), err
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newLimitedBuffer(limit int) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.limit - b.buf.Len()
	if rem <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		_, _ = b.buf.Write(p[:rem])
		b.truncated = true
		return len(p), nil
	}
	_, _ = b.buf.Write(p)
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	raw := b.buf.Bytes()
	if b.truncated {
		raw = truncateUTF8(raw, b.limit)
	}
	return string(raw)
}

func truncateUTF8(b []byte, limit int) []byte {
	if len(b) > limit {
		b = b[:limit]
	}
	start := len(b)
	for start > 0 && len(b)-start < utf8.UTFMax && !utf8.RuneStart(b[start-1]) {
		start--
	}
	if start > 0 && utf8.RuneStart(b[start-1]) && !utf8.FullRune(b[start-1:]) {
		return b[:start-1]
	}
	return b
}
