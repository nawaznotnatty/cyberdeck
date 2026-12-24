package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/integrations/mqtt"
	"github.com/nawaznotnatty/cyberdeck/internal/integrations/obs"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

// OBSInputState represents a named OBS audio input's mute status for the frontend UI.
type OBSInputState struct {
	Name  string `json:"name"`
	Muted bool   `json:"muted"`
}

// OBSStateSnapshot aligns OBS WebSocket v5 client state with the frontend OBSStateSnapshot contract.
type OBSStateSnapshot struct {
	Connected          bool            `json:"connected"`
	URL                string          `json:"url,omitempty"`
	CurrentScene       string          `json:"currentScene"`
	Scenes             []string        `json:"scenes,omitempty"`
	Streaming          bool            `json:"streaming"`
	Recording          bool            `json:"recording"`
	ReplayBufferActive bool            `json:"replayBufferActive,omitempty"`
	MutedInputs        map[string]bool `json:"mutedInputs,omitempty"`
	Inputs             []OBSInputState `json:"inputs,omitempty"`
	Error              string          `json:"error,omitempty"`
	UpdatedAt          time.Time       `json:"updatedAt,omitempty"`
}

// MQTTStateSnapshot aligns LAN-only MQTT v3.1.1 client state with the frontend MQTTStateSnapshot contract.
type MQTTStateSnapshot struct {
	Connected bool      `json:"connected"`
	Broker    string    `json:"broker,omitempty"`
	ClientID  string    `json:"clientId,omitempty"`
	LastScene string    `json:"lastScene,omitempty"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}

func obsSnapshotFromClient(s obs.StateSnapshot) OBSStateSnapshot {
	out := OBSStateSnapshot{
		Connected:    s.Connected,
		URL:          s.URL,
		CurrentScene: s.CurrentScene,
		Scenes:       append([]string(nil), s.Scenes...),
		Streaming:    s.Streaming,
		Recording:    s.Recording,
		Error:        s.LastError,
		UpdatedAt:    s.UpdatedAt,
	}
	if len(s.MutedInputs) > 0 {
		out.MutedInputs = make(map[string]bool, len(s.MutedInputs))
		names := make([]string, 0, len(s.MutedInputs))
		for k, v := range s.MutedInputs {
			out.MutedInputs[k] = v
			names = append(names, k)
		}
		sort.Strings(names)
		out.Inputs = make([]OBSInputState, 0, len(names))
		for _, n := range names {
			out.Inputs = append(out.Inputs, OBSInputState{Name: n, Muted: out.MutedInputs[n]})
		}
	}
	return out
}

func mqttSnapshotFromClient(s mqtt.StateSnapshot, lastScene string) MQTTStateSnapshot {
	return MQTTStateSnapshot{
		Connected: s.Connected,
		Broker:    s.Broker,
		ClientID:  s.ClientID,
		LastScene: lastScene,
		Error:     s.LastError,
		UpdatedAt: s.UpdatedAt,
	}
}

func cloneOBSSnapshot(s OBSStateSnapshot) OBSStateSnapshot {
	s.Scenes = append([]string(nil), s.Scenes...)
	s.Inputs = append([]OBSInputState(nil), s.Inputs...)
	if s.MutedInputs != nil {
		cp := make(map[string]bool, len(s.MutedInputs))
		for k, v := range s.MutedInputs {
			cp[k] = v
		}
		s.MutedInputs = cp
	}
	return s
}

// OBSState returns a thread-safe snapshot of the active OBS state.
func (e *Engine) OBSState() OBSStateSnapshot {
	e.mu.RLock()
	client := e.obsClient
	cached := cloneOBSSnapshot(e.obsState)
	e.mu.RUnlock()
	if client != nil {
		snap := obsSnapshotFromClient(client.State())
		if snap.Connected || snap.Error != "" {
			return snap
		}
	}
	return cached
}

// MQTTState returns a thread-safe snapshot of the active MQTT bridge state.
func (e *Engine) MQTTState() MQTTStateSnapshot {
	e.mu.RLock()
	client := e.mqttClient
	cached := e.mqttState
	e.mu.RUnlock()
	if client != nil {
		snap := mqttSnapshotFromClient(client.State(), cached.LastScene)
		if snap.Connected || snap.Error != "" {
			return snap
		}
	}
	return cached
}

// SyncIntegrations reconciles OBS WebSocket v5 and LAN-only MQTT clients against Deck.Integrations
// using escrowed passwords, reconnecting when config changes and tearing down when disabled.
func (e *Engine) SyncIntegrations(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	deck := e.GetDeck()
	e.mu.RLock()
	esc := e.escrow
	e.mu.RUnlock()

	var obsCfg *domain.OBSConfig
	var mqttCfg *domain.MQTTConfig
	if deck.Integrations != nil {
		obsCfg = deck.Integrations.OBS
		mqttCfg = deck.Integrations.MQTT
	}
	e.syncOBS(ctx, obsCfg, esc)
	e.syncMQTT(ctx, mqttCfg, esc)
}

func (e *Engine) syncOBS(ctx context.Context, cfg *domain.OBSConfig, esc interface{ GetSecret(string) (string, bool) }) {
	e.obsSyncMu.Lock()
	defer e.obsSyncMu.Unlock()

	if cfg == nil || !cfg.Enabled || strings.TrimSpace(cfg.URL) == "" {
		e.mu.Lock()
		old := e.obsClient
		e.obsClient = nil
		e.obsConnKey = ""
		e.obsGen++
		e.obsState = OBSStateSnapshot{MutedInputs: make(map[string]bool)}
		snap := cloneOBSSnapshot(e.obsState)
		e.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		if e.hub != nil {
			e.hub.Publish(transport.Envelope{Type: "obs.updated", Payload: snap}, domain.ScopeHUDView)
		}
		e.RecomputeTally()
		return
	}

	pw := ""
	if esc != nil {
		pw, _ = esc.GetSecret("obs_password")
	}
	key := strings.TrimSpace(cfg.URL) + "\x00" + pw

	e.mu.Lock()
	curClient := e.obsClient
	curKey := e.obsConnKey
	e.mu.Unlock()

	if curClient != nil && curKey == key && curClient.State().Connected {
		return
	}
	if curClient != nil && curKey == key && !cfg.AutoReconnect && curClient.State().LastError != "" {
		return
	}

	e.mu.Lock()
	e.obsGen++
	gen := e.obsGen
	e.mu.Unlock()

	var client *obs.Client
	client = obs.NewClient(obs.ClientConfig{
		URL:      strings.TrimSpace(cfg.URL),
		Password: pw,
		OnEvent: func(_ obs.Event, s obs.StateSnapshot) {
			snap := obsSnapshotFromClient(s)
			e.mu.Lock()
			if e.obsGen != gen || e.obsClient != client {
				e.mu.Unlock()
				return
			}
			e.obsState = cloneOBSSnapshot(snap)
			e.mu.Unlock()
			if e.hub != nil {
				e.hub.Publish(transport.Envelope{Type: "obs.updated", Payload: snap}, domain.ScopeHUDView)
			}
			e.RecomputeTally()
		},
	})

	err := client.Connect(ctx)
	snap := obsSnapshotFromClient(client.State())
	if err != nil {
		snap.Error = err.Error()
		_ = client.Close()
		client = nil
	}

	e.mu.Lock()
	old := e.obsClient
	if e.obsGen != gen {
		e.mu.Unlock()
		if client != nil {
			_ = client.Close()
		}
		return
	}
	e.obsClient = client
	e.obsConnKey = key
	e.obsState = cloneOBSSnapshot(snap)
	e.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "obs.updated", Payload: snap}, domain.ScopeHUDView)
	}
	e.RecomputeTally()
}

func (e *Engine) syncMQTT(ctx context.Context, cfg *domain.MQTTConfig, esc interface{ GetSecret(string) (string, bool) }) {
	e.mqttSyncMu.Lock()
	defer e.mqttSyncMu.Unlock()

	if cfg == nil || !cfg.Enabled || strings.TrimSpace(cfg.Broker) == "" {
		e.mu.Lock()
		old := e.mqttClient
		e.mqttClient = nil
		e.mqttConnKey = ""
		e.mqttGen++
		e.mqttState = MQTTStateSnapshot{}
		snap := e.mqttState
		e.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		if e.hub != nil {
			e.hub.Publish(transport.Envelope{Type: "mqtt.updated", Payload: snap}, domain.ScopeHUDView)
		}
		return
	}

	pw := ""
	if esc != nil {
		pw, _ = esc.GetSecret("mqtt_password")
	}
	key := strings.Join([]string{
		strings.TrimSpace(cfg.Broker),
		strings.TrimSpace(cfg.ClientID),
		strings.TrimSpace(cfg.Username),
		pw,
	}, "\x00")

	e.mu.Lock()
	curClient := e.mqttClient
	curKey := e.mqttConnKey
	lastScene := e.mqttState.LastScene
	e.mu.Unlock()

	if curClient != nil && curKey == key && curClient.State().Connected {
		return
	}

	e.mu.Lock()
	e.mqttGen++
	gen := e.mqttGen
	e.mu.Unlock()

	client := mqtt.NewClient(mqtt.ClientConfig{
		Broker:   strings.TrimSpace(cfg.Broker),
		ClientID: strings.TrimSpace(cfg.ClientID),
		Username: strings.TrimSpace(cfg.Username),
		Password: pw,
	})

	err := client.Connect(ctx)
	snap := mqttSnapshotFromClient(client.State(), lastScene)
	if err != nil {
		snap.Error = err.Error()
		_ = client.Close()
		client = nil
	}

	e.mu.Lock()
	old := e.mqttClient
	if e.mqttGen != gen {
		e.mu.Unlock()
		if client != nil {
			_ = client.Close()
		}
		return
	}
	e.mqttClient = client
	e.mqttConnKey = key
	e.mqttState = snap
	e.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "mqtt.updated", Payload: snap}, domain.ScopeHUDView)
	}
}

// CloseIntegrations cleanly closes active OBS and MQTT clients.
func (e *Engine) CloseIntegrations() {
	e.obsSyncMu.Lock()
	e.mu.Lock()
	obsCli := e.obsClient
	e.obsClient = nil
	e.obsConnKey = ""
	e.obsGen++
	e.obsState.Connected = false
	e.mu.Unlock()
	if obsCli != nil {
		_ = obsCli.Close()
	}
	e.obsSyncMu.Unlock()

	e.mqttSyncMu.Lock()
	e.mu.Lock()
	mqttCli := e.mqttClient
	e.mqttClient = nil
	e.mqttConnKey = ""
	e.mqttGen++
	e.mqttState.Connected = false
	e.mu.Unlock()
	if mqttCli != nil {
		_ = mqttCli.Close()
	}
	e.mqttSyncMu.Unlock()
}

// ExecOBSCommand dispatches an OBS WebSocket v5 command and returns the updated OBSStateSnapshot.
func (e *Engine) ExecOBSCommand(ctx context.Context, target string, params map[string]any) (OBSStateSnapshot, int, error) {
	e.mu.RLock()
	client := e.obsClient
	e.mu.RUnlock()

	if client == nil || !client.State().Connected {
		deck := e.GetDeck()
		if deck.Integrations != nil && deck.Integrations.OBS != nil && deck.Integrations.OBS.Enabled {
			e.SyncIntegrations(ctx)
			e.mu.RLock()
			client = e.obsClient
			e.mu.RUnlock()
		}
	}
	if client == nil || !client.State().Connected {
		return e.OBSState(), http.StatusServiceUnavailable, errors.New("obs not connected")
	}

	var cmdErr error
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "scene":
		scene, _ := params["scene"].(string)
		if strings.TrimSpace(scene) == "" {
			scene, _ = params["sceneName"].(string)
		}
		if strings.TrimSpace(scene) == "" {
			return e.OBSState(), http.StatusBadRequest, errors.New("obs scene name is required")
		}
		cmdErr = client.SwitchScene(ctx, scene)
	case "stream.toggle":
		cmdErr = client.ToggleStream(ctx)
	case "record.toggle":
		cmdErr = client.ToggleRecord(ctx)
	case "replay.save":
		cmdErr = client.SaveReplayBuffer(ctx)
	case "input.mute":
		input, _ := params["input"].(string)
		if strings.TrimSpace(input) == "" {
			input, _ = params["inputName"].(string)
		}
		muted, _ := params["muted"].(bool)
		if strings.TrimSpace(input) == "" {
			return e.OBSState(), http.StatusBadRequest, errors.New("obs input name is required")
		}
		cmdErr = client.SetInputMute(ctx, input, muted)
	default:
		return e.OBSState(), http.StatusBadRequest, fmt.Errorf("unknown obs command %q", target)
	}

	snap := obsSnapshotFromClient(client.State())
	if cmdErr != nil {
		snap.Error = cmdErr.Error()
		e.mu.Lock()
		e.obsState = cloneOBSSnapshot(snap)
		e.mu.Unlock()
		return snap, http.StatusBadGateway, cmdErr
	}

	e.mu.Lock()
	e.obsState = cloneOBSSnapshot(snap)
	e.mu.Unlock()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "obs.updated", Payload: snap}, domain.ScopeHUDView)
	}
	e.RecomputeTally()
	return snap, http.StatusOK, nil
}

// ExecMQTTScene publishes an allowlisted MQTT scene configured in Deck.Integrations.MQTT.Scenes.
func (e *Engine) ExecMQTTScene(ctx context.Context, sceneID string) (MQTTStateSnapshot, int, error) {
	deck := e.GetDeck()
	var scene *domain.MQTTScene
	if deck.Integrations != nil && deck.Integrations.MQTT != nil {
		for i := range deck.Integrations.MQTT.Scenes {
			if deck.Integrations.MQTT.Scenes[i].ID == sceneID {
				cp := deck.Integrations.MQTT.Scenes[i]
				scene = &cp
				break
			}
		}
	}
	if scene == nil {
		return e.MQTTState(), http.StatusNotFound, fmt.Errorf("mqtt scene %q not found", sceneID)
	}

	e.mu.RLock()
	client := e.mqttClient
	e.mu.RUnlock()

	if client == nil || !client.State().Connected {
		if deck.Integrations != nil && deck.Integrations.MQTT != nil && deck.Integrations.MQTT.Enabled {
			e.SyncIntegrations(ctx)
			e.mu.RLock()
			client = e.mqttClient
			e.mu.RUnlock()
		}
	}
	if client == nil || !client.State().Connected {
		return e.MQTTState(), http.StatusServiceUnavailable, errors.New("mqtt broker not connected")
	}

	topic := scene.Topic
	if prefix := strings.TrimRight(strings.TrimSpace(deck.Integrations.MQTT.TopicPrefix), "/"); prefix != "" {
		if !strings.HasPrefix(topic, "/") && topic != prefix && !strings.HasPrefix(topic, prefix+"/") {
			topic = prefix + "/" + strings.TrimLeft(topic, "/")
		}
	}

	if err := client.Publish(ctx, topic, []byte(scene.Payload), scene.QoS, false); err != nil {
		snap := mqttSnapshotFromClient(client.State(), e.MQTTState().LastScene)
		snap.Error = err.Error()
		e.mu.Lock()
		e.mqttState = snap
		e.mu.Unlock()
		return snap, http.StatusBadGateway, err
	}

	snap := mqttSnapshotFromClient(client.State(), scene.ID)
	e.mu.Lock()
	e.mqttState = snap
	e.mu.Unlock()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "mqtt.updated", Payload: snap}, domain.ScopeHUDView)
	}
	return snap, http.StatusOK, nil
}
