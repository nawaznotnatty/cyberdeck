package security

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"sync"
)

// Redaction markers substituted into logs in place of sensitive values.
const (
	redactedMarker      = "[REDACTED]"
	redactedTokenMarker = "[REDACTED_TOKEN]"
	redactedPinMarker   = "[REDACTED_PIN]"
)

var (
	tokenRe = regexp.MustCompile(`cd_tok_[A-Za-z0-9_-]+`)
	pinRe   = regexp.MustCompile(`\b\d{6}\b`)
)

// sensitiveAttrKeys are attribute keys whose values are always redacted
// wholesale, compared case-insensitively.
var sensitiveAttrKeys = map[string]struct{}{
	"authorization":             {},
	"cookie":                    {},
	"set-cookie":                {},
	"x-cyberdeck-launch-secret": {},
	"token":                     {},
	"session_token":             {},
	"pin":                       {},
	"launch_secret":             {},
	"recovery_key":              {},
}

// Redactor replaces registered secrets and well-known credential patterns in
// log output. It is safe for concurrent use.
type Redactor struct {
	mu      sync.RWMutex
	secrets map[string]struct{}
}

// NewRedactor returns an empty Redactor.
func NewRedactor() *Redactor {
	return &Redactor{secrets: make(map[string]struct{})}
}

// AddSecret registers s for exact-match redaction. Empty strings are ignored.
func (r *Redactor) AddSecret(s string) {
	if s == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.secrets[s] = struct{}{}
}

// Redact replaces every registered exact secret with "[REDACTED]", every
// cd_tok_ token with "[REDACTED_TOKEN]", and every 6-digit PIN with
// "[REDACTED_PIN]".
func (r *Redactor) Redact(s string) string {
	r.mu.RLock()
	secrets := make([]string, 0, len(r.secrets))
	for secret := range r.secrets {
		secrets = append(secrets, secret)
	}
	r.mu.RUnlock()
	for _, secret := range secrets {
		s = strings.ReplaceAll(s, secret, redactedMarker)
	}
	s = tokenRe.ReplaceAllString(s, redactedTokenMarker)
	s = pinRe.ReplaceAllString(s, redactedPinMarker)
	return s
}

// redactAttr returns a copy of attr with sensitive values replaced.
func (r *Redactor) redactAttr(attr slog.Attr) slog.Attr {
	if _, ok := sensitiveAttrKeys[strings.ToLower(attr.Key)]; ok {
		return slog.String(attr.Key, redactedMarker)
	}
	attr.Value = attr.Value.Resolve()
	if attr.Value.Kind() == slog.KindString {
		attr.Value = slog.StringValue(r.Redact(attr.Value.String()))
	}
	return attr
}

// redactingHandler wraps a slog.Handler and redacts messages and attributes.
type redactingHandler struct {
	slog.Handler
	r *Redactor
}

// NewRedactingHandler returns a slog.Handler that redacts secrets, tokens, and
// PINs from messages and attribute values before delegating to next.
func NewRedactingHandler(next slog.Handler, r *Redactor) slog.Handler {
	return &redactingHandler{Handler: next, r: r}
}

// Handle clones the record, redacts the message, and redacts each attribute.
func (h *redactingHandler) Handle(ctx context.Context, rec slog.Record) error {
	attrs := make([]slog.Attr, 0, rec.NumAttrs())
	rec.Attrs(func(attr slog.Attr) bool {
		attrs = append(attrs, h.r.redactAttr(attr))
		return true
	})
	redacted := slog.NewRecord(rec.Time, rec.Level, h.r.Redact(rec.Message), rec.PC)
	redacted.AddAttrs(attrs...)
	return h.Handler.Handle(ctx, redacted)
}

// WithAttrs redacts the attributes, then delegates to the wrapped handler.
func (h *redactingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	redacted := make([]slog.Attr, len(attrs))
	for i, attr := range attrs {
		redacted[i] = h.r.redactAttr(attr)
	}
	return &redactingHandler{Handler: h.Handler.WithAttrs(redacted), r: h.r}
}

// WithGroup delegates to the wrapped handler.
func (h *redactingHandler) WithGroup(name string) slog.Handler {
	return &redactingHandler{Handler: h.Handler.WithGroup(name), r: h.r}
}
