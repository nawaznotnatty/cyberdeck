package app

import (
	"fmt"
	"strings"
	"sync"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

// FeedbackResult is the cached non-blocking visual evaluation output for a widget feedback.
type FeedbackResult struct {
	WidgetID string `json:"widgetId"`
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Active   bool   `json:"active"`
	Style    string `json:"style,omitempty"`
	Label    string `json:"label,omitempty"`
	Error    string `json:"error,omitempty"`
}

// CollectorTracker reference-counts active metric subscriptions so unused providers
// pause or throttle automatically when no widget or trigger subscribes to them.
type CollectorTracker struct {
	mu      sync.Mutex
	holders map[string]map[string]bool // holderID -> set of metrics
	counts  map[string]int             // metric -> refcount
}

// NewCollectorTracker initializes a reference-counted metric subscription tracker.
func NewCollectorTracker() *CollectorTracker {
	return &CollectorTracker{
		holders: make(map[string]map[string]bool),
		counts:  make(map[string]int),
	}
}

// Subscribe registers holderID as consuming the listed metrics, replacing any previous set for holderID.
func (c *CollectorTracker) Subscribe(holderID string, metrics []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if prev, ok := c.holders[holderID]; ok {
		for m := range prev {
			c.counts[m]--
			if c.counts[m] <= 0 {
				delete(c.counts, m)
			}
		}
	}
	next := make(map[string]bool, len(metrics))
	for _, m := range metrics {
		if m == "" || next[m] {
			continue
		}
		next[m] = true
		c.counts[m]++
	}
	if len(next) == 0 {
		delete(c.holders, holderID)
	} else {
		c.holders[holderID] = next
	}
}

// Unsubscribe removes all metric subscriptions held by holderID (zero leaks on disconnect/page switch).
func (c *CollectorTracker) Unsubscribe(holderID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	prev, ok := c.holders[holderID]
	if !ok {
		return
	}
	for m := range prev {
		c.counts[m]--
		if c.counts[m] <= 0 {
			delete(c.counts, m)
		}
	}
	delete(c.holders, holderID)
}

// IsActive reports whether at least one holder currently subscribes to metric.
func (c *CollectorTracker) IsActive(metric string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[metric] > 0
}

// RefCount returns the active reference count for metric.
func (c *CollectorTracker) RefCount(metric string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[metric]
}

// ActiveMetrics returns a snapshot map of metric -> refcount.
func (c *CollectorTracker) ActiveMetrics() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]int, len(c.counts))
	for k, v := range c.counts {
		out[k] = v
	}
	return out
}

// EvaluateWidgetFeedbacks evaluates Boolean and Advanced feedbacks strictly from cached state.
func EvaluateWidgetFeedbacks(w domain.MultiSpanWidget, lookup func(ident string) any) []FeedbackResult {
	if len(w.Feedbacks) == 0 {
		return nil
	}
	results := make([]FeedbackResult, 0, len(w.Feedbacks))
	for _, fb := range w.Feedbacks {
		res := FeedbackResult{
			WidgetID: w.ID,
			ID:       fb.ID,
			Kind:     fb.Kind,
		}
		val, err := EvalExpression(fb.Expression, func(ident string) (any, error) {
			if len(ident) > 6 && ident[:6] == "local." && w.LocalVars != nil {
				return w.LocalVars[ident[6:]], nil
			}
			if lookup != nil {
				return lookup(ident), nil
			}
			return nil, nil
		})
		if err != nil {
			res.Error = err.Error()
			results = append(results, res)
			continue
		}
		if fb.Kind == "advanced" {
			res.Active = toBool(val)
			res.Label = toString(val)
			if res.Active {
				res.Style = fb.TrueStyle
			} else {
				res.Style = fb.FalseStyle
			}
		} else {
			res.Active = toBool(val)
			if res.Active {
				res.Style = fb.TrueStyle
			} else {
				res.Style = fb.FalseStyle
			}
			if fb.Kind == "boolean" && fb.LabelFormat != "" {
				if strings.Contains(fb.LabelFormat, "{val}") {
					res.Label = strings.ReplaceAll(fb.LabelFormat, "{val}", toString(val))
				} else {
					lbl, lerr := EvalExpression(fb.LabelFormat, func(ident string) (any, error) {
						if ident == "val" {
							return val, nil
						}
						if len(ident) > 6 && ident[:6] == "local." && w.LocalVars != nil {
							if v, ok := w.LocalVars[ident[6:]]; ok {
								return v, nil
							}
							return nil, fmt.Errorf("unknown local %q", ident)
						}
						if lookup != nil {
							if v := lookup(ident); v != nil {
								return v, nil
							}
						}
						return nil, fmt.Errorf("unknown ident %q", ident)
					})
					if lerr == nil && lbl != nil {
						res.Label = toString(lbl)
					} else {
						res.Label = fb.LabelFormat
					}
				}
			}
		}
		results = append(results, res)
	}
	return results
}
