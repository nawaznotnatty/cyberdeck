package domain

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxSnippets caps the number of pinned prompt/command snippets in a Deck.
	MaxSnippets = 200
	// MaxSnippetBodyBytes caps snippet body size to match input.keyboard limits.
	MaxSnippetBodyBytes = 4096
	// MaxICSPaths caps local .ics calendar files configured in a Deck.
	MaxICSPaths = 8
	// MaxMQTTScenes caps MQTT scene definitions in a Deck.
	MaxMQTTScenes = 64
	// MaxFleetHosts caps paired remote Cyberdeck hosts in a Deck.
	MaxFleetHosts = 16

	// GlyphGridSize is the fixed width and height of glyph_matrix frames.
	GlyphGridSize = 16
	// MaxGlyphFrames caps animation frame sequences on a glyph_matrix tile.
	MaxGlyphFrames = 16
	// MinGlyphDurationMs is the minimum frame duration in milliseconds.
	MinGlyphDurationMs = 50
	// MaxGlyphDurationMs is the maximum frame duration in milliseconds.
	MaxGlyphDurationMs = 5000
	// DefaultGlyphDurationMs is used when a frame omits durationMs (0).
	DefaultGlyphDurationMs = 250
)

var (
	snippetSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	certFPPattern      = regexp.MustCompile(`^[0-9A-Fa-f]{64}$`)
	macPattern         = regexp.MustCompile(`^([0-9A-Fa-f]{2}[:-]){5}[0-9A-Fa-f]{2}$`)
	tailscaleCGNAT     = netip.MustParsePrefix("100.64.0.0/10")
)

// SnippetDef defines a pinned reusable prompt, command, or reply snippet.
type SnippetDef struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Category string   `json:"category,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Shell    bool     `json:"shell,omitempty"`
}

// IsShell reports whether the snippet is marked as shell-executable (requiring ops:admin + ARMED).
func (s SnippetDef) IsShell() bool {
	return s.Shell || slices.ContainsFunc(s.Tags, func(tag string) bool {
		return strings.EqualFold(strings.TrimSpace(tag), "shell")
	})
}

// CalendarConfig configures read-only local .ics files and optional CalDAV polling.
type CalendarConfig struct {
	ICSPaths   []string `json:"icsPaths,omitempty"`
	CalDAVURL  string   `json:"caldavUrl,omitempty"`
	CalDAVUser string   `json:"caldavUser,omitempty"`
	PollSec    int      `json:"pollSec,omitempty"`
}

// IntegrationConfig configures optional OBS WebSocket v5 and LAN-only MQTT integrations.
type IntegrationConfig struct {
	OBS  *OBSConfig  `json:"obs,omitempty"`
	MQTT *MQTTConfig `json:"mqtt,omitempty"`
}

// OBSConfig configures the built-in OBS Studio WebSocket v5 client.
type OBSConfig struct {
	Enabled       bool   `json:"enabled"`
	URL           string `json:"url"`
	AutoReconnect bool   `json:"autoReconnect,omitempty"`
}

// MQTTConfig configures the opt-in LAN-only MQTT v3.1.1 bridge.
type MQTTConfig struct {
	Enabled     bool        `json:"enabled"`
	Broker      string      `json:"broker"`
	ClientID    string      `json:"clientId,omitempty"`
	Username    string      `json:"username,omitempty"`
	TopicPrefix string      `json:"topicPrefix,omitempty"`
	Scenes      []MQTTScene `json:"scenes,omitempty"`
}

// MQTTScene maps a one-tap desk scene trigger to an MQTT topic and payload.
type MQTTScene struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Topic   string `json:"topic"`
	Payload string `json:"payload"`
	QoS     int    `json:"qos"`
}

// FleetHostRef describes a paired remote Cyberdeck host for multi-host switching and WoL.
type FleetHostRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Origin    string `json:"origin"`
	HostID    string `json:"hostId,omitempty"`
	CertFP    string `json:"certFp,omitempty"`
	TLS       bool   `json:"tls"`
	MAC       string `json:"mac,omitempty"`
	Broadcast string `json:"broadcast,omitempty"`
}

// GlyphFrame defines a single 16x16 dot-matrix sprite frame.
type GlyphFrame struct {
	Pixels     []string          `json:"pixels"`
	Palette    map[string]string `json:"palette,omitempty"`
	DurationMs int               `json:"durationMs,omitempty"`
}

// Validate checks 16x16 grid dimensions, palette colors, and frame duration bounds.
func (f GlyphFrame) Validate() error {
	if len(f.Pixels) != GlyphGridSize {
		return fmt.Errorf("glyph frame must have %d rows, got %d", GlyphGridSize, len(f.Pixels))
	}
	for i, row := range f.Pixels {
		if len(row) != GlyphGridSize {
			return fmt.Errorf("glyph frame row %d must have %d chars, got %d", i, GlyphGridSize, len(row))
		}
	}
	for k, hex := range f.Palette {
		if len(k) != 1 {
			return fmt.Errorf("glyph palette key %q must be a single character", k)
		}
		if !hexColorPattern.MatchString(hex) {
			return fmt.Errorf("glyph palette color %q must match ^#[0-9A-Fa-f]{6}$", hex)
		}
	}
	if f.DurationMs != 0 && (f.DurationMs < MinGlyphDurationMs || f.DurationMs > MaxGlyphDurationMs) {
		return fmt.Errorf("glyph frame durationMs %d out of range [%d..%d]", f.DurationMs, MinGlyphDurationMs, MaxGlyphDurationMs)
	}
	return nil
}

// GlyphAnimation holds the active sprite frame sequence for a glyph_matrix tile.
type GlyphAnimation struct {
	TileID    string       `json:"tileId"`
	Name      string       `json:"name,omitempty"`
	Loop      bool         `json:"loop"`
	Frames    []GlyphFrame `json:"frames"`
	UpdatedAt time.Time    `json:"updatedAt"`
}

// Validate checks tileId, frame count [1..16], and each frame's 16x16 constraints.
func (a GlyphAnimation) Validate() error {
	if strings.TrimSpace(a.TileID) == "" {
		return errors.New("glyph animation tileId is required")
	}
	if len(a.Frames) == 0 || len(a.Frames) > MaxGlyphFrames {
		return fmt.Errorf("glyph frames count %d out of range [1..%d]", len(a.Frames), MaxGlyphFrames)
	}
	for i, f := range a.Frames {
		if err := f.Validate(); err != nil {
			return fmt.Errorf("frame[%d]: %w", i, err)
		}
	}
	return nil
}

// BeaconStatus holds live build/test traffic-light status reported by cyberdeck watch or MCP.
type BeaconStatus struct {
	TileID     string    `json:"tileId"`
	State      string    `json:"state"` // idle | running | pass | fail
	Command    string    `json:"command,omitempty"`
	ExitCode   int       `json:"exitCode"`
	DurationMs int64     `json:"durationMs,omitempty"`
	LastLine   string    `json:"lastLine,omitempty"`
	StartedAt  time.Time `json:"startedAt,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// TallyState tracks studio ON AIR / ON CALL / MUTED perimeter state.
type TallyState struct {
	OnAir            bool      `json:"onAir"`
	OnCall           bool      `json:"onCall"`
	Muted            bool      `json:"muted"`
	MicMuted         bool      `json:"micMuted"`
	PendingApprovals int       `json:"pendingApprovals"`
	AgentsRunning    int       `json:"agentsRunning"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// CalendarEvent represents a parsed upcoming meeting or calendar event.
type CalendarEvent struct {
	UID     string    `json:"uid"`
	Summary string    `json:"summary"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Source  string    `json:"source,omitempty"`
}

// FocusState tracks Pomodoro timer, notification batching, and meeting state.
type FocusState struct {
	Mode             string         `json:"mode"` // idle | work | break
	WorkSec          int            `json:"workSec"`
	BreakSec         int            `json:"breakSec"`
	RemainingSec     int            `json:"remainingSec"`
	EndsAt           *time.Time     `json:"endsAt,omitempty"`
	BatchLowPriority bool           `json:"batchLowPriority"`
	BufferedCount    int            `json:"bufferedCount"`
	InMeeting        bool           `json:"inMeeting"`
	NextMeeting      *CalendarEvent `json:"nextMeeting,omitempty"`
}

// AgentBudgetBucket aggregates token and cost totals for a single model or agent.
type AgentBudgetBucket struct {
	Tokens  int64   `json:"tokens"`
	CostUSD float64 `json:"costUsd"`
}

// DailyAgentBudget summarizes UTC-day token and USD cost burn from SQLite WAL history.
type DailyAgentBudget struct {
	Day          string                       `json:"day"`
	TotalTokens  int64                        `json:"totalTokens"`
	TotalCostUSD float64                      `json:"totalCostUsd"`
	ByModel      map[string]AgentBudgetBucket `json:"byModel"`
	ByAgent      map[string]AgentBudgetBucket `json:"byAgent"`
}

// IsLANAddr reports whether addr is a loopback, RFC1918, Tailscale CGNAT, or IPv6 ULA address,
// explicitly rejecting unspecified, multicast, link-local, and public addresses.
func IsLANAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return false
	}
	if addr.IsLoopback() || addr.IsPrivate() {
		return true
	}
	if addr.Is4() && tailscaleCGNAT.Contains(addr) {
		return true
	}
	return false
}

// IsLANHostname reports whether a non-IP hostname is a local/LAN/Tailscale name.
func IsLANHostname(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if !strings.Contains(h, ".") {
		// Single-label local mDNS/Docker/LAN hostnames (e.g. "mosquitto", "homeassistant").
		return true
	}
	for _, suffix := range []string{".local", ".lan", ".home", ".home.arpa", ".internal", ".localdomain", ".ts.net"} {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	return false
}

// ValidateLANBroker validates that broker is host:port, tcp://, mqtts://, or tls:// targeting a LAN/Tailscale/loopback host.
func ValidateLANBroker(broker string) error {
	raw := strings.TrimSpace(broker)
	if raw == "" {
		return errors.New("mqtt broker is required")
	}
	hostPort := raw
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return fmt.Errorf("invalid mqtt broker url: %w", err)
		}
		switch strings.ToLower(u.Scheme) {
		case "tcp", "mqtts", "tls":
		default:
			return fmt.Errorf("mqtt broker scheme %q must be tcp, mqtts, or tls", u.Scheme)
		}
		if u.User != nil {
			return errors.New("mqtt broker must not embed credentials in url")
		}
		if u.Path != "" && u.Path != "/" {
			return errors.New("mqtt broker url must not contain path")
		}
		hostPort = u.Host
	}
	host, portStr, err := splitHostPortStrict(hostPort)
	if err != nil {
		return fmt.Errorf("invalid mqtt broker %q: %w", broker, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("mqtt broker port %q out of range [1..65535]", portStr)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !IsLANAddr(addr) {
			return fmt.Errorf("mqtt broker ip %s is not LAN/Tailscale/loopback", addr.String())
		}
		return nil
	}
	if !IsLANHostname(host) {
		return fmt.Errorf("mqtt broker host %q rejected by LAN-only policy", host)
	}
	return nil
}

// ValidateCalDAVURLString validates CalDAV URL syntax, scheme, absence of embedded userinfo,
// and rejects link-local metadata, multicast, unspecified, and non-loopback plain http targets.
func ValidateCalDAVURLString(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid caldavUrl: %w", err)
	}
	if u.User != nil {
		return errors.New("caldavUrl must not embed userinfo credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("caldavUrl scheme %q must be http or https", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("caldavUrl host is required")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
			return fmt.Errorf("caldavUrl ip %s is disallowed", addr.String())
		}
		if scheme == "http" && !addr.IsLoopback() {
			return errors.New("caldavUrl over plain http is only permitted for loopback hosts")
		}
		return nil
	}
	if isNonCanonicalNumericIP(host) {
		return fmt.Errorf("caldavUrl host %q uses disallowed non-canonical IP form", host)
	}
	if scheme == "http" && !strings.EqualFold(host, "localhost") && !strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return errors.New("caldavUrl over plain http is only permitted for loopback hosts")
	}
	return nil
}

func isNonCanonicalNumericIP(host string) bool {
	h := strings.TrimSuffix(strings.TrimSpace(host), ".")
	if h == "" {
		return false
	}
	labels := strings.Split(h, ".")
	for _, label := range labels {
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

// ValidateOBSURL validates an OBS WebSocket v5 URL (ws:// or wss:// with non-empty host,
// no userinfo, and no unspecified, multicast, link-local metadata, or non-canonical numeric IP).
func ValidateOBSURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid obs url: %w", err)
	}
	if u.User != nil {
		return errors.New("obs url must not embed userinfo credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "ws" && scheme != "wss" {
		return fmt.Errorf("obs url scheme %q must be ws or wss", u.Scheme)
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return errors.New("obs url host is required")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
			return fmt.Errorf("obs url ip %s is disallowed", addr.String())
		}
		return nil
	}
	if isNonCanonicalNumericIP(host) {
		return fmt.Errorf("obs url host %q uses disallowed non-canonical IP form", host)
	}
	return nil
}

// ValidateFleetOrigin validates a paired peer Cyberdeck origin URL (LAN/Tailscale/loopback http or https).
func ValidateFleetOrigin(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid fleet origin: %w", err)
	}
	if u.User != nil {
		return errors.New("fleet origin must not embed userinfo")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("fleet origin scheme %q must be http or https", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("fleet origin host is required")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !IsLANAddr(addr) {
			return fmt.Errorf("fleet origin ip %s is not LAN/Tailscale/loopback", addr.String())
		}
		return nil
	}
	if !IsLANHostname(host) {
		return fmt.Errorf("fleet origin host %q is not a LAN/Tailscale hostname", host)
	}
	return nil
}

// IsValidMAC reports whether mac matches AA:BB:CC:DD:EE:FF or AA-BB-CC-DD-EE-FF.
func IsValidMAC(mac string) bool {
	return macPattern.MatchString(strings.TrimSpace(mac))
}

func splitHostPortStrict(hostPort string) (string, string, error) {
	if strings.HasPrefix(hostPort, "[") {
		end := strings.IndexByte(hostPort, ']')
		if end <= 1 || end+1 >= len(hostPort) || hostPort[end+1] != ':' {
			return "", "", errors.New("malformed bracketed host:port")
		}
		return hostPort[1:end], hostPort[end+2:], nil
	}
	idx := strings.LastIndexByte(hostPort, ':')
	if idx <= 0 || idx+1 >= len(hostPort) {
		return "", "", errors.New("missing host or port")
	}
	host := hostPort[:idx]
	if strings.ContainsRune(host, ':') {
		return "", "", errors.New("ipv6 address must be bracketed")
	}
	return host, hostPort[idx+1:], nil
}

func validateSnippets(snippets []SnippetDef) error {
	if len(snippets) > MaxSnippets {
		return fmt.Errorf("snippets count %d exceeds max %d", len(snippets), MaxSnippets)
	}
	seen := make(map[string]bool, len(snippets))
	for i, s := range snippets {
		if !snippetSlugPattern.MatchString(s.ID) {
			return fmt.Errorf("snippet[%d] id %q must match ^[a-z0-9][a-z0-9_-]{0,63}$", i, s.ID)
		}
		if seen[s.ID] {
			return fmt.Errorf("duplicate snippet id: %q", s.ID)
		}
		seen[s.ID] = true
		if strings.TrimSpace(s.Title) == "" {
			return fmt.Errorf("snippet %q title is required", s.ID)
		}
		if len(s.Body) == 0 || len(s.Body) > MaxSnippetBodyBytes {
			return fmt.Errorf("snippet %q body length %d out of range [1..%d]", s.ID, len(s.Body), MaxSnippetBodyBytes)
		}
	}
	return nil
}

func validateAndNormalizeCalendar(cal *CalendarConfig) error {
	if cal == nil {
		return nil
	}
	if len(cal.ICSPaths) > MaxICSPaths {
		return fmt.Errorf("calendar icsPaths count %d exceeds max %d", len(cal.ICSPaths), MaxICSPaths)
	}
	for i, p := range cal.ICSPaths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || strings.ContainsRune(p, '\x00') {
			return fmt.Errorf("calendar icsPaths[%d] is empty or contains NUL", i)
		}
		if !strings.HasSuffix(strings.ToLower(trimmed), ".ics") {
			return fmt.Errorf("calendar icsPaths[%d] %q must end with .ics", i, p)
		}
	}
	if strings.TrimSpace(cal.CalDAVURL) != "" {
		if err := ValidateCalDAVURLString(cal.CalDAVURL); err != nil {
			return err
		}
	}
	if cal.PollSec == 0 {
		cal.PollSec = 120
	} else if cal.PollSec < 30 {
		cal.PollSec = 30
	} else if cal.PollSec > 3600 {
		cal.PollSec = 3600
	}
	return nil
}

func validateIntegrations(cfg *IntegrationConfig) error {
	if cfg == nil {
		return nil
	}
	if cfg.OBS != nil {
		if cfg.OBS.Enabled || strings.TrimSpace(cfg.OBS.URL) != "" {
			if err := ValidateOBSURL(cfg.OBS.URL); err != nil {
				return err
			}
		}
	}
	if cfg.MQTT != nil {
		if cfg.MQTT.Enabled || strings.TrimSpace(cfg.MQTT.Broker) != "" {
			if err := ValidateLANBroker(cfg.MQTT.Broker); err != nil {
				return err
			}
		}
		if len(cfg.MQTT.TopicPrefix) > 65535 || strings.ContainsAny(cfg.MQTT.TopicPrefix, "\x00+#") {
			return errors.New("mqtt topicPrefix must not contain NUL or wildcards (+, #) and must be <= 65535 bytes")
		}
		if len(cfg.MQTT.Scenes) > MaxMQTTScenes {
			return fmt.Errorf("mqtt scenes count %d exceeds max %d", len(cfg.MQTT.Scenes), MaxMQTTScenes)
		}
		seenScenes := make(map[string]bool, len(cfg.MQTT.Scenes))
		for i, sc := range cfg.MQTT.Scenes {
			if strings.TrimSpace(sc.ID) == "" {
				return fmt.Errorf("mqtt scene[%d] id is required", i)
			}
			if seenScenes[sc.ID] {
				return fmt.Errorf("duplicate mqtt scene id: %q", sc.ID)
			}
			seenScenes[sc.ID] = true
			if strings.TrimSpace(sc.Topic) == "" {
				return fmt.Errorf("mqtt scene %q topic is required", sc.ID)
			}
			if len(sc.Topic) > 65535 || strings.ContainsAny(sc.Topic, "\x00+#") {
				return fmt.Errorf("mqtt scene %q topic must not contain NUL or wildcards (+, #) and must be <= 65535 bytes", sc.ID)
			}
			if sc.QoS != 0 && sc.QoS != 1 {
				return fmt.Errorf("mqtt scene %q qos %d must be 0 or 1", sc.ID, sc.QoS)
			}
		}
	}
	return nil
}

func validateFleetHosts(hosts []FleetHostRef) error {
	if len(hosts) > MaxFleetHosts {
		return fmt.Errorf("fleetHosts count %d exceeds max %d", len(hosts), MaxFleetHosts)
	}
	seen := make(map[string]bool, len(hosts))
	for i, h := range hosts {
		if !themeSlugPattern.MatchString(h.ID) {
			return fmt.Errorf("fleetHost[%d] id %q must match ^[a-z0-9-]{1,64}$", i, h.ID)
		}
		if seen[h.ID] {
			return fmt.Errorf("duplicate fleetHost id: %q", h.ID)
		}
		seen[h.ID] = true
		if strings.TrimSpace(h.Name) == "" {
			return fmt.Errorf("fleetHost %q name is required", h.ID)
		}
		if err := ValidateFleetOrigin(h.Origin); err != nil {
			return fmt.Errorf("fleetHost %q: %w", h.ID, err)
		}
		u, _ := url.Parse(strings.TrimSpace(h.Origin))
		isHTTPS := u != nil && strings.EqualFold(u.Scheme, "https")
		if h.TLS && !isHTTPS {
			return fmt.Errorf("fleetHost %q has tls=true with non-https origin", h.ID)
		}
		if isHTTPS && !certFPPattern.MatchString(strings.TrimSpace(h.CertFP)) {
			return fmt.Errorf("fleetHost %q with https origin requires 64-char hex certFp", h.ID)
		}
		if strings.TrimSpace(h.CertFP) != "" && !certFPPattern.MatchString(strings.TrimSpace(h.CertFP)) {
			return fmt.Errorf("fleetHost %q certFp must be 64-char hex", h.ID)
		}
		if strings.TrimSpace(h.MAC) != "" && !IsValidMAC(h.MAC) {
			return fmt.Errorf("fleetHost %q mac %q is invalid", h.ID, h.MAC)
		}
		if strings.TrimSpace(h.Broadcast) != "" {
			addr, err := netip.ParseAddr(strings.TrimSpace(h.Broadcast))
			if err != nil || !addr.Is4() {
				return fmt.Errorf("fleetHost %q broadcast %q must be a valid IPv4 address", h.ID, h.Broadcast)
			}
			isBcast := addr == netip.MustParseAddr("255.255.255.255")
			if !isBcast && !IsLANAddr(addr) {
				return fmt.Errorf("fleetHost %q broadcast %q must be 255.255.255.255 or a LAN/loopback IPv4", h.ID, h.Broadcast)
			}
		}
	}
	return nil
}
