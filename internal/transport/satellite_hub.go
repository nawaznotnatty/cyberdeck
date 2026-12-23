package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

const (
	maxSatelliteNodes  = 64
	maxSatelliteEvents = 12
	maxSatelliteList   = 32
)

// SatelliteRegistry tracks paired edge satellite health, capabilities, and bounded recent events.
type SatelliteRegistry struct {
	mu    sync.RWMutex
	nodes map[string]*domain.SatelliteNodeSnapshot
}

func newSatelliteRegistry() *SatelliteRegistry {
	return &SatelliteRegistry{nodes: make(map[string]*domain.SatelliteNodeSnapshot)}
}

func sanitizeStringSlice(in []string, maxLen int) []string {
	if len(in) == 0 {
		return nil
	}
	if len(in) > maxLen {
		in = in[:maxLen]
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if len(s) > 64 {
			s = s[:64]
		}
		out = append(out, s)
	}
	return out
}

// UpsertReport updates the stored node report and marks the satellite connected.
func (r *SatelliteRegistry) UpsertReport(deviceID, deviceName string, rep domain.SatelliteReport) domain.SatelliteNodeSnapshot {
	now := time.Now().UTC()
	rep.Name = strings.TrimSpace(rep.Name)
	if rep.Name == "" {
		rep.Name = strings.TrimSpace(deviceName)
	}
	if rep.Name == "" {
		rep.Name = deviceID
	}
	if len(rep.Name) > 80 {
		rep.Name = rep.Name[:80]
	}
	if len(rep.Arch) > 32 {
		rep.Arch = rep.Arch[:32]
	}
	if len(rep.ChargeGuard) > 32 {
		rep.ChargeGuard = rep.ChargeGuard[:32]
	}
	if rep.BatteryPct < -1 {
		rep.BatteryPct = -1
	} else if rep.BatteryPct > 100 {
		rep.BatteryPct = 100
	}
	rep.Buttons = sanitizeStringSlice(rep.Buttons, maxSatelliteList)
	rep.Encoders = sanitizeStringSlice(rep.Encoders, maxSatelliteList)
	rep.UpdatedAt = now

	r.mu.Lock()
	defer r.mu.Unlock()
	node := r.getOrCreateLocked(deviceID, rep.Name, now)
	node.Name = rep.Name
	node.Connected = true
	node.Report = rep
	node.LastSeenAt = now
	return cloneSatelliteSnapshot(*node)
}

// RecordEvent appends a sanitized hardware event (excluding any single-use armToken)
// to the node's bounded event ring.
func (r *SatelliteRegistry) RecordEvent(deviceID, deviceName string, ev domain.SatelliteEvent) domain.SatelliteNodeSnapshot {
	now := time.Now().UTC()
	ev.Kind = strings.ToLower(strings.TrimSpace(ev.Kind))
	if ev.Kind == "" {
		ev.Kind = "button"
	}
	if len(ev.Control) > 64 {
		ev.Control = ev.Control[:64]
	}
	if len(ev.MacroID) > 64 {
		ev.MacroID = ev.MacroID[:64]
	}
	// Never retain or broadcast armToken in event history.
	ev.ArmToken = ""
	ev.Timestamp = now

	r.mu.Lock()
	defer r.mu.Unlock()
	name := strings.TrimSpace(deviceName)
	if name == "" {
		name = deviceID
	}
	node := r.getOrCreateLocked(deviceID, name, now)
	node.Connected = true
	node.LastSeenAt = now
	node.RecentEvents = append(node.RecentEvents, ev)
	if len(node.RecentEvents) > maxSatelliteEvents {
		node.RecentEvents = append([]domain.SatelliteEvent(nil), node.RecentEvents[len(node.RecentEvents)-maxSatelliteEvents:]...)
	}
	return cloneSatelliteSnapshot(*node)
}

// MarkDisconnected sets Connected=false for deviceID when revoked or dropped.
func (r *SatelliteRegistry) MarkDisconnected(deviceID string) (domain.SatelliteNodeSnapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	node, ok := r.nodes[deviceID]
	if !ok {
		return domain.SatelliteNodeSnapshot{}, false
	}
	node.Connected = false
	return cloneSatelliteSnapshot(*node), true
}

// Remove deletes a revoked satellite node record.
func (r *SatelliteRegistry) Remove(deviceID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.nodes[deviceID]; !ok {
		return false
	}
	delete(r.nodes, deviceID)
	return true
}

// List returns snapshots sorted by Name ascending (stable UI ordering).
func (r *SatelliteRegistry) List() []domain.SatelliteNodeSnapshot {
	r.mu.RLock()
	out := make([]domain.SatelliteNodeSnapshot, 0, len(r.nodes))
	for _, n := range r.nodes {
		out = append(out, cloneSatelliteSnapshot(*n))
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].DeviceID < out[j].DeviceID
	})
	return out
}

func (r *SatelliteRegistry) getOrCreateLocked(deviceID, name string, now time.Time) *domain.SatelliteNodeSnapshot {
	if n, ok := r.nodes[deviceID]; ok {
		return n
	}
	if len(r.nodes) >= maxSatelliteNodes {
		var oldestID string
		var oldest time.Time
		for id, n := range r.nodes {
			if oldestID == "" || n.LastSeenAt.Before(oldest) {
				oldestID = id
				oldest = n.LastSeenAt
			}
		}
		if oldestID != "" {
			delete(r.nodes, oldestID)
		}
	}
	n := &domain.SatelliteNodeSnapshot{
		DeviceID:   deviceID,
		Name:       name,
		Connected:  true,
		Report:     domain.SatelliteReport{Name: name, BatteryPct: -1, UpdatedAt: now},
		LastSeenAt: now,
	}
	r.nodes[deviceID] = n
	return n
}

func cloneSatelliteSnapshot(n domain.SatelliteNodeSnapshot) domain.SatelliteNodeSnapshot {
	cp := n
	cp.Report.Buttons = append([]string(nil), n.Report.Buttons...)
	cp.Report.Encoders = append([]string(nil), n.Report.Encoders...)
	if len(n.RecentEvents) > 0 {
		cp.RecentEvents = append([]domain.SatelliteEvent(nil), n.RecentEvents...)
	}
	return cp
}

func (s *Server) handleSatelliteCommand(ctx context.Context, dev DeviceContext, req CommandRequest) (bool, any, int, error) {
	switch req.Action {
	case "satellite.report":
		if !dev.HasScope(domain.ScopeHUDView) {
			return true, nil, http.StatusForbidden, errors.New("missing required scope: hud:view")
		}
		var rep domain.SatelliteReport
		if req.Params != nil {
			raw, err := json.Marshal(req.Params)
			if err != nil {
				return true, nil, http.StatusBadRequest, errors.New("invalid satellite report params")
			}
			if err := json.Unmarshal(raw, &rep); err != nil {
				return true, nil, http.StatusBadRequest, errors.New("invalid satellite report payload")
			}
		}
		snap := s.satellites.UpsertReport(dev.Device.ID, dev.Device.Name, rep)
		if s.hub != nil {
			s.hub.Publish(Envelope{Type: "satellite.updated", Payload: snap}, domain.ScopeHUDView)
		}
		return true, snap, http.StatusOK, nil

	case "satellite.event":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return true, nil, http.StatusForbidden, errors.New("missing required scope: macros:exec")
		}
		var ev domain.SatelliteEvent
		if req.Params != nil {
			raw, err := json.Marshal(req.Params)
			if err != nil {
				return true, nil, http.StatusBadRequest, errors.New("invalid satellite event params")
			}
			if err := json.Unmarshal(raw, &ev); err != nil {
				return true, nil, http.StatusBadRequest, errors.New("invalid satellite event payload")
			}
		}
		if ev.Control == "" && req.Target != "" {
			ev.Control = req.Target
		}
		if ev.ArmToken == "" {
			ev.ArmToken = req.ArmToken
		}
		macroID := strings.TrimSpace(ev.MacroID)
		armTok := ev.ArmToken
		var macroRes any
		if macroID != "" {
			if s.OnCommand == nil {
				return true, nil, http.StatusServiceUnavailable, errors.New("macro execution unavailable")
			}
			res, code, err := s.OnCommand(ctx, dev, CommandRequest{
				ID:       req.ID,
				Action:   "macro.exec",
				Target:   macroID,
				ArmToken: armTok,
			})
			if err != nil {
				return true, nil, code, err
			}
			macroRes = res
		}
		snap := s.satellites.RecordEvent(dev.Device.ID, dev.Device.Name, ev)
		if s.hub != nil {
			s.hub.Publish(Envelope{Type: "satellite.updated", Payload: snap}, domain.ScopeHUDView)
		}
		return true, map[string]any{"node": snap, "macroResult": macroRes}, http.StatusOK, nil

	default:
		return false, nil, 0, nil
	}
}

func (s *Server) handleSatellitesList(w http.ResponseWriter, _ *http.Request) {
	if s.satellites == nil {
		WriteJSON(w, http.StatusOK, map[string]any{"satellites": []domain.SatelliteNodeSnapshot{}})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"satellites": s.satellites.List()})
}

func (s *Server) handleSatelliteReport(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	var rep domain.SatelliteReport
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&rep); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid satellite report JSON")
		return
	}
	snap := s.satellites.UpsertReport(dc.Device.ID, dc.Device.Name, rep)
	if s.hub != nil {
		s.hub.Publish(Envelope{Type: "satellite.updated", Payload: snap}, domain.ScopeHUDView)
	}
	WriteJSON(w, http.StatusOK, snap)
}

func (s *Server) handleSatelliteEvent(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	var ev domain.SatelliteEvent
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&ev); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid satellite event JSON")
		return
	}
	if ev.ArmToken == "" {
		ev.ArmToken = r.Header.Get("X-Cyberdeck-Arm-Token")
	}
	params := map[string]any{
		"kind":     ev.Kind,
		"control":  ev.Control,
		"value":    ev.Value,
		"macroId":  ev.MacroID,
		"armToken": ev.ArmToken,
	}
	_, res, code, err := s.handleSatelliteCommand(r.Context(), dc, CommandRequest{
		Action:   "satellite.event",
		Target:   ev.Control,
		Params:   params,
		ArmToken: ev.ArmToken,
	})
	if err != nil {
		if code == 0 {
			code = http.StatusBadRequest
		}
		WriteError(w, code, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, res)
}
