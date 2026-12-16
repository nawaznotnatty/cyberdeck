// HTTP middleware: loopback launch-secret gate and scope-gated session auth
// for the public listener.
package security

import (
	"context"
	"encoding/json"
	"net/http"

	"cyberdeck/internal/domain"
)

// LaunchSecretHeader carries the host-admin launch secret on the loopback
// admin listener.
const LaunchSecretHeader = "X-Cyberdeck-Launch-Secret"

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// RequireLaunchSecret gates a handler behind the constant-time launch-secret
// check. Missing or mismatched secret → 401.
func RequireLaunchSecret(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !CheckLaunchSecret(r.Header.Get(LaunchSecretHeader), secret) {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type ctxKey string

const deviceCtxKey ctxKey = "cyberdeck.device"

// DeviceFromContext returns the device injected by RequireScope.
func DeviceFromContext(ctx context.Context) (domain.Device, bool) {
	dev, ok := ctx.Value(deviceCtxKey).(domain.Device)
	return dev, ok
}

// RequireScope authenticates the request via session token and requires the
// given capability scope to be present in BOTH the session token's scope
// snapshot AND the live pinned device's GrantedScopes (ADR 0003: scopes are
// enforced on every request, so host-admin narrowing takes effect
// immediately). No/invalid token → 401; missing scope → 403 scope_denied
// with reason missing_required_scope in the body.
func RequireScope(sm *SessionManager, required domain.Scope) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := sm.TokenFromRequest(r)
			if token == "" {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			sess, err := sm.Validate(token)
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			dev, ok := sm.Store().Device(sess.DeviceID)
			if !ok || dev.RevokedAt != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			sessGranted := false
			for _, s := range sess.Scopes {
				if s == required {
					sessGranted = true
					break
				}
			}
			deviceGranted := false
			for _, s := range dev.GrantedScopes {
				if s == required {
					deviceGranted = true
					break
				}
			}
			if !sessGranted || !deviceGranted {
				writeJSON(w, http.StatusForbidden, map[string]string{
					"error":          "scope_denied",
					"reason":         "missing_required_scope",
					"required_scope": string(required),
				})
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), deviceCtxKey, dev)))
		})
	}
}
