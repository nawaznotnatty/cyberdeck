package transport

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

func (s *Server) handlePairRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DeviceName      string         `json:"deviceName"`
		DeviceType      string         `json:"deviceType"`
		PIN             string         `json:"pin"`
		PairToken       string         `json:"pairToken"`
		RequestedScopes []domain.Scope `json:"requestedScopes"`
		ClientPubKey    string         `json:"clientPubKey"`
		Fingerprint     string         `json:"fingerprint"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(body.DeviceName) == "" {
		body.DeviceName = "Unnamed Deck"
	}
	if strings.TrimSpace(body.DeviceType) == "" {
		body.DeviceType = "tablet"
	}
	remoteHost, _, splitErr := net.SplitHostPort(r.RemoteAddr)
	if splitErr != nil {
		remoteHost = r.RemoteAddr
	}
	usedQR, ok, rateErr := s.pairing.ValidatePINOrToken(remoteHost, body.PIN, body.PairToken)
	if errors.Is(rateErr, security.ErrPairingRateLimited) {
		w.Header().Set("Retry-After", "30")
		WriteError(w, http.StatusTooManyRequests, rateErr.Error())
		return
	}
	if !ok {
		WriteError(w, http.StatusUnauthorized, "invalid or expired pairing code")
		return
	}

	s.pairMu.Lock()
	defer s.pairMu.Unlock()

	isFirst := s.store.DeviceCount() == 0
	var requested []domain.Scope
	if isFirst {
		if len(body.RequestedScopes) > 0 {
			norm, err := domain.NormalizeScopes(body.RequestedScopes)
			if err != nil {
				WriteError(w, http.StatusBadRequest, err.Error())
				return
			}
			requested = norm
		} else {
			requested = domain.DefaultOwnerSafeScopes()
		}
	} else {
		// Subsequent devices STRICTLY default to hud:view + telemetry:read.
		requested = domain.DefaultNonOwnerScopes()
	}

	// QR auto-approve NEVER grants high-risk scopes (input:*, terminal:pty, ops:admin);
	// those strictly require explicit Loopback Admin approval or scope grant.
	if usedQR && s.autoApproveQR {
		autoGranted := domain.DefaultNonOwnerScopes()
		if isFirst {
			autoGranted = domain.DefaultOwnerSafeScopes()
		}
		res, err := s.issueDevice(body.DeviceName, body.DeviceType, isFirst, autoGranted, body.ClientPubKey, body.Fingerprint)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     security.LegacyCookieName,
			Value:    res.LegacySessionToken,
			Path:     "/",
			HttpOnly: true,
			Secure:   !s.cfg.AllowLegacyHTTP,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   7 * 24 * 3600,
		})
		if !s.cfg.AllowLegacyHTTP {
			res.LegacySessionToken = ""
		}
		WriteJSON(w, http.StatusOK, res)
		return
	}

	// Otherwise queue for explicit Loopback Admin confirmation.
	pending, err := s.pairing.AddPending(body.DeviceName, body.DeviceType, requested, body.ClientPubKey, body.Fingerprint)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.logger.Info("pairing request pending admin approval", "request_id", pending.ID, "device_name", pending.DeviceName)
	WriteJSON(w, http.StatusAccepted, map[string]any{
		"status":    "pending_approval",
		"requestId": pending.ID,
		"expiresAt": pending.ExpiresAt,
	})
}

func (s *Server) issueDevice(name, devType string, owner bool, scopes []domain.Scope, pubKey, fp string) (*security.PairResult, error) {
	devID, err := security.RandomHex(8)
	if err != nil {
		return nil, err
	}
	cred, err := security.RandomHex(32)
	if err != nil {
		return nil, err
	}
	norm, err := domain.NormalizeScopes(scopes)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	dev := domain.PairedDevice{
		ID:             "dev-" + devID,
		Name:           name,
		Type:           devType,
		Owner:          owner,
		Scopes:         norm,
		CredentialHash: security.HashToken(cred),
		ClientPubKey:   pubKey,
		Fingerprint:    fp,
		PairedAt:       now,
		LastSeenAt:     now,
	}
	if err := s.store.UpsertDevice(dev); err != nil {
		return nil, err
	}
	tokenTTL := 7 * 24 * time.Hour
	if s.cfg.AllowLegacyHTTP {
		tokenTTL = 24 * time.Hour
	}
	tok, err := s.signer.Sign(security.LegacyTokenPayload{
		DeviceID: dev.ID,
		Scopes:   norm,
		IssuedAt: now.Unix(),
		Exp:      now.Add(tokenTTL).Unix(),
	})
	if err != nil {
		return nil, err
	}
	s.logger.Info("device paired", "device_id", dev.ID, "owner", owner, "scopes", norm)
	return &security.PairResult{
		DeviceID:           dev.ID,
		Credential:         cred,
		LegacySessionToken: tok,
		Scopes:             norm,
		Owner:              owner,
		HostID:             s.identity.HostID,
		HostCertFP:         s.identity.CertFP,
	}, nil
}

func (s *Server) authenticateRequest(r *http.Request, allowQuery bool) (DeviceContext, bool) {
	raw := security.ExtractBearerOrCookie(r, allowQuery)
	if raw == "" {
		return DeviceContext{}, false
	}
	// 1. Check opaque revocable device credential hash.
	if dev, ok := s.store.AuthenticateCredential(raw); ok {
		return DeviceContext{Device: dev, Scopes: dev.Scopes}, true
	}
	// 2. Check HMAC-signed legacy session token (cross-checked against live device store for revocation/scope downgrades).
	if payload, err := s.signer.Verify(raw, time.Now()); err == nil {
		dev, ok := s.store.GetDevice(payload.DeviceID)
		if !ok || dev.Revoked {
			return DeviceContext{}, false
		}
		return DeviceContext{Device: dev, Scopes: dev.Scopes}, true
	}
	return DeviceContext{}, false
}

func (s *Server) verifyDisplayToken(tok string) bool {
	if tok == "" {
		return false
	}
	s.mu.RLock()
	want := s.displayTokenHash
	s.mu.RUnlock()
	if want == "" {
		return false
	}
	got := security.HashToken(tok)
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (s *Server) requireHUDOrDisplayToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.verifyDisplayToken(security.ExtractDisplayToken(r)) {
			next.ServeHTTP(w, r)
			return
		}
		dc, ok := s.authenticateRequest(r, true)
		if !ok {
			WriteError(w, http.StatusUnauthorized, "authentication or valid display token required")
			return
		}
		if !dc.HasScope(domain.ScopeHUDView) {
			WriteError(w, http.StatusForbidden, "missing required scope: hud:view")
			return
		}
		ctx := context.WithValue(r.Context(), deviceCtxKey, dc)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return s.requireAuthMode(false, next)
}

func validateCookieCSRF(r *http.Request) bool {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return true
	}
	if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
		return true
	}
	cookie, err := r.Cookie(security.LegacyCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return true
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		u, err := url.Parse(origin)
		return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
	}
	if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" {
		u, err := url.Parse(referer)
		if err != nil || u.Host == "" || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	if r.URL.Path == "/api/v1/files/upload" || r.URL.Path == "/api/v1/deck/import/streamdeck" {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(r.Header.Get("Content-Type")))
	return err == nil && strings.EqualFold(mediaType, "application/json")
}

func (s *Server) requireAuthMode(allowQuery bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dc, ok := s.authenticateRequest(r, allowQuery)
		if !ok {
			WriteError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if !validateCookieCSRF(r) {
			WriteError(w, http.StatusForbidden, "cross-origin or non-JSON cookie-authenticated request rejected")
			return
		}
		ctx := context.WithValue(r.Context(), deviceCtxKey, dc)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requireScope(scope domain.Scope, next http.Handler) http.Handler {
	return s.requireScopeMode(scope, false, next)
}

func (s *Server) requireScopeQuery(scope domain.Scope, next http.Handler) http.Handler {
	return s.requireScopeMode(scope, true, next)
}

func (s *Server) requireScopeMode(scope domain.Scope, allowQuery bool, next http.Handler) http.Handler {
	return s.requireAuthMode(allowQuery, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dc, _ := DeviceFromRequest(r)
		if !dc.HasScope(scope) {
			WriteError(w, http.StatusForbidden, fmt.Sprintf("missing required scope: %s", scope))
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func (s *Server) requireArmedScope(scope domain.Scope, allowQuery bool, next http.Handler) http.Handler {
	return s.requireScopeMode(scope, allowQuery, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dc, _ := DeviceFromRequest(r)
		armTok := r.Header.Get(security.ArmTokenHeader)
		if allowQuery && armTok == "" {
			armTok = r.URL.Query().Get("armToken")
		}
		// Single-use consume ensures an armToken cannot be replayed across requests or shells.
		if !s.arm.Consume(armTok, dc.Device.ID, scope) {
			WriteError(w, http.StatusForbidden, fmt.Sprintf("action requires ARMED interlock for scope %s", scope))
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func (s *Server) handleArm(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	var body struct {
		Scope domain.Scope `json:"scope"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil || body.Scope == "" {
		WriteError(w, http.StatusBadRequest, "scope is required")
		return
	}
	if !dc.HasScope(body.Scope) {
		WriteError(w, http.StatusForbidden, fmt.Sprintf("device lacks scope %s", body.Scope))
		return
	}
	tok, exp, err := s.arm.Arm(dc.Device.ID, body.Scope)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"armToken": tok, "scope": body.Scope, "expiresAt": exp})
}

func (s *Server) handleLock(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	s.arm.Disarm(dc.Device.ID)
	WriteJSON(w, http.StatusOK, map[string]any{"state": "LOCKED"})
}
