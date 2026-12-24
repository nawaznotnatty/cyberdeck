package feeds

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func TestFileDropSandboxAndTraversalPrevention(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p, err := New(Config{DropDir: dir})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Reject path traversal, separators, and dotfiles.
	for _, bad := range []string{"../evil.txt", "a/b.txt", `a\b.txt`, "..", ".", ".htaccess", "foo..bar", "x\x00y"} {
		if _, err := p.SaveFile(bad, []byte("x")); err == nil {
			t.Errorf("expected SaveFile(%q) to fail", bad)
		}
		if _, err := p.OpenFilePath(bad); err == nil {
			t.Errorf("expected OpenFilePath(%q) to fail", bad)
		}
	}

	// Accept safe filename and round-trip.
	entry, err := p.SaveFile("report.txt", []byte("hello cyberdeck"))
	if err != nil {
		t.Fatalf("SaveFile valid: %v", err)
	}
	if entry.Name != "report.txt" || entry.Size != 15 {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	resolved, err := p.OpenFilePath("report.txt")
	if err != nil {
		t.Fatalf("OpenFilePath valid: %v", err)
	}
	got, err := os.ReadFile(resolved)
	if err != nil || string(got) != "hello cyberdeck" {
		t.Fatalf("read back failed: %q err=%v", string(got), err)
	}

	// Symlink escape inside drop dir must be rejected.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("secret"), 0o600)
	_ = os.Symlink(outside, filepath.Join(dir, "link.txt"))
	if _, err := p.OpenFilePath("link.txt"); err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
}

func TestRunMacroAndServiceProbes(t *testing.T) {
	t.Parallel()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("tcp listen: %v", err)
	}
	defer ln.Close()

	p, err := New(Config{
		DropDir: t.TempDir(),
		Services: []ServiceProbe{
			{Name: "HTTP OK", Target: ts.URL},
			{Name: "TCP OK", Target: "tcp://" + ln.Addr().String()},
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// Production defaults block loopback; inject local test client/dialer for happy-path httptest checks.
	p.client = &http.Client{Timeout: 2 * time.Second}
	p.dialContext = (&net.Dialer{Timeout: 1500 * time.Millisecond}).DialContext
	for _, sp := range p.cfg.Services {
		st := p.probeService(context.Background(), sp)
		if !st.Up {
			t.Errorf("expected probe %s (%s) up, got %+v", sp.Name, sp.Target, st)
		}
	}
	if _, err := p.RunMacro(context.Background(), providers.MacroAction{}); err == nil {
		t.Fatal("expected empty macro command to fail")
	}
	out, err := p.RunMacro(context.Background(), providers.MacroAction{Command: "echo", Args: []string{"safe-arg"}})
	if err != nil || out != "safe-arg" {
		t.Fatalf("RunMacro got %q err=%v", out, err)
	}
}

type localOnlyTransport struct {
	base http.RoundTripper
}

func (l localOnlyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	if host != "127.0.0.1" && host != "::1" && host != "localhost" {
		return nil, errors.New("offline test transport")
	}
	return l.base.RoundTrip(req)
}

func TestSetServiceProbesAndCached(t *testing.T) {
	t.Parallel()
	ts1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts1.Close()

	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ts2.Close()

	p, err := New(Config{
		DropDir:  t.TempDir(),
		Services: []ServiceProbe{{Name: "First", Target: ts1.URL}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	p.client = &http.Client{Timeout: 2 * time.Second, Transport: localOnlyTransport{base: http.DefaultTransport}}

	// Cached starts empty before any Fetch.
	if c := p.Cached(); len(c.Services) != 0 || !c.UpdatedAt.IsZero() {
		t.Fatalf("expected empty initial Cached(), got %+v", c)
	}

	snap1, err := p.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch 1: %v", err)
	}
	if len(snap1.Services) != 1 || snap1.Services[0].Name != "First" || !snap1.Services[0].Up {
		t.Fatalf("unexpected snap1 services: %+v", snap1.Services)
	}
	cached1 := p.Cached()
	if len(cached1.Services) != 1 || cached1.Services[0].Name != "First" {
		t.Fatalf("Cached() did not reflect Fetch 1: %+v", cached1)
	}

	// SetServiceProbes must replace targets and reset cache immediately.
	p.SetServiceProbes([]ServiceProbe{{Name: "Second", Target: ts2.URL}})
	snap2, err := p.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch 2: %v", err)
	}
	if len(snap2.Services) != 1 || snap2.Services[0].Name != "Second" || snap2.Services[0].Up {
		t.Fatalf("expected Second probe (down 503) immediately after SetServiceProbes, got %+v", snap2.Services)
	}

	// Empty probes leaves Services empty (no hardcoded 127.0.0.1:53 fallback).
	p.SetServiceProbes(nil)
	p.mu.Lock()
	gotServices := append([]ServiceProbe(nil), p.cfg.Services...)
	fetchedZero := p.fetched.IsZero()
	p.mu.Unlock()
	if !fetchedZero {
		t.Fatal("expected fetched timestamp reset after SetServiceProbes")
	}
	if len(gotServices) != 0 {
		t.Fatalf("expected empty default Services, got %+v", gotServices)
	}

	// Concurrent SetServiceProbes + Fetch + Cached under -race.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if idx%2 == 0 {
					p.SetServiceProbes([]ServiceProbe{{Name: "First", Target: ts1.URL}})
				} else {
					_, _ = p.Fetch(context.Background())
					_ = p.Cached()
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestFetchExternalFeedsWithLocalServers(t *testing.T) {
	t.Parallel()
	moon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"result":{"status":{"print_stats":{"state":"printing"}}}}`))
	}))
	defer moon.Close()
	meteo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"current_weather":{"temperature":21.5}}`))
	}))
	defer meteo.Close()
	hn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/topstories.json":
			_, _ = w.Write([]byte(`[101,102]`))
		case "/v0/item/101.json":
			_, _ = w.Write([]byte(`{"title":"Pure Go","url":"https://example.com/go","score":42}`))
		case "/v0/item/102.json":
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer hn.Close()

	p, err := New(Config{
		DropDir:          t.TempDir(),
		Latitude:         12.97,
		Longitude:        77.59,
		MoonrakerURL:     moon.URL,
		OpenMeteoBaseURL: meteo.URL,
		HNBaseURL:        hn.URL,
		HTTPClient:       &http.Client{Timeout: 2 * time.Second},
		Services:         []ServiceProbe{{Name: "Moon", Target: moon.URL}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	snap, err := p.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if snap.Printer == nil || snap.Weather == nil {
		t.Fatalf("expected printer and weather payloads, got %+v", snap)
	}
	if len(snap.HN) != 1 || snap.HN[0].Title != "Pure Go" || snap.HN[0].Score != 42 {
		t.Fatalf("unexpected HN items: %+v", snap.HN)
	}
}

func TestSafeRedirectPolicyBlocksSSRFTargets(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"http://127.0.0.1:9444/admin/v1/status",
		"http://[::1]:9444/",
		"http://localhost:9444/",
		"http://localhost.:9444/",
		"http://sub.localhost:9444/",
		"http://169.254.169.254/latest/meta-data/",
		"http://2852039166/latest/meta-data/",
		"http://0x7f.0.0.1/",
		"http://[fe80::1]/",
		"http://0.0.0.0/",
		"http://224.0.0.1/",
		"file:///etc/passwd",
	} {
		req, err := http.NewRequest("GET", raw, nil)
		if err != nil {
			t.Fatalf("NewRequest(%q): %v", raw, err)
		}
		if err := safeRedirectPolicy(req, []*http.Request{{}}); err == nil {
			t.Errorf("expected redirect to %q to be blocked", raw)
		}
	}
	okReq, _ := http.NewRequest("GET", "https://example.com/data.json", nil)
	if err := safeRedirectPolicy(okReq, []*http.Request{{}}); err != nil {
		t.Fatalf("expected valid https redirect to pass: %v", err)
	}
	if err := safeRedirectPolicy(okReq, make([]*http.Request, 5)); err == nil {
		t.Fatal("expected redirect chain >= 5 to be rejected")
	}
}

type stubResolver struct {
	ips []net.IPAddr
	err error
}

func (s stubResolver) LookupIPAddr(_ context.Context, _ string) ([]net.IPAddr, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.ips, nil
}

func TestDefaultProviderBlocksSSRFAndInvalidSchemes(t *testing.T) {
	t.Parallel()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	p, err := New(Config{DropDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(p.cfg.Services) != 0 {
		t.Fatalf("expected empty default services from New(), got %+v", p.cfg.Services)
	}

	targets := []string{
		ts.URL,
		"HTTP://127.0.0.1:80/",
		"http://localhost./",
		"http://evil.localhost/",
		"http://169.254.169.254/latest/meta-data/",
		"http://2852039166/",
		"tcp://" + ln.Addr().String(),
		"tcp://169.254.169.254:80",
		"tcp://localhost.:53",
		"file:///etc/passwd",
		"ftp://example.com/",
		"udp://8.8.8.8:53",
		"example.com:80",
	}
	for _, tgt := range targets {
		st := p.probeService(context.Background(), ServiceProbe{Name: "blocked", Target: tgt})
		if st.Up {
			t.Errorf("expected default probeService(%q) to be blocked, got %+v", tgt, st)
		}
	}

	// Mixed DNS response containing a disallowed IP must fail before dialing.
	dial := newSafeDialContext(stubResolver{
		ips: []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}, {IP: net.ParseIP("169.254.169.254")}},
	}, time.Second)
	if _, err := dial(context.Background(), "tcp", "example.com:443"); err == nil {
		t.Fatal("expected mixed DNS response containing link-local IP to be rejected")
	}
}

func TestLimitedBufferUTF8Truncation(t *testing.T) {
	t.Parallel()
	b := newLimitedBuffer(5)
	// "abc" (3 bytes) + "é" (2 bytes, U+00E9) + "é" (2 bytes) -> exact 5 bytes fits cleanly.
	_, _ = b.Write([]byte("abcéé"))
	got := b.String()
	if !utf8.ValidString(got) || got != "abcé" {
		t.Fatalf("got %q (valid=%v), want %q", got, utf8.ValidString(got), "abcé")
	}

	// Cut inside 3-byte rune "€" (E2 82 AC): "ab" (2B) + "€" (3B) -> limit 4 cuts to "ab".
	b2 := newLimitedBuffer(4)
	_, _ = b2.Write([]byte("ab€"))
	got2 := b2.String()
	if !utf8.ValidString(got2) || got2 != "ab" {
		t.Fatalf("got %q (valid=%v), want %q", got2, utf8.ValidString(got2), "ab")
	}
}

func TestFetchStampedeDedupAndNoCacheOnCancel(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(80 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	p, err := New(Config{
		DropDir:    t.TempDir(),
		HTTPClient: &http.Client{Timeout: 2 * time.Second},
		Services:   []ServiceProbe{{Name: "Slow", Target: srv.URL}},
		HNBaseURL:  srv.URL + "/hn-disabled",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.Fetch(context.Background()); err != nil {
				t.Errorf("Fetch: %v", err)
			}
		}()
	}
	wg.Wait()
	// Expect exactly 1 probe hit + 1 HN hit (2 total) from 6 concurrent callers.
	if got := hits.Load(); got > 2 {
		t.Fatalf("expected stampede dedup (<=2 upstream hits), got %d", got)
	}

	// Cancelled fetch must not populate cache.
	p.SetServiceProbes([]ServiceProbe{{Name: "Slow", Target: srv.URL}})
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Fetch(cCtx); err == nil {
		t.Fatal("expected error from cancelled Fetch")
	}
	p.mu.Lock()
	fetchedZero := p.fetched.IsZero()
	p.mu.Unlock()
	if !fetchedZero {
		t.Fatal("expected cancelled Fetch not to cache snapshot")
	}
	if !strings.Contains(p.Capability().Backend, "sandbox") {
		t.Fatalf("unexpected backend: %+v", p.Capability())
	}
}
