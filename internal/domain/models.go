package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Scope identifies a least-privilege capability granted to a paired device.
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

// AllScopes returns every defined capability scope.
func AllScopes() []Scope {
	return []Scope{
		ScopeHUDView,
		ScopeTelemetryRead,
		ScopeMacrosExec,
		ScopeAudioWrite,
		ScopeInputPointer,
		ScopeInputKeyboard,
		ScopeMirrorView,
		ScopeTerminalPTY,
		ScopeOpsAdmin,
	}
}

// DefaultNonOwnerScopes returns the strict least-privilege default for non-owner devices.
func DefaultNonOwnerScopes() []Scope {
	return []Scope{ScopeHUDView, ScopeTelemetryRead}
}

// DefaultOwnerSafeScopes returns the default owner scopes excluding high-risk scopes until explicitly granted.
func DefaultOwnerSafeScopes() []Scope {
	return []Scope{
		ScopeHUDView,
		ScopeTelemetryRead,
		ScopeMacrosExec,
		ScopeAudioWrite,
		ScopeMirrorView,
	}
}

// IsValidScope reports whether s is a recognized capability scope.
func IsValidScope(s Scope) bool {
	return slices.Contains(AllScopes(), s)
}

// IsHighRiskScope reports whether s requires explicit grant and/or ARMED interlock.
func IsHighRiskScope(s Scope) bool {
	switch s {
	case ScopeInputPointer, ScopeInputKeyboard, ScopeTerminalPTY, ScopeOpsAdmin:
		return true
	default:
		return false
	}
}

// RequiresArmInterlock reports whether executing actions under s requires a LOCKED->ARMED token.
func RequiresArmInterlock(s Scope) bool {
	return s == ScopeTerminalPTY || s == ScopeOpsAdmin
}

// NormalizeScopes deduplicates, validates, and sorts scopes in canonical order.
func NormalizeScopes(in []Scope) ([]Scope, error) {
	seen := make(map[Scope]bool, len(in))
	out := make([]Scope, 0, len(in))
	for _, s := range in {
		if !IsValidScope(s) {
			return nil, fmt.Errorf("unknown capability scope: %q", s)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// Deck is the authoritative configuration model persisted atomically.
type Deck struct {
	Version        int                `json:"version"`
	Name           string             `json:"name"`
	Theme          string             `json:"theme"` // dark | light | eink
	ClockMode      string             `json:"clockMode"` // dotmatrix | mono | off
	Columns        int                `json:"columns"`
	Rows           int                `json:"rows"`
	ActivePageID   string             `json:"activePageId"`
	StickyWidgets  []MultiSpanWidget  `json:"stickyWidgets"`
	Pages          []Page             `json:"pages"`
	Expressions    []ExpressionVar    `json:"expressions"`
	Collections    []TriggerCollection `json:"collections"`
	Macros         []MacroDef         `json:"macros"`
	AllowlistedMCP []string           `json:"allowlistedMcpActions"`
	UpdatedAt      time.Time          `json:"updatedAt"`
}

// Page groups multi-span widgets and optional profile overrides.
type Page struct {
	ID            string            `json:"id"`
	Title         string            `json:"title"`
	Columns       int               `json:"columns,omitempty"`
	Rows          int               `json:"rows,omitempty"`
	Profile       string            `json:"profile,omitempty"` // default | phone | tablet | desktop
	ActiveAppRule string            `json:"activeAppRule,omitempty"`
	Widgets       []MultiSpanWidget `json:"widgets"`
}

// MultiSpanWidget represents a tile occupying (col, row) spanning (colSpan, rowSpan) cells.
type MultiSpanWidget struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"` // button | toggle | fader | sparkline | gauge | media | mixer | touchpad | mirror | terminal | feed | agent_status | clock | files | notes
	Title     string         `json:"title"`
	Col       int            `json:"col"`
	Row       int            `json:"row"`
	ColSpan   int            `json:"colSpan"`
	RowSpan   int            `json:"rowSpan"`
	Sticky    bool           `json:"sticky,omitempty"`
	Scope     Scope          `json:"scope,omitempty"`
	Config    map[string]any `json:"config,omitempty"`
	LocalVars map[string]any `json:"localVars,omitempty"`
	Feedbacks []Feedback     `json:"feedbacks,omitempty"`
	Action    *WidgetAction  `json:"action,omitempty"`
	// ProfileOverrides adjusts coordinates/spans on specific responsive profiles (phone, tablet, desktop).
	ProfileOverrides map[string]GridPlacement `json:"profileOverrides,omitempty"`
}

// GridPlacement overrides grid position and span for a responsive layout profile.
type GridPlacement struct {
	Col     int  `json:"col"`
	Row     int  `json:"row"`
	ColSpan int  `json:"colSpan"`
	RowSpan int  `json:"rowSpan"`
	Hidden  bool `json:"hidden,omitempty"`
}

// WidgetAction defines what a widget invokes when pressed or adjusted.
type WidgetAction struct {
	Kind   string         `json:"kind"` // macro | page | audio | media | command | plugin | none
	Target string         `json:"target"`
	Params map[string]any `json:"params,omitempty"`
}

// Feedback defines a cached reactive rule transforming widget appearance/value without blocking.
type Feedback struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"` // boolean | advanced
	Metric      string `json:"metric,omitempty"`
	Expression  string `json:"expression"`
	TrueStyle   string `json:"trueStyle,omitempty"`   // active | alert | muted | ok
	FalseStyle  string `json:"falseStyle,omitempty"`
	LabelFormat string `json:"labelFormat,omitempty"`
	PluginID    string `json:"pluginId,omitempty"`
}

// ExpressionVar defines a global named expression evaluated with cycle detection and rate limits.
type ExpressionVar struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
}

// TriggerCollection groups toggleable event-driven triggers.
type TriggerCollection struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Enabled  bool      `json:"enabled"`
	Triggers []Trigger `json:"triggers"`
}

// Trigger fires bounded step sequences when an event occurs.
type Trigger struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Enabled   bool          `json:"enabled"`
	Event     string        `json:"event"` // on_client_connect | on_client_disconnect | on_active_window | on_metric_threshold | on_host_lock | on_host_unlock | on_schedule | on_mcp_event
	Condition string        `json:"condition,omitempty"`
	MaxLoops  int           `json:"maxLoops,omitempty"`
	Actions   []TriggerStep `json:"actions"`
}

// TriggerStep is a single step inside a trigger action sequence.
type TriggerStep struct {
	Kind   string         `json:"kind"` // page.select | set_var | set_tile | macro.exec | notify | audio.mute
	Target string         `json:"target,omitempty"`
	Value  any            `json:"value,omitempty"`
	Params map[string]any `json:"params,omitempty"`
}

// MacroDef defines a configurable desktop macro action.
type MacroDef struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Command  string   `json:"command"`
	Args     []string `json:"args,omitempty"`
	HighRisk bool     `json:"highRisk,omitempty"`
}

// PairedDevice tracks an authenticated peer and its TOFU identity + capability scopes.
type PairedDevice struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Type           string    `json:"type"` // phone | tablet | eink | desktop | satellite
	Owner          bool      `json:"owner"`
	Scopes         []Scope   `json:"scopes"`
	CredentialHash string    `json:"credentialHash"`
	ClientPubKey   string    `json:"clientPubKey,omitempty"`
	Fingerprint    string    `json:"fingerprint,omitempty"`
	PairedAt       time.Time `json:"pairedAt"`
	LastSeenAt     time.Time `json:"lastSeenAt"`
	Revoked        bool      `json:"revoked,omitempty"`
}

// HasScope checks whether the device possesses the requested scope and is not revoked.
func (d PairedDevice) HasScope(s Scope) bool {
	if d.Revoked {
		return false
	}
	return slices.Contains(d.Scopes, s)
}

// PublicDevice strips sensitive hashes for API responses.
type PublicDevice struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Type        string    `json:"type"`
	Owner       bool      `json:"owner"`
	Scopes      []Scope   `json:"scopes"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	PairedAt    time.Time `json:"pairedAt"`
	LastSeenAt  time.Time `json:"lastSeenAt"`
	Revoked     bool      `json:"revoked,omitempty"`
}

// Public converts a PairedDevice to a safe view without credential hashes.
func (d PairedDevice) Public() PublicDevice {
	return PublicDevice{
		ID:          d.ID,
		Name:        d.Name,
		Type:        d.Type,
		Owner:       d.Owner,
		Scopes:      append([]Scope(nil), d.Scopes...),
		Fingerprint: d.Fingerprint,
		PairedAt:    d.PairedAt,
		LastSeenAt:  d.LastSeenAt,
		Revoked:     d.Revoked,
	}
}

// AgentTileStatus holds live state pushed via MCP cyberdeck_set_tile_status.
type AgentTileStatus struct {
	TileID    string    `json:"tileId"`
	State     string    `json:"state"` // idle | running | blocked | done | error
	Progress  int       `json:"progress"`
	Message   string    `json:"message"`
	Badge     string    `json:"badge,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ApprovalPrompt represents a pending one-tap Approve/Deny request from MCP.
type ApprovalPrompt struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail"`
	Source    string    `json:"source"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	Status    string    `json:"status"` // pending | approved | denied | timeout
	DeviceID  string    `json:"deviceId,omitempty"`
	Reason    string    `json:"reason,omitempty"`
}

// TelemetrySnapshot is the domain-level cached snapshot shared with expressions, UI, and e-ink.
type TelemetrySnapshot struct {
	Timestamp     time.Time `json:"timestamp"`
	CPUPercent    float64   `json:"cpuPercent"`
	CPUTempC      float64   `json:"cpuTempC,omitempty"`
	MemPercent    float64   `json:"memPercent"`
	MemUsedBytes  uint64    `json:"memUsedBytes"`
	MemTotalBytes uint64    `json:"memTotalBytes"`
	DiskPercent   float64   `json:"diskPercent"`
	DiskUsedBytes uint64    `json:"diskUsedBytes"`
	DiskTotal     uint64    `json:"diskTotalBytes"`
	NetRxBps      float64   `json:"netRxBps"`
	NetTxBps      float64   `json:"netTxBps"`
	GPUPercent    float64   `json:"gpuPercent,omitempty"`
	GPUTempC      float64   `json:"gpuTempC,omitempty"`
	GPUName       string    `json:"gpuName,omitempty"`
	FanRPM        int       `json:"fanRpm,omitempty"`
	BatteryPct    float64   `json:"batteryPct,omitempty"`
	BatteryCharge bool      `json:"batteryCharging,omitempty"`
	HasBattery    bool      `json:"hasBattery,omitempty"`
	UptimeSec     uint64    `json:"uptimeSec"`
	Load1         float64   `json:"load1,omitempty"`
	Containers    int       `json:"containers,omitempty"`
	Source        string    `json:"source"`
}

// CapabilityManifest summarizes advertised host features and listener policy.
type CapabilityManifest struct {
	HostID          string         `json:"hostId"`
	Version         string         `json:"version"`
	LegacyHTTPEnable bool          `json:"legacyHttpEnabled"`
	SafeMode        bool           `json:"safeMode"`
	Providers       map[string]any `json:"providers"`
	HostState       string         `json:"hostState"`
}

// NoteEntry is a quick Markdown inbox note.
type NoteEntry struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

// Validate checks Deck invariants before atomic persistence.
func (d *Deck) Validate() error {
	if d == nil {
		return errors.New("deck is nil")
	}
	if strings.TrimSpace(d.Name) == "" {
		return errors.New("deck name is required")
	}
	if d.Columns < 1 || d.Columns > 24 {
		return fmt.Errorf("deck columns %d out of range [1..24]", d.Columns)
	}
	if d.Rows < 1 || d.Rows > 24 {
		return fmt.Errorf("deck rows %d out of range [1..24]", d.Rows)
	}
	if len(d.Pages) == 0 {
		return errors.New("deck must contain at least one page")
	}
	pageIDs := make(map[string]bool, len(d.Pages))
	widgetIDs := make(map[string]bool)
	for _, w := range d.StickyWidgets {
		if err := validateWidget(w, d.Columns, d.Rows, widgetIDs); err != nil {
			return fmt.Errorf("sticky widget %q: %w", w.ID, err)
		}
	}
	activeFound := false
	for _, p := range d.Pages {
		if strings.TrimSpace(p.ID) == "" {
			return errors.New("page id is required")
		}
		if pageIDs[p.ID] {
			return fmt.Errorf("duplicate page id: %q", p.ID)
		}
		pageIDs[p.ID] = true
		if p.ID == d.ActivePageID {
			activeFound = true
		}
		cols, rows := d.Columns, d.Rows
		if p.Columns > 0 {
			cols = p.Columns
		}
		if p.Rows > 0 {
			rows = p.Rows
		}
		if cols < 1 || cols > 24 || rows < 1 || rows > 24 {
			return fmt.Errorf("page %q grid %dx%d out of range", p.ID, cols, rows)
		}
		for _, w := range p.Widgets {
			if err := validateWidget(w, cols, rows, widgetIDs); err != nil {
				return fmt.Errorf("page %q widget %q: %w", p.ID, w.ID, err)
			}
		}
	}
	if d.ActivePageID == "" || !activeFound {
		d.ActivePageID = d.Pages[0].ID
	}
	for _, col := range d.Collections {
		for _, tr := range col.Triggers {
			if tr.MaxLoops < 0 || tr.MaxLoops > 10 {
				return fmt.Errorf("trigger %q maxLoops %d out of range [0..10]", tr.ID, tr.MaxLoops)
			}
		}
	}
	return nil
}

func validateWidget(w MultiSpanWidget, cols, rows int, seen map[string]bool) error {
	if strings.TrimSpace(w.ID) == "" {
		return errors.New("widget id is required")
	}
	if seen[w.ID] {
		return fmt.Errorf("duplicate widget id: %q", w.ID)
	}
	seen[w.ID] = true
	if strings.TrimSpace(w.Type) == "" {
		return errors.New("widget type is required")
	}
	if w.ColSpan < 1 {
		w.ColSpan = 1
	}
	if w.RowSpan < 1 {
		w.RowSpan = 1
	}
	if w.Col < 0 || w.Row < 0 || w.Col+w.ColSpan > cols || w.Row+w.RowSpan > rows {
		return fmt.Errorf("bounds (%d,%d %dx%d) exceed grid %dx%d", w.Col, w.Row, w.ColSpan, w.RowSpan, cols, rows)
	}
	if w.Scope != "" && !IsValidScope(w.Scope) {
		return fmt.Errorf("invalid scope %q", w.Scope)
	}
	return nil
}
