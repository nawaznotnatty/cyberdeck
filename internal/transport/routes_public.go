package transport

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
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
		if limit <= 0 || limit > 300 {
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
	m.Handle("POST /api/v1/mirror/webrtc/offer", s.requireScope(domain.ScopeMirrorView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnMirrorOffer == nil {
			WriteJSON(w, http.StatusNotImplemented, map[string]any{"error": "webrtc disabled; use /api/v1/mirror/stream"})
			return
		}
		s.OnMirrorOffer(w, r)
	})))
	m.Handle("GET /api/v1/pty/ws", s.requireArmedScope(domain.ScopeTerminalPTY, true, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnPTY == nil {
			WriteError(w, http.StatusNotImplemented, "pty unavailable")
			return
		}
		dc, _ := DeviceFromRequest(r)
		s.OnPTY(w, r, dc)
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
			WriteJSON(w, http.StatusOK, map[string]any{
				"filename":        "cyberdeck-frame.png",
				"image_url":       "/api/v1/render/frame.png?w=800&h=480",
				"refresh_rate":    60,
				"host_state":      hostState,
				"reset_firmware":  false,
				"update_firmware": false,
			})
			return
		}
		s.OnDisplayJSON(w, r)
	})))

	// Reject any unknown /api/* route instead of falling through to static HTML.
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, http.StatusNotFound, "unknown api endpoint")
	})

	// Static web UI (routed dynamically in Milestone 4).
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
	WriteJSON(w, http.StatusOK, domain.CapabilityManifest{
		HostID:           s.identity.HostID,
		Version:          s.cfg.Version,
		LegacyHTTPEnable: s.cfg.AllowLegacyHTTP,
		SafeMode:         s.cfg.SafeMode,
		Providers:        map[string]any{},
		HostState:        "active",
	})
}

func (s *Server) handleSaveDeck(w http.ResponseWriter, r *http.Request) {
	var deck domain.Deck
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&deck); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid deck JSON")
		return
	}
	s.deckMu.Lock()
	defer s.deckMu.Unlock()
	if ifMatch := strings.TrimSpace(r.Header.Get("If-Match")); ifMatch != "" {
		if cur := DeckETag(s.store.GetDeck()); cur != "" && !ETagMatches(ifMatch, cur) {
			WriteErrorCode(w, http.StatusPreconditionFailed, "PRECONDITION_FAILED", "deck modified concurrently; reload and retry")
			return
		}
	}
	if err := s.store.SaveDeck(deck); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved := s.store.GetDeck()
	if etag := DeckETag(saved); etag != "" {
		w.Header().Set("ETag", etag)
	}
	WriteJSON(w, http.StatusOK, saved)
}
