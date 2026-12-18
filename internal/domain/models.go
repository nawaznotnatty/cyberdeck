package domain

import "time"

// Scope represents an authorization scope string, e.g. "hud:view", "telemetry:read".
type Scope string

const (
	ScopeHUDView       Scope = "hud:view"
	ScopeTelemetryRead Scope = "telemetry:read"
	ScopeMacrosExec    Scope = "macros:exec"
	ScopeAudioWrite    Scope = "audio:write"
	ScopeInputPointer  Scope = "input:pointer"
	ScopeInputKeyboard Scope = "input:keyboard"
	ScopeMirrorView    Scope = "mirror:view"
	ScopeTerminalPTY   Scope = "terminal:pty"
	ScopeOpsAdmin      Scope = "ops:admin"
)

// ValidScopes is the closed set of permissible capability scopes in Cyberdeck.
var ValidScopes = map[Scope]struct{}{
	ScopeHUDView:       {},
	ScopeTelemetryRead: {},
	ScopeMacrosExec:    {},
	ScopeAudioWrite:    {},
	ScopeInputPointer:  {},
	ScopeInputKeyboard: {},
	ScopeMirrorView:    {},
	ScopeTerminalPTY:   {},
	ScopeOpsAdmin:      {},
}

// DefaultNonOwnerScopes are the default scopes granted to non-owner clients on first pairing.
var DefaultNonOwnerScopes = []Scope{ScopeHUDView, ScopeTelemetryRead}

// Coordinate defines the grid position of a widget.
type Coordinate struct {
	Col int `json:"col"`
	Row int `json:"row"`
}

// Span defines the dimension of a widget in grid units.
type Span struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// LocalVar holds a strongly typed local variable for a widget.
type LocalVar struct {
	Name  string      `json:"name"`
	Value interface{} `json:"value"`
}

// Expression represents a bounded arithmetic/boolean expression evaluated on state updates.
type Expression struct {
	Source   string `json:"source"`
	Compiled string `json:"compiled,omitempty"` // Internal representation / cache key
}

// Feedback defines how target visual properties bind to dynamic expressions.
type Feedback struct {
	Mode           string            `json:"mode"` // "boolean"|"advanced"
	TargetProperty string            `json:"target_property"`
	Expr           Expression        `json:"expr"`
	Style          map[string]string `json:"style,omitempty"`
}

// Trigger represents an action executed upon an interaction event.
type Trigger struct {
	ID           string                 `json:"id"`    // Optional identifier for the trigger
	Event        string                 `json:"event"` // e.g. "on_press", "on_release", "on_hold"
	Action       string                 `json:"action"`
	Params       map[string]interface{} `json:"params,omitempty"`
	Enabled      bool                   `json:"enabled"`
	CollectionID string                 `json:"collection_id,omitempty"`
}

// WidgetAction represents an action attached to widget events.
type WidgetAction struct {
	Type   string                 `json:"type"` // "on_press"|"on_release"|"on_hold"
	Action string                 `json:"action"`
	Params map[string]interface{} `json:"params,omitempty"`
}

// MultiSpanWidget models a configurable tile in the deck interface spanning NxM cells.
type MultiSpanWidget struct {
	ID               string                 `json:"id"`
	Title            string                 `json:"title"`
	Coord            Coordinate             `json:"coord"`
	Span             Span                   `json:"span"`
	Sticky           bool                   `json:"sticky"`
	WidgetType       string                 `json:"widget_type"`
	LocalVars        map[string]interface{} `json:"local_vars,omitempty"`
	FeedbackBindings []Feedback             `json:"feedback_bindings,omitempty"`
	Triggers         []Trigger              `json:"triggers,omitempty"`
	Actions          []WidgetAction         `json:"actions,omitempty"`
}

// Page represents a single grid surface composed of multi-span widgets.
type Page struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	GridCols    int               `json:"grid_cols"`
	GridRows    int               `json:"grid_rows"`
	Widgets     []MultiSpanWidget `json:"widgets"`
	AccentColor string            `json:"accent_color,omitempty"`
}

// Collection groups related pages or decks.
type Collection struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Enabled     bool     `json:"enabled"`
	PageIDs     []string `json:"page_ids"`
}

// Deck is the root container configuration holding collections and pages.
type Deck struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	ActivePage  string       `json:"active_page"`
	Pages       []Page       `json:"pages"`
	Collections []Collection `json:"collections,omitempty"`
}

// Device models a paired client device pinned via Ed25519 TOFU.
type Device struct {
	DeviceID      string     `json:"device_id"`
	DeviceName    string     `json:"device_name"`
	PublicKey     string     `json:"pubkey"`
	GrantedScopes []Scope    `json:"granted_scopes"`
	PinnedAt      time.Time  `json:"pinned_at"`
	LastSeenAt    time.Time  `json:"last_seen_at"`
	ClientTier    string     `json:"client_tier"` // "modern", "legacy", or "eink"
	Fingerprint   string     `json:"fingerprint"`
	IsOwner       bool       `json:"is_owner"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
}

// HostMetadata holds machine metadata for the capability manifest.
type HostMetadata struct {
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Hostname      string `json:"hostname"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	CGO           bool   `json:"cgo"`
}

// ProviderStatus describes the availability of a specific host provider.
type ProviderStatus struct {
	Name          string  `json:"name"`
	Available     bool    `json:"available"`
	Reason        string  `json:"reason,omitempty"`
	Tier          string  `json:"tier"`
	RefreshRateHz float64 `json:"refresh_rate_hz"`
}

// CapabilityManifest declares host capabilities, client tier support, and scopes.
type CapabilityManifest struct {
	Version     string              `json:"version"`
	Host        HostMetadata        `json:"host"`
	Providers   []ProviderStatus    `json:"providers"`
	Scopes      []Scope             `json:"scopes"`
	ClientTiers map[string][]string `json:"client_tiers"`
}

// AutomationTrigger represents an automated action tied to an event.
type AutomationTrigger struct {
	ID           string                 `json:"id"`
	Event        string                 `json:"event"`
	Action       string                 `json:"action"`
	Params       map[string]interface{} `json:"params,omitempty"`
	Enabled      bool                   `json:"enabled"`
	CollectionID string                 `json:"collection_id,omitempty"`
}

// TriggerCollection groups automation triggers.
type TriggerCollection struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Enabled    bool     `json:"enabled"`
	TriggerIDs []string `json:"trigger_ids,omitempty"`
}

// ExpressionVar represents a variable for expression evaluation with bounds.
type ExpressionVar struct {
	Name          string `json:"name"`
	Expr          string `json:"expr"`
	MaxEvalPerSec int    `json:"max_eval_per_sec"`
}

// TelemetrySnapshot represents a set of metrics collected from the host OS.
type TelemetrySnapshot struct {
	Timestamp   time.Time              `json:"timestamp"`
	CPUPercent  float64                `json:"cpu_percent"`
	CPUCores    []float64              `json:"cpu_cores,omitempty"`
	MemoryUsed  uint64                 `json:"memory_used_bytes"`
	MemoryTotal uint64                 `json:"memory_total_bytes"`
	NetworkRx   uint64                 `json:"network_rx_bytes_per_sec"`
	NetworkTx   uint64                 `json:"network_tx_bytes_per_sec"`
	DiskUsage   float64                `json:"disk_usage_percent"`
	Custom      map[string]interface{} `json:"custom,omitempty"`
}
