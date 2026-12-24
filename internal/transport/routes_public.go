package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/mirror"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/streamdeck"
)

func (s *Server) registerPublicRoutes() {
	m := s.publicMux

	// Minimal unauthenticated liveness & pairing bootstrap endpoints.
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": s.cfg.Version})
	})

	m.HandleFunc("GET /api/v1/pair/info", func(w http.ResponseWriter, r *http.Request) {
		_, winOpen := s.pairing.ActiveWindow()
		WriteJSON(w, http.StatusOK, map[string]any{
			"hostId":            s.identity.HostID,
			"certFp":            s.identity.CertFP,
			"version":           s.cfg.Version,
			"tls":               !s.cfg.AllowLegacyHTTP,
			"legacyHttpEnabled": s.cfg.AllowLegacyHTTP,
			"pairingOpen":       winOpen,
		})
	})

	m.HandleFunc("POST /api/v1/pair/request", s.handlePairRequest)

	// Strictly block any admin/mcp path on the public listener.
	m.HandleFunc("/admin/", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, http.StatusNotFound, "not found")
	})
	m.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, http.StatusNotFound, "not found")
	})
	m.HandleFunc("/mcp/", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, http.StatusNotFound, "not found")
	})

	// Authenticated Public API endpoints.
	m.Handle("POST /api/v1/interlock/arm", s.requireAuth(http.HandlerFunc(s.handleArm)))
	m.Handle("POST /api/v1/interlock/lock", s.requireAuth(http.HandlerFunc(s.handleLock)))
	m.Handle("GET /api/v1/capabilities", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleCapabilities)))
	m.Handle("GET /api/v1/deck", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deck := s.store.GetDeck()
		profile := strings.TrimSpace(r.URL.Query().Get("profile"))
		if profile != "" && profile != "default" {
			deck = deck.ProjectProfile(profile)
		} else if etag := DeckETag(deck); etag != "" {
			w.Header().Set("ETag", etag)
		}
		WriteJSON(w, http.StatusOK, deck)
	})))
	m.Handle("GET /api/v1/approvals", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnListApproval != nil {
			WriteJSON(w, http.StatusOK, s.OnListApproval())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"approvals": []any{}})
	})))
	m.Handle("PUT /api/v1/deck", s.requireArmedScope(domain.ScopeOpsAdmin, false, http.HandlerFunc(s.handleSaveDeck)))
	m.Handle("GET /api/v1/telemetry", s.requireScope(domain.ScopeTelemetryRead, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnTelemetry != nil {
			WriteJSON(w, http.StatusOK, s.OnTelemetry(r.Context()))
			return
		}
		recent := s.metrics.Recent(1)
		if len(recent) > 0 {
			WriteJSON(w, http.StatusOK, recent[0])
			return
		}
		WriteJSON(w, http.StatusOK, domain.TelemetrySnapshot{Timestamp: time.Now().UTC(), Source: "init"})
	})))
	m.Handle("GET /api/v1/telemetry/history", s.requireScope(domain.ScopeTelemetryRead, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 600 {
			limit = 60
		}
		since := time.Now().Add(-1 * time.Hour)
		hist, err := s.metrics.QueryHistory(r.Context(), since, limit)
		if err != nil {
			WriteJSON(w, http.StatusOK, map[string]any{"points": s.metrics.Recent(limit)})
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"points": hist})
	})))
	m.Handle("GET /api/v1/notes", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]any{"notes": s.store.ListNotes()})
	})))
	m.Handle("POST /api/v1/notes", s.requireScope(domain.ScopeMacrosExec, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, 8192))
		if err != nil {
			WriteError(w, http.StatusBadRequest, "failed to read body")
			return
		}
		dc, _ := DeviceFromRequest(r)
		s.idem.run(w, r, "note:"+dc.Device.ID+":", rawBody, func() (any, bool) {
			var body struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(rawBody, &body); err != nil {
				WriteError(w, http.StatusBadRequest, "invalid JSON")
				return nil, false
			}
			entry, err := s.store.AddNote(body.Text)
			if err != nil {
				WriteError(w, http.StatusBadRequest, err.Error())
				return nil, false
			}
			s.hub.Publish(Envelope{Type: "note.added", Payload: entry}, domain.ScopeHUDView)
			return entry, true
		})
	})))
	m.Handle("GET /api/v1/ws", s.requireScopeQuery(domain.ScopeHUDView, http.HandlerFunc(s.handleWS)))
	m.Handle("GET /api/v1/events", s.requireScopeQuery(domain.ScopeHUDView, http.HandlerFunc(s.handleSSE)))
	m.Handle("GET /api/v1/poll", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handlePoll)))
	m.Handle("POST /api/v1/command", s.requireAuth(http.HandlerFunc(s.handleCommand)))

	// Mirror, PTY, Files, and E-Ink hooks.
	m.Handle("GET /api/v1/mirror/displays", s.requireScope(domain.ScopeMirrorView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var displays []string
		if s.OnMirrorDisplays != nil {
			displays = s.OnMirrorDisplays()
		}
		if displays == nil {
			displays = []string{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"displays": displays})
	})))
	m.Handle("GET /api/v1/mirror/frame.jpg", s.requireScopeQuery(domain.ScopeMirrorView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnMirrorFrame == nil {
			WriteError(w, http.StatusNotImplemented, "mirror unavailable")
			return
		}
		cropRect, cropErr := mirror.ParseCropParam(r.URL.Query().Get("crop"))
		if cropErr != nil {
			WriteError(w, http.StatusBadRequest, cropErr.Error())
			return
		}
		_ = r.URL.Query().Get("display") // accepted cleanly for display-aware backends
		maxW, _ := strconv.Atoi(r.URL.Query().Get("w"))
		if maxW <= 0 || maxW > 1920 {
			maxW = 960
		}
		q, _ := strconv.Atoi(r.URL.Query().Get("q"))
		if q <= 0 || q > 95 {
			q = 65
		}
		jpg, err := s.OnMirrorFrame(r.Context(), maxW, q)
		if err != nil {
			WriteError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		if cropRect.W > 0 && cropRect.H > 0 {
			cropped, err := mirror.CropJPEG(jpg, cropRect, q)
			if err != nil {
				WriteError(w, http.StatusBadRequest, err.Error())
				return
			}
			jpg = cropped
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(jpg)
	})))
	m.Handle("GET /api/v1/mirror/stream", s.requireScopeQuery(domain.ScopeMirrorView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnMirrorStream == nil {
			WriteError(w, http.StatusNotImplemented, "mirror unavailable")
			return
		}
		_ = r.URL.Query().Get("display") // accepted cleanly for display-aware backends
		s.OnMirrorStream(w, r)
	})))
	m.Handle("POST /api/v1/mirror/webrtc/offer", s.requireScope(domain.ScopeMirrorView, http.HandlerFunc(s.handleMirrorWebRTCOffer)))
	m.Handle("GET /api/v1/pty/ws", s.requireScopeMode(domain.ScopeTerminalPTY, true, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnPTY == nil {
			WriteError(w, http.StatusNotImplemented, "pty unavailable")
			return
		}
		dc, _ := DeviceFromRequest(r)
		// Prefer opening-frame pty.auth armToken; still accept header/query for legacy/CLI callers.
		armTok := r.Header.Get(security.ArmTokenHeader)
		if armTok == "" {
			armTok = r.URL.Query().Get("armToken")
		}
		ptyCtx := r.Context()
		devID := dc.Device.ID
		if armTok != "" {
			if !s.arm.Consume(armTok, devID, domain.ScopeTerminalPTY) {
				WriteError(w, http.StatusForbidden, "action requires ARMED interlock for scope terminal:pty")
				return
			}
		} else if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			WriteError(w, http.StatusForbidden, "action requires ARMED interlock for scope terminal:pty")
			return
		} else {
			ptyCtx = withPTYArmCheck(ptyCtx, func(tok string) bool {
				return s.arm.Consume(tok, devID, domain.ScopeTerminalPTY)
			})
		}
		ptyID, err := security.RandomHex(8)
		if err != nil {
			s.logger.Error("generate pty session id failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to create pty session")
			return
		}
		ptyCtx, ptyCancel := context.WithCancel(ptyCtx)
		defer ptyCancel()
		if s.hub != nil {
			if !s.hub.RegisterPTY(ptyID, dc.Device.ID, ptyCancel) {
				WriteError(w, http.StatusInternalServerError, "pty session id collision")
				return
			}
			defer s.hub.UnregisterPTY(ptyID)
		}
		ptyCtx = withPTYAuthCheck(ptyCtx, func() bool {
			if s.store == nil {
				return true
			}
			dev, ok := s.store.GetDevice(devID)
			return ok && dev.HasScope(domain.ScopeTerminalPTY)
		})
		s.OnPTY(w, r.WithContext(ptyCtx), dc)
	})))
	m.Handle("GET /api/v1/files", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnFilesList == nil {
			WriteJSON(w, http.StatusOK, map[string]any{"files": []any{}})
			return
		}
		s.OnFilesList(w, r)
	})))
	m.Handle("POST /api/v1/files/upload", s.requireScope(domain.ScopeMacrosExec, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnFilesUpload == nil {
			WriteError(w, http.StatusNotImplemented, "file drop unavailable")
			return
		}
		s.OnFilesUpload(w, r)
	})))
	m.Handle("GET /api/v1/files/download/{name}", s.requireScopeQuery(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnFilesGet == nil {
			WriteError(w, http.StatusNotFound, "not found")
			return
		}
		s.OnFilesGet(w, r, r.PathValue("name"))
	})))
	m.Handle("GET /api/v1/render/frame.png", s.requireHUDOrDisplayToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnRenderPNG == nil {
			WriteError(w, http.StatusNotImplemented, "e-ink renderer unavailable")
			return
		}
		s.OnRenderPNG(w, r)
	})))
	m.Handle("GET /api/v1/display", s.requireHUDOrDisplayToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnDisplayJSON == nil {
			hostState := "active"
			if s.OnHostState != nil {
				hostState = s.OnHostState()
			}
			payload := map[string]any{
				"filename":        "cyberdeck-frame.png",
				"image_url":       "/api/v1/render/frame.png?w=800&h=480",
				"refresh_rate":    60,
				"host_state":      hostState,
				"reset_firmware":  false,
				"update_firmware": false,
			}
			if fw := s.FirmwareStore(); fw != nil {
				meta := fw.DisplayMetadata(ClientFirmwareVersion(r))
				payload["reset_firmware"] = meta.ResetFirmware
				payload["update_firmware"] = meta.UpdateFirmware
				if meta.FirmwareURL != "" {
					payload["firmware_url"] = meta.FirmwareURL
				}
				if meta.FirmwareVersion != "" {
					payload["firmware_version"] = meta.FirmwareVersion
				}
				if meta.FirmwareSHA256 != "" {
					payload["firmware_sha256"] = meta.FirmwareSHA256
				}
				if meta.FirmwareSize > 0 {
					payload["firmware_size"] = meta.FirmwareSize
				}
			}
			WriteJSON(w, http.StatusOK, payload)
			return
		}
		s.OnDisplayJSON(w, r)
	})))
	m.Handle("GET /api/v1/display/firmware/{name}", s.requireHUDOrDisplayToken(http.HandlerFunc(s.handleDisplayFirmwareDownload)))

	// Starter templates, audio routing profiles, Stream Deck HID/import, and sandboxed pack icons.
	m.Handle("GET /api/v1/templates", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleTemplatesList)))
	m.Handle("POST /api/v1/deck/templates/apply", s.requireArmedScope(domain.ScopeOpsAdmin, false, http.HandlerFunc(s.handleTemplatesApply)))

	m.Handle("GET /api/v1/audio/profiles", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleAudioProfilesList)))
	m.Handle("PUT /api/v1/audio/profiles/{id}", s.requireScope(domain.ScopeAudioWrite, http.HandlerFunc(s.handleAudioProfilePut)))
	m.Handle("POST /api/v1/audio/profiles/{id}/snapshot", s.requireScope(domain.ScopeAudioWrite, http.HandlerFunc(s.handleAudioProfileSnapshot)))
	m.Handle("POST /api/v1/audio/profiles/{id}/apply", s.requireScope(domain.ScopeAudioWrite, http.HandlerFunc(s.handleAudioProfileApply)))
	m.Handle("DELETE /api/v1/audio/profiles/{id}", s.requireScope(domain.ScopeAudioWrite, http.HandlerFunc(s.handleAudioProfileDelete)))

	m.Handle("GET /api/v1/streamdeck/devices", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleStreamDeckDevices)))
	m.Handle("POST /api/v1/streamdeck/brightness", s.requireScope(domain.ScopeMacrosExec, http.HandlerFunc(s.handleStreamDeckBrightness)))
	m.Handle("POST /api/v1/deck/import/streamdeck", s.requireArmedScope(domain.ScopeOpsAdmin, false, http.HandlerFunc(s.handleStreamDeckImport)))
	m.Handle("GET /api/v1/icons/{pack}/{name}", s.requireScopeQuery(domain.ScopeHUDView, http.HandlerFunc(s.handleIconGet)))

	// Reject any unknown /api/* route instead of falling through to static HTML.
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, http.StatusNotFound, "unknown api endpoint")
	})

	// Embedded web UI static assets (routed via OnWebStatic when mounted).
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if s.OnWebStatic != nil {
			s.OnWebStatic.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<!doctype html><html><body style='background:#0A0A0A;color:#F4F4F4;font-family:monospace;padding:24px'><h1>CYBERDECK</h1><p>Host running. Web assets pending build.</p></body></html>"))
	})
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	if s.OnCapabilities != nil {
		WriteJSON(w, http.StatusOK, s.OnCapabilities(r.Context()))
		return
	}
	provs := map[string]any{}
	if s.OnMirrorOffer != nil {
		provs["webrtc"] = providers.CapabilityInfo{
			Available: true,
			Backend:   "pion-webrtc-v4",
			Detail:    "Pure-Go WebRTC DataChannel signaling at /api/v1/mirror/webrtc/offer (MJPEG fallback at /api/v1/mirror/stream)",
		}
	}
	if s.OnListStreamDeckDevices != nil {
		_, sdCap := s.OnListStreamDeckDevices()
		provs["streamdeck"] = sdCap
	}
	WriteJSON(w, http.StatusOK, domain.CapabilityManifest{
		HostID:           s.identity.HostID,
		Version:          s.cfg.Version,
		LegacyHTTPEnable: s.cfg.AllowLegacyHTTP,
		SafeMode:         s.cfg.SafeMode,
		Providers:        provs,
		HostState:        "active",
	})
}

var errPreconditionFailed = errors.New("deck modified concurrently; reload and retry")

func (s *Server) handleSaveDeck(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	var deck domain.Deck
	if err := json.NewDecoder(r.Body).Decode(&deck); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(w, http.StatusRequestEntityTooLarge, "deck payload exceeds 2 MiB limit")
			return
		}
		WriteError(w, http.StatusBadRequest, "invalid deck JSON")
		return
	}
	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	saved, err := s.store.UpdateDeckWithPrecheck(
		func(cur domain.Deck) error {
			if ifMatch != "" {
				if etag := DeckETag(cur); etag != "" && !ETagMatches(ifMatch, etag) {
					return errPreconditionFailed
				}
			}
			return nil
		},
		func(cur *domain.Deck) error {
			*cur = deck
			return nil
		},
	)
	if err != nil {
		if errors.Is(err, errPreconditionFailed) {
			WriteErrorCode(w, http.StatusPreconditionFailed, "PRECONDITION_FAILED", err.Error())
			return
		}
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.OnDeckUpdated != nil {
		s.OnDeckUpdated(saved)
	}
	if etag := DeckETag(saved); etag != "" {
		w.Header().Set("ETag", etag)
	}
	WriteJSON(w, http.StatusOK, saved)
}

func (s *Server) handleMirrorWebRTCOffer(w http.ResponseWriter, r *http.Request) {
	if s.OnMirrorOffer == nil {
		WriteErrorCode(w, http.StatusNotImplemented, "NOT_IMPLEMENTED", "webrtc disabled; use /api/v1/mirror/stream")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var req mirror.WebRTCOfferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(w, http.StatusRequestEntityTooLarge, "offer payload exceeds 256 KiB limit")
			return
		}
		WriteError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	ans, err := s.OnMirrorOffer(r.Context(), req)
	if err != nil {
		var valErr *mirror.WebRTCValidationError
		switch {
		case errors.As(err, &valErr) || errors.Is(err, mirror.ErrWebRTCInvalidOffer):
			WriteError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, mirror.ErrWebRTCCapacity):
			WriteErrorCode(w, http.StatusServiceUnavailable, "WEBRTC_CAPACITY_REACHED", err.Error())
		case errors.Is(err, mirror.ErrWebRTCMirrorUnavailable) || errors.Is(err, mirror.ErrWebRTCClosed):
			WriteError(w, http.StatusServiceUnavailable, err.Error())
		default:
			s.logger.Error("webrtc offer failed", "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to process WebRTC offer")
		}
		return
	}
	WriteJSON(w, http.StatusOK, ans)
}

func (s *Server) handleDisplayFirmwareDownload(w http.ResponseWriter, r *http.Request) {
	fw := s.FirmwareStore()
	if fw == nil {
		WriteError(w, http.StatusNotFound, "firmware not configured")
		return
	}
	name := r.PathValue("name")
	expectedSHA := r.URL.Query().Get("sha256")
	binPath, rel, err := fw.ResolveBinary(name, expectedSHA)
	if err != nil {
		if errors.Is(err, ErrFirmwareChecksumMismatch) {
			WriteErrorCode(w, http.StatusConflict, "FIRMWARE_CHECKSUM_MISMATCH", err.Error())
			return
		}
		WriteError(w, http.StatusNotFound, "firmware not found")
		return
	}
	f, err := os.Open(binPath)
	if err != nil {
		WriteError(w, http.StatusNotFound, "firmware not found")
		return
	}
	defer f.Close()

	etag := ""
	if len(rel.SHA256) >= 16 {
		etag = fmt.Sprintf(`"fw-%s"`, rel.SHA256[:16])
	} else {
		etag = fmt.Sprintf(`"fw-%s"`, rel.SHA256)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, rel.Filename))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Firmware-SHA256", rel.SHA256)
	w.Header().Set("X-Firmware-Version", rel.Version)
	http.ServeContent(w, r, rel.Filename, rel.UploadedAt, f)
}

func (s *Server) handleTemplatesList(w http.ResponseWriter, _ *http.Request) {
	var list []domain.StarterTemplate
	if s.OnListTemplates != nil {
		list = s.OnListTemplates()
	} else {
		list = domain.StarterTemplates()
	}
	if list == nil {
		list = []domain.StarterTemplate{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"templates": list})
}

func (s *Server) handleTemplatesApply(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var body struct {
		TemplateID       string `json:"templateId"`
		Mode             string `json:"mode"`
		ConfirmOverwrite bool   `json:"confirmOverwrite"`
		BackupFirst      bool   `json:"backupFirst"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(w, http.StatusRequestEntityTooLarge, "template payload exceeds 64 KiB limit")
			return
		}
		WriteError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	templateID := strings.TrimSpace(body.TemplateID)
	if templateID == "" {
		WriteError(w, http.StatusBadRequest, "templateId is required")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "merge"
	}
	if mode != "merge" && mode != "replace" {
		WriteError(w, http.StatusBadRequest, "mode must be merge or replace")
		return
	}
	if mode == "replace" && !body.ConfirmOverwrite {
		WriteErrorCode(w, http.StatusConflict, "TEMPLATE_OVERWRITE_CONFIRM_REQUIRED", "replace mode requires confirmOverwrite=true")
		return
	}
	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))

	if s.OnApplyTemplate != nil {
		res, code, err := s.OnApplyTemplate(r.Context(), templateID, mode, body.ConfirmOverwrite, body.BackupFirst, ifMatch)
		if err != nil {
			if code == 0 {
				code = http.StatusBadRequest
			}
			switch code {
			case http.StatusPreconditionFailed:
				WriteErrorCode(w, http.StatusPreconditionFailed, "PRECONDITION_FAILED", err.Error())
			case http.StatusConflict:
				WriteErrorCode(w, http.StatusConflict, "TEMPLATE_OVERWRITE_CONFIRM_REQUIRED", err.Error())
			default:
				WriteError(w, code, err.Error())
			}
			return
		}
		if etag := DeckETag(res.Deck); etag != "" {
			w.Header().Set("ETag", etag)
		}
		WriteJSON(w, http.StatusOK, res)
		return
	}

	tpl, ok := domain.FindStarterTemplate(templateID)
	if !ok {
		WriteError(w, http.StatusNotFound, "template not found")
		return
	}

	errBackupFailed := errors.New("failed to create backup")
	var backupPtr *store.BackupInfo
	saved, err := s.store.UpdateDeckWithPrecheck(
		func(cur domain.Deck) error {
			if ifMatch != "" {
				if etag := DeckETag(cur); etag != "" && !ETagMatches(ifMatch, etag) {
					return errPreconditionFailed
				}
			}
			if mode == "replace" || body.BackupFirst {
				bkp, bErr := s.store.CreateBackup()
				if bErr != nil {
					s.logger.Error("template backup failed", "error", bErr)
					return errBackupFailed
				}
				backupPtr = &bkp
			}
			return nil
		},
		func(cur *domain.Deck) error {
			if mode == "replace" {
				*cur = tpl.Deck
			} else {
				*cur = domain.MergeDeckWithTemplate(*cur, tpl.Deck)
			}
			return nil
		},
	)
	if err != nil {
		if errors.Is(err, errPreconditionFailed) {
			WriteErrorCode(w, http.StatusPreconditionFailed, "PRECONDITION_FAILED", err.Error())
			return
		}
		if errors.Is(err, errBackupFailed) {
			WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	if s.OnDeckUpdated != nil {
		s.OnDeckUpdated(saved)
	} else if s.hub != nil {
		s.hub.Publish(Envelope{Type: "deck.updated", Payload: saved}, domain.ScopeHUDView)
	}
	if etag := DeckETag(saved); etag != "" {
		w.Header().Set("ETag", etag)
	}
	WriteJSON(w, http.StatusOK, TemplateApplyResponse{
		Deck:       saved,
		Backup:     backupPtr,
		TemplateID: tpl.ID,
		Mode:       mode,
	})
}

func (s *Server) handleAudioProfilesList(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	var profiles []domain.AudioRoutingProfile
	var active string
	if s.OnListAudioProfiles != nil {
		profiles, active = s.OnListAudioProfiles(dc.Device.ID)
	} else {
		profiles = s.store.GetDeck().AudioProfiles
	}
	if profiles == nil {
		profiles = []domain.AudioRoutingProfile{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"profiles":      profiles,
		"activeProfile": active,
	})
}

func (s *Server) handleAudioProfilePut(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		WriteError(w, http.StatusBadRequest, "audio profile id is required")
		return
	}
	var prof domain.AudioRoutingProfile
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&prof); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if prof.ID != "" && !strings.EqualFold(strings.TrimSpace(prof.ID), id) {
		WriteError(w, http.StatusBadRequest, "audio profile id in body does not match path")
		return
	}
	prof.ID = id
	if s.OnSaveAudioProfile != nil {
		saved, code, err := s.OnSaveAudioProfile(r.Context(), id, prof.Name, prof.ClientID, &prof)
		if err != nil {
			if code == 0 {
				code = http.StatusBadRequest
			}
			WriteError(w, code, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, saved)
		return
	}

	if strings.TrimSpace(prof.Name) == "" {
		WriteError(w, http.StatusBadRequest, "audio profile name is required")
		return
	}
	for i, app := range prof.Apps {
		if strings.TrimSpace(app.Name) == "" && strings.TrimSpace(app.AppID) == "" {
			WriteError(w, http.StatusBadRequest, fmt.Sprintf("audio profile app[%d] requires name or appId", i))
			return
		}
	}
	prof.UpdatedAt = time.Now().UTC()
	var saved domain.AudioRoutingProfile
	updatedDeck, err := s.store.UpdateDeck(func(d *domain.Deck) error {
		idx := -1
		for i := range d.AudioProfiles {
			if d.AudioProfiles[i].ID == id || strings.EqualFold(d.AudioProfiles[i].ID, id) {
				idx = i
				break
			}
		}
		if idx >= 0 {
			prof.ID = d.AudioProfiles[idx].ID
			d.AudioProfiles[idx] = prof
		} else {
			d.AudioProfiles = append(d.AudioProfiles, prof)
		}
		saved = prof
		return nil
	})
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.OnDeckUpdated != nil {
		s.OnDeckUpdated(updatedDeck)
	} else if s.hub != nil {
		s.hub.Publish(Envelope{Type: "deck.updated", Payload: updatedDeck}, domain.ScopeHUDView)
	}
	WriteJSON(w, http.StatusOK, saved)
}

func (s *Server) handleAudioProfileSnapshot(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		WriteError(w, http.StatusBadRequest, "audio profile id is required")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
	if err != nil {
		WriteError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	var body struct {
		Name     string `json:"name"`
		ClientID string `json:"clientId"`
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
	}
	if s.OnSaveAudioProfile == nil {
		WriteError(w, http.StatusNotImplemented, "audio snapshot unavailable")
		return
	}
	saved, code, err := s.OnSaveAudioProfile(r.Context(), id, body.Name, body.ClientID, nil)
	if err != nil {
		if code == 0 {
			code = http.StatusBadRequest
		}
		WriteError(w, code, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, saved)
}

func (s *Server) handleAudioProfileApply(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		WriteError(w, http.StatusBadRequest, "audio profile id is required")
		return
	}
	if s.OnApplyAudioProfile == nil {
		WriteError(w, http.StatusNotImplemented, "audio profile apply unavailable")
		return
	}
	dc, _ := DeviceFromRequest(r)
	res, code, err := s.OnApplyAudioProfile(r.Context(), dc.Device.ID, id)
	if err != nil {
		if code == 0 {
			code = http.StatusBadRequest
		}
		WriteError(w, code, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handleAudioProfileDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		WriteError(w, http.StatusBadRequest, "audio profile id is required")
		return
	}
	if s.OnDeleteAudioProfile != nil {
		code, err := s.OnDeleteAudioProfile(r.Context(), id)
		if err != nil {
			if code == 0 {
				code = http.StatusBadRequest
			}
			WriteError(w, code, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"deleted": id})
		return
	}

	found := false
	updatedDeck, err := s.store.UpdateDeck(func(d *domain.Deck) error {
		idx := -1
		for i := range d.AudioProfiles {
			if d.AudioProfiles[i].ID == id || strings.EqualFold(d.AudioProfiles[i].ID, id) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil
		}
		found = true
		d.AudioProfiles = append(d.AudioProfiles[:idx], d.AudioProfiles[idx+1:]...)
		if d.AudioProfiles == nil {
			d.AudioProfiles = []domain.AudioRoutingProfile{}
		}
		return nil
	})
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !found {
		WriteError(w, http.StatusNotFound, "audio profile not found")
		return
	}
	if s.OnDeckUpdated != nil {
		s.OnDeckUpdated(updatedDeck)
	} else if s.hub != nil {
		s.hub.Publish(Envelope{Type: "deck.updated", Payload: updatedDeck}, domain.ScopeHUDView)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleStreamDeckDevices(w http.ResponseWriter, _ *http.Request) {
	var devs []streamdeck.DeviceInfo
	capInfo := providers.CapabilityInfo{Available: false, Backend: "disabled"}
	if s.OnListStreamDeckDevices != nil {
		devs, capInfo = s.OnListStreamDeckDevices()
	}
	if devs == nil {
		devs = []streamdeck.DeviceInfo{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"devices":    devs,
		"capability": capInfo,
	})
}

func (s *Server) handleStreamDeckBrightness(w http.ResponseWriter, r *http.Request) {
	if s.OnSetStreamDeckBrightness == nil {
		WriteError(w, http.StatusNotImplemented, "stream deck brightness control unavailable")
		return
	}
	var body struct {
		Brightness *int   `json:"brightness"`
		DevicePath string `json:"devicePath"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.Brightness == nil || *body.Brightness < 0 || *body.Brightness > 100 {
		WriteError(w, http.StatusBadRequest, "brightness must be an integer in [0..100]")
		return
	}
	if err := s.OnSetStreamDeckBrightness(strings.TrimSpace(body.DevicePath), *body.Brightness); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no stream deck") {
			WriteError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"brightness": *body.Brightness,
		"devicePath": strings.TrimSpace(body.DevicePath),
	})
}

func (s *Server) handleStreamDeckImport(w http.ResponseWriter, r *http.Request) {
	var (
		archiveBytes     []byte
		mode             = strings.TrimSpace(r.URL.Query().Get("mode"))
		confirmOverwrite = parseBoolFlag(r.URL.Query().Get("confirmOverwrite"))
	)
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, streamdeck.MaxArchiveBytes+(1<<20))
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			WriteError(w, http.StatusRequestEntityTooLarge, "invalid or oversized multipart payload")
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		file, _, err := r.FormFile("file")
		if err != nil {
			WriteError(w, http.StatusBadRequest, "missing file field")
			return
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, streamdeck.MaxArchiveBytes+1))
		if err != nil {
			WriteError(w, http.StatusBadRequest, "failed to read archive file")
			return
		}
		if int64(len(data)) > streamdeck.MaxArchiveBytes {
			WriteError(w, http.StatusRequestEntityTooLarge, "archive exceeds 25 MiB limit")
			return
		}
		archiveBytes = data
		if mode == "" {
			mode = strings.TrimSpace(r.FormValue("mode"))
		}
		if !confirmOverwrite {
			confirmOverwrite = parseBoolFlag(r.FormValue("confirmOverwrite"))
		}
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, streamdeck.MaxArchiveBytes+1)
		data, err := io.ReadAll(io.LimitReader(r.Body, streamdeck.MaxArchiveBytes+1))
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				WriteError(w, http.StatusRequestEntityTooLarge, "archive exceeds 25 MiB limit")
				return
			}
			WriteError(w, http.StatusBadRequest, "failed to read archive body")
			return
		}
		if int64(len(data)) > streamdeck.MaxArchiveBytes {
			WriteError(w, http.StatusRequestEntityTooLarge, "archive exceeds 25 MiB limit")
			return
		}
		archiveBytes = data
	}

	mode = strings.ToLower(mode)
	if mode == "" {
		mode = "merge"
	}
	if mode != "merge" && mode != "replace" {
		WriteError(w, http.StatusBadRequest, "mode must be merge or replace")
		return
	}
	if mode == "replace" && !confirmOverwrite {
		WriteErrorCode(w, http.StatusConflict, "TEMPLATE_OVERWRITE_CONFIRM_REQUIRED", streamdeck.ErrOverwriteConfirmRequired.Error())
		return
	}

	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	if s.OnImportStreamDeck != nil {
		res, code, err := s.OnImportStreamDeck(r.Context(), archiveBytes, mode, confirmOverwrite, ifMatch)
		if err != nil {
			if code == 0 {
				code = http.StatusBadRequest
			}
			switch code {
			case http.StatusPreconditionFailed:
				WriteErrorCode(w, http.StatusPreconditionFailed, "PRECONDITION_FAILED", err.Error())
			case http.StatusConflict:
				WriteErrorCode(w, http.StatusConflict, "TEMPLATE_OVERWRITE_CONFIRM_REQUIRED", err.Error())
			default:
				WriteError(w, code, err.Error())
			}
			return
		}
		if etag := DeckETag(res.Deck); etag != "" {
			w.Header().Set("ETag", etag)
		}
		WriteJSON(w, http.StatusOK, res)
		return
	}

	iconsBase := s.iconsBaseDir()
	stateDir := s.store.Dir()
	if filepath.Base(iconsBase) == "icons" {
		stateDir = filepath.Dir(iconsBase)
	}
	pack, report, err := streamdeck.ParseMarketplaceArchive(archiveBytes, streamdeck.ImportOptions{
		Mode:             streamdeck.ImportMode(mode),
		ConfirmOverwrite: confirmOverwrite,
		StateDir:         stateDir,
	})
	if err != nil {
		if errors.Is(err, streamdeck.ErrOverwriteConfirmRequired) {
			WriteErrorCode(w, http.StatusConflict, "TEMPLATE_OVERWRITE_CONFIRM_REQUIRED", err.Error())
			return
		}
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	errBackupFailed := errors.New("failed to create backup")
	errWriteIcons := errors.New("failed to write pack icons")
	var rollbackIcons func()
	saved, err := s.store.UpdateDeckWithPrecheck(
		func(cur domain.Deck) error {
			if ifMatch != "" {
				if etag := DeckETag(cur); etag != "" && !ETagMatches(ifMatch, etag) {
					return errPreconditionFailed
				}
			}
			if mode == "replace" {
				if _, bErr := s.store.CreateBackup(); bErr != nil {
					s.logger.Error("streamdeck replace backup failed", "error", bErr)
					return errBackupFailed
				}
			}
			return nil
		},
		func(cur *domain.Deck) error {
			applied, applyErr := pack.Apply(*cur, streamdeck.ImportMode(mode))
			if applyErr != nil {
				return applyErr
			}
			if err := applied.Validate(); err != nil {
				return err
			}
			rb, wErr := writePackIconsToBaseDir(pack, iconsBase, report.PackSlug)
			if wErr != nil {
				s.logger.Error("streamdeck write icons failed", "error", wErr)
				return errWriteIcons
			}
			rollbackIcons = rb
			*cur = applied
			return nil
		},
	)
	if err != nil {
		if rollbackIcons != nil {
			rollbackIcons()
		}
		switch {
		case errors.Is(err, errPreconditionFailed):
			WriteErrorCode(w, http.StatusPreconditionFailed, "PRECONDITION_FAILED", err.Error())
		case errors.Is(err, errBackupFailed), errors.Is(err, errWriteIcons):
			WriteError(w, http.StatusInternalServerError, err.Error())
		default:
			WriteError(w, http.StatusBadRequest, err.Error())
		}
		return
	}

	if s.OnDeckUpdated != nil {
		s.OnDeckUpdated(saved)
	} else if s.hub != nil {
		s.hub.Publish(Envelope{Type: "deck.updated", Payload: saved}, domain.ScopeHUDView)
	}
	if etag := DeckETag(saved); etag != "" {
		w.Header().Set("ETag", etag)
	}
	WriteJSON(w, http.StatusOK, StreamDeckImportResponse{
		Deck:   saved,
		Report: report,
	})
}

func (s *Server) handleIconGet(w http.ResponseWriter, r *http.Request) {
	sandbox, err := s.IconsSandbox(r.PathValue("pack"))
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid icon pack")
		return
	}
	cleanName, err := fsutil.SanitizeName(strings.TrimSpace(r.PathValue("name")), 180)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid icon name")
		return
	}
	resolvedPath, err := sandbox.ResolveRead(cleanName)
	if err != nil {
		WriteError(w, http.StatusNotFound, "icon not found")
		return
	}
	f, err := os.Open(resolvedPath)
	if err != nil {
		WriteError(w, http.StatusNotFound, "icon not found")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		WriteError(w, http.StatusNotFound, "icon not found")
		return
	}

	ct := "application/octet-stream"
	switch strings.ToLower(filepath.Ext(cleanName)) {
	case ".png":
		ct = "image/png"
	case ".jpg", ".jpeg":
		ct = "image/jpeg"
	case ".svg":
		ct = "image/svg+xml"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, cleanName, fi.ModTime(), f)
}

func writePackIconsToBaseDir(pack *streamdeck.ParsedMarketplacePack, iconsBase, packSlug string) (func(), error) {
	if pack == nil || strings.TrimSpace(iconsBase) == "" || strings.TrimSpace(packSlug) == "" {
		return nil, nil
	}
	if err := os.MkdirAll(iconsBase, 0o700); err != nil {
		return nil, err
	}
	targetPackDir := filepath.Join(iconsBase, packSlug)
	_, statErr := os.Stat(targetPackDir)
	existedBefore := statErr == nil

	tmpStage, err := os.MkdirTemp(iconsBase, ".sd-stage-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmpStage) }()

	if err := pack.WriteIcons(tmpStage); err != nil {
		return nil, err
	}
	stagedPackDir := filepath.Join(tmpStage, "icons", packSlug)
	entries, err := os.ReadDir(stagedPackDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if err := os.MkdirAll(targetPackDir, 0o700); err != nil {
		return nil, err
	}
	var writtenFiles []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		dst := filepath.Join(targetPackDir, entry.Name())
		src := filepath.Join(stagedPackDir, entry.Name())
		if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
			writtenFiles = append(writtenFiles, dst)
		}
		if err := os.Rename(src, dst); err != nil {
			if !existedBefore {
				_ = os.RemoveAll(targetPackDir)
			} else {
				for _, wf := range writtenFiles {
					_ = os.Remove(wf)
				}
			}
			return nil, err
		}
	}
	return func() {
		if !existedBefore {
			_ = os.RemoveAll(targetPackDir)
			return
		}
		for _, wf := range writtenFiles {
			_ = os.Remove(wf)
		}
	}, nil
}

func parseBoolFlag(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
