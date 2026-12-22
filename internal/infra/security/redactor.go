package security

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

const redactedValue = "[REDACTED]"

var sensitiveKeyNames = map[string]bool{
	"token":                     true,
	"secret":                    true,
	"launch_secret":             true,
	"launchsecret":              true,
	"pin":                       true,
	"pairtoken":                 true,
	"pair_token":                true,
	"displaytoken":              true,
	"display_token":             true,
	"bootstrap":                 true,
	"bootstrap_token":           true,
	"bootstraptoken":            true,
	"share_token":               true,
	"sharetoken":                true,
	"onboard_token":             true,
	"onboardtoken":              true,
	"recovery_key":              true,
	"recoverykey":               true,
	"password":                  true,
	"obs_password":              true,
	"obspassword":               true,
	"mqtt_password":             true,
	"mqttpassword":              true,
	"caldav_password":           true,
	"caldavpassword":            true,
	"passphrase":                true,
	"apikey":                    true,
	"api_key":                   true,
	"x-api-key":                 true,
	"credential":                true,
	"credentialhash":            true,
	"authorization":             true,
	"cookie":                    true,
	"set-cookie":                true,
	"x-cyberdeck-launch-secret": true,
	"x-cyberdeck-arm-token":     true,
	"x-cyberdeck-mcp-token":     true,
	"x-cyberdeck-display-token": true,
	"x-cyberdeck-onboard-token": true,
	"armtoken":                  true,
	"arm_token":                 true,
	"legacysessiontoken":        true,
	"private_key":               true,
	"privatekey":                true,
}

var bearerRegex = regexp.MustCompile(`(?i)(bearer|basic)\s+[A-Za-z0-9\-._~+/]+=*`)
var pinRegex = regexp.MustCompile(`(?i)\b([a-z0-9_-]*(?:secret|token|password|passphrase|recovery[_-]?key|api[_-]?key|credential|fleet_cred[a-z0-9_-]*)|pin|bootstrap|authorization|set-cookie|cookie)\s*[:=]\s*["']?[^\s"',;}&]+`)
var urlUserInfoRegex = regexp.MustCompile(`(?i)\b(https?|wss?|tcp)://([^:@/\s]+):([^@/\s]+)@`)

// RedactingHandler wraps any slog.Handler to automatically scrub secrets, tokens, PINs,
// recovery keys, and Authorization/Cookie headers from all structured log output.
type RedactingHandler struct {
	inner slog.Handler
}

// NewRedactingHandler returns a slog.Handler that redacts sensitive fields before delegating.
func NewRedactingHandler(inner slog.Handler) *RedactingHandler {
	return &RedactingHandler{inner: inner}
}

func (h *RedactingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *RedactingHandler) Handle(ctx context.Context, r slog.Record) error {
	clean := slog.NewRecord(r.Time, r.Level, redactString(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		clean.AddAttrs(redactAttr(a))
		return true
	})
	return h.inner.Handle(ctx, clean)
}

func (h *RedactingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	redacted := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		redacted[i] = redactAttr(a)
	}
	return &RedactingHandler{inner: h.inner.WithAttrs(redacted)}
}

func (h *RedactingHandler) WithGroup(name string) slog.Handler {
	return &RedactingHandler{inner: h.inner.WithGroup(name)}
}

func redactAttr(a slog.Attr) slog.Attr {
	keyLower := strings.ToLower(strings.TrimSpace(a.Key))
	if isSensitiveKey(keyLower) {
		return slog.String(a.Key, redactedValue)
	}
	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, redactString(a.Value.String()))
	case slog.KindGroup:
		groupAttrs := a.Value.Group()
		out := make([]slog.Attr, len(groupAttrs))
		for i, ga := range groupAttrs {
			out[i] = redactAttr(ga)
		}
		return slog.Group(a.Key, attrsToAny(out)...)
	case slog.KindAny:
		switch v := a.Value.Any().(type) {
		case error:
			raw := v.Error()
			clean := redactString(raw)
			if clean != raw {
				return slog.String(a.Key, clean)
			}
			return a
		case fmt.Stringer:
			raw := v.String()
			clean := redactString(raw)
			if clean != raw {
				return slog.String(a.Key, clean)
			}
			return a
		default:
			return a
		}
	default:
		return a
	}
}

func attrsToAny(attrs []slog.Attr) []any {
	out := make([]any, len(attrs))
	for i, a := range attrs {
		out[i] = a
	}
	return out
}

func isSensitiveKey(k string) bool {
	if sensitiveKeyNames[k] {
		return true
	}
	return strings.Contains(k, "secret") ||
		strings.Contains(k, "token") ||
		strings.Contains(k, "password") ||
		strings.Contains(k, "passphrase") ||
		strings.Contains(k, "apikey") ||
		strings.Contains(k, "api_key") ||
		strings.Contains(k, "api-key") ||
		strings.Contains(k, "recovery") ||
		strings.Contains(k, "authorization") ||
		strings.Contains(k, "cookie") ||
		strings.Contains(k, "credential") ||
		strings.Contains(k, "session") ||
		strings.HasPrefix(k, "fleet_cred") ||
		k == "bootstrap" ||
		k == "pin"
}

func redactString(s string) string {
	if s == "" {
		return s
	}
	s = urlUserInfoRegex.ReplaceAllString(s, "$1://$2:"+redactedValue+"@")
	s = bearerRegex.ReplaceAllString(s, "$1 "+redactedValue)
	s = pinRegex.ReplaceAllString(s, "$1="+redactedValue)
	return s
}

// RedactText exposes the inline scrubber for diagnostics/tests.
func RedactText(s string) string {
	return redactString(s)
}
