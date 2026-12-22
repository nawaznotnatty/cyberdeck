package security

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	defaultLogRingCap  = 500
	defaultLogQueryLim = 100
	maxLogQueryLimit   = 500
)

// LogEntry represents a single redacted structured audit log record stored in LogRing.
type LogEntry struct {
	Time    time.Time      `json:"time"`
	Level   string         `json:"level"`
	Message string         `json:"msg"`
	Attrs   map[string]any `json:"attrs,omitempty"`
}

// LogRing is a thread-safe bounded circular buffer of redacted audit log entries.
type LogRing struct {
	mu      sync.RWMutex
	entries []LogEntry
	cap     int
	head    int
	count   int
}

// NewLogRing allocates a bounded LogRing with capacity entries (default 500).
func NewLogRing(capacity int) *LogRing {
	if capacity <= 0 {
		capacity = defaultLogRingCap
	}
	return &LogRing{
		entries: make([]LogEntry, capacity),
		cap:     capacity,
	}
}

// Record appends entry into the ring buffer after applying defensive redaction.
func (r *LogRing) Record(entry LogEntry) {
	if r == nil {
		return
	}
	if entry.Time.IsZero() {
		entry.Time = time.Now().UTC()
	} else {
		entry.Time = entry.Time.UTC()
	}
	lvl := strings.ToUpper(strings.TrimSpace(entry.Level))
	if lvl == "" {
		lvl = "INFO"
	}
	entry.Level = lvl
	entry.Message = RedactText(entry.Message)
	if len(entry.Attrs) > 0 {
		entry.Attrs = redactAttrMap(entry.Attrs)
	} else {
		entry.Attrs = nil
	}

	r.mu.Lock()
	r.entries[r.head] = entry
	r.head = (r.head + 1) % r.cap
	if r.count < r.cap {
		r.count++
	}
	r.mu.Unlock()
}

// Entries returns up to limit matching log entries (newest first).
// limit is clamped to [1..500] with default 100 when <= 0.
func (r *LogRing) Entries(limit int, level string) []LogEntry {
	if r == nil {
		return []LogEntry{}
	}
	if limit <= 0 {
		limit = defaultLogQueryLim
	}
	if limit > maxLogQueryLimit {
		limit = maxLogQueryLimit
	}
	if limit > r.cap {
		limit = r.cap
	}
	levelFilter := strings.ToUpper(strings.TrimSpace(level))
	if levelFilter == "ALL" {
		levelFilter = ""
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]LogEntry, 0, min(limit, r.count))
	for i := 0; i < r.count && len(out) < limit; i++ {
		idx := (r.head - 1 - i + r.cap) % r.cap
		ent := r.entries[idx]
		if levelFilter != "" && !strings.EqualFold(ent.Level, levelFilter) {
			continue
		}
		out = append(out, cloneLogEntry(ent))
	}
	return out
}

func cloneLogEntry(e LogEntry) LogEntry {
	if len(e.Attrs) > 0 {
		e.Attrs = cloneAnyMap(e.Attrs)
	}
	return e
}

func cloneAnyMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneAnyValue(v)
	}
	return dst
}

func cloneAnyValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneAnyMap(tv)
	case []any:
		cp := make([]any, len(tv))
		for i, item := range tv {
			cp[i] = cloneAnyValue(item)
		}
		return cp
	case []string:
		return slices.Clone(tv)
	case []byte:
		return slices.Clone(tv)
	case map[string]string:
		cp := make(map[string]string, len(tv))
		for k, s := range tv {
			cp[k] = s
		}
		return cp
	default:
		return v
	}
}

func redactAttrMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		keyLower := strings.ToLower(strings.TrimSpace(k))
		if isSensitiveKey(keyLower) {
			dst[k] = redactedValue
			continue
		}
		dst[k] = redactAnyValue(v)
	}
	return dst
}

func redactAnyValue(v any) any {
	switch tv := v.(type) {
	case string:
		return RedactText(tv)
	case map[string]any:
		return redactAttrMap(tv)
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			out[i] = redactAnyValue(item)
		}
		return out
	case []string:
		out := make([]string, len(tv))
		for i, s := range tv {
			out[i] = RedactText(s)
		}
		return out
	case []byte:
		return RedactText(string(tv))
	case map[string]string:
		out := make(map[string]string, len(tv))
		for k, s := range tv {
			if isSensitiveKey(strings.ToLower(strings.TrimSpace(k))) {
				out[k] = redactedValue
			} else {
				out[k] = RedactText(s)
			}
		}
		return out
	case error:
		return RedactText(tv.Error())
	case fmt.Stringer:
		return RedactText(tv.String())
	default:
		return v
	}
}

type teeAttr struct {
	groups []string
	attr   slog.Attr
}

// TeeHandler duplicates structured slog records to primary and a bounded LogRing,
// propagating WithAttrs and WithGroup to both targets.
type TeeHandler struct {
	primary slog.Handler
	ring    *LogRing
	groups  []string
	attrs   []teeAttr
}

// NewTeeHandler returns a slog.Handler forwarding records to both primary and ring.
func NewTeeHandler(primary slog.Handler, ring *LogRing) *TeeHandler {
	return &TeeHandler{
		primary: primary,
		ring:    ring,
	}
}

func (h *TeeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if h.primary != nil {
		return h.primary.Enabled(ctx, level)
	}
	return h.ring != nil
}

func (h *TeeHandler) Handle(ctx context.Context, r slog.Record) error {
	if h.ring != nil {
		attrs := make(map[string]any)
		for _, ta := range h.attrs {
			insertSlogAttr(attrs, ta.groups, ta.attr)
		}
		r.Attrs(func(a slog.Attr) bool {
			insertSlogAttr(attrs, h.groups, a)
			return true
		})
		if len(attrs) == 0 {
			attrs = nil
		}
		h.ring.Record(LogEntry{
			Time:    r.Time,
			Level:   r.Level.String(),
			Message: r.Message,
			Attrs:   attrs,
		})
	}
	if h.primary != nil {
		return h.primary.Handle(ctx, r)
	}
	return nil
}

func (h *TeeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	nextAttrs := make([]teeAttr, len(h.attrs), len(h.attrs)+len(attrs))
	copy(nextAttrs, h.attrs)
	grpSnap := slices.Clone(h.groups)
	for _, a := range attrs {
		nextAttrs = append(nextAttrs, teeAttr{
			groups: grpSnap,
			attr:   a,
		})
	}
	var nextPrimary slog.Handler
	if h.primary != nil {
		nextPrimary = h.primary.WithAttrs(attrs)
	}
	return &TeeHandler{
		primary: nextPrimary,
		ring:    h.ring,
		groups:  slices.Clone(h.groups),
		attrs:   nextAttrs,
	}
}

func (h *TeeHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	nextGroups := make([]string, len(h.groups)+1)
	copy(nextGroups, h.groups)
	nextGroups[len(h.groups)] = name
	var nextPrimary slog.Handler
	if h.primary != nil {
		nextPrimary = h.primary.WithGroup(name)
	}
	return &TeeHandler{
		primary: nextPrimary,
		ring:    h.ring,
		groups:  nextGroups,
		attrs:   slices.Clone(h.attrs),
	}
}

func insertSlogAttr(root map[string]any, groups []string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		ga := a.Value.Group()
		if len(ga) == 0 {
			return
		}
		targetGroups := groups
		if a.Key != "" {
			targetGroups = append(slices.Clone(groups), a.Key)
		}
		for _, child := range ga {
			insertSlogAttr(root, targetGroups, child)
		}
		return
	}
	if a.Key == "" {
		return
	}
	target := root
	for _, g := range groups {
		if g == "" {
			continue
		}
		sub, ok := target[g].(map[string]any)
		if !ok || sub == nil {
			sub = make(map[string]any)
			target[g] = sub
		}
		target = sub
	}
	target[a.Key] = slogValueToAny(a.Value)
}

func slogValueToAny(v slog.Value) any {
	switch v.Kind() {
	case slog.KindString:
		return v.String()
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	case slog.KindFloat64:
		return v.Float64()
	case slog.KindBool:
		return v.Bool()
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().UTC()
	case slog.KindAny:
		switch tv := v.Any().(type) {
		case error:
			return tv.Error()
		case fmt.Stringer:
			return tv.String()
		default:
			return tv
		}
	default:
		return v.Any()
	}
}
