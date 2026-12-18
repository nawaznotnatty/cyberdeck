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
}

// ActionDispatcher defines the interface for dispatching action execution.
type ActionDispatcher interface {
	Dispatch(ctx context.Context, action string, params map[string]interface{}) error
}

// NewEngine creates a new Engine with the given store.
// The engine subscribes to store deltas to receive telemetry updates.
func NewEngine(s *store.Store) *Engine {
	e := &Engine{
		store: s,
		cache: expr.NewCache(),
	}

	// Subscribe to store deltas to handle collection changes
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
	e.cache.InvalidateAll()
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

	// Build telemetry variable map for expression evaluation
	vars := buildTelemetryVars(snapshot)

	// Track deltas to emit
	var deltas []store.Delta

	for i := range page.Widgets {
		widget := &page.Widgets[i]
		widgetDeltas := e.evaluateWidget(widget, pageID, vars, &snapshot)
		deltas = append(deltas, widgetDeltas...)
	}

	// Emit all deltas
	for _, d := range deltas {
		e.store.EmitDelta(d)
	}
}

// buildTelemetryVars creates a variable map from a telemetry snapshot.
// Zero-valued telemetry variables and custom numeric variables are emitted unconditionally.
func buildTelemetryVars(snapshot domain.TelemetrySnapshot) map[string]expr.Value {
	vars := make(map[string]expr.Value)

	// Always emit all telemetry variables (zero-valued included)
	vars["cpu"] = expr.Value{Kind: expr.KindNumber, Float: snapshot.CPUPercent}
	vars["memory"] = expr.Value{Kind: expr.KindNumber, Float: float64(snapshot.MemoryUsed)}
	vars["memory_total"] = expr.Value{Kind: expr.KindNumber, Float: float64(snapshot.MemoryTotal)}
	vars["net_rx"] = expr.Value{Kind: expr.KindNumber, Float: float64(snapshot.NetworkRx)}
	vars["net_tx"] = expr.Value{Kind: expr.KindNumber, Float: float64(snapshot.NetworkTx)}
	vars["disk"] = expr.Value{Kind: expr.KindNumber, Float: snapshot.DiskUsage}

	// Add custom telemetry variables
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

	// Copy vars map to prevent widget-to-widget leakage when adding local_vars.* entries
	localVars := make(map[string]expr.Value, len(widget.LocalVars)+len(vars))
	for k, v := range vars {
		localVars[k] = v
	}

	// Merge local vars from the widget BEFORE evaluating feedback bindings
	// so they're available during expression evaluation - using copy above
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
	var deltas []store.Delta

	// Build full VarSchema with telemetry vars and local vars
	schema := expr.VarSchema{
		"cpu":          expr.KindNumber,
		"memory":       expr.KindNumber,
		"disk":         expr.KindNumber,
		"memory_total": expr.KindNumber,
		"net_rx":       expr.KindNumber,
		"net_tx":       expr.KindNumber,
	}

	// Add local vars to schema with proper types
	for name, val := range vars {
		if strings.HasPrefix(name, "local_vars.") {
			// Local vars are already converted to appropriate types
			_, exists := schema[name]
			if !exists {
				// Default to knowing it's a valid local var
				switch val.Kind {
				case expr.KindNumber:
					schema[name] = expr.KindNumber
				case expr.KindBool:
					schema[name] = expr.KindBool
				case expr.KindString:
					schema[name] = expr.KindString
				}
			}
		}
	}

	// Compile or retrieve from cache
	key := expr.ComputeCacheKey(fb.Expr.Source, schema)
	compiled, ok := e.cache.Get(key, schema)
	if !ok {
		var err error
		compiled, err = expr.Compile(fb.Expr.Source, schema)
		if err != nil {
			// Emit feedback_error delta
			deltas = append(deltas, store.Delta{
				Kind:   store.DeltaFeedback,
				PageID: pageID,
				Payload: map[string]any{
					"widget_id": widgetID,
					"path":      "feedback.error",
					"value":     "feedback_error",
				},
			})
			return deltas, true // halt evaluation on error
		}
		e.cache.Set(key, schema, compiled)
	}

	// Evaluate
	result, err := compiled.Eval(vars)
	if err != nil {
		deltas = append(deltas, store.Delta{
			Kind:   store.DeltaFeedback,
			PageID: pageID,
			Payload: map[string]any{
				"widget_id": widgetID,
				"path":      "feedback.error",
				"value":     "feedback_error",
			},
		})
		return deltas, true // halt evaluation on error
	}

	// Format the value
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

	deltas = append(deltas, store.Delta{
		Kind:   store.DeltaFeedback,
		PageID: pageID,
		Payload: map[string]any{
			"widget_id": widgetID,
			"path":      fb.TargetProperty,
			"value":     resultValue,
		},
	})

	return deltas, false // continue evaluation
}

// handleDeckDelta handles deck delta notifications from the store.
func (e *Engine) handleDeckDelta() {
	// Invalidate all cached expressions since deck structure may have changed
	e.cache.InvalidateAll()
}

// ExecuteTrigger executes a trigger action if all guards pass.
// clientScopes contains the scopes granted to the client making the request.
func (e *Engine) ExecuteTrigger(ctx context.Context, widgetID string, eventName string, clientScopes []domain.Scope) error {
	e.mu.RLock()
	if e.closed {
		e.mu.RUnlock()
		return fmt.Errorf("engine: closed")
	}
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

	// Find matching trigger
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

	// Check collection is enabled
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

	// Check armed scope requirement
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

		// Check SafeMode AFTER armed-scope classification
		// SafeMode only blocks armed-scope actions
		cfg := e.store.Config()
		if cfg.SafeMode {
			return fmt.Errorf("engine: SafeMode enabled, trigger blocked")
		}
	}

	// Dispatch the action
	if e.actionDispatcher != nil {
		return e.actionDispatcher.Dispatch(ctx, trigger.Action, trigger.Params)
	}

	return fmt.Errorf("engine: no action dispatcher configured")
}

// IsArmedScope checks if the given scope is an armed scope that requires
// explicit client authorization for execution. Only terminal:pty and ops:admin
// are armed scopes.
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
	// Check trigger is enabled
	if !trigger.Enabled {
		return fmt.Errorf("automation trigger %q is disabled", trigger.ID)
	}

	// Check collection is enabled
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

	// Check armed scope requirement
	// Actions are in format "namespace:action" (e.g., "macro:deploy_prod").
	// Derive the required scope from the FULL action string (before namespace extraction).
	requiredScope := deriveRequiredScope(trigger.Action)

	// If the action requires an armed scope, verify the client has it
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

		// Check SafeMode AFTER armed-scope classification
		// SafeMode only blocks armed-scope actions
		cfg := tr.engine.store.Config()
		if cfg.SafeMode {
			return fmt.Errorf("SafeMode enabled, trigger execution blocked")
		}
	}

	// Extract the action name for dispatch
	action := extractAction(trigger.Action)
	if action == "" {
		return fmt.Errorf("invalid action format: %q", trigger.Action)
	}

	// Dispatch the action
	if tr.engine.actionDispatcher != nil {
		return tr.engine.actionDispatcher.Dispatch(ctx, trigger.Action, trigger.Params)
	}

	return fmt.Errorf("engine: no action dispatcher configured")
}

// extractAction extracts the action name from a scoped action string.
func extractAction(action string) string {
	// Actions are in format "scope:action" or just "action"
	for i := 0; i < len(action); i++ {
		if action[i] == ':' {
			return action[i+1:]
		}
	}
	return action
}

// deriveRequiredScope maps an action namespace to the required armed scope.
// For example, "macro:deploy_prod" maps to "macros:exec" (plural form with :exec).
// This is used to check if a client has the necessary armed scope for a trigger action.
func deriveRequiredScope(action string) string {
	// Find the namespace prefix (everything before the first ':')
	for i := 0; i < len(action); i++ {
		if action[i] == ':' {
			namespace := action[:i]
			// Map namespace to required scope
			// e.g., "macro" -> "macros:exec"
			switch namespace {
			case "macro":
				return "macros:exec"
			case "audio":
				return "audio:write"
			case "input":
				// Could be input:pointer or input:keyboard
				// Default to pointer for now
				return "input:pointer"
			case "terminal":
				return "terminal:pty"
			case "trigger":
				// trigger:pty maps to terminal:pty armed scope
				if strings.HasPrefix(action, "trigger:pty") {
					return "terminal:pty"
				}
				return ""
			case "ops":
				return "ops:admin"
			default:
				// Unknown namespace - no armed scope required
				return ""
			}
		}
	}
	return ""
}
