package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/discovery"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/plugins"
)

func (s *Server) registerAdminRoutes() {
	m := s.adminMux
	m.HandleFunc("GET /admin/v1/ui", handleAdminUI)
	m.HandleFunc("GET /admin/v1/ui.js", handleAdminUIJS)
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
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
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
		s.pairMu.Lock()
		defer s.pairMu.Unlock()

		req, err := s.pairing.ClaimPending(body.RequestID)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "not found") || strings.Contains(strings.ToLower(err.Error()), "expired") {
				WriteError(w, http.StatusNotFound, err.Error())
				return
			}
			WriteError(w, http.StatusConflict, err.Error())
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
			s.pairing.UnclaimPending(body.RequestID)
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := s.pairing.Resolve(body.RequestID, true, res); err != nil {
			s.pairing.UnclaimPending(body.RequestID)
			if revErr := s.store.RevokeDevice(res.DeviceID); revErr != nil {
				s.logger.Error("failed to roll back orphaned paired device", "device_id", res.DeviceID, "error", revErr)
			}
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
		s.arm.Disarm(id)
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
		s.reconcileAfterStateReplace(r.Context())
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
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		data, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				WriteError(w, http.StatusRequestEntityTooLarge, "import payload exceeds 4 MiB limit")
				return
			}
			WriteError(w, http.StatusBadRequest, "read failed")
			return
		}
		if err := s.store.Import(data); err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.reconcileAfterStateReplace(r.Context())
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
		if err := os.Remove(filepath.Join(s.store.Dir(), "display.hash")); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.logger.Error("remove display token hash failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to revoke display token")
			return
		}
		s.mu.Lock()
		s.displayTokenHash = ""
		s.mu.Unlock()
		WriteJSON(w, http.StatusOK, map[string]any{"revoked": true})
	})

	// Starter deck templates.
	m.HandleFunc("GET /admin/v1/templates", s.handleTemplatesList)
	m.HandleFunc("POST /admin/v1/templates/apply", s.handleTemplatesApply)

	// Trusted plugin Ed25519 signing keys.
	m.HandleFunc("GET /admin/v1/plugins/keys", func(w http.ResponseWriter, r *http.Request) {
		var keys []plugins.TrustedKey
		if s.OnListPluginKeys != nil {
			keys = s.OnListPluginKeys()
		}
		if keys == nil {
			keys = []plugins.TrustedKey{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"keys": keys})
	})

	m.HandleFunc("POST /admin/v1/plugins/keys", func(w http.ResponseWriter, r *http.Request) {
		if s.OnAddPluginKey == nil {
			WriteError(w, http.StatusNotImplemented, "plugin trusted keys unavailable")
			return
		}
		var body struct {
			Label     string `json:"label"`
			PublicKey string `json:"publicKey"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		tk, err := s.OnAddPluginKey(body.Label, body.PublicKey)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, tk)
	})

	m.HandleFunc("DELETE /admin/v1/plugins/keys/{keyId}", func(w http.ResponseWriter, r *http.Request) {
		if s.OnRemovePluginKey == nil {
			WriteError(w, http.StatusNotImplemented, "plugin trusted keys unavailable")
			return
		}
		keyID := strings.TrimSpace(r.PathValue("keyId"))
		if err := s.OnRemovePluginKey(keyID); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "not found") {
				WriteError(w, http.StatusNotFound, err.Error())
				return
			}
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"removed": keyID})
	})

	// Stream Deck HID devices & Marketplace pack import.
	m.HandleFunc("GET /admin/v1/streamdeck/devices", s.handleStreamDeckDevices)
	m.HandleFunc("POST /admin/v1/streamdeck/import", s.handleStreamDeckImport)

	// Local TRMNL OTA firmware hosting & control.
	m.HandleFunc("GET /admin/v1/firmware", func(w http.ResponseWriter, r *http.Request) {
		fw := s.FirmwareStore()
		if fw == nil {
			WriteJSON(w, http.StatusOK, map[string]any{"configured": false, "release": nil})
			return
		}
		cfg, rel := fw.Status()
		WriteJSON(w, http.StatusOK, map[string]any{"configured": cfg, "release": rel})
	})

	m.HandleFunc("POST /admin/v1/firmware/upload", s.handleAdminFirmwareUpload)

	m.HandleFunc("POST /admin/v1/firmware/state", func(w http.ResponseWriter, r *http.Request) {
		fw := s.FirmwareStore()
		if fw == nil {
			WriteError(w, http.StatusNotImplemented, "firmware store unavailable")
			return
		}
		var body struct {
			UpdateFirmware bool   `json:"updateFirmware"`
			ResetFirmware  bool   `json:"resetFirmware"`
			Version        string `json:"version"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		rel, err := fw.SetState(body.UpdateFirmware, body.ResetFirmware, body.Version)
		if err != nil {
			if errors.Is(err, ErrFirmwareNotFound) {
				WriteError(w, http.StatusNotFound, err.Error())
				return
			}
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, rel)
	})

	m.HandleFunc("DELETE /admin/v1/firmware", func(w http.ResponseWriter, r *http.Request) {
		fw := s.FirmwareStore()
		if fw == nil {
			WriteError(w, http.StatusNotImplemented, "firmware store unavailable")
			return
		}
		if err := fw.Delete(); err != nil {
			s.logger.Error("delete firmware failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to delete firmware")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
	})
}

func (s *Server) handleAdminFirmwareUpload(w http.ResponseWriter, r *http.Request) {
	fw := s.FirmwareStore()
	if fw == nil {
		WriteError(w, http.StatusNotImplemented, "firmware store unavailable")
		return
	}

	var (
		filename       string
		version        string
		expectedSHA256 string
		updateFirmware bool
		resetFirmware  bool
		data           []byte
	)

	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, MaxFirmwareBytes+(1<<20))
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			WriteError(w, http.StatusRequestEntityTooLarge, "invalid or oversized multipart payload")
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		file, header, err := r.FormFile("file")
		if err != nil {
			WriteError(w, http.StatusBadRequest, "missing file field")
			return
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, MaxFirmwareBytes+1))
		if err != nil {
			WriteError(w, http.StatusBadRequest, "failed to read firmware file")
			return
		}
		if int64(len(raw)) > MaxFirmwareBytes {
			WriteError(w, http.StatusRequestEntityTooLarge, ErrFirmwareTooLarge.Error())
			return
		}
		data = raw
		filename = strings.TrimSpace(r.FormValue("filename"))
		if filename == "" {
			filename = header.Filename
		}
		if filename == "" {
			filename = strings.TrimSpace(r.Header.Get("X-Firmware-Filename"))
		}
		version = firstNonEmpty(r.FormValue("version"), r.Header.Get("X-Firmware-Version"), r.URL.Query().Get("version"))
		expectedSHA256 = firstNonEmpty(r.FormValue("sha256"), r.Header.Get("X-Firmware-SHA256"), r.URL.Query().Get("sha256"))
		updateFirmware = parseBoolFlag(firstNonEmpty(r.FormValue("updateFirmware"), r.Header.Get("X-Firmware-Update"), r.URL.Query().Get("updateFirmware")))
		resetFirmware = parseBoolFlag(firstNonEmpty(r.FormValue("resetFirmware"), r.Header.Get("X-Firmware-Reset"), r.URL.Query().Get("resetFirmware")))
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, MaxFirmwareBytes+1)
		raw, err := io.ReadAll(io.LimitReader(r.Body, MaxFirmwareBytes+1))
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				WriteError(w, http.StatusRequestEntityTooLarge, ErrFirmwareTooLarge.Error())
				return
			}
			WriteError(w, http.StatusBadRequest, "failed to read firmware body")
			return
		}
		if int64(len(raw)) > MaxFirmwareBytes {
			WriteError(w, http.StatusRequestEntityTooLarge, ErrFirmwareTooLarge.Error())
			return
		}
		data = raw
		filename = firstNonEmpty(r.Header.Get("X-Firmware-Filename"), r.URL.Query().Get("filename"))
		version = firstNonEmpty(r.Header.Get("X-Firmware-Version"), r.URL.Query().Get("version"))
		expectedSHA256 = firstNonEmpty(r.Header.Get("X-Firmware-SHA256"), r.URL.Query().Get("sha256"))
		updateFirmware = parseBoolFlag(firstNonEmpty(r.Header.Get("X-Firmware-Update"), r.URL.Query().Get("updateFirmware")))
		resetFirmware = parseBoolFlag(firstNonEmpty(r.Header.Get("X-Firmware-Reset"), r.URL.Query().Get("resetFirmware")))
	}

	rel, err := fw.SaveUpload(filename, version, expectedSHA256, updateFirmware, resetFirmware, data)
	if err != nil {
		switch {
		case errors.Is(err, ErrFirmwareTooLarge):
			WriteError(w, http.StatusRequestEntityTooLarge, err.Error())
		case errors.Is(err, ErrFirmwareChecksumMismatch):
			WriteErrorCode(w, http.StatusBadRequest, "FIRMWARE_CHECKSUM_MISMATCH", err.Error())
		default:
			WriteError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	WriteJSON(w, http.StatusOK, rel)
}

func (s *Server) reconcileAfterStateReplace(ctx context.Context) {
	if s.arm != nil {
		s.arm.DisarmAll()
	}
	if s.hub != nil && s.store != nil {
		for _, devID := range s.hub.ConnectedDeviceIDs() {
			dev, ok := s.store.GetDevice(devID)
			if !ok || dev.Revoked {
				s.hub.DisconnectDevice(devID)
			} else {
				s.hub.UpdateDeviceScopes(devID, dev.Scopes)
			}
		}
	}
	if s.store != nil {
		deck := s.store.GetDeck()
		if s.OnDeckUpdated != nil {
			s.OnDeckUpdated(deck)
		} else if s.hub != nil {
			s.hub.Publish(Envelope{Type: "deck.updated", Payload: deck}, domain.ScopeHUDView)
		}
	}
	if s.OnSyncIntegrations != nil {
		s.OnSyncIntegrations(ctx)
	}
	if s.OnRefreshCalendar != nil {
		if err := s.OnRefreshCalendar(ctx); err != nil {
			s.logger.Warn("refresh calendar after state replace failed", "error", err)
		}
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
