package app

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/integrations/mqtt"
	"github.com/nawaznotnatty/cyberdeck/internal/integrations/obs"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/feeds"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

// Engine is the authoritative reactive state, expression, feedback, trigger, and MCP-approval coordinator.
type Engine struct {
	mu          sync.RWMutex
	store       *store.Store
	metrics     *store.MetricStore
	escrow      *store.SecretEscrow
	hub         *transport.Hub
	bundle      providers.Bundle
	logger      *slog.Logger
	tracker     *CollectorTracker
	exprLimiter *ExprRateLimiter
	exprCache   *ExprCache

	lastDeckVersion int
	lastDeckUpdated time.Time

	telemetry           domain.TelemetrySnapshot
	activeWindow        providers.WindowInfo
	hostState           string // active | locked | sleeping
	agentTiles          map[string]domain.AgentTileStatus
	exprVars            map[string]any
	feedbacks           map[string][]FeedbackResult
	customVars          map[string]any
	approvals           map[string]*approvalWaiter
	activeAudioProfiles map[string]string

	onPluginInvoke   func(ctx context.Context, pluginID, action, device, page, widgetID string, params map[string]any) (any, error)
	onArmVerify      func(token, deviceID string, scope domain.Scope) bool
	onProbeSync      func([]domain.ServiceProbe)
	lastSyncedProbes []domain.ServiceProbe

	glyphs          map[string]domain.GlyphAnimation
	beacons         map[string]domain.BeaconStatus
	tally           domain.TallyState
	tallyManualAir  bool
	tallyManualCall bool
	tallyMuted      bool
	tallyMicMuted   bool
	focus           domain.FocusState
	bufferedNotifs  []bufferedNotification
	lastAlertMeet   string
	manualInMeet    *bool
	audioPeak       providers.AudioPeak
	obsState        OBSStateSnapshot
	obsClient       *obs.Client
	obsConnKey      string
	obsGen          uint64
	obsSyncMu       sync.Mutex
	mqttState       MQTTStateSnapshot
	mqttClient      *mqtt.Client
	mqttConnKey     string
	mqttGen         uint64
	mqttSyncMu      sync.Mutex
	nextMeeting     *domain.CalendarEvent
	gitStatus       *feeds.GitStatus
	lastMetricErrAt time.Time
	lastEndedMeet   string

	bgMu     sync.Mutex
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
	calWake  chan struct{}
}

// SetEscrow attaches the encrypted SecretEscrow used for integration and fleet credentials.
func (e *Engine) SetEscrow(esc *store.SecretEscrow) {
	e.mu.Lock()
	e.escrow = esc
	e.mu.Unlock()
}

// SetArmVerifier wires the single-use LOCKED -> ARMED interlock checker for high-risk macros.
func (e *Engine) SetArmVerifier(fn func(token, deviceID string, scope domain.Scope) bool) {
	e.mu.Lock()
	e.onArmVerify = fn
	e.mu.Unlock()
}

// SetProbeSyncer wires dynamic Service Radar probe synchronization with the feeds provider.
func (e *Engine) SetProbeSyncer(fn func([]domain.ServiceProbe)) {
	e.mu.Lock()
	e.onProbeSync = fn
	e.lastSyncedProbes = nil
	e.mu.Unlock()
}

// SyncServiceProbes pushes updated Service Radar probes to the active syncer or feeds provider.
func (e *Engine) SyncServiceProbes(probes []domain.ServiceProbe) {
	cp := append([]domain.ServiceProbe(nil), probes...)
	e.mu.Lock()
	fn := e.onProbeSync
	e.lastSyncedProbes = append([]domain.ServiceProbe(nil), cp...)
	e.mu.Unlock()
	if fn != nil {
		fn(cp)
		return
	}
	if setter, ok := e.bundle.Feeds.(providers.ServiceProbeSetter); ok {
		fp := make([]providers.ServiceProbe, 0, len(cp))
		for _, sp := range cp {
			fp = append(fp, providers.ServiceProbe{Name: sp.Name, Target: sp.Target})
		}
		setter.SetServiceProbes(fp)
	}
}

type approvalWaiter struct {
	prompt domain.ApprovalPrompt
	done   chan struct{}
}

// NewEngine creates the reactive control engine.
func NewEngine(st *store.Store, ms *store.MetricStore, hub *transport.Hub, bundle providers.Bundle, logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		store:               st,
		metrics:             ms,
		hub:                 hub,
		bundle:              bundle,
		logger:              logger,
		tracker:             NewCollectorTracker(),
		exprLimiter:         NewExprRateLimiter(20),
		exprCache:           NewExprCache(),
		hostState:           "active",
		agentTiles:          make(map[string]domain.AgentTileStatus),
		exprVars:            make(map[string]any),
		feedbacks:           make(map[string][]FeedbackResult),
		customVars:          make(map[string]any),
		approvals:           make(map[string]*approvalWaiter),
		activeAudioProfiles: make(map[string]string),
		glyphs:              make(map[string]domain.GlyphAnimation),
		beacons:             make(map[string]domain.BeaconStatus),
		focus: domain.FocusState{
			Mode:     "idle",
			WorkSec:  1500,
			BreakSec: 300,
		},
		obsState: OBSStateSnapshot{
			MutedInputs: make(map[string]bool),
		},
		calWake: make(chan struct{}, 1),
	}
}

// SetPluginInvoker wires plugin command invocation with Context authorization.
func (e *Engine) SetPluginInvoker(fn func(ctx context.Context, pluginID, action, device, page, widgetID string, params map[string]any) (any, error)) {
	e.mu.Lock()
	e.onPluginInvoke = fn
	e.mu.Unlock()
}

// Tracker exposes the reference-counted collector subscription tracker.
func (e *Engine) Tracker() *CollectorTracker { return e.tracker }

// InvalidateExprCache clears all compiled expression tokens from the engine's cache.
func (e *Engine) InvalidateExprCache() {
	e.mu.RLock()
	cache := e.exprCache
	e.mu.RUnlock()
	if cache != nil {
		cache.InvalidateAll()
	}
}

// ExprCacheStats returns cache hit/miss and occupancy metrics for the engine's expression cache.
func (e *Engine) ExprCacheStats() ExprCacheStats {
	e.mu.RLock()
	cache := e.exprCache
	e.mu.RUnlock()
	if cache == nil {
		return ExprCacheStats{}
	}
	return cache.Stats()
}

// HostState returns current host state (active | locked | sleeping).
func (e *Engine) HostState() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.hostState
}

// SetHostState updates host state and triggers on_host_lock / on_host_unlock.
func (e *Engine) SetHostState(ctx context.Context, state string) {
	e.mu.Lock()
	prev := e.hostState
	e.hostState = state
	e.mu.Unlock()
	if prev != state {
		if e.hub != nil {
			e.hub.Publish(transport.Envelope{Type: "host.state", Payload: map[string]string{"state": state}}, domain.ScopeHUDView)
		}
		if state == "locked" {
			e.FireEvent(ctx, "on_host_lock", map[string]any{"state": state})
		} else if state == "active" && prev == "locked" {
			e.FireEvent(ctx, "on_host_unlock", map[string]any{"state": state})
		}
	}
}

// UpdateTelemetry stores the latest snapshot, recomputes expressions/feedbacks strictly from cache, and checks triggers.
func (e *Engine) UpdateTelemetry(ctx context.Context, snap domain.TelemetrySnapshot) {
	if snap.Timestamp.IsZero() {
		snap.Timestamp = time.Now().UTC()
	}
	e.mu.Lock()
	e.telemetry = snap
	e.mu.Unlock()

	if e.metrics != nil {
		if err := e.metrics.Record(ctx, snap); err != nil {
			now := time.Now()
			e.mu.Lock()
			shouldLog := now.Sub(e.lastMetricErrAt) >= time.Minute
			if shouldLog {
				e.lastMetricErrAt = now
			}
			e.mu.Unlock()
			if shouldLog && e.logger != nil {
				e.logger.Warn("telemetry metric record failed", "error", err)
			}
		}
	}
	e.RecomputeCachedState()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "telemetry.snapshot", Payload: snap}, domain.ScopeTelemetryRead)
	}
	e.FireEvent(ctx, "on_metric_threshold", map[string]any{"cpu": snap.CPUPercent, "mem": snap.MemPercent, "gpu": snap.GPUPercent})
}

// LatestTelemetry returns cached telemetry snapshot.
func (e *Engine) LatestTelemetry() domain.TelemetrySnapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.telemetry
}

// SetActiveWindow updates foreground window info, routes active-window page rules, and fires triggers.
func (e *Engine) SetActiveWindow(ctx context.Context, info providers.WindowInfo) {
	e.mu.Lock()
	prev := e.activeWindow
	e.activeWindow = info
	e.mu.Unlock()
	if prev.AppID == info.AppID && prev.Title == info.Title {
		return
	}
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "window.active", Payload: info}, domain.ScopeHUDView)
	}
	if e.store != nil {
		windowInfo := strings.ToLower(info.AppID + " " + info.Class + " " + info.Title)
		deck := e.store.GetDeck()
		targetPageID := ""
		for _, p := range deck.Pages {
			if p.ActiveAppRule != "" && strings.Contains(windowInfo, strings.ToLower(p.ActiveAppRule)) {
				if deck.ActivePageID != p.ID {
					targetPageID = p.ID
				}
				break
			}
		}
		if targetPageID != "" {
			errNoChange := errors.New("no deck change")
			_, _ = e.store.UpdateDeck(func(d *domain.Deck) error {
				for _, p := range d.Pages {
					if p.ActiveAppRule != "" && strings.Contains(windowInfo, strings.ToLower(p.ActiveAppRule)) {
						if d.ActivePageID != p.ID {
							d.ActivePageID = p.ID
							return nil
						}
						break
					}
				}
				return errNoChange
			})
		}
	}
	e.FireEvent(ctx, "on_active_window", map[string]any{"appId": info.AppID, "title": info.Title, "class": info.Class})
}

// ActiveWindow returns the cached foreground window info.
func (e *Engine) ActiveWindow() providers.WindowInfo {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activeWindow
}

// RecomputeCachedState evaluates global expressions and widget feedbacks strictly from cached state.
func (e *Engine) RecomputeCachedState() {
	if e.store == nil {
		return
	}
	deck := e.store.GetDeck()
	e.mu.Lock()
	deckChanged := deck.Version != e.lastDeckVersion || !deck.UpdatedAt.Equal(e.lastDeckUpdated)
	if deckChanged {
		e.lastDeckVersion = deck.Version
		e.lastDeckUpdated = deck.UpdatedAt
	}
	cache := e.exprCache
	e.mu.Unlock()
	if deckChanged && cache != nil {
		cache.InvalidateAll()
	}

	exprMap := make(map[string]string, len(deck.Expressions))
	for _, ev := range deck.Expressions {
		exprMap[ev.Name] = ev.Expression
	}
	vars, _ := ResolveExpressionVarsCached(exprMap, e.lookupCachedIdent, e.exprLimiter, cache)

	e.mu.Lock()
	e.exprVars = vars
	e.mu.Unlock()

	fbMap := make(map[string][]FeedbackResult)
	for _, w := range deck.StickyWidgets {
		if res := EvaluateWidgetFeedbacks(w, e.lookupCachedIdent); len(res) > 0 {
			fbMap[w.ID] = res
		}
	}
	for _, p := range deck.Pages {
		for _, w := range p.Widgets {
			if res := EvaluateWidgetFeedbacks(w, e.lookupCachedIdent); len(res) > 0 {
				fbMap[w.ID] = res
			}
		}
	}

	e.mu.Lock()
	e.feedbacks = fbMap
	e.mu.Unlock()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{
			Type: "feedback.update",
			Payload: map[string]any{
				"vars":      vars,
				"feedbacks": fbMap,
			},
		}, domain.ScopeHUDView)
	}
}

func (e *Engine) lookupCachedIdent(ident string) any {
	e.mu.RLock()
	defer e.mu.RUnlock()
	switch ident {
	case "telemetry.cpu":
		return e.telemetry.CPUPercent
	case "telemetry.cpuTemp":
		return e.telemetry.CPUTempC
	case "telemetry.mem":
		return e.telemetry.MemPercent
	case "telemetry.disk":
		return e.telemetry.DiskPercent
	case "telemetry.gpu":
		return e.telemetry.GPUPercent
	case "telemetry.gpuTemp":
		return e.telemetry.GPUTempC
	case "telemetry.battery":
		return e.telemetry.BatteryPct
	case "telemetry.load1":
		return e.telemetry.Load1
	case "telemetry.netRx":
		return e.telemetry.NetRxBps
	case "telemetry.netTx":
		return e.telemetry.NetTxBps
	case "telemetry.fanRpm":
		return e.telemetry.FanRPM
	case "telemetry.containers":
		return e.telemetry.Containers
	case "telemetry.uptimeSec":
		return float64(e.telemetry.UptimeSec)
	case "host.state":
		return e.hostState
	case "window.appId":
		return e.activeWindow.AppID
	case "window.title":
		return e.activeWindow.Title
	}
	if strings.HasPrefix(ident, "var.") {
		k := strings.TrimPrefix(ident, "var.")
		if v, ok := e.exprVars[k]; ok {
			return v
		}
		return e.customVars[k]
	}
	return nil
}

// ResolvePageWidgets returns merged sticky widgets + page widgets with responsive profile placement applied.
func ResolvePageWidgets(deck domain.Deck, pageID, profile string) (domain.Page, []domain.MultiSpanWidget) {
	if profile != "" && profile != "default" {
		deck = deck.ProjectProfile(profile)
	}
	var target domain.Page
	found := false
	for _, p := range deck.Pages {
		if p.ID == pageID {
			target = p
			found = true
			break
		}
	}
	if !found && len(deck.Pages) > 0 {
		target = deck.Pages[0]
	}
	combined := make([]domain.MultiSpanWidget, 0, len(deck.StickyWidgets)+len(target.Widgets))
	combined = append(combined, deck.StickyWidgets...)
	combined = append(combined, target.Widgets...)
	return target, combined
}

// CachedFeedbacks returns a thread-safe snapshot of the latest evaluated widget feedbacks.
func (e *Engine) CachedFeedbacks() map[string][]FeedbackResult {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string][]FeedbackResult, len(e.feedbacks))
	for k, list := range e.feedbacks {
		cp := make([]FeedbackResult, len(list))
		copy(cp, list)
		out[k] = cp
	}
	return out
}

// CachedExprVars returns a thread-safe snapshot of the latest resolved global expression variables.
func (e *Engine) CachedExprVars() map[string]any {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]any, len(e.exprVars))
	for k, v := range e.exprVars {
		out[k] = v
	}
	return out
}

// GetDeck returns a deep copy of the authoritative deck from the underlying store.
func (e *Engine) GetDeck() domain.Deck {
	if e.store == nil {
		return domain.Deck{}
	}
	return e.store.GetDeck()
}

// ListAudioProfiles returns all configured audio routing profiles and the active profile ID for deviceID.
func (e *Engine) ListAudioProfiles(deviceID string) ([]domain.AudioRoutingProfile, string) {
	deck := e.GetDeck()
	profiles := make([]domain.AudioRoutingProfile, 0, len(deck.AudioProfiles))
	for _, ap := range deck.AudioProfiles {
		profiles = append(profiles, cloneAudioProfile(ap))
	}

	key := strings.TrimSpace(deviceID)
	if key == "" {
		key = "default"
	}
	e.mu.RLock()
	active := e.activeAudioProfiles[key]
	if active == "" && key != "default" {
		active = e.activeAudioProfiles["default"]
	}
	e.mu.RUnlock()

	if active != "" {
		matched := ""
		for _, ap := range profiles {
			if ap.ID == active || strings.EqualFold(ap.ID, active) {
				matched = ap.ID
				break
			}
		}
		active = matched
	}
	return profiles, active
}

// StateSyncPayload builds the authoritative state.sync payload for a client device (including telemetry fields).
func (e *Engine) StateSyncPayload(deviceID string) map[string]any {
	return e.stateSyncPayload(deviceID, true)
}

// StateSyncPayloadForScopes builds the state.sync payload filtered by device scopes.
func (e *Engine) StateSyncPayloadForScopes(deviceID string, scopes []domain.Scope) map[string]any {
	includeTelemetry := false
	for _, s := range scopes {
		if s == domain.ScopeTelemetryRead {
			includeTelemetry = true
			break
		}
	}
	return e.stateSyncPayload(deviceID, includeTelemetry)
}

func (e *Engine) stateSyncPayload(deviceID string, includeTelemetry bool) map[string]any {
	profiles, activeProfile := e.ListAudioProfiles(deviceID)
	notes := []domain.NoteEntry{}
	if e.store != nil {
		notes = e.store.ListNotes()
	}
	payload := map[string]any{
		"agentTiles":         e.AgentTiles(),
		"approvals":          e.ListApprovals(),
		"hostState":          e.HostState(),
		"window":             e.ActiveWindow(),
		"notes":              notes,
		"feedbacks":          e.CachedFeedbacks(),
		"vars":               e.CachedExprVars(),
		"audioProfiles":      profiles,
		"activeAudioProfile": activeProfile,
		"glyphs":             e.Glyphs(),
		"beacons":            e.Beacons(),
		"tally":              e.Tally(),
		"focus":              e.Focus(),
		"obs":                e.OBSState(),
		"mqtt":               e.MQTTState(),
		"fleetHosts":         e.FleetHostsWithCredentialStatus(),
	}
	if includeTelemetry {
		budget, _ := e.DailyAgentBudget(context.Background())
		payload["audioPeak"] = e.AudioPeak()
		payload["agentBudget"] = budget
	}
	return payload
}

func cloneAudioProfile(ap domain.AudioRoutingProfile) domain.AudioRoutingProfile {
	if ap.Apps != nil {
		apps := make([]domain.AudioAppRule, len(ap.Apps))
		copy(apps, ap.Apps)
		ap.Apps = apps
	}
	return ap
}
