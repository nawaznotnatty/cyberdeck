package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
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

// NormalizeScopes deduplicates and validates scopes, preserving input order.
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
	Version        int                   `json:"version"`
	Name           string                `json:"name"`
	Theme          string                `json:"theme"`     // dark | light | braun | field | eink
	ClockMode      string                `json:"clockMode"` // dotmatrix | mono | off
	Columns        int                   `json:"columns"`
	Rows           int                   `json:"rows"`
	ActivePageID   string                `json:"activePageId"`
	Folders        []PageFolder          `json:"folders,omitempty"`
	StickyWidgets  []MultiSpanWidget     `json:"stickyWidgets"`
	Pages          []Page                `json:"pages"`
	Expressions    []ExpressionVar       `json:"expressions"`
	Collections    []TriggerCollection   `json:"collections"`
	Macros         []MacroDef            `json:"macros"`
	AllowlistedMCP []string              `json:"allowlistedMcpActions"`
	ServiceProbes  []ServiceProbe        `json:"serviceProbes,omitempty"`
	AudioProfiles  []AudioRoutingProfile `json:"audioProfiles"`
	ThemePack      *ThemePack            `json:"themePack,omitempty"`
	Snippets       []SnippetDef          `json:"snippets,omitempty"`
	Calendar       *CalendarConfig       `json:"calendar,omitempty"`
	Integrations   *IntegrationConfig    `json:"integrations,omitempty"`
	FleetHosts     []FleetHostRef        `json:"fleetHosts,omitempty"`
	UpdatedAt      time.Time             `json:"updatedAt"`
}

// AudioAppRule defines a target volume and mute state for an application audio stream.
type AudioAppRule struct {
	AppID  string  `json:"appId,omitempty"`
	Name   string  `json:"name"`
	Volume float64 `json:"volume"` // [0.0..1.5]
	Muted  bool    `json:"muted"`
}

// AudioRoutingProfile stores a named master and per-app audio routing snapshot preset.
type AudioRoutingProfile struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	ClientID     string         `json:"clientId,omitempty"` // optional per-client association
	MasterVolume float64        `json:"masterVolume"`       // [0.0..1.5]
	MasterMuted  bool           `json:"masterMuted"`
	OutputDevice string         `json:"outputDevice,omitempty"`
	Apps         []AudioAppRule `json:"apps,omitempty"`
	UpdatedAt    time.Time      `json:"updatedAt,omitempty"`
}

// DefaultAudioProfiles returns the built-in named audio routing presets.
func DefaultAudioProfiles() []AudioRoutingProfile {
	return []AudioRoutingProfile{
		{
			ID:           "focus",
			Name:         "Focus",
			MasterVolume: 0.35,
			MasterMuted:  false,
		},
		{
			ID:           "call",
			Name:         "Call",
			MasterVolume: 0.70,
			MasterMuted:  false,
		},
		{
			ID:           "stream",
			Name:         "Stream",
			MasterVolume: 0.85,
			MasterMuted:  false,
		},
	}
}

// ServiceProbe configures a Service Radar HTTP(S) or TCP probe inside a Deck.
type ServiceProbe struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name"`
	Target string `json:"target"` // http(s)://... or tcp://host:port
}

// PageFolder organizes pages into an optional nested folder hierarchy.
type PageFolder struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	ParentID string `json:"parentId,omitempty"`
	Order    int    `json:"order,omitempty"`
}

// Page groups multi-span widgets and optional profile overrides.
type Page struct {
	ID            string            `json:"id"`
	Title         string            `json:"title"`
	FolderID      string            `json:"folderId,omitempty"`
	Order         int               `json:"order,omitempty"`
	Columns       int               `json:"columns,omitempty"`
	Rows          int               `json:"rows,omitempty"`
	Profile       string            `json:"profile,omitempty"` // default | phone | tablet | desktop
	ActiveAppRule string            `json:"activeAppRule,omitempty"`
	Widgets       []MultiSpanWidget `json:"widgets"`
}

// MultiSpanWidget represents a tile occupying (col, row) spanning (colSpan, rowSpan) cells.
type MultiSpanWidget struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"` // 33 canonical widget types (see IsValidWidgetType)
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
	TrueStyle   string `json:"trueStyle,omitempty"` // active | alert | muted | ok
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
	Kind   string         `json:"kind"` // page.select | set_var | set_tile | set_glyph | set_beacon | macro.exec | notify | audio.mute
	Target string         `json:"target,omitempty"`
	Value  any            `json:"value,omitempty"`
	Params map[string]any `json:"params,omitempty"`
}

// MacroStep defines a single action step inside a multi-step macro sequence.
type MacroStep struct {
	Kind    string   `json:"kind"` // macro | media | audio | note | delay | glyph
	Target  string   `json:"target,omitempty"`
	Args    []string `json:"args,omitempty"`
	DelayMs int      `json:"delayMs,omitempty"` // [0..5000]
}

// MacroDef defines a configurable desktop macro action.
type MacroDef struct {
	ID       string      `json:"id"`
	Label    string      `json:"label"`
	Command  string      `json:"command"`
	Args     []string    `json:"args,omitempty"`
	HighRisk bool        `json:"highRisk,omitempty"`
	Steps    []MacroStep `json:"steps,omitempty"`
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

// AgentStep records a timestamped milestone step on an agent tile.
type AgentStep struct {
	At     time.Time `json:"at"`
	Label  string    `json:"label"`
	Status string    `json:"status"` // running | done | error | info
}

// AgentTileStatus holds live state pushed via MCP cyberdeck_set_tile_status.
type AgentTileStatus struct {
	TileID      string      `json:"tileId"`
	State       string      `json:"state"` // idle | running | blocked | done | error
	Progress    int         `json:"progress"`
	Message     string      `json:"message"`
	Badge       string      `json:"badge,omitempty"`
	AgentName   string      `json:"agentName,omitempty"`
	Model       string      `json:"model,omitempty"`
	Repo        string      `json:"repo,omitempty"`
	Branch      string      `json:"branch,omitempty"`
	CurrentTool string      `json:"currentTool,omitempty"`
	TokensUsed  int64       `json:"tokensUsed,omitempty"`
	TokenLimit  int64       `json:"tokenLimit,omitempty"`
	CostUSD     float64     `json:"costUsd,omitempty"`
	Steps       []AgentStep `json:"steps,omitempty"`
	UpdatedAt   time.Time   `json:"updatedAt"`
}

// ApprovalPrompt represents a pending one-tap Approve/Deny request from MCP.
type ApprovalPrompt struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail"`
	Source    string    `json:"source"`
	ToolName  string    `json:"toolName,omitempty"`
	ToolArgs  any       `json:"toolArgs,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	Status    string    `json:"status"` // pending | approved | denied | timeout
	DeviceID  string    `json:"deviceId,omitempty"`
	Reason    string    `json:"reason,omitempty"`
}

// ProcessStat captures a top resource-consuming process.
type ProcessStat struct {
	PID    int     `json:"pid"`
	Name   string  `json:"name"`
	CPUPct float64 `json:"cpuPct"`
	MemMB  float64 `json:"memMb"`
}

// TelemetrySnapshot is the domain-level cached snapshot shared with expressions, UI, and e-ink.
type TelemetrySnapshot struct {
	Timestamp     time.Time     `json:"timestamp"`
	CPUPercent    float64       `json:"cpuPercent"`
	CPUCores      []float64     `json:"cpuCores,omitempty"`
	CPUTempC      float64       `json:"cpuTempC,omitempty"`
	MemPercent    float64       `json:"memPercent"`
	MemUsedBytes  uint64        `json:"memUsedBytes"`
	MemTotalBytes uint64        `json:"memTotalBytes"`
	DiskPercent   float64       `json:"diskPercent"`
	DiskUsedBytes uint64        `json:"diskUsedBytes"`
	DiskTotal     uint64        `json:"diskTotalBytes"`
	NetRxBps      float64       `json:"netRxBps"`
	NetTxBps      float64       `json:"netTxBps"`
	GPUPercent    float64       `json:"gpuPercent,omitempty"`
	GPUTempC      float64       `json:"gpuTempC,omitempty"`
	GPUName       string        `json:"gpuName,omitempty"`
	FanRPM        int           `json:"fanRpm,omitempty"`
	BatteryPct    float64       `json:"batteryPct,omitempty"`
	BatteryCharge bool          `json:"batteryCharging,omitempty"`
	HasBattery    bool          `json:"hasBattery,omitempty"`
	UptimeSec     uint64        `json:"uptimeSec"`
	Load1         float64       `json:"load1,omitempty"`
	TopProcs      []ProcessStat `json:"topProcs,omitempty"`
	Containers    int           `json:"containers,omitempty"`
	Source        string        `json:"source"`
}

// CapabilityManifest summarizes advertised host features and listener policy.
type CapabilityManifest struct {
	HostID           string         `json:"hostId"`
	Version          string         `json:"version"`
	LegacyHTTPEnable bool           `json:"legacyHttpEnabled"`
	SafeMode         bool           `json:"safeMode"`
	Providers        map[string]any `json:"providers"`
	HostState        string         `json:"hostState"`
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
	folderParents, err := validateFolders(d.Folders)
	if err != nil {
		return err
	}
	pageIDs := make(map[string]bool, len(d.Pages))
	widgetIDs := make(map[string]bool)
	for i := range d.StickyWidgets {
		if err := validateWidget(&d.StickyWidgets[i], d.Columns, d.Rows, widgetIDs); err != nil {
			return fmt.Errorf("sticky widget %q: %w", d.StickyWidgets[i].ID, err)
		}
	}
	activeFound := false
	for pi := range d.Pages {
		p := &d.Pages[pi]
		if strings.TrimSpace(p.ID) == "" {
			return errors.New("page id is required")
		}
		if pageIDs[p.ID] {
			return fmt.Errorf("duplicate page id: %q", p.ID)
		}
		pageIDs[p.ID] = true
		if p.FolderID != "" {
			if _, ok := folderParents[p.FolderID]; !ok {
				return fmt.Errorf("page %q references unknown folderId %q", p.ID, p.FolderID)
			}
		}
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
		for wi := range p.Widgets {
			if err := validateWidget(&p.Widgets[wi], cols, rows, widgetIDs); err != nil {
				return fmt.Errorf("page %q widget %q: %w", p.ID, p.Widgets[wi].ID, err)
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
			for i, step := range tr.Actions {
				switch step.Kind {
				case "page.select", "set_var", "set_tile", "set_glyph", "set_beacon", "macro.exec", "notify", "audio.mute":
				default:
					return fmt.Errorf("trigger %q action[%d] invalid kind %q", tr.ID, i, step.Kind)
				}
			}
		}
	}
	if len(d.ServiceProbes) > 32 {
		return fmt.Errorf("serviceProbes count %d exceeds max 32", len(d.ServiceProbes))
	}
	for i, sp := range d.ServiceProbes {
		if strings.TrimSpace(sp.Name) == "" {
			return fmt.Errorf("serviceProbe[%d] name is required", i)
		}
		if !isValidProbeTarget(sp.Target) {
			return fmt.Errorf("serviceProbe[%d] target %q must start with http://, https://, or tcp://", i, sp.Target)
		}
	}
	profileIDs := make(map[string]bool, len(d.AudioProfiles))
	for i, ap := range d.AudioProfiles {
		normID := strings.ToLower(strings.TrimSpace(ap.ID))
		if normID == "" {
			return fmt.Errorf("audioProfile[%d] id is required", i)
		}
		if profileIDs[normID] {
			return fmt.Errorf("duplicate audioProfile id: %q", ap.ID)
		}
		profileIDs[normID] = true
		if !isValidAudioVolume(ap.MasterVolume) {
			return fmt.Errorf("audioProfile %q masterVolume %v out of range [0.0..1.5]", ap.ID, ap.MasterVolume)
		}
		for j, app := range ap.Apps {
			if !isValidAudioVolume(app.Volume) {
				return fmt.Errorf("audioProfile %q app[%d] volume %v out of range [0.0..1.5]", ap.ID, j, app.Volume)
			}
		}
	}
	macroMap := make(map[string]MacroDef, len(d.Macros))
	for _, m := range d.Macros {
		if len(m.Steps) > 16 {
			return fmt.Errorf("macro %q steps count %d exceeds max 16", m.ID, len(m.Steps))
		}
		totalDelay := 0
		for i, step := range m.Steps {
			switch step.Kind {
			case "macro", "media", "audio", "note", "delay", "glyph":
			default:
				return fmt.Errorf("macro %q step[%d] invalid kind %q", m.ID, i, step.Kind)
			}
			if step.Kind == "audio" {
				if step.Target == "profile" {
					if len(step.Args) == 0 || strings.TrimSpace(step.Args[0]) == "" {
						return fmt.Errorf("macro %q step[%d] audio profile step requires non-empty args[0]", m.ID, i)
					}
				} else if strings.HasPrefix(step.Target, "profile:") {
					if strings.TrimSpace(strings.TrimPrefix(step.Target, "profile:")) == "" {
						return fmt.Errorf("macro %q step[%d] audio profile step requires non-empty profile id", m.ID, i)
					}
				}
			}
			if step.DelayMs < 0 || step.DelayMs > 5000 {
				return fmt.Errorf("macro %q step[%d] delayMs %d out of range [0..5000]", m.ID, i, step.DelayMs)
			}
			totalDelay += step.DelayMs
			if totalDelay > 10000 {
				return fmt.Errorf("macro %q total delay %dms exceeds max 10000ms", m.ID, totalDelay)
			}
		}
		if m.ID != "" {
			if _, dup := macroMap[m.ID]; dup {
				return fmt.Errorf("duplicate macro id: %q", m.ID)
			}
			macroMap[m.ID] = m
		}
	}
	for _, m := range d.Macros {
		if len(m.Steps) == 0 || m.ID == "" {
			continue
		}
		if err := validateMacroGraph(m.ID, 0, make(map[string]bool), macroMap); err != nil {
			return err
		}
	}
	if d.ThemePack != nil {
		if err := d.ThemePack.Validate(); err != nil {
			return err
		}
	}
	if err := validateSnippets(d.Snippets); err != nil {
		return err
	}
	if err := validateAndNormalizeCalendar(d.Calendar); err != nil {
		return err
	}
	if err := validateIntegrations(d.Integrations); err != nil {
		return err
	}
	if err := validateFleetHosts(d.FleetHosts); err != nil {
		return err
	}
	return nil
}

func validateFolders(folders []PageFolder) (map[string]string, error) {
	if len(folders) == 0 {
		return nil, nil
	}
	parents := make(map[string]string, len(folders))
	for i, f := range folders {
		if strings.TrimSpace(f.ID) == "" {
			return nil, fmt.Errorf("folder[%d] id is required", i)
		}
		if _, dup := parents[f.ID]; dup {
			return nil, fmt.Errorf("duplicate folder id: %q", f.ID)
		}
		if strings.TrimSpace(f.Title) == "" {
			return nil, fmt.Errorf("folder %q title is required", f.ID)
		}
		parents[f.ID] = f.ParentID
	}
	for _, f := range folders {
		if f.ParentID == "" {
			continue
		}
		if f.ParentID == f.ID {
			return nil, fmt.Errorf("folder %q cannot reference itself as parent", f.ID)
		}
		if _, ok := parents[f.ParentID]; !ok {
			return nil, fmt.Errorf("folder %q references unknown parentId %q", f.ID, f.ParentID)
		}
		curr := f.ParentID
		for steps := 0; curr != ""; steps++ {
			if steps >= len(folders) || curr == f.ID {
				return nil, fmt.Errorf("folder parent cycle detected at %q", f.ID)
			}
			curr = parents[curr]
		}
	}
	return parents, nil
}

func isValidAudioVolume(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0.0 && v <= 1.5
}

func isValidProbeTarget(target string) bool {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n\x00") {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "tcp" {
		return false
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return false
	}
	if portStr := u.Port(); portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return false
		}
	} else if scheme == "tcp" {
		return false
	}
	return true
}

// MacroIndex returns a map of non-empty macro IDs to their MacroDef.
func (d Deck) MacroIndex() map[string]MacroDef {
	idx := make(map[string]MacroDef, len(d.Macros))
	for _, m := range d.Macros {
		if m.ID != "" {
			idx[m.ID] = m
		}
	}
	return idx
}

func validateMacroGraph(id string, depth int, visiting map[string]bool, macroMap map[string]MacroDef) error {
	if depth > 4 {
		return fmt.Errorf("macro %q exceeds max nesting depth 4", id)
	}
	if visiting[id] {
		return fmt.Errorf("macro cycle detected at %q", id)
	}
	m, ok := macroMap[id]
	if !ok {
		return nil
	}
	visiting[id] = true
	defer delete(visiting, id)
	for _, step := range m.Steps {
		if step.Kind == "macro" && step.Target != "" {
			if err := validateMacroGraph(step.Target, depth+1, visiting, macroMap); err != nil {
				return err
			}
		}
	}
	return nil
}

var knownWidgetTypes = map[string]bool{
	"button":         true,
	"toggle":         true,
	"fader":          true,
	"sparkline":      true,
	"gauge":          true,
	"media":          true,
	"mixer":          true,
	"touchpad":       true,
	"mirror":         true,
	"terminal":       true,
	"feed":           true,
	"agent_status":   true,
	"clock":          true,
	"files":          true,
	"notes":          true,
	"processes":      true,
	"sensors":        true,
	"dial":           true,
	"tally_vu":       true,
	"safety_switch":  true,
	"control_strip":  true,
	"fleet_swimlane": true,
	"git_status":     true,
	"meeting_bar":    true,
	"snippet_vault":  true,
	"beacon":         true,
	"mirror_watch":   true,
	"split_flap":     true,
	"glyph_matrix":   true,
	"core_matrix":    true,
	"obs_scene":      true,
	"scene_bridge":   true,
	"wol":            true,
}

// IsValidWidgetType reports whether t is one of the 33 canonical widget types.
func IsValidWidgetType(t string) bool {
	return knownWidgetTypes[t]
}

func validateWidget(w *MultiSpanWidget, cols, rows int, seen map[string]bool) error {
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
	if !IsValidWidgetType(w.Type) {
		return fmt.Errorf("unknown widget type %q", w.Type)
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

// ProjectProfile returns a deep-copied Deck with responsive profile overrides
// and grid-bounds clamping applied without mutating the canonical Deck.
func (d Deck) ProjectProfile(profile string) Deck {
	if profile != "phone" && profile != "tablet" && profile != "desktop" {
		return d
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return d
	}
	var out Deck
	if err := json.Unmarshal(raw, &out); err != nil {
		return d
	}
	apply := func(list []MultiSpanWidget, cols, rows int) []MultiSpanWidget {
		if cols < 1 {
			cols = 6
		}
		if rows < 1 {
			rows = 6
		}
		res := make([]MultiSpanWidget, 0, len(list))
		for _, w := range list {
			if w.ProfileOverrides != nil {
				if ov, ok := w.ProfileOverrides[profile]; ok {
					if ov.Hidden {
						continue
					}
					w.Col, w.Row, w.ColSpan, w.RowSpan = ov.Col, ov.Row, ov.ColSpan, ov.RowSpan
				}
			}
			if w.ColSpan < 1 {
				w.ColSpan = 1
			}
			if w.RowSpan < 1 {
				w.RowSpan = 1
			}
			if w.ColSpan > cols {
				w.ColSpan = cols
			}
			if w.RowSpan > rows {
				w.RowSpan = rows
			}
			if w.Col < 0 {
				w.Col = 0
			}
			if w.Row < 0 {
				w.Row = 0
			}
			if w.Col+w.ColSpan > cols {
				w.Col = cols - w.ColSpan
			}
			if w.Row+w.RowSpan > rows {
				w.Row = rows - w.RowSpan
			}
			res = append(res, w)
		}
		return res
	}
	baseCols, baseRows := out.Columns, out.Rows
	if baseCols < 1 {
		baseCols = 6
	}
	if baseRows < 1 {
		baseRows = 6
	}
	out.StickyWidgets = apply(out.StickyWidgets, baseCols, baseRows)
	for i := range out.Pages {
		cols, rows := out.Pages[i].Columns, out.Pages[i].Rows
		if cols < 1 {
			cols = baseCols
		}
		if rows < 1 {
			rows = baseRows
		}
		out.Pages[i].Widgets = apply(out.Pages[i].Widgets, cols, rows)
	}
	return out
}
