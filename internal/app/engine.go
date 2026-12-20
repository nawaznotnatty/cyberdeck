package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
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

	onPluginInvoke func(ctx context.Context, pluginID, action, device, page, widgetID string, params map[string]any) (any, error)
	onArmVerify    func(token, deviceID string, scope domain.Scope) bool
}

// SetArmVerifier wires the single-use LOCKED -> ARMED interlock checker for high-risk macros.
func (e *Engine) SetArmVerifier(fn func(token, deviceID string, scope domain.Scope) bool) {
	e.mu.Lock()
	e.onArmVerify = fn
	e.mu.Unlock()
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

// SetTileStatus updates an agent_status tile and broadcasts the delta to connected clients.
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
	e.agentTiles[status.TileID] = status
	e.mu.Unlock()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "agent.status", Payload: status}, domain.ScopeHUDView)
	}
	return status
}

// AgentTiles returns a snapshot of all live agent tile statuses.
func (e *Engine) AgentTiles() map[string]domain.AgentTileStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]domain.AgentTileStatus, len(e.agentTiles))
	for k, v := range e.agentTiles {
		out[k] = v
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
	for _, m := range deck.Macros {
		if m.ID != macroID {
			continue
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
			e.hub.Publish(transport.Envelope{Type: "note.added", Payload: entry}, domain.ScopeHUDView)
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
	return "", fmt.Errorf("macro %q not found", macroID)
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
		for _, m := range deck.Macros {
			if m.ID == req.Target && m.HighRisk {
				e.mu.RLock()
				verify := e.onArmVerify
				e.mu.RUnlock()
				if verify == nil || !verify(req.ArmToken, dev.Device.ID, domain.ScopeOpsAdmin) {
					return nil, http.StatusForbidden, errors.New("high-risk macro requires ARMED interlock for ops:admin")
				}
				break
			}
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
		if err := e.bundle.Input.Inject(ctx, providers.InputEvent{Kind: kind, DX: int(dx), DY: int(dy), Button: btn}); err != nil {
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
		kind := "key"
		if text != "" {
			kind = "text"
		}
		if err := e.bundle.Input.Inject(ctx, providers.InputEvent{Kind: kind, Key: key, Text: text}); err != nil {
			return nil, http.StatusServiceUnavailable, err
		}
		return map[string]any{"ok": true}, http.StatusOK, nil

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
		}, http.StatusOK, nil

	default:
		return nil, http.StatusBadRequest, fmt.Errorf("unknown action: %q", req.Action)
	}
}
