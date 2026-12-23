package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

func (s *Server) registerAdminExtRoutes() {
	m := s.adminMux

	m.HandleFunc("GET /admin/v1/satellites", s.handleSatellitesList)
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
		s.saveEscrowedDeckConfig(w, r, "caldav_password", "caldav password", body.CalDAVPassword, body.ClearPassword,
			func(d *domain.Deck) error {
				d.Calendar = cfg
				return nil
			},
			func(prev, next domain.Deck) bool {
				prevURL := ""
				if prev.Calendar != nil {
					prevURL = strings.TrimSpace(prev.Calendar.CalDAVURL)
				}
				nextURL := ""
				if next.Calendar != nil {
					nextURL = strings.TrimSpace(next.Calendar.CalDAVURL)
				}
				return prevURL != "" && nextURL != "" && !strings.EqualFold(prevURL, nextURL)
			},
			func(_ domain.Deck) {
				if s.OnRefreshCalendar != nil {
					_ = s.OnRefreshCalendar(r.Context())
				}
			},
			func(saved domain.Deck, hasPw bool) map[string]any {
				return map[string]any{"calendar": saved.Calendar, "hasPassword": hasPw}
			},
		)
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
		s.saveEscrowedDeckConfig(w, r, "obs_password", "obs password", body.Password, body.ClearPassword,
			func(d *domain.Deck) error {
				if d.Integrations == nil {
					d.Integrations = &domain.IntegrationConfig{}
				}
				d.Integrations.OBS = obsCfg
				return nil
			},
			func(prev, next domain.Deck) bool {
				prevURL := ""
				if prev.Integrations != nil && prev.Integrations.OBS != nil {
					prevURL = strings.TrimSpace(prev.Integrations.OBS.URL)
				}
				nextURL := ""
				if next.Integrations != nil && next.Integrations.OBS != nil {
					nextURL = strings.TrimSpace(next.Integrations.OBS.URL)
				}
				return prevURL != "" && nextURL != "" && !strings.EqualFold(prevURL, nextURL)
			},
			func(_ domain.Deck) {
				if s.OnSyncIntegrations != nil {
					s.OnSyncIntegrations(r.Context())
				}
			},
			func(saved domain.Deck, hasPw bool) map[string]any {
				return map[string]any{"obs": saved.Integrations.OBS, "hasPassword": hasPw}
			},
		)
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
		s.saveEscrowedDeckConfig(w, r, "mqtt_password", "mqtt password", body.Password, body.ClearPassword,
			func(d *domain.Deck) error {
				if d.Integrations == nil {
					d.Integrations = &domain.IntegrationConfig{}
				}
				d.Integrations.MQTT = mqttCfg
				return nil
			},
			func(prev, next domain.Deck) bool {
				prevBroker := ""
				if prev.Integrations != nil && prev.Integrations.MQTT != nil {
					prevBroker = strings.TrimSpace(prev.Integrations.MQTT.Broker)
				}
				nextBroker := ""
				if next.Integrations != nil && next.Integrations.MQTT != nil {
					nextBroker = strings.TrimSpace(next.Integrations.MQTT.Broker)
				}
				return prevBroker != "" && nextBroker != "" && !strings.EqualFold(prevBroker, nextBroker)
			},
			func(_ domain.Deck) {
				if s.OnSyncIntegrations != nil {
					s.OnSyncIntegrations(r.Context())
				}
			},
			func(saved domain.Deck, hasPw bool) map[string]any {
				return map[string]any{"mqtt": saved.Integrations.MQTT, "hasPassword": hasPw}
			},
		)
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

func (s *Server) saveEscrowedDeckConfig(
	w http.ResponseWriter,
	_ *http.Request,
	secretKey, secretLabel, secretVal string,
	clearSecret bool,
	mutate func(d *domain.Deck) error,
	targetChanged func(prev, next domain.Deck) bool,
	afterSave func(saved domain.Deck),
	response func(saved domain.Deck, hasPassword bool) map[string]any,
) {
	errEscrow := errors.New("escrow update failed")
	var (
		prevSecret    string
		hadPrevSecret bool
		escrowMutated bool
		escrowStatus  int
		escrowErrMsg  string
	)
	saved, err := s.store.UpdateDeckWithPrecheck(
		func(cur domain.Deck) error {
			raw, err := json.Marshal(cur)
			if err != nil {
				return err
			}
			var cand domain.Deck
			if err := json.Unmarshal(raw, &cand); err != nil {
				return err
			}
			if err := mutate(&cand); err != nil {
				return err
			}
			if err := cand.Validate(); err != nil {
				return err
			}
			if targetChanged != nil && targetChanged(cur, cand) && secretVal == "" && !clearSecret {
				if s.escrow != nil {
					if _, exists := s.escrow.GetSecret(secretKey); exists {
						return errors.New("target changed; supply a new password or set clearPassword=true")
					}
				}
			}
			return nil
		},
		func(d *domain.Deck) error {
			if err := mutate(d); err != nil {
				return err
			}
			if s.escrow != nil && (clearSecret || secretVal != "") {
				prevSecret, hadPrevSecret = s.escrow.GetSecret(secretKey)
				if clearSecret {
					if err := s.escrow.DeleteSecret(secretKey); err != nil {
						escrowStatus = http.StatusInternalServerError
						escrowErrMsg = "failed to clear " + secretLabel
						return errEscrow
					}
					escrowMutated = true
				} else if secretVal != "" {
					if err := s.escrow.SetSecret(secretKey, secretVal); err != nil {
						escrowStatus = http.StatusInternalServerError
						escrowErrMsg = "failed to escrow " + secretLabel
						return errEscrow
					}
					escrowMutated = true
				}
			}
			return nil
		},
	)
	if err != nil {
		if escrowMutated && s.escrow != nil {
			if hadPrevSecret {
				if rbErr := s.escrow.SetSecret(secretKey, prevSecret); rbErr != nil {
					s.logger.Error("escrow rollback failed", "key", secretKey, "error", rbErr)
				}
			} else {
				if rbErr := s.escrow.DeleteSecret(secretKey); rbErr != nil {
					s.logger.Error("escrow rollback delete failed", "key", secretKey, "error", rbErr)
				}
			}
		}
		if errors.Is(err, errEscrow) {
			WriteError(w, escrowStatus, escrowErrMsg)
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
	if afterSave != nil {
		afterSave(saved)
	}
	hasPw := false
	if s.escrow != nil {
		_, hasPw = s.escrow.GetSecret(secretKey)
	}
	WriteJSON(w, http.StatusOK, response(saved, hasPw))
}

func (s *Server) handleLogsQuery(w http.ResponseWriter, r *http.Request) {
	limit := 0
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "invalid limit parameter")
			return
		}
		limit = parsed
	}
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
