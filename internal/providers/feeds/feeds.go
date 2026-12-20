package feeds

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const MaxDropFileBytes = 50 << 20 // 50 MB hard cap per LAN file drop

// ServiceProbe configures a Service Radar TCP/HTTP health probe.
type ServiceProbe struct {
	Name   string `json:"name"`
	Target string `json:"target"` // http(s)://... or tcp://host:port
}

// Config configures optional feed integrations.
type Config struct {
	DropDir      string
	Latitude     float64
	Longitude    float64
	MoonrakerURL string
	Services     []ServiceProbe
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
	if len(cfg.Services) == 0 {
		cfg.Services = []ServiceProbe{
			{Name: "Local DNS", Target: "tcp://127.0.0.1:53"},
		}
	}
	return &Provider{
		cfg:    cfg,
		client: &http.Client{Timeout: 4 * time.Second},
	}, nil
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
	lat := p.cfg.Latitude
	lon := p.cfg.Longitude
	gen := p.probeGen
	p.mu.Unlock()

	snap := providers.FeedSnapshot{UpdatedAt: time.Now().UTC()}

	// Service Radar TCP/HTTP probes (local/fast).
	for _, sp := range services {
		snap.Services = append(snap.Services, p.probeService(ctx, sp))
	}

	// Optional Moonraker 3D printer status.
	if moonrakerURL != "" {
		if pr, err := p.fetchJSON(ctx, strings.TrimRight(moonrakerURL, "/")+"/printer/objects/query?print_stats&extruder&heater_bed"); err == nil {
			snap.Printer = pr
		}
	}

	// Open-Meteo weather (when coordinates provided).
	if lat != 0 || lon != 0 {
		u := fmt.Sprintf("https://api.open-meteo.com/v1/forecast?latitude=%.4f&longitude=%.4f&current_weather=true", lat, lon)
		if w, err := p.fetchJSON(ctx, u); err == nil {
			snap.Weather = w
		}
	}

	// Hacker News top stories (best-effort, strictly capped at 5 items).
	if items, err := p.fetchHN(ctx, 5); err == nil {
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

func (p *Provider) probeService(ctx context.Context, sp ServiceProbe) providers.ServiceStatus {
	start := time.Now()
	res := providers.ServiceStatus{Name: sp.Name, Target: sp.Target}
	if strings.HasPrefix(sp.Target, "http://") || strings.HasPrefix(sp.Target, "https://") {
		req, err := http.NewRequestWithContext(ctx, "GET", sp.Target, nil)
		if err != nil {
			res.Detail = err.Error()
			return res
		}
		resp, err := p.client.Do(req)
		res.LatencyMs = time.Since(start).Milliseconds()
		if err != nil {
			res.Detail = err.Error()
			return res
		}
		_ = resp.Body.Close()
		res.Up = resp.StatusCode < 500
		res.Detail = resp.Status
		return res
	}
	addr := strings.TrimPrefix(sp.Target, "tcp://")
	d := net.Dialer{Timeout: 1500 * time.Millisecond}
	conn, err := d.DialContext(ctx, "tcp", addr)
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.Detail = err.Error()
		return res
	}
	_ = conn.Close()
	res.Up = true
	res.Detail = "open"
	return res
}

func (p *Provider) fetchJSON(ctx context.Context, url string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (p *Provider) fetchHN(ctx context.Context, max int) ([]providers.FeedItem, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://hacker-news.firebaseio.com/v0/topstories.json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("hn status %d", resp.StatusCode)
	}
	var ids []int
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128*1024)).Decode(&ids); err != nil {
		return nil, err
	}
	if len(ids) > max {
		ids = ids[:max]
	}
	out := make([]providers.FeedItem, 0, len(ids))
	for _, id := range ids {
		m, err := p.fetchJSON(ctx, fmt.Sprintf("https://hacker-news.firebaseio.com/v0/item/%d.json", id))
		if err != nil {
			continue
		}
		title, _ := m["title"].(string)
		u, _ := m["url"].(string)
		score, _ := m["score"].(float64)
		if title != "" {
			out = append(out, providers.FeedItem{Title: title, URL: u, Score: int(score)})
		}
	}
	return out, nil
}

func (p *Provider) ReadClipboard(ctx context.Context) (string, error) {
	switch runtime.GOOS {
	case "linux":
		for _, tool := range [][]string{{"wl-paste", "--no-newline"}, {"xclip", "-o", "-selection", "clipboard"}} {
			if path, err := exec.LookPath(tool[0]); err == nil {
				out, err := exec.CommandContext(ctx, path, tool[1:]...).Output()
				if err == nil {
					return string(out), nil
				}
			}
		}
	case "darwin":
		out, err := exec.CommandContext(ctx, "pbpaste").Output()
		return string(out), err
	case "windows":
		out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", "Get-Clipboard").Output()
		return strings.TrimRight(string(out), "\r\n"), err
	}
	return "", errors.New("clipboard utility unavailable")
}

func (p *Provider) WriteClipboard(ctx context.Context, text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		if path, err := exec.LookPath("wl-copy"); err == nil {
			cmd = exec.CommandContext(ctx, path)
		} else if path, err := exec.LookPath("xclip"); err == nil {
			cmd = exec.CommandContext(ctx, path, "-selection", "clipboard")
		} else {
			return errors.New("wl-copy/xclip not found")
		}
	case "darwin":
		cmd = exec.CommandContext(ctx, "pbcopy")
	case "windows":
		cmd = exec.CommandContext(ctx, "clip")
	default:
		return errors.New("clipboard unsupported")
	}
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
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

func (p *Provider) ListFiles() ([]providers.FileEntry, error) {
	entries, err := os.ReadDir(p.cfg.DropDir)
	if err != nil {
		return nil, err
	}
	out := make([]providers.FileEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, providers.FileEntry{Name: e.Name(), Size: info.Size(), ModTime: info.ModTime().UTC()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out, nil
}

// SanitizeDropName rejects traversal (..), absolute paths, separators, and control characters.
func SanitizeDropName(name string) (string, error) {
	if name == "" || len(name) > 180 {
		return "", errors.New("invalid filename length")
	}
	if strings.ContainsAny(name, `/\:`+"\x00") || name == "." || name == ".." || strings.Contains(name, "..") || strings.HasPrefix(name, ".") {
		return "", errors.New("path traversal or dotfile rejected")
	}
	base := filepath.Base(name)
	if base != name {
		return "", errors.New("invalid filename")
	}
	return base, nil
}

func (p *Provider) SaveFile(name string, data []byte) (providers.FileEntry, error) {
	clean, err := SanitizeDropName(name)
	if err != nil {
		return providers.FileEntry{}, err
	}
	if len(data) > MaxDropFileBytes {
		return providers.FileEntry{}, fmt.Errorf("file exceeds %d byte cap", MaxDropFileBytes)
	}
	target := filepath.Join(p.cfg.DropDir, clean)
	if !strings.HasPrefix(target, p.cfg.DropDir+string(os.PathSeparator)) {
		return providers.FileEntry{}, errors.New("sandbox root escape rejected")
	}
	// Reject existing symlinks inside sandbox.
	if fi, err := os.Lstat(target); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return providers.FileEntry{}, errors.New("symlink target rejected")
	}
	tmp, err := os.CreateTemp(p.cfg.DropDir, ".drop-*")
	if err != nil {
		return providers.FileEntry{}, err
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return providers.FileEntry{}, err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return providers.FileEntry{}, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return providers.FileEntry{}, err
	}
	if err := tmp.Close(); err != nil {
		return providers.FileEntry{}, err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return providers.FileEntry{}, err
	}
	keep = true
	info, err := os.Stat(target)
	if err != nil {
		return providers.FileEntry{}, err
	}
	return providers.FileEntry{Name: clean, Size: info.Size(), ModTime: info.ModTime().UTC()}, nil
}

func (p *Provider) OpenFilePath(name string) (string, error) {
	clean, err := SanitizeDropName(name)
	if err != nil {
		return "", err
	}
	target := filepath.Join(p.cfg.DropDir, clean)
	fi, err := os.Lstat(target)
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
		return "", errors.New("disallowed file type")
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(resolved, p.cfg.DropDir+string(os.PathSeparator)) {
		return "", errors.New("symlink escaped sandbox root")
	}
	return resolved, nil
}
