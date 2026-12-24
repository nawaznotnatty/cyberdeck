package security

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
)

const (
	redactedValue  = "[REDACTED]"
	maxRedactDepth = 8
)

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
	"private-key":               true,
	"privatekey":                true,
	"ssh_key":                   true,
	"sshkey":                    true,
	"pair_pin":                  true,
	"pin_code":                  true,
	"pincode":                   true,
}

var bearerRegex = regexp.MustCompile(`(?i)(bearer|basic)\s+[A-Za-z0-9\-._~+/]+=*`)
var pinRegex = regexp.MustCompile(`(?i)(?:["']?)\b([a-z0-9_-]*(?:secret|token|password|passphrase|recovery[_-]?key|api[_-]?key|private[_-]?key|ssh[_-]?key|credential|fleet_cred[a-z0-9_-]*)|pin|pair[_-]?pin|pin[_-]?code|pincode|session|bootstrap|authorization|set-cookie|cookie)\b(?:["']?)\s*[:=]\s*(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s"',;}&]+)`)
var urlUserInfoRegex = regexp.MustCompile(`(?i)\b(https?|wss?|tcp|mqtts?|rediss?|socks5)://([^:@/\s]*):([^@/\s]+)@`)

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
	return redactAttrDepth(a, 0)
}

func redactAttrDepth(a slog.Attr, depth int) slog.Attr {
	if depth >= maxRedactDepth {
		return slog.String(a.Key, redactedValue)
	}
	a.Value = a.Value.Resolve()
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
			out[i] = redactAttrDepth(ga, depth+1)
		}
		return slog.Group(a.Key, attrsToAny(out)...)
	case slog.KindAny:
		orig := a.Value.Any()
		clean := redactAny(orig, depth+1, nil)
		return slog.Any(a.Key, clean)
	default:
		return a
	}
}

func redactAny(v any, depth int, visited map[uintptr]bool) any {
	if v == nil {
		return nil
	}
	if depth >= maxRedactDepth {
		return redactedValue
	}
	switch x := v.(type) {
	case string:
		return redactString(x)
	case []byte:
		raw := string(x)
		clean := redactString(raw)
		if clean != raw {
			return clean
		}
		return x
	case slog.LogValuer:
		return redactSlogValue(x.LogValue(), depth+1, visited)
	case error:
		raw := x.Error()
		clean := redactString(raw)
		if clean != raw {
			return clean
		}
		return x
	case fmt.Stringer:
		raw := x.String()
		clean := redactString(raw)
		if clean != raw {
			return clean
		}
		return x
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if isSensitiveKey(strings.ToLower(strings.TrimSpace(k))) {
				out[k] = redactedValue
			} else {
				out[k] = redactAny(val, depth+1, visited)
			}
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(x))
		for k, val := range x {
			if isSensitiveKey(strings.ToLower(strings.TrimSpace(k))) {
				out[k] = redactedValue
			} else {
				out[k] = redactString(val)
			}
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, s := range x {
			out[i] = redactString(s)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = redactAny(item, depth+1, visited)
		}
		return out
	default:
		rv := reflect.ValueOf(v)
		return redactReflectValue(rv, depth, visited)
	}
}

func redactSlogValue(val slog.Value, depth int, visited map[uintptr]bool) any {
	if depth >= maxRedactDepth {
		return redactedValue
	}
	val = val.Resolve()
	switch val.Kind() {
	case slog.KindString:
		return redactString(val.String())
	case slog.KindGroup:
		groupAttrs := val.Group()
		out := make(map[string]any, len(groupAttrs))
		for _, ga := range groupAttrs {
			clean := redactAttrDepth(ga, depth+1)
			out[clean.Key] = clean.Value.Any()
		}
		return out
	case slog.KindAny:
		return redactAny(val.Any(), depth+1, visited)
	default:
		return val.Any()
	}
}

func redactReflectValue(rv reflect.Value, depth int, visited map[uintptr]bool) any {
	if !rv.IsValid() {
		return nil
	}
	if depth >= maxRedactDepth {
		return redactedValue
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return nil
		}
		elem := rv.Elem()
		if elem.CanInterface() {
			return redactAny(elem.Interface(), depth+1, visited)
		}
		return redactReflectValue(elem, depth+1, visited)
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		ptr := rv.Pointer()
		if visited == nil {
			visited = make(map[uintptr]bool)
		}
		if visited[ptr] {
			return redactedValue
		}
		visited[ptr] = true
		defer delete(visited, ptr)
		elem := rv.Elem()
		if elem.CanInterface() {
			return redactAny(elem.Interface(), depth+1, visited)
		}
		return redactReflectValue(elem, depth+1, visited)
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil
		}
		n := rv.Len()
		out := make([]any, n)
		for i := 0; i < n; i++ {
			elem := rv.Index(i)
			if elem.CanInterface() {
				out[i] = redactAny(elem.Interface(), depth+1, visited)
			} else {
				out[i] = redactReflectValue(elem, depth+1, visited)
			}
		}
		return out
	case reflect.Map:
		if rv.IsNil() {
			return nil
		}
		ptr := rv.Pointer()
		if visited == nil {
			visited = make(map[uintptr]bool)
		}
		if visited[ptr] {
			return redactedValue
		}
		visited[ptr] = true
		defer delete(visited, ptr)
		if rv.Type().Key().Kind() == reflect.String {
			out := make(map[string]any, rv.Len())
			iter := rv.MapRange()
			for iter.Next() {
				k := iter.Key().String()
				if isSensitiveKey(strings.ToLower(strings.TrimSpace(k))) {
					out[k] = redactedValue
					continue
				}
				mv := iter.Value()
				if mv.CanInterface() {
					out[k] = redactAny(mv.Interface(), depth+1, visited)
				} else {
					out[k] = redactReflectValue(mv, depth+1, visited)
				}
			}
			return out
		}
		return rv.Interface()
	case reflect.Struct:
		rt := rv.Type()
		out := make(map[string]any, rt.NumField())
		for i := 0; i < rt.NumField(); i++ {
			ft := rt.Field(i)
			if !ft.IsExported() {
				continue
			}
			if isSensitiveKey(strings.ToLower(strings.TrimSpace(ft.Name))) {
				out[ft.Name] = redactedValue
				continue
			}
			fv := rv.Field(i)
			if fv.CanInterface() {
				out[ft.Name] = redactAny(fv.Interface(), depth+1, visited)
			} else {
				out[ft.Name] = redactReflectValue(fv, depth+1, visited)
			}
		}
		return out
	default:
		if rv.CanInterface() {
			return rv.Interface()
		}
		return nil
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
		strings.Contains(k, "private_key") ||
		strings.Contains(k, "private-key") ||
		strings.Contains(k, "privatekey") ||
		strings.Contains(k, "ssh_key") ||
		strings.Contains(k, "ssh-key") ||
		strings.Contains(k, "sshkey") ||
		strings.Contains(k, "pair_pin") ||
		strings.Contains(k, "pair-pin") ||
		strings.Contains(k, "pin_code") ||
		strings.Contains(k, "pin-code") ||
		strings.Contains(k, "pincode") ||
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
