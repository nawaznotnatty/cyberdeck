package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/engine/expr"
	"cyberdeck/internal/infra/store"
)

// Engine is the reactive feedback evaluation engine for Cyberdeck.
// It evaluates widget feedback expressions against telemetry snapshots,
// dispatches trigger actions, and maintains a compiled expression cache.
type Engine struct {
	store            *store.Store
	cache            *expr.Cache
	actionDispatcher ActionDispatcher

	mu          sync.RWMutex
	closed      bool
	unsubscribe func() // unsubscribe function for store deltas
	lastValues  map[string]any
	halted      map[string]bool
}

// ActionDispatcher defines the interface for dispatching action execution.
type ActionDispatcher interface {
	Dispatch(ctx context.Context, action string, params map[string]interface{}) error
}

// NewEngine creates a new Engine with the given store.
// The engine subscribes to store deltas to receive deck invalidations.
func NewEngine(s *store.Store) *Engine {
	e := &Engine{
		store:      s,
		cache:      expr.NewCache(),
		lastValues: make(map[string]any),
		halted:     make(map[string]bool),
	}

	e.unsubscribe = s.Subscribe(func(d store.Delta) {
		if d.Kind == store.DeltaDeck {
			e.handleDeckDelta()
		}
	})

	return e
}

// Close shuts down the engine and releases resources.
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	if e.unsubscribe != nil {
		e.unsubscribe()
		e.unsubscribe = nil
	}
	e.lastValues = make(map[string]any)
	e.halted = make(map[string]bool)
	e.cache.InvalidateAll()
}

// InvalidateWidget evicts cached expressions and resets diff/error-halt state
// for a specific widget so its bindings re-evaluate cleanly on the next tick.
func (e *Engine) InvalidateWidget(widgetID string) {
	e.cache.Invalidate(widgetID)

	e.mu.Lock()
	defer e.mu.Unlock()
	haltPrefix := widgetID + "\x00"
	for k := range e.halted {
		if strings.HasPrefix(k, haltPrefix) {
			delete(e.halted, k)
		}
	}
	valMarker := "\x00" + widgetID + "\x00"
	for k := range e.lastValues {
		if strings.Contains(k, valMarker) {
			delete(e.lastValues, k)
		}
	}
}

// CacheStats returns the cache hit and miss statistics.
func (e *Engine) CacheStats() (hits, misses int) {
	return e.cache.Stats()
}

// SetActionDispatcher sets the action dispatcher for trigger execution.
func (e *Engine) SetActionDispatcher(d ActionDispatcher) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.actionDispatcher = d
}

// EvaluatePage evaluates all widget feedback expressions on a page
// against the provided telemetry snapshot.
func (e *Engine) EvaluatePage(ctx context.Context, pageID string, snapshot domain.TelemetrySnapshot) {
	e.mu.RLock()
	if e.closed {
		e.mu.RUnlock()
		return
	}
	e.mu.RUnlock()

	deck := e.store.Deck()
	var page *domain.Page
	for i := range deck.Pages {
		if deck.Pages[i].ID == pageID {
			page = &deck.Pages[i]
			break
		}
	}
	if page == nil {
		return
	}

	vars := buildTelemetryVars(snapshot)
	var deltas []store.Delta

	for i := range page.Widgets {
		widget := &page.Widgets[i]
		widgetDeltas := e.evaluateWidget(widget, pageID, vars, &snapshot)
		deltas = append(deltas, widgetDeltas...)
	}

	for _, d := range deltas {
		e.store.EmitDelta(d)
	}
}

// buildTelemetryVars creates a variable map from a telemetry snapshot.
// Zero-valued telemetry variables and custom numeric variables are emitted unconditionally.
func buildTelemetryVars(snapshot domain.TelemetrySnapshot) map[string]expr.Value {
	vars := make(map[string]expr.Value)

	vars["cpu"] = expr.Value{Kind: expr.KindNumber, Float: snapshot.CPUPercent}
	vars["memory"] = expr.Value{Kind: expr.KindNumber, Float: float64(snapshot.MemoryUsed)}
	vars["memory_total"] = expr.Value{Kind: expr.KindNumber, Float: float64(snapshot.MemoryTotal)}
	vars["net_rx"] = expr.Value{Kind: expr.KindNumber, Float: float64(snapshot.NetworkRx)}
	vars["net_tx"] = expr.Value{Kind: expr.KindNumber, Float: float64(snapshot.NetworkTx)}
	vars["disk"] = expr.Value{Kind: expr.KindNumber, Float: snapshot.DiskUsage}

	for name, val := range snapshot.Custom {
		var v expr.Value
		switch typed := val.(type) {
		case float64:
			v = expr.Value{Kind: expr.KindNumber, Float: typed}
		case int:
			v = expr.Value{Kind: expr.KindNumber, Float: float64(typed)}
		case string:
			if typed != "" {
				v = expr.Value{Kind: expr.KindString, String: typed}
			}
		case bool:
			v = expr.Value{Kind: expr.KindBool, Bool: typed}
		}
		if v.Kind != expr.KindInvalid {
			vars[name] = v
		}
	}

	return vars
}

// evaluateWidget evaluates a widget's feedback bindings and returns deltas.
func (e *Engine) evaluateWidget(widget *domain.MultiSpanWidget, pageID string, vars map[string]expr.Value, snapshot *domain.TelemetrySnapshot) []store.Delta {
	var deltas []store.Delta

	// Copy vars map per widget to prevent widget-to-widget leakage.
	localVars := make(map[string]expr.Value, len(widget.LocalVars)*2+len(vars))
	for k, v := range vars {
		localVars[k] = v
	}

	// Bind each LocalVars entry under both bare name (PROTOCOL.md §5)
	// and "local_vars.<name>" for backward compatibility.
	for name, val := range widget.LocalVars {
		var v expr.Value
		switch typed := val.(type) {
		case float64:
			v = expr.Value{Kind: expr.KindNumber, Float: typed}
		case int:
			v = expr.Value{Kind: expr.KindNumber, Float: float64(typed)}
		case string:
			v = expr.Value{Kind: expr.KindString, String: typed}
		case bool:
			v = expr.Value{Kind: expr.KindBool, Bool: typed}
		}
		if v.Kind != expr.KindInvalid {
			localVars[name] = v
			localVars["local_vars."+name] = v
		}
	}

	for i := range widget.FeedbackBindings {
		fb := &widget.FeedbackBindings[i]
		delta, halt := e.evaluateFeedbackBinding(widget.ID, pageID, fb, localVars)
		deltas = append(deltas, delta...)
		if halt {
			break
		}
	}

	return deltas
}

// evaluateFeedbackBinding evaluates a single feedback binding and returns deltas.
// Returns the deltas and a boolean indicating if evaluation halted due to error.
func (e *Engine) evaluateFeedbackBinding(widgetID string, pageID string, fb *domain.Feedback, vars map[string]expr.Value) ([]store.Delta, bool) {
	haltKey := widgetID + "\x00" + fb.TargetProperty
	valKey := pageID + "\x00" + widgetID + "\x00" + fb.TargetProperty

	e.mu.RLock()
	if e.halted[haltKey] {
		e.mu.RUnlock()
		return nil, false
	}
	e.mu.RUnlock()

	schema := expr.VarSchema{
		"cpu":          expr.KindNumber,
		"memory":       expr.KindNumber,
		"disk":         expr.KindNumber,
		"memory_total": expr.KindNumber,
		"net_rx":       expr.KindNumber,
		"net_tx":       expr.KindNumber,
	}
	for name, val := range vars {
		if val.Kind != expr.KindInvalid {
			schema[name] = val.Kind
		}
	}

	markHalted := func() ([]store.Delta, bool) {
		e.mu.Lock()
		e.halted[haltKey] = true
		e.mu.Unlock()
		return []store.Delta{{
			Kind:   store.DeltaFeedback,
			PageID: pageID,
			Payload: map[string]any{
				"widget_id": widgetID,
				"path":      "feedback.error",
				"value":     "feedback_error",
			},
		}}, true
	}

	key := expr.ComputeCacheKey(fb.Expr.Source, schema)
	compiled, ok := e.cache.Get(key, schema)
	if !ok {
		var err error
		compiled, err = expr.Compile(fb.Expr.Source, schema)
		if err != nil {
			return markHalted()
		}
		e.cache.Set(key, schema, compiled)
		e.cache.RegisterWidget(widgetID, key)
	}

	result, err := compiled.Eval(vars)
	if err != nil {
		return markHalted()
	}

	var resultValue any
	switch result.Kind {
	case expr.KindNumber:
		resultValue = result.Float
	case expr.KindString:
		resultValue = result.String
	case expr.KindBool:
		resultValue = result.Bool
	default:
		resultValue = result.String
	}

	e.mu.Lock()
	if prev, exists := e.lastValues[valKey]; exists && prev == resultValue {
		e.mu.Unlock()
		return nil, false
	}
	e.lastValues[valKey] = resultValue
	e.mu.Unlock()

	return []store.Delta{{
		Kind:   store.DeltaFeedback,
		PageID: pageID,
		Payload: map[string]any{
			"widget_id": widgetID,
			"path":      fb.TargetProperty,
			"value":     resultValue,
		},
	}}, false
}

// handleDeckDelta handles deck delta notifications from the store.
func (e *Engine) handleDeckDelta() {
	e.cache.InvalidateAll()
	e.mu.Lock()
	e.lastValues = make(map[string]any)
	e.halted = make(map[string]bool)
	e.mu.Unlock()
}

// ExecuteTrigger executes a trigger action if all guards pass.
// clientScopes contains the scopes granted to the client making the request.
func (e *Engine) ExecuteTrigger(ctx context.Context, widgetID string, eventName string, clientScopes []domain.Scope) error {
	e.mu.RLock()
	if e.closed {
		e.mu.RUnlock()
		return fmt.Errorf("engine: closed")
	}
	dispatcher := e.actionDispatcher
	e.mu.RUnlock()

	deck := e.store.Deck()
	var widget *domain.MultiSpanWidget

	for i := range deck.Pages {
		for j := range deck.Pages[i].Widgets {
			if deck.Pages[i].Widgets[j].ID == widgetID {
				widget = &deck.Pages[i].Widgets[j]
				break
			}
		}
		if widget != nil {
			break
		}
	}

	if widget == nil {
		return fmt.Errorf("engine: widget %q not found", widgetID)
	}

	var trigger *domain.Trigger
	for i := range widget.Triggers {
		if widget.Triggers[i].Event == eventName {
			trigger = &widget.Triggers[i]
			break
		}
	}

	if trigger == nil || !trigger.Enabled {
		return fmt.Errorf("engine: trigger not found or disabled")
	}

	if trigger.CollectionID != "" {
		for i := range deck.Collections {
			if deck.Collections[i].ID == trigger.CollectionID {
				if !deck.Collections[i].Enabled {
					return fmt.Errorf("engine: collection %q disabled", trigger.CollectionID)
				}
				break
			}
		}
	}

	requiredScope := deriveRequiredScope(trigger.Action)
	if requiredScope != "" && IsArmedScope(domain.Scope(requiredScope)) {
		hasScope := false
		for _, s := range clientScopes {
			if s == domain.Scope(requiredScope) {
				hasScope = true
				break
			}
		}
		if !hasScope {
			return fmt.Errorf("403 scope_denied: missing scope %q", requiredScope)
		}

		cfg := e.store.Config()
		if cfg.SafeMode {
			return fmt.Errorf("engine: SafeMode enabled, trigger blocked")
		}
	}

	if dispatcher != nil {
		return dispatcher.Dispatch(ctx, trigger.Action, trigger.Params)
	}

	return fmt.Errorf("engine: no action dispatcher configured")
}

// IsArmedScope checks if the given scope is an armed scope that requires
// explicit client authorization and SafeMode enforcement.
// Only terminal:pty and ops:admin are armed scopes.
func IsArmedScope(scope domain.Scope) bool {
	switch scope {
	case domain.ScopeTerminalPTY, domain.ScopeOpsAdmin:
		return true
	default:
		return false
	}
}

// TriggerRunner encapsulates the logic for running automation triggers with proper guards.
type TriggerRunner struct {
	engine *Engine
}

// NewTriggerRunner creates a new TriggerRunner.
func NewTriggerRunner(e *Engine) *TriggerRunner {
	return &TriggerRunner{engine: e}
}

// Run executes an automation trigger with armed-scope and safe-mode checks.
func (tr *TriggerRunner) Run(ctx context.Context, trigger domain.AutomationTrigger, clientScopes []domain.Scope) error {
	if !trigger.Enabled {
		return fmt.Errorf("automation trigger %q is disabled", trigger.ID)
	}

	deck := tr.engine.store.Deck()
	if trigger.CollectionID != "" {
		for i := range deck.Collections {
			if deck.Collections[i].ID == trigger.CollectionID {
				if !deck.Collections[i].Enabled {
					return fmt.Errorf("collection %q is disabled", trigger.CollectionID)
				}
				break
			}
		}
	}

	requiredScope := deriveRequiredScope(trigger.Action)
	if requiredScope != "" && IsArmedScope(domain.Scope(requiredScope)) {
		hasScope := false
		for _, s := range clientScopes {
			if s == domain.Scope(requiredScope) {
				hasScope = true
				break
			}
		}
		if !hasScope {
			return fmt.Errorf("403 scope_denied: missing scope %q", requiredScope)
		}

		cfg := tr.engine.store.Config()
		if cfg.SafeMode {
			return fmt.Errorf("SafeMode enabled, trigger execution blocked")
		}
	}

	action := extractAction(trigger.Action)
	if action == "" {
		return fmt.Errorf("invalid action format: %q", trigger.Action)
	}

	tr.engine.mu.RLock()
	dispatcher := tr.engine.actionDispatcher
	tr.engine.mu.RUnlock()
	if dispatcher != nil {
		return dispatcher.Dispatch(ctx, trigger.Action, trigger.Params)
	}

	return fmt.Errorf("engine: no action dispatcher configured")
}

func extractAction(action string) string {
	for i := 0; i < len(action); i++ {
		if action[i] == ':' {
			return action[i+1:]
		}
	}
	return action
}

func deriveRequiredScope(action string) string {
	for i := 0; i < len(action); i++ {
		if action[i] == ':' {
			namespace := action[:i]
			switch namespace {
			case "macro":
				return "macros:exec"
			case "audio":
				return "audio:write"
			case "input":
				return "input:pointer"
			case "terminal":
				return "terminal:pty"
			case "trigger":
				if strings.HasPrefix(action, "trigger:pty") {
					return "terminal:pty"
				}
				return ""
			case "ops":
				return "ops:admin"
			default:
				return ""
			}
		}
	}
	return ""
}
