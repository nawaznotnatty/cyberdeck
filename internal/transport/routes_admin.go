package transport

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/discovery"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
)

func (s *Server) registerAdminRoutes() {
	m := s.adminMux
	m.HandleFunc("GET /admin/v1/ui", handleAdminUI)
	m.HandleFunc("GET /admin/v1/status", func(w http.ResponseWriter, r *http.Request) {
		win, winOpen := s.pairing.ActiveWindow()
		WriteJSON(w, http.StatusOK, map[string]any{
			"version":           s.cfg.Version,
			"hostId":            s.identity.HostID,
			"certFp":            s.identity.CertFP,
			"adminAddr":         s.AdminAddr(),
			"publicAddr":        s.PublicAddr(),
			"advertisedHosts":   s.advertisedHosts(),
			"legacyHttpEnabled": s.cfg.AllowLegacyHTTP,
			"safeMode":          s.cfg.SafeMode,
			"paused":            s.IsPaused(),
			"deviceCount":       s.store.DeviceCount(),
			"activeSessions":    s.hub.ActiveSessions(),
			"pairingOpen":       winOpen,
			"pairingExpiresAt":  win.ExpiresAt,
		})
	})

	m.HandleFunc("POST /admin/v1/pairing/open", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			TTLSeconds int `json:"ttlSeconds"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body)
		ttl := time.Duration(body.TTLSeconds) * time.Second
		if ttl <= 0 {
			ttl = 2 * time.Minute
		}
		if ttl > 15*time.Minute {
			ttl = 15 * time.Minute
		}
		win, qrJSON, err := s.OpenPairingWindow(ttl)
		if err != nil {
			s.logger.Error("open pairing window failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to open pairing window")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"pin":       win.PIN,
			"token":     win.Token,
			"expiresAt": win.ExpiresAt,
			"qrPayload": qrJSON,
		})
	})

	m.HandleFunc("GET /admin/v1/pairing/qr.png", func(w http.ResponseWriter, r *http.Request) {
		win, ok := s.pairing.ActiveWindow()
		if !ok {
			WriteError(w, http.StatusNotFound, "no active pairing window")
			return
		}
		hosts := s.advertisedHosts()
		if len(hosts) == 0 {
			WriteError(w, http.StatusServiceUnavailable, "no reachable LAN or Tailscale IP detected for pairing QR")
			return
		}
		payload, err := discovery.EncodePairQRJSON(discovery.PairQRPayload{
			V: 1, HostID: s.identity.HostID, CertFP: s.identity.CertFP,
			Hosts: hosts, PIN: win.PIN, Token: win.Token, TLS: !s.cfg.AllowLegacyHTTP,
			ExpiresAt: win.ExpiresAt.UTC().Format(time.RFC3339),
		})
		if err != nil {
			s.logger.Error("encode pairing QR payload failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to encode pairing QR")
			return
		}
		pngBytes, err := discovery.RenderQRPNG(payload, 256)
		if err != nil {
			s.logger.Error("render pairing QR failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to render pairing QR")
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pngBytes)
	})

	m.HandleFunc("GET /admin/v1/pairing/pending", func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]any{"pending": s.pairing.ListPending()})
	})

	m.HandleFunc("POST /admin/v1/pairing/approve", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RequestID string         `json:"requestId"`
			Scopes    []domain.Scope `json:"scopes"`
			Owner     *bool          `json:"owner"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		req, ok := s.pairing.GetPending(body.RequestID)
		if !ok {
			WriteError(w, http.StatusNotFound, "pairing request not found")
			return
		}
		isOwner := s.store.DeviceCount() == 0
		if body.Owner != nil {
			isOwner = *body.Owner
		}
		effectiveScopes := body.Scopes
		if len(effectiveScopes) == 0 {
			if isOwner {
				effectiveScopes = domain.DefaultOwnerSafeScopes()
			} else {
				effectiveScopes = domain.DefaultNonOwnerScopes()
			}
		}
		res, err := s.issueDevice(req.DeviceName, req.DeviceType, isOwner, effectiveScopes, req.ClientPubKey, req.Fingerprint)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := s.pairing.Resolve(body.RequestID, true, res); err != nil {
			WriteError(w, http.StatusConflict, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, res)
	})

	m.HandleFunc("POST /admin/v1/pairing/deny", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RequestID string `json:"requestId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if _, err := s.pairing.Resolve(body.RequestID, false, nil); err != nil {
			WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"status": "denied"})
	})

	m.HandleFunc("GET /admin/v1/devices", func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]any{"devices": s.store.ListDevices()})
	})

	m.HandleFunc("POST /admin/v1/devices/{id}/scopes", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var body struct {
			Scopes []domain.Scope `json:"scopes"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		updated, err := s.store.UpdateDeviceScopes(id, body.Scopes)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.hub.UpdateDeviceScopes(id, updated.Scopes)
		WriteJSON(w, http.StatusOK, updated)
	})

	m.HandleFunc("DELETE /admin/v1/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := s.store.RevokeDevice(id); err != nil {
			WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		s.arm.Disarm(id)
		s.hub.DisconnectDevice(id)
		WriteJSON(w, http.StatusOK, map[string]any{"revoked": id})
	})

	m.HandleFunc("GET /admin/v1/backups", func(w http.ResponseWriter, r *http.Request) {
		list, err := s.store.ListBackups()
		if err != nil {
			s.logger.Error("list backups failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to list backups")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"backups": list})
	})

	m.HandleFunc("POST /admin/v1/backups/create", func(w http.ResponseWriter, r *http.Request) {
		s.idem.run(w, r, "admin:backup:", nil, func() (any, bool) {
			info, err := s.store.CreateBackup()
			if err != nil {
				s.logger.Error("create backup failed", "error", err)
				WriteError(w, http.StatusInternalServerError, "failed to create backup")
				return nil, false
			}
			return info, true
		})
	})

	m.HandleFunc("POST /admin/v1/backups/restore", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if err := s.store.RestoreBackup(body.Name); err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"restored": body.Name})
	})

	m.HandleFunc("GET /admin/v1/export", func(w http.ResponseWriter, r *http.Request) {
		raw, err := s.store.Export()
		if err != nil {
			s.logger.Error("export failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to export state")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="cyberdeck-backup.json"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	})

	m.HandleFunc("POST /admin/v1/import", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			WriteError(w, http.StatusBadRequest, "read failed")
			return
		}
		if err := s.store.Import(data); err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"status": "imported"})
	})

	m.HandleFunc("POST /admin/v1/recovery-key/rotate", func(w http.ResponseWriter, r *http.Request) {
		newKey, err := s.escrow.Rotate()
		if err != nil {
			s.logger.Error("rotate recovery key failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to rotate recovery key")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"recoveryKey": newKey})
	})

	m.HandleFunc("GET /admin/v1/deck", func(w http.ResponseWriter, r *http.Request) {
		deck := s.store.GetDeck()
		if etag := DeckETag(deck); etag != "" {
			w.Header().Set("ETag", etag)
		}
		WriteJSON(w, http.StatusOK, deck)
	})

	m.HandleFunc("POST /admin/v1/deck", s.handleSaveDeck)

	m.HandleFunc("GET /admin/v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		if s.OnListPlugins != nil {
			WriteJSON(w, http.StatusOK, s.OnListPlugins())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"plugins": []any{}, "safeMode": s.cfg.SafeMode})
	})

	m.HandleFunc("POST /admin/v1/plugins/{id}/enable", func(w http.ResponseWriter, r *http.Request) {
		if s.OnTogglePlugin == nil {
			WriteError(w, http.StatusNotImplemented, "plugins disabled")
			return
		}
		if err := s.OnTogglePlugin(r.PathValue("id"), true); err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"enabled": r.PathValue("id")})
	})

	m.HandleFunc("POST /admin/v1/plugins/{id}/disable", func(w http.ResponseWriter, r *http.Request) {
		if s.OnTogglePlugin == nil {
			WriteError(w, http.StatusNotImplemented, "plugins disabled")
			return
		}
		if err := s.OnTogglePlugin(r.PathValue("id"), false); err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"disabled": r.PathValue("id")})
	})

	m.HandleFunc("GET /admin/v1/approvals", func(w http.ResponseWriter, r *http.Request) {
		if s.OnListApproval != nil {
			WriteJSON(w, http.StatusOK, s.OnListApproval())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"approvals": []any{}})
	})

	m.HandleFunc("POST /admin/v1/display-token/rotate", func(w http.ResponseWriter, r *http.Request) {
		tok, err := security.RandomHex(24)
		if err != nil {
			s.logger.Error("generate display token failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to rotate display token")
			return
		}
		hash := security.HashToken(tok)
		if err := store.WriteFileAtomic(filepath.Join(s.store.Dir(), "display.hash"), []byte(hash+"\n"), 0o600); err != nil {
			s.logger.Error("persist display token hash failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to persist display token")
			return
		}
		s.mu.Lock()
		s.displayTokenHash = hash
		s.mu.Unlock()
		WriteJSON(w, http.StatusOK, map[string]any{"displayToken": tok})
	})

	m.HandleFunc("DELETE /admin/v1/display-token", func(w http.ResponseWriter, r *http.Request) {
		_ = os.Remove(filepath.Join(s.store.Dir(), "display.hash"))
		s.mu.Lock()
		s.displayTokenHash = ""
		s.mu.Unlock()
		WriteJSON(w, http.StatusOK, map[string]any{"revoked": true})
	})
}
