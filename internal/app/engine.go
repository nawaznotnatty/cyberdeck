package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/feeds"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

// Engine is the authoritative reactive state, expression, feedback, trigger, and MCP-approval coordinator.
type Engine struct {
	mu          sync.RWMutex
	store       *store.Store
	metrics     *store.MetricStore
	hub         *transport.Hub
	bundle      providers.Bundle
	logger      *slog.Logger
	tracker     *CollectorTracker
	exprLimiter *ExprRateLimiter

	telemetry    domain.TelemetrySnapshot
	activeWindow providers.WindowInfo
	hostState    string // active | locked | sleeping
	agentTiles   map[string]domain.AgentTileStatus
	exprVars     map[string]any
	feedbacks    map[string][]FeedbackResult
	customVars   map[string]any
	approvals    map[string]*approvalWaiter

	onPluginInvoke   func(ctx context.Context, pluginID, action, device, page, widgetID string, params map[string]any) (any, error)
	onArmVerify      func(token, deviceID string, scope domain.Scope) bool
	onProbeSync      func([]domain.ServiceProbe)
	lastSyncedProbes []domain.ServiceProbe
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
	if setter, ok := e.bundle.Feeds.(interface{ SetServiceProbes([]feeds.ServiceProbe) }); ok {
		fp := make([]feeds.ServiceProbe, 0, len(cp))
		for _, sp := range cp {
			fp = append(fp, feeds.ServiceProbe{Name: sp.Name, Target: sp.Target})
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
		store:       st,
		metrics:     ms,
		hub:         hub,
		bundle:      bundle,
		logger:      logger,
		tracker:     NewCollectorTracker(),
		exprLimiter: NewExprRateLimiter(20),
		hostState:   "active",
		agentTiles:  make(map[string]domain.AgentTileStatus),
		exprVars:    make(map[string]any),
		feedbacks:   make(map[string][]FeedbackResult),
		customVars:  make(map[string]any),
		approvals:   make(map[string]*approvalWaiter),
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
		e.hub.Publish(transport.Envelope{Type: "host.state", Payload: map[string]string{"state": state}}, domain.ScopeHUDView)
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
		_ = e.metrics.Record(ctx, snap)
	}
	e.RecomputeCachedState()
	e.hub.Publish(transport.Envelope{Type: "telemetry.snapshot", Payload: snap}, domain.ScopeTelemetryRead)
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
	e.hub.Publish(transport.Envelope{Type: "window.active", Payload: info}, domain.ScopeHUDView)
	deck := e.store.GetDeck()
	for _, p := range deck.Pages {
		if p.ActiveAppRule != "" && strings.Contains(strings.ToLower(info.AppID+" "+info.Class+" "+info.Title), strings.ToLower(p.ActiveAppRule)) {
			if deck.ActivePageID != p.ID {
				deck.ActivePageID = p.ID
				_ = e.store.SaveDeck(deck)
			}
			break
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
	deck := e.store.GetDeck()
	exprMap := make(map[string]string, len(deck.Expressions))
	for _, ev := range deck.Expressions {
		exprMap[ev.Name] = ev.Expression
	}
	vars, _ := ResolveExpressionVars(exprMap, e.lookupCachedIdent, e.exprLimiter)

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
	applyProfile := func(w domain.MultiSpanWidget) (domain.MultiSpanWidget, bool) {
		if profile != "" && w.ProfileOverrides != nil {
			if ov, ok := w.ProfileOverrides[profile]; ok {
				if ov.Hidden {
					return w, false
				}
				w.Col, w.Row, w.ColSpan, w.RowSpan = ov.Col, ov.Row, ov.ColSpan, ov.RowSpan
			}
		}
		return w, true
	}
	for _, sw := range deck.StickyWidgets {
		if out, keep := applyProfile(sw); keep {
			combined = append(combined, out)
		}
	}
	for _, w := range target.Widgets {
		if out, keep := applyProfile(w); keep {
			combined = append(combined, out)
		}
	}
	return target, combined
}

// FireEvent executes matching enabled triggers inside enabled collections with hard loop caps.
func (e *Engine) FireEvent(ctx context.Context, eventName string, eventData map[string]any) {
	deck := e.store.GetDeck()
	for _, col := range deck.Collections {
		if !col.Enabled {
			continue
		}
		for _, tr := range col.Triggers {
			if !tr.Enabled || tr.Event != eventName {
				continue
			}
			if tr.Condition != "" {
				v, err := EvalExpression(tr.Condition, func(ident string) (any, error) {
					if strings.HasPrefix(ident, "event.") {
						return eventData[strings.TrimPrefix(ident, "event.")], nil
					}
					return e.lookupCachedIdent(ident), nil
				})
				if err != nil || !toBool(v) {
					continue
				}
			}
			loops := tr.MaxLoops
			if loops <= 0 {
				loops = 1
			}
			if loops > 10 {
				loops = 10
			}
			for i := 0; i < loops; i++ {
				for _, step := range tr.Actions {
					e.execTriggerStep(ctx, step)
				}
			}
		}
	}
}

func (e *Engine) execTriggerStep(ctx context.Context, step domain.TriggerStep) {
	switch step.Kind {
	case "page.select":
		deck := e.store.GetDeck()
		if step.Target != "" {
			deck.ActivePageID = step.Target
			_ = e.store.SaveDeck(deck)
		}
	case "set_var":
		if step.Target != "" {
			e.mu.Lock()
			e.customVars[step.Target] = step.Value
			e.mu.Unlock()
		}
	case "set_tile":
		if m, ok := step.Value.(map[string]any); ok {
			st, _ := m["state"].(string)
			msg, _ := m["message"].(string)
			badge, _ := m["badge"].(string)
			prog := 0
			if f, ok := m["progress"].(float64); ok {
				prog = int(f)
			}
			e.SetTileStatus(domain.AgentTileStatus{
				TileID:   step.Target,
				State:    st,
				Progress: prog,
				Message:  msg,
				Badge:    badge,
			})
		}
	case "audio.mute":
		if e.bundle.Audio != nil {
			muted := toBool(step.Value)
			_ = e.bundle.Audio.SetMasterMute(ctx, muted)
		}
	case "macro.exec":
		_, _ = e.ExecuteAllowlistedAction(ctx, step.Target)
	case "notify":
		e.hub.Publish(transport.Envelope{
			Type:    "notify",
			Payload: map[string]any{"message": toString(step.Value), "target": step.Target},
		}, domain.ScopeHUDView)
	}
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

// SetTileStatus updates an agent_status tile and broadcasts the delta to connected clients.
// If status.Steps is empty and the tile already exists, existing Steps are preserved.
func (e *Engine) SetTileStatus(status domain.AgentTileStatus) domain.AgentTileStatus {
	if status.TileID == "" {
		status.TileID = "agent-1"
	}
	if status.State == "" {
		status.State = "idle"
	}
	if status.Progress < 0 {
		status.Progress = 0
	}
	if status.Progress > 100 {
		status.Progress = 100
	}
	status.UpdatedAt = time.Now().UTC()
	e.mu.Lock()
	if len(status.Steps) == 0 {
		if prev, ok := e.agentTiles[status.TileID]; ok && len(prev.Steps) > 0 {
			status.Steps = append([]domain.AgentStep(nil), prev.Steps...)
		}
	} else {
		steps := append([]domain.AgentStep(nil), status.Steps...)
		if len(steps) > 5 {
			steps = steps[len(steps)-5:]
		}
		status.Steps = steps
	}
	e.agentTiles[status.TileID] = status
	out := cloneAgentTile(status)
	e.mu.Unlock()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "agent.status", Payload: out}, domain.ScopeHUDView)
	}
	return out
}

// AppendTileStep appends a milestone step (max 5 ring) to an agent tile and broadcasts the update.
func (e *Engine) AppendTileStep(tileID, label, stepStatus string) domain.AgentTileStatus {
	if strings.TrimSpace(tileID) == "" {
		tileID = "agent-1"
	}
	if strings.TrimSpace(stepStatus) == "" {
		stepStatus = "done"
	}
	if utf8.RuneCountInString(label) > 120 {
		runes := []rune(label)
		label = string(runes[:120])
	}
	now := time.Now().UTC()
	e.mu.Lock()
	tile, ok := e.agentTiles[tileID]
	if !ok {
		tile = domain.AgentTileStatus{
			TileID: tileID,
			State:  "idle",
		}
	}
	steps := append([]domain.AgentStep(nil), tile.Steps...)
	steps = append(steps, domain.AgentStep{
		At:     now,
		Label:  label,
		Status: stepStatus,
	})
	if len(steps) > 5 {
		steps = steps[len(steps)-5:]
	}
	tile.Steps = steps
	tile.UpdatedAt = now
	e.agentTiles[tileID] = tile
	out := cloneAgentTile(tile)
	e.mu.Unlock()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "agent.status", Payload: out}, domain.ScopeHUDView)
	}
	return out
}

// ClearTileStatus removes an agent tile and emits agent.cleared if it existed.
func (e *Engine) ClearTileStatus(tileID string) bool {
	e.mu.Lock()
	_, ok := e.agentTiles[tileID]
	if ok {
		delete(e.agentTiles, tileID)
	}
	e.mu.Unlock()
	if ok && e.hub != nil {
		e.hub.Publish(transport.Envelope{
			Type:    "agent.cleared",
			Payload: map[string]string{"tileId": tileID},
		}, domain.ScopeHUDView)
	}
	return ok
}

// TruncateUTF8 truncates s to at most maxBytes without splitting a multi-byte UTF-8 rune.
func TruncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// ActiveAgentTiles returns agent tiles updated within maxAge plus any running or blocked tiles.
func (e *Engine) ActiveAgentTiles(maxAge time.Duration) map[string]domain.AgentTileStatus {
	tiles := e.AgentTiles()
	cutoff := time.Now().UTC().Add(-maxAge)
	filtered := make(map[string]domain.AgentTileStatus, len(tiles))
	for k, t := range tiles {
		if t.UpdatedAt.IsZero() || t.UpdatedAt.After(cutoff) || t.State == "running" || t.State == "blocked" {
			filtered[k] = t
		}
	}
	return filtered
}

// SendNotification broadcasts a normalized, rune-safe notification toast envelope to clients with hud:view.
func (e *Engine) SendNotification(title, message, level string) {
	title = TruncateUTF8(title, 120)
	message = TruncateUTF8(message, 512)
	switch strings.TrimSpace(level) {
	case "info", "ok", "warn", "alert":
		level = strings.TrimSpace(level)
	default:
		level = "info"
	}
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{
			Type:    "notify",
			Payload: map[string]any{"title": title, "message": message, "level": level},
		}, domain.ScopeHUDView)
	}
}

func cloneAgentTile(t domain.AgentTileStatus) domain.AgentTileStatus {
	if len(t.Steps) > 0 {
		t.Steps = append([]domain.AgentStep(nil), t.Steps...)
	}
	return t
}

// AgentTiles returns a snapshot of all live agent tile statuses.
func (e *Engine) AgentTiles() map[string]domain.AgentTileStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]domain.AgentTileStatus, len(e.agentTiles))
	for k, v := range e.agentTiles {
		out[k] = cloneAgentTile(v)
	}
	return out
}

// RequestApproval pushes an Approve/Deny prompt to paired decks and waits up to timeout.
func (e *Engine) RequestApproval(ctx context.Context, title, detail, source string, timeout time.Duration) (domain.ApprovalPrompt, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > 120*time.Second {
		timeout = 120 * time.Second
	}
	id, err := security.RandomHex(8)
	if err != nil {
		return domain.ApprovalPrompt{}, err
	}
	now := time.Now().UTC()
	w := &approvalWaiter{
		prompt: domain.ApprovalPrompt{
			ID:        "apr-" + id,
			Title:     title,
			Detail:    detail,
			Source:    source,
			CreatedAt: now,
			ExpiresAt: now.Add(timeout),
			Status:    "pending",
		},
		done: make(chan struct{}),
	}
	promptCopy := w.prompt
	e.mu.Lock()
	// Prune resolved approval prompts older than 5 minutes to prevent unbounded map growth.
	cutoff := now.Add(-5 * time.Minute)
	for k, existing := range e.approvals {
		if existing.prompt.Status != "pending" && existing.prompt.ExpiresAt.Before(cutoff) {
			delete(e.approvals, k)
		}
	}
	e.approvals[promptCopy.ID] = w
	e.mu.Unlock()

	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "approval.request", Payload: promptCopy}, domain.ScopeHUDView)
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-w.done:
		e.mu.RLock()
		res := w.prompt
		e.mu.RUnlock()
		return res, nil
	case <-timer.C:
		e.mu.Lock()
		if w.prompt.Status == "pending" {
			w.prompt.Status = "timeout"
			close(w.done)
		}
		res := w.prompt
		e.mu.Unlock()
		if e.hub != nil {
			e.hub.Publish(transport.Envelope{Type: "approval.resolved", Payload: res}, domain.ScopeHUDView)
		}
		return res, nil
	case <-ctx.Done():
		e.mu.Lock()
		if w.prompt.Status == "pending" {
			w.prompt.Status = "denied"
			w.prompt.Reason = "context cancelled"
			close(w.done)
		}
		res := w.prompt
		e.mu.Unlock()
		return res, ctx.Err()
	}
}

// RespondApproval resolves a pending MCP approval request from a paired deck.
func (e *Engine) RespondApproval(id, deviceID string, approved bool, reason string) (domain.ApprovalPrompt, error) {
	e.mu.Lock()
	w, ok := e.approvals[id]
	if !ok {
		e.mu.Unlock()
		return domain.ApprovalPrompt{}, errors.New("approval prompt not found")
	}
	if w.prompt.Status != "pending" {
		res := w.prompt
		e.mu.Unlock()
		return res, errors.New("approval already resolved")
	}
	if approved {
		w.prompt.Status = "approved"
	} else {
		w.prompt.Status = "denied"
	}
	w.prompt.DeviceID = deviceID
	w.prompt.Reason = reason
	res := w.prompt
	close(w.done)
	e.mu.Unlock()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "approval.resolved", Payload: res}, domain.ScopeHUDView)
	}
	return res, nil
}

// ListApprovals returns active and recent approval prompts.
func (e *Engine) ListApprovals() []domain.ApprovalPrompt {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]domain.ApprovalPrompt, 0, len(e.approvals))
	for _, w := range e.approvals {
		out = append(out, w.prompt)
	}
	return out
}

// ExecuteAllowlistedAction executes an action strictly if its ID is in Deck.AllowlistedMCP.
func (e *Engine) ExecuteAllowlistedAction(ctx context.Context, actionID string) (string, error) {
	deck := e.store.GetDeck()
	if !slices.Contains(deck.AllowlistedMCP, actionID) {
		return "", fmt.Errorf("action %q is not allowlisted", actionID)
	}
	return e.runMacroByID(ctx, deck, actionID)
}

func (e *Engine) runMacroByID(ctx context.Context, deck domain.Deck, macroID string) (string, error) {
	macroMap := make(map[string]domain.MacroDef, len(deck.Macros))
	for _, m := range deck.Macros {
		if m.ID != "" {
			macroMap[m.ID] = m
		}
	}
	budget := 10 * time.Second
	return e.runMacroByIDWithGuard(ctx, macroMap, macroID, 0, make(map[string]bool), &budget)
}

func macroRequiresArm(macroID string, depth int, visiting map[string]bool, macroMap map[string]domain.MacroDef) (bool, error) {
	if depth > 4 {
		return false, fmt.Errorf("macro %q exceeds max nesting depth 4", macroID)
	}
	if visiting[macroID] {
		return false, fmt.Errorf("macro cycle detected at %q", macroID)
	}
	m, ok := macroMap[macroID]
	if !ok {
		return false, nil
	}
	if m.HighRisk {
		return true, nil
	}
	visiting[macroID] = true
	defer delete(visiting, macroID)
	for _, step := range m.Steps {
		if step.Kind == "macro" && step.Target != "" {
			hr, err := macroRequiresArm(step.Target, depth+1, visiting, macroMap)
			if err != nil {
				return false, err
			}
			if hr {
				return true, nil
			}
		}
	}
	return false, nil
}

func (e *Engine) runMacroByIDWithGuard(ctx context.Context, macroMap map[string]domain.MacroDef, macroID string, depth int, visiting map[string]bool, remainingBudget *time.Duration) (string, error) {
	if depth > 4 {
		return "", fmt.Errorf("macro %q exceeds max nesting depth 4", macroID)
	}
	if visiting[macroID] {
		return "", fmt.Errorf("macro cycle detected at %q", macroID)
	}
	m, ok := macroMap[macroID]
	if !ok {
		return "", fmt.Errorf("macro %q not found", macroID)
	}
	visiting[macroID] = true
	defer delete(visiting, macroID)

	if len(m.Steps) > 0 {
		if len(m.Steps) > 16 {
			return "", fmt.Errorf("macro %q steps count %d exceeds max 16", m.ID, len(m.Steps))
		}
		outputs := make([]string, 0, len(m.Steps))
		for _, step := range m.Steps {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			switch step.Kind {
			case "macro":
				out, err := e.runMacroByIDWithGuard(ctx, macroMap, step.Target, depth+1, visiting, remainingBudget)
				if err != nil {
					return "", err
				}
				outputs = append(outputs, out)
			case "media":
				if e.bundle.Media != nil {
					val := 0.0
					if len(step.Args) > 0 {
						val, _ = strconv.ParseFloat(step.Args[0], 64)
					}
					if err := e.bundle.Media.Command(ctx, step.Target, val); err != nil {
						return "", err
					}
				}
				outputs = append(outputs, "media:"+step.Target)
			case "audio":
				if err := e.execMacroAudioStep(ctx, step); err != nil {
					return "", err
				}
				outputs = append(outputs, "audio:"+step.Target)
			case "note":
				entry, err := e.store.AddNote(step.Target)
				if err != nil {
					return "", err
				}
				if e.hub != nil {
					e.hub.Publish(transport.Envelope{Type: "note.added", Payload: entry}, domain.ScopeHUDView)
				}
				outputs = append(outputs, "note:"+entry.ID)
			case "delay":
				d := time.Duration(step.DelayMs) * time.Millisecond
				if d < 0 {
					d = 0
				}
				if d > 5*time.Second {
					d = 5 * time.Second
				}
				if d > *remainingBudget {
					d = *remainingBudget
				}
				if d > 0 {
					timer := time.NewTimer(d)
					select {
					case <-ctx.Done():
						timer.Stop()
						return "", ctx.Err()
					case <-timer.C:
						*remainingBudget -= d
					}
				}
				outputs = append(outputs, fmt.Sprintf("delay:%dms", d.Milliseconds()))
			default:
				return "", fmt.Errorf("unknown macro step kind %q", step.Kind)
			}
		}
		return strings.Join(outputs, ";"), nil
	}

	if strings.HasPrefix(m.Command, "internal:media:") && e.bundle.Media != nil {
		cmd := strings.TrimPrefix(m.Command, "internal:media:")
		if err := e.bundle.Media.Command(ctx, cmd, 0); err != nil {
			return "", err
		}
		return "media:" + cmd, nil
	}
	if strings.HasPrefix(m.Command, "internal:audio:") && e.bundle.Audio != nil {
		if strings.TrimPrefix(m.Command, "internal:audio:") == "ToggleMute" {
			st, err := e.bundle.Audio.State(ctx)
			if err != nil {
				return "", err
			}
			if err := e.bundle.Audio.SetMasterMute(ctx, !st.MasterMuted); err != nil {
				return "", err
			}
			return "audio:toggled", nil
		}
	}
	if strings.HasPrefix(m.Command, "internal:note:") {
		entry, err := e.store.AddNote(strings.TrimPrefix(m.Command, "internal:note:"))
		if err != nil {
			return "", err
		}
		if e.hub != nil {
			e.hub.Publish(transport.Envelope{Type: "note.added", Payload: entry}, domain.ScopeHUDView)
		}
		return "note:" + entry.ID, nil
	}
	if e.bundle.Feeds != nil {
		return e.bundle.Feeds.RunMacro(ctx, providers.MacroAction{
			ID:       m.ID,
			Label:    m.Label,
			Command:  m.Command,
			Args:     m.Args,
			HighRisk: m.HighRisk,
		})
	}
	return "executed:" + m.ID, nil
}

func (e *Engine) execMacroAudioStep(ctx context.Context, step domain.MacroStep) error {
	if e.bundle.Audio == nil {
		return nil
	}
	switch step.Target {
	case "ToggleMute":
		st, err := e.bundle.Audio.State(ctx)
		if err != nil {
			return err
		}
		return e.bundle.Audio.SetMasterMute(ctx, !st.MasterMuted)
	case "mute", "unmute":
		muted := step.Target == "mute"
		if len(step.Args) > 0 && step.Args[0] != "" && step.Args[0] != "master" {
			return e.bundle.Audio.SetAppMute(ctx, step.Args[0], muted)
		}
		return e.bundle.Audio.SetMasterMute(ctx, muted)
	case "volume":
		if len(step.Args) == 0 {
			return errors.New("audio volume step requires value argument")
		}
		vol, err := strconv.ParseFloat(step.Args[0], 64)
		if err != nil {
			return fmt.Errorf("invalid volume %q: %w", step.Args[0], err)
		}
		if vol < 0 {
			vol = 0
		} else if vol > 1 {
			vol = 1
		}
		if len(step.Args) >= 2 && step.Args[1] != "" && step.Args[1] != "master" {
			return e.bundle.Audio.SetAppVolume(ctx, step.Args[1], vol)
		}
		return e.bundle.Audio.SetMasterVolume(ctx, vol)
	default:
		if len(step.Args) > 0 {
			if vol, err := strconv.ParseFloat(step.Args[0], 64); err == nil {
				if vol < 0 {
					vol = 0
				} else if vol > 1 {
					vol = 1
				}
				if step.Target == "" || step.Target == "master" {
					return e.bundle.Audio.SetMasterVolume(ctx, vol)
				}
				return e.bundle.Audio.SetAppVolume(ctx, step.Target, vol)
			}
		}
		return nil
	}
}

// HandleCommand enforces per-action capability scopes and executes client commands.
func (e *Engine) HandleCommand(ctx context.Context, dev transport.DeviceContext, req transport.CommandRequest) (any, int, error) {
	switch req.Action {
	case "subscribe":
		var metrics []string
		if raw, ok := req.Params["metrics"].([]any); ok {
			for _, v := range raw {
				if s, ok := v.(string); ok {
					metrics = append(metrics, s)
				}
			}
		}
		e.tracker.Subscribe(dev.Device.ID, metrics)
		return map[string]any{"subscribed": metrics}, http.StatusOK, nil

	case "unsubscribe":
		e.tracker.Unsubscribe(dev.Device.ID)
		return map[string]any{"unsubscribed": true}, http.StatusOK, nil

	case "page.select":
		if !dev.HasScope(domain.ScopeOpsAdmin) {
			return nil, http.StatusForbidden, errors.New("missing scope ops:admin")
		}
		deck := e.store.GetDeck()
		deck.ActivePageID = req.Target
		if err := e.store.SaveDeck(deck); err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"activePageId": req.Target}, http.StatusOK, nil

	case "approval.respond":
		if !dev.Device.Owner && !dev.HasScope(domain.ScopeOpsAdmin) {
			return nil, http.StatusForbidden, errors.New("owner or ops:admin scope required to respond to approvals")
		}
		approved, _ := req.Params["approved"].(bool)
		reason, _ := req.Params["reason"].(string)
		res, err := e.RespondApproval(req.Target, dev.Device.ID, approved, reason)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return res, http.StatusOK, nil

	case "macro.exec":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		deck := e.store.GetDeck()
		macroMap := make(map[string]domain.MacroDef, len(deck.Macros))
		for _, m := range deck.Macros {
			if m.ID != "" {
				macroMap[m.ID] = m
			}
		}
		highRisk, hrErr := macroRequiresArm(req.Target, 0, make(map[string]bool), macroMap)
		if highRisk {
			e.mu.RLock()
			verify := e.onArmVerify
			e.mu.RUnlock()
			if verify == nil || !verify(req.ArmToken, dev.Device.ID, domain.ScopeOpsAdmin) {
				return nil, http.StatusForbidden, errors.New("high-risk macro requires ARMED interlock for ops:admin")
			}
		}
		if hrErr != nil {
			return nil, http.StatusBadRequest, hrErr
		}
		out, err := e.runMacroByID(ctx, deck, req.Target)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"output": out}, http.StatusOK, nil

	case "audio.set":
		if !dev.HasScope(domain.ScopeAudioWrite) {
			return nil, http.StatusForbidden, errors.New("missing scope audio:write")
		}
		if e.bundle.Audio == nil {
			return nil, http.StatusServiceUnavailable, errors.New("audio provider unavailable")
		}
		if vol, ok := req.Params["volume"].(float64); ok {
			if req.Target == "" || req.Target == "master" {
				if err := e.bundle.Audio.SetMasterVolume(ctx, vol); err != nil {
					return nil, http.StatusBadRequest, err
				}
			} else {
				if err := e.bundle.Audio.SetAppVolume(ctx, req.Target, vol); err != nil {
					return nil, http.StatusBadRequest, err
				}
			}
		}
		if muted, ok := req.Params["muted"].(bool); ok {
			if req.Target == "" || req.Target == "master" {
				if err := e.bundle.Audio.SetMasterMute(ctx, muted); err != nil {
					return nil, http.StatusBadRequest, err
				}
			} else {
				if err := e.bundle.Audio.SetAppMute(ctx, req.Target, muted); err != nil {
					return nil, http.StatusBadRequest, err
				}
			}
		}
		st, _ := e.bundle.Audio.State(ctx)
		return st, http.StatusOK, nil

	case "audio.state":
		if !dev.HasScope(domain.ScopeHUDView) {
			return nil, http.StatusForbidden, errors.New("missing scope hud:view")
		}
		if e.bundle.Audio == nil {
			return providers.AudioState{}, http.StatusOK, nil
		}
		st, err := e.bundle.Audio.State(ctx)
		if err != nil {
			return providers.AudioState{}, http.StatusOK, nil
		}
		return st, http.StatusOK, nil

	case "media.cmd":
		if !dev.HasScope(domain.ScopeAudioWrite) {
			return nil, http.StatusForbidden, errors.New("missing scope audio:write")
		}
		if e.bundle.Media == nil {
			return nil, http.StatusServiceUnavailable, errors.New("media provider unavailable")
		}
		val, _ := req.Params["value"].(float64)
		if err := e.bundle.Media.Command(ctx, req.Target, val); err != nil {
			return nil, http.StatusBadRequest, err
		}
		st, _ := e.bundle.Media.State(ctx)
		return st, http.StatusOK, nil

	case "media.state":
		if !dev.HasScope(domain.ScopeHUDView) {
			return nil, http.StatusForbidden, errors.New("missing scope hud:view")
		}
		if e.bundle.Media == nil {
			return providers.MediaState{Status: "Stopped"}, http.StatusOK, nil
		}
		st, err := e.bundle.Media.State(ctx)
		if err != nil {
			return providers.MediaState{Status: "Stopped"}, http.StatusOK, nil
		}
		return st, http.StatusOK, nil

	case "input.pointer":
		if !dev.HasScope(domain.ScopeInputPointer) {
			return nil, http.StatusForbidden, errors.New("missing scope input:pointer")
		}
		if e.bundle.Input == nil {
			return nil, http.StatusServiceUnavailable, errors.New("input provider unavailable")
		}
		dx, _ := req.Params["dx"].(float64)
		dy, _ := req.Params["dy"].(float64)
		btn, _ := req.Params["button"].(string)
		kind, _ := req.Params["kind"].(string)
		if kind == "" {
			kind = "move"
		}
		switch kind {
		case "move", "click", "scroll":
		default:
			return nil, http.StatusBadRequest, fmt.Errorf("invalid pointer kind %q", kind)
		}
		switch btn {
		case "", "left", "right", "middle":
		default:
			return nil, http.StatusBadRequest, fmt.Errorf("invalid pointer button %q", btn)
		}
		idx, idy := int(dx), int(dy)
		if kind == "scroll" {
			idx = clampInt(idx, -50, 50)
			idy = clampInt(idy, -50, 50)
		} else {
			idx = clampInt(idx, -500, 500)
			idy = clampInt(idy, -500, 500)
		}
		if err := e.bundle.Input.Inject(ctx, providers.InputEvent{Kind: kind, DX: idx, DY: idy, Button: btn}); err != nil {
			return nil, http.StatusServiceUnavailable, err
		}
		return map[string]any{"ok": true}, http.StatusOK, nil

	case "input.keyboard":
		if !dev.HasScope(domain.ScopeInputKeyboard) {
			return nil, http.StatusForbidden, errors.New("missing scope input:keyboard")
		}
		if e.bundle.Input == nil {
			return nil, http.StatusServiceUnavailable, errors.New("input provider unavailable")
		}
		key, _ := req.Params["key"].(string)
		text, _ := req.Params["text"].(string)
		if len(text) > 4096 {
			return nil, http.StatusBadRequest, errors.New("keyboard text exceeds 4096 byte cap")
		}
		kind := "key"
		if text != "" {
			kind = "text"
		}
		if err := e.bundle.Input.Inject(ctx, providers.InputEvent{Kind: kind, Key: key, Text: text}); err != nil {
			return nil, http.StatusServiceUnavailable, err
		}
		return map[string]any{"ok": true}, http.StatusOK, nil

	case "clipboard.read":
		if !dev.HasScope(domain.ScopeInputKeyboard) {
			return nil, http.StatusForbidden, errors.New("missing scope input:keyboard")
		}
		if e.bundle.Feeds == nil {
			return nil, http.StatusServiceUnavailable, errors.New("clipboard provider unavailable")
		}
		text, err := e.bundle.Feeds.ReadClipboard(ctx)
		if err != nil {
			return nil, http.StatusServiceUnavailable, errors.New("clipboard utility unavailable")
		}
		const maxClipboardBytes = 65536
		truncated := len(text) > maxClipboardBytes
		if truncated {
			text = TruncateUTF8(text, maxClipboardBytes)
		}
		return map[string]any{"text": text, "truncated": truncated}, http.StatusOK, nil

	case "clipboard.write":
		if !dev.HasScope(domain.ScopeInputKeyboard) {
			return nil, http.StatusForbidden, errors.New("missing scope input:keyboard")
		}
		text, ok := req.Params["text"].(string)
		if !ok || text == "" || len(text) > 65536 {
			return nil, http.StatusBadRequest, errors.New("clipboard text must be 1..65536 bytes")
		}
		if e.bundle.Feeds == nil {
			return nil, http.StatusServiceUnavailable, errors.New("clipboard provider unavailable")
		}
		if err := e.bundle.Feeds.WriteClipboard(ctx, text); err != nil {
			return nil, http.StatusServiceUnavailable, errors.New("clipboard utility unavailable")
		}
		return map[string]any{"ok": true, "bytes": len(text)}, http.StatusOK, nil

	case "mirror.displays":
		if !dev.HasScope(domain.ScopeMirrorView) {
			return nil, http.StatusForbidden, errors.New("missing scope mirror:view")
		}
		if e.bundle.Mirror == nil {
			return map[string]any{"displays": []string{}}, http.StatusOK, nil
		}
		displays := e.bundle.Mirror.Displays()
		if displays == nil {
			displays = []string{}
		}
		return map[string]any{"displays": displays}, http.StatusOK, nil

	case "trigger.toggle":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		enabled, _ := req.Params["enabled"].(bool)
		deck := e.store.GetDeck()
		found := false
		for i := range deck.Collections {
			if deck.Collections[i].ID == req.Target {
				deck.Collections[i].Enabled = enabled
				found = true
			}
		}
		if !found {
			return nil, http.StatusNotFound, errors.New("collection not found")
		}
		if err := e.store.SaveDeck(deck); err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"id": req.Target, "enabled": enabled}, http.StatusOK, nil

	case "feeds.fetch":
		if !dev.HasScope(domain.ScopeTelemetryRead) {
			return nil, http.StatusForbidden, errors.New("missing scope telemetry:read")
		}
		if e.bundle.Feeds == nil {
			return providers.FeedSnapshot{}, http.StatusOK, nil
		}
		deck := e.store.GetDeck()
		if len(deck.ServiceProbes) > 0 {
			e.mu.RLock()
			synced := slices.Equal(e.lastSyncedProbes, deck.ServiceProbes)
			e.mu.RUnlock()
			if !synced {
				e.SyncServiceProbes(deck.ServiceProbes)
			}
		}
		snap, err := e.bundle.Feeds.Fetch(ctx)
		if err != nil {
			return nil, http.StatusBadGateway, err
		}
		return snap, http.StatusOK, nil

	case "plugin.invoke":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		e.mu.RLock()
		fn := e.onPluginInvoke
		e.mu.RUnlock()
		if fn == nil {
			return nil, http.StatusServiceUnavailable, errors.New("plugin host unavailable")
		}
		pluginID, _ := req.Params["pluginId"].(string)
		page, _ := req.Params["page"].(string)
		widgetID, _ := req.Params["widgetId"].(string)
		res, err := fn(ctx, pluginID, req.Target, dev.Device.ID, page, widgetID, req.Params)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return res, http.StatusOK, nil

	case "note.create":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		text, _ := req.Params["text"].(string)
		entry, err := e.store.AddNote(text)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		e.hub.Publish(transport.Envelope{Type: "note.added", Payload: entry}, domain.ScopeHUDView)
		return entry, http.StatusOK, nil

	case "state.sync":
		return map[string]any{
			"agentTiles": e.AgentTiles(),
			"approvals":  e.ListApprovals(),
			"hostState":  e.HostState(),
			"window":     e.ActiveWindow(),
			"notes":      e.store.ListNotes(),
			"feedbacks":  e.CachedFeedbacks(),
			"vars":       e.CachedExprVars(),
		}, http.StatusOK, nil

	default:
		return nil, http.StatusBadRequest, fmt.Errorf("unknown action: %q", req.Action)
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
