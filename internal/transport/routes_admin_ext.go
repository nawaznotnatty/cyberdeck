package transport

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

func (s *Server) registerAdminExtRoutes() {
	m := s.adminMux

	m.HandleFunc("GET /admin/v1/summary", func(w http.ResponseWriter, r *http.Request) {
		if s.OnSummary != nil {
			WriteJSON(w, http.StatusOK, s.OnSummary(r.Context()))
			return
		}
		var cpu, mem float64
		if s.OnTelemetry != nil {
			snap := s.OnTelemetry(r.Context())
			cpu, mem = snap.CPUPercent, snap.MemPercent
		} else if recent := s.metrics.Recent(1); len(recent) > 0 {
			cpu, mem = recent[0].CPUPercent, recent[0].MemPercent
		}
		hostState := "active"
		if s.OnHostState != nil {
			hostState = s.OnHostState()
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"cpuPercent":       cpu,
			"memPercent":       mem,
			"agentsRunning":    0,
			"agentsBlocked":    0,
			"pendingApprovals": 0,
			"beacons":          map[string]any{},
			"hostState":        hostState,
			"tally":            domain.TallyState{},
			"focus":            domain.FocusState{Mode: "idle", WorkSec: 1500, BreakSec: 300},
		})
	})

	m.HandleFunc("POST /admin/v1/beacon", func(w http.ResponseWriter, r *http.Request) {
		var status domain.BeaconStatus
		if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&status); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if s.OnSetBeacon == nil {
			WriteError(w, http.StatusNotImplemented, "beacon handler unavailable")
			return
		}
		out, err := s.OnSetBeacon(status)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, out)
	})

	m.HandleFunc("POST /admin/v1/calendar/config", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ICSPaths       []string `json:"icsPaths"`
			CalDAVURL      string   `json:"caldavUrl"`
			CalDAVUser     string   `json:"caldavUser"`
			PollSec        int      `json:"pollSec"`
			CalDAVPassword string   `json:"caldavPassword"`
			ClearPassword  bool     `json:"clearPassword"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		cfg := &domain.CalendarConfig{
			ICSPaths:   body.ICSPaths,
			CalDAVURL:  strings.TrimSpace(body.CalDAVURL),
			CalDAVUser: strings.TrimSpace(body.CalDAVUser),
			PollSec:    body.PollSec,
		}
		saved, err := s.store.UpdateDeck(func(d *domain.Deck) error {
			d.Calendar = cfg
			return nil
		})
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if s.escrow != nil {
			if body.ClearPassword {
				if err := s.escrow.DeleteSecret("caldav_password"); err != nil {
					WriteError(w, http.StatusInternalServerError, "failed to clear caldav password")
					return
				}
			} else if body.CalDAVPassword != "" {
				if err := s.escrow.SetSecret("caldav_password", body.CalDAVPassword); err != nil {
					WriteError(w, http.StatusInternalServerError, "failed to escrow caldav password")
					return
				}
			}
		}
		if s.OnDeckUpdated != nil {
			s.OnDeckUpdated(saved)
		} else if s.hub != nil {
			s.hub.Publish(Envelope{Type: "deck.updated", Payload: saved}, domain.ScopeHUDView)
		}
		if s.OnRefreshCalendar != nil {
			_ = s.OnRefreshCalendar(r.Context())
		}
		hasPw := false
		if s.escrow != nil {
			_, hasPw = s.escrow.GetSecret("caldav_password")
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"calendar":    saved.Calendar,
			"hasPassword": hasPw,
		})
	})

	m.HandleFunc("POST /admin/v1/integrations/obs", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Enabled       bool   `json:"enabled"`
			URL           string `json:"url"`
			AutoReconnect bool   `json:"autoReconnect"`
			Password      string `json:"password"`
			ClearPassword bool   `json:"clearPassword"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&body); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		obsCfg := &domain.OBSConfig{
			Enabled:       body.Enabled,
			URL:           strings.TrimSpace(body.URL),
			AutoReconnect: body.AutoReconnect,
		}
		saved, err := s.store.UpdateDeck(func(d *domain.Deck) error {
			if d.Integrations == nil {
				d.Integrations = &domain.IntegrationConfig{}
			}
			d.Integrations.OBS = obsCfg
			return nil
		})
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if s.escrow != nil {
			if body.ClearPassword {
				if err := s.escrow.DeleteSecret("obs_password"); err != nil {
					WriteError(w, http.StatusInternalServerError, "failed to clear obs password")
					return
				}
			} else if body.Password != "" {
				if err := s.escrow.SetSecret("obs_password", body.Password); err != nil {
					WriteError(w, http.StatusInternalServerError, "failed to escrow obs password")
					return
				}
			}
		}
		if s.OnDeckUpdated != nil {
			s.OnDeckUpdated(saved)
		} else if s.hub != nil {
			s.hub.Publish(Envelope{Type: "deck.updated", Payload: saved}, domain.ScopeHUDView)
		}
		if s.OnSyncIntegrations != nil {
			s.OnSyncIntegrations(r.Context())
		}
		hasPw := false
		if s.escrow != nil {
			_, hasPw = s.escrow.GetSecret("obs_password")
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"obs":         saved.Integrations.OBS,
			"hasPassword": hasPw,
		})
	})

	m.HandleFunc("POST /admin/v1/integrations/mqtt", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Enabled       bool               `json:"enabled"`
			Broker        string             `json:"broker"`
			ClientID      string             `json:"clientId"`
			Username      string             `json:"username"`
			TopicPrefix   string             `json:"topicPrefix"`
			Scenes        []domain.MQTTScene `json:"scenes"`
			Password      string             `json:"password"`
			ClearPassword bool               `json:"clearPassword"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&body); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		mqttCfg := &domain.MQTTConfig{
			Enabled:     body.Enabled,
			Broker:      strings.TrimSpace(body.Broker),
			ClientID:    strings.TrimSpace(body.ClientID),
			Username:    strings.TrimSpace(body.Username),
			TopicPrefix: strings.TrimSpace(body.TopicPrefix),
			Scenes:      body.Scenes,
		}
		saved, err := s.store.UpdateDeck(func(d *domain.Deck) error {
			if d.Integrations == nil {
				d.Integrations = &domain.IntegrationConfig{}
			}
			d.Integrations.MQTT = mqttCfg
			return nil
		})
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if s.escrow != nil {
			if body.ClearPassword {
				if err := s.escrow.DeleteSecret("mqtt_password"); err != nil {
					WriteError(w, http.StatusInternalServerError, "failed to clear mqtt password")
					return
				}
			} else if body.Password != "" {
				if err := s.escrow.SetSecret("mqtt_password", body.Password); err != nil {
					WriteError(w, http.StatusInternalServerError, "failed to escrow mqtt password")
					return
				}
			}
		}
		if s.OnDeckUpdated != nil {
			s.OnDeckUpdated(saved)
		} else if s.hub != nil {
			s.hub.Publish(Envelope{Type: "deck.updated", Payload: saved}, domain.ScopeHUDView)
		}
		if s.OnSyncIntegrations != nil {
			s.OnSyncIntegrations(r.Context())
		}
		hasPw := false
		if s.escrow != nil {
			_, hasPw = s.escrow.GetSecret("mqtt_password")
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"mqtt":        saved.Integrations.MQTT,
			"hasPassword": hasPw,
		})
	})

	m.HandleFunc("POST /admin/v1/onboarding/open", func(w http.ResponseWriter, _ *http.Request) {
		url, exp, err := s.OpenOnboarding()
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "failed to open onboarding session")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"url":       url,
			"expiresAt": exp,
		})
	})

	m.HandleFunc("GET /admin/v1/doctor", func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, s.buildDoctorReport(r.Context(), true))
	})

	m.HandleFunc("GET /admin/v1/logs", s.handleLogsQuery)

	s.registerOnboardingRoutes(m)
}

func (s *Server) handleLogsQuery(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	level := strings.TrimSpace(r.URL.Query().Get("level"))
	ring := s.LogRing()
	var entries []security.LogEntry
	if ring != nil {
		entries = ring.Entries(limit, level)
	} else {
		entries = []security.LogEntry{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"count":   len(entries),
	})
}
