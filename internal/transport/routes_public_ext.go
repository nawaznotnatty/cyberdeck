package transport

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/feeds"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/network"
)

func (s *Server) registerPublicExtRoutes() {
	m := s.publicMux

	m.Handle("GET /api/v1/satellites", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleSatellitesList)))
	m.Handle("POST /api/v1/satellites/report", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleSatelliteReport)))
	m.Handle("POST /api/v1/satellites/event", s.requireScope(domain.ScopeMacrosExec, http.HandlerFunc(s.handleSatelliteEvent)))

	m.Handle("GET /api/v1/audio/peak", s.requireScope(domain.ScopeTelemetryRead, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnAudioPeak != nil {
			pk, err := s.OnAudioPeak(r.Context())
			if err != nil {
				WriteError(w, http.StatusServiceUnavailable, err.Error())
				return
			}
			WriteJSON(w, http.StatusOK, pk)
			return
		}
		WriteJSON(w, http.StatusOK, providers.AudioPeak{Available: false, UpdatedAt: time.Now().UTC()})
	})))

	m.Handle("GET /api/v1/agents/budget", s.requireScope(domain.ScopeTelemetryRead, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnAgentBudget != nil {
			b, err := s.OnAgentBudget(r.Context())
			if err != nil {
				WriteError(w, http.StatusInternalServerError, err.Error())
				return
			}
			WriteJSON(w, http.StatusOK, b)
			return
		}
		if s.metrics != nil {
			b, err := s.metrics.QueryDailyAgentBudget(r.Context(), time.Now().UTC())
			if err != nil {
				WriteError(w, http.StatusInternalServerError, err.Error())
				return
			}
			WriteJSON(w, http.StatusOK, b)
			return
		}
		WriteJSON(w, http.StatusOK, domain.DailyAgentBudget{
			Day:     time.Now().UTC().Format("2006-01-02"),
			ByModel: map[string]domain.AgentBudgetBucket{},
			ByAgent: map[string]domain.AgentBudgetBucket{},
		})
	})))

	m.Handle("GET /api/v1/git/status", s.requireScope(domain.ScopeTelemetryRead, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		widgetID := strings.TrimSpace(r.URL.Query().Get("widgetId"))
		if widgetID == "" {
			WriteError(w, http.StatusNotFound, "allowlisted git_status widgetId is required")
			return
		}
		if s.OnGitStatus != nil {
			st, err := s.OnGitStatus(r.Context(), widgetID)
			if err != nil {
				if strings.Contains(strings.ToLower(err.Error()), "not found") {
					WriteError(w, http.StatusNotFound, err.Error())
					return
				}
				WriteError(w, http.StatusBadRequest, err.Error())
				return
			}
			WriteJSON(w, http.StatusOK, st)
			return
		}
		repoDir, ok := resolveAllowlistedGitWidgetPath(s.store.GetDeck(), widgetID)
		if !ok {
			WriteError(w, http.StatusNotFound, "allowlisted git_status widget not found")
			return
		}
		WriteJSON(w, http.StatusOK, feeds.ReadGitStatus(r.Context(), repoDir))
	})))

	m.Handle("GET /api/v1/calendar/next", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.OnCalendarNext != nil {
			next, inMeet, focus := s.OnCalendarNext()
			WriteJSON(w, http.StatusOK, map[string]any{
				"next":      next,
				"inMeeting": inMeet,
				"focus":     focus,
			})
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"next":      nil,
			"inMeeting": false,
			"focus":     domain.FocusState{Mode: "idle", WorkSec: 1500, BreakSec: 300},
		})
	})))

	m.Handle("POST /api/v1/focus/pomodoro", s.requireScope(domain.ScopeMacrosExec, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&raw); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		action, _ := raw["action"].(string)
		if s.OnFocusAction == nil {
			WriteError(w, http.StatusNotImplemented, "focus controller unavailable")
			return
		}
		st, err := s.OnFocusAction(r.Context(), action, raw)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, st)
	})))

	m.Handle("POST /api/v1/snippets/{id}/inject", s.requireScope(domain.ScopeInputKeyboard, http.HandlerFunc(s.handleSnippetInject)))
	m.Handle("POST /api/v1/share/qr", s.requireScope(domain.ScopeMacrosExec, http.HandlerFunc(s.handleShareQRCreate)))
	m.HandleFunc("GET /api/v1/share/{token}", s.handleShareGet)

	m.Handle("POST /api/v1/theme/validate", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, domain.MaxThemePackBytes+1))
		if err != nil {
			WriteError(w, http.StatusBadRequest, "failed to read theme pack")
			return
		}
		pack, err := domain.ParseThemePack(raw)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"valid": true, "themePack": pack})
	})))

	m.Handle("GET /api/v1/deck/card.svg", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleDeckCardSVG)))
	m.Handle("GET /api/v1/deck/card.png", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleDeckCardPNG)))
	m.Handle("POST /api/v1/wol/wake", s.requireArmedScope(domain.ScopeOpsAdmin, false, http.HandlerFunc(s.handleWoLWake)))

	m.Handle("GET /api/v1/fleet/hosts", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleFleetHostsList)))
	m.Handle("POST /api/v1/fleet/hosts/{id}/credential", s.requireArmedScope(domain.ScopeOpsAdmin, false, http.HandlerFunc(s.handleFleetCredentialSet)))
	m.Handle("DELETE /api/v1/fleet/hosts/{id}/credential", s.requireArmedScope(domain.ScopeOpsAdmin, false, http.HandlerFunc(s.handleFleetCredentialDelete)))
	m.Handle("GET /api/v1/fleet/{hostId}/telemetry", s.requireScope(domain.ScopeTelemetryRead, http.HandlerFunc(s.handleFleetTelemetry)))
	m.Handle("GET /api/v1/fleet/{hostId}/deck", s.requireScope(domain.ScopeHUDView, http.HandlerFunc(s.handleFleetDeck)))
	m.Handle("POST /api/v1/fleet/{hostId}/command", s.requireScope(domain.ScopeMacrosExec, http.HandlerFunc(s.handleFleetCommand)))

	m.Handle("GET /api/v1/ops/doctor", s.requireScope(domain.ScopeOpsAdmin, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, s.buildDoctorReport(r.Context(), false))
	})))
	m.Handle("GET /api/v1/ops/logs", s.requireScope(domain.ScopeOpsAdmin, http.HandlerFunc(s.handleLogsQuery)))
}

func (s *Server) handleSnippetInject(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	id := strings.TrimSpace(r.PathValue("id"))
	deck := s.store.GetDeck()

	var found *domain.SnippetDef
	for i := range deck.Snippets {
		if deck.Snippets[i].ID == id {
			cp := deck.Snippets[i]
			found = &cp
			break
		}
	}
	if found == nil {
		WriteError(w, http.StatusNotFound, "snippet not found")
		return
	}

	var body struct {
		ArmToken string `json:"armToken"`
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 8<<10))
	if len(strings.TrimSpace(string(raw))) > 0 {
		_ = json.Unmarshal(raw, &body)
	}

	if found.IsShell() {
		if !dc.HasScope(domain.ScopeOpsAdmin) {
			WriteError(w, http.StatusForbidden, "shell snippet requires scope ops:admin")
			return
		}
		armTok := strings.TrimSpace(r.Header.Get(security.ArmTokenHeader))
		if armTok == "" {
			armTok = strings.TrimSpace(body.ArmToken)
		}
		if !s.ConsumeArmToken(armTok, dc.Device.ID, domain.ScopeOpsAdmin) {
			WriteError(w, http.StatusForbidden, "shell snippet requires ARMED interlock for scope ops:admin")
			return
		}
	}

	if s.OnInjectInput != nil {
		if err := s.OnInjectInput(r.Context(), found.Body); err != nil {
			WriteError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "snippetId": found.ID, "shell": found.IsShell()})
		return
	}
	if s.OnCommand != nil {
		_, code, err := s.OnCommand(r.Context(), dc, CommandRequest{
			Action: "input.keyboard",
			Params: map[string]any{"text": found.Body},
		})
		if err != nil {
			if code == 0 {
				code = http.StatusServiceUnavailable
			}
			WriteError(w, code, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "snippetId": found.ID, "shell": found.IsShell()})
		return
	}
	WriteError(w, http.StatusServiceUnavailable, "input injector unavailable")
}

func (s *Server) handleWoLWake(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HostID    string `json:"hostId"`
		MAC       string `json:"mac"`
		Broadcast string `json:"broadcast"`
		Port      int    `json:"port"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	mac := strings.TrimSpace(body.MAC)
	broadcast := strings.TrimSpace(body.Broadcast)
	if hid := strings.TrimSpace(body.HostID); hid != "" {
		host, ok := s.findFleetHost(hid)
		if !ok {
			WriteError(w, http.StatusNotFound, "fleet host not found")
			return
		}
		if mac == "" {
			mac = host.MAC
		}
		if broadcast == "" {
			broadcast = host.Broadcast
		}
	}
	if err := network.SendMagicPacket(r.Context(), mac, broadcast, body.Port); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"mac":       mac,
		"broadcast": broadcast,
	})
}

func resolveAllowlistedGitWidgetPath(deck domain.Deck, widgetID string) (string, bool) {
	check := func(w domain.MultiSpanWidget) (string, bool) {
		if w.ID != widgetID || w.Type != "git_status" {
			return "", false
		}
		if w.Config != nil {
			if raw, ok := w.Config["repoPath"].(string); ok && strings.TrimSpace(raw) != "" {
				return strings.TrimSpace(raw), true
			}
		}
		return "", false
	}
	for _, w := range deck.StickyWidgets {
		if p, ok := check(w); ok {
			return p, true
		}
	}
	for _, pg := range deck.Pages {
		for _, w := range pg.Widgets {
			if p, ok := check(w); ok {
				return p, true
			}
		}
	}
	return "", false
}
