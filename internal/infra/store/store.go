// Package store provides the authoritative persistence layer for Cyberdeck
// host state.
//
// Every mutation follows the project persistence invariant: validate the
// requested change, update the in-memory domain model, write the state file
// atomically (temp file + fsync + rename), refresh the runtime cache, and
// broadcast the resulting delta to subscribers.
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/fsutil"
)

const (
	// configFileName holds the host configuration document.
	configFileName = "cyberdeck.json"
	// deckFileName holds the deck document.
	deckFileName = "deck.json"
	// pairingFileName holds the pinned device map.
	pairingFileName = "pairing.json"
	// backupsDirName is the directory holding backup snapshots.
	backupsDirName = "backups"

	// MaxBackups is the default number of backup snapshots retained by a
	// store opened with Open. SetRetainedBackups overrides it per store.
	MaxBackups = 5
)

// Config is the minimal host configuration persisted in cyberdeck.json.
type Config struct {
	DeckName   string `json:"deck_name"`
	SafeMode   bool   `json:"safe_mode"`
	PublicBind string `json:"public_bind"`
	AdminBind  string `json:"admin_bind"`
}

// DefaultConfig returns the configuration used when no config file exists.
func DefaultConfig() Config {
	return Config{
		DeckName:   "Cyberdeck",
		SafeMode:   false,
		PublicBind: "0.0.0.0:8443",
		AdminBind:  "127.0.0.1:8444",
	}
}

// DeltaKind identifies the state document that changed.
type DeltaKind string

const (
	// DeltaConfig marks a configuration change.
	DeltaConfig DeltaKind = "config"
	// DeltaDeck marks a deck change.
	DeltaDeck DeltaKind = "deck"
	// DeltaDevices marks a change to the pinned device map.
	DeltaDevices DeltaKind = "devices"
	// DeltaFeedback marks a widget feedback delta (transient UI event).
	DeltaFeedback DeltaKind = "feedback"
)

// Delta describes a persisted state change.
type Delta struct {
	// Kind identifies the changed state document.
	Kind DeltaKind
	// DeviceID is set for single-device changes.
	DeviceID string
	// PageID is set for page-scoped deltas (e.g., feedback events).
	PageID string
	// Payload carries additional delta data (e.g., widget feedback).
	Payload map[string]any
}

// EmitDelta broadcasts a delta to all subscribers.
func (s *Store) EmitDelta(d Delta) {
	s.broadcast(d)
}

// Store is the authoritative state holder for a Cyberdeck host.
type Store struct {
	// mu guards the cached state and the subscriber set.
	mu sync.RWMutex
	// mutMu serializes whole mutation sequences so that state writes and
	// the resulting delta broadcasts keep their order.
	mutMu      sync.Mutex
	dir        string
	config     Config
	deck       domain.Deck
	devices    map[string]domain.Device
	maxBackups int

	subscribers    map[uint64]func(Delta)
	nextSubscriber uint64
}

// DefaultDir returns the default state directory: $XDG_CONFIG_HOME/cyberdeck
// when XDG_CONFIG_HOME is set, otherwise ~/.config/cyberdeck.
func DefaultDir() (string, error) {
	if base := os.Getenv("XDG_CONFIG_HOME"); base != "" {
		return filepath.Join(base, "cyberdeck"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("store: resolve user home directory: %w", err)
	}
	return filepath.Join(home, ".config", "cyberdeck"), nil
}

// Open prepares dir and loads the persisted state, creating default state
// files when they are absent.
func Open(dir string) (*Store, error) {
	if dir == "" {
		resolved, err := DefaultDir()
		if err != nil {
			return nil, err
		}
		dir = resolved
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("store: create state directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("store: secure state directory: %w", err)
	}
	if err := removeStaleTempFiles(dir); err != nil {
		return nil, err
	}

	s := &Store{
		dir:        dir,
		devices:    map[string]domain.Device{},
		maxBackups: MaxBackups,
	}

	config, err := s.loadConfig()
	if err != nil {
		return nil, err
	}
	deck, err := s.loadDeck()
	if err != nil {
		return nil, err
	}
	devices, err := s.loadDevices()
	if err != nil {
		return nil, err
	}

	s.config = config
	s.deck = deck
	s.devices = devices
	return s, nil
}

// Dir returns the state directory backing the store.
func (s *Store) Dir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dir
}

// Config returns a copy of the current configuration.
func (s *Store) Config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config
}

// UpdateConfig applies fn to a copy of the configuration. The change is
// validated and persisted atomically before the runtime cache is refreshed
// and the resulting delta is broadcast to subscribers.
func (s *Store) UpdateConfig(fn func(*Config) error) error {
	if fn == nil {
		return errors.New("store: update config callback is nil")
	}

	s.mutMu.Lock()
	defer s.mutMu.Unlock()

	s.mu.RLock()
	next := s.config
	s.mu.RUnlock()

	if err := fn(&next); err != nil {
		return fmt.Errorf("store: update config: %w", err)
	}
	if err := validateConfig(next); err != nil {
		return err
	}
	if err := s.writeConfig(next); err != nil {
		return err
	}

	s.mu.Lock()
	s.config = next
	s.mu.Unlock()

	s.broadcast(Delta{Kind: DeltaConfig})
	return nil
}

// Deck returns a deep copy of the current deck.
func (s *Store) Deck() domain.Deck {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneDeck(s.deck)
}

// UpdateDeck applies fn to a copy of the deck. The change is validated and
// persisted atomically before the runtime cache is refreshed and the
// resulting delta is broadcast to subscribers.
func (s *Store) UpdateDeck(fn func(*domain.Deck) error) error {
	if fn == nil {
		return errors.New("store: update deck callback is nil")
	}

	s.mutMu.Lock()
	defer s.mutMu.Unlock()

	s.mu.RLock()
	next := cloneDeck(s.deck)
	s.mu.RUnlock()

	if err := fn(&next); err != nil {
		return fmt.Errorf("store: update deck: %w", err)
	}
	if err := s.writeDeck(next); err != nil {
		return err
	}

	s.mu.Lock()
	s.deck = next
	s.mu.Unlock()

	s.broadcast(Delta{Kind: DeltaDeck})
	return nil
}

// Devices returns the pinned devices sorted by device ID.
func (s *Store) Devices() []domain.Device {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]domain.Device, 0, len(s.devices))
	for _, device := range s.devices {
		out = append(out, cloneDevice(device))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}

// Device returns the pinned device with the given ID.
func (s *Store) Device(id string) (domain.Device, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	device, ok := s.devices[id]
	if !ok {
		return domain.Device{}, false
	}
	return cloneDevice(device), true
}

// UpsertDevice pins or updates a device and persists the pairing map.
func (s *Store) UpsertDevice(d domain.Device) error {
	if strings.TrimSpace(d.DeviceID) == "" {
		return errors.New("store: device id must not be empty")
	}

	s.mutMu.Lock()
	defer s.mutMu.Unlock()

	s.mu.RLock()
	next := cloneDevices(s.devices)
	s.mu.RUnlock()

	next[d.DeviceID] = cloneDevice(d)
	if err := s.writeDevices(next); err != nil {
		return err
	}

	s.mu.Lock()
	s.devices = next
	s.mu.Unlock()

	s.broadcast(Delta{Kind: DeltaDevices, DeviceID: d.DeviceID})
	return nil
}

// RevokeDevice marks a pinned device as revoked at the given time.
func (s *Store) RevokeDevice(deviceID string, at time.Time) error {
	s.mutMu.Lock()
	defer s.mutMu.Unlock()

	s.mu.RLock()
	current, ok := s.devices[deviceID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("store: unknown device %q", deviceID)
	}

	next := cloneDevices(s.devices)
	revoked := cloneDevice(current)
	revokedAt := at
	revoked.RevokedAt = &revokedAt
	next[deviceID] = revoked
	if err := s.writeDevices(next); err != nil {
		return err
	}

	s.mu.Lock()
	s.devices = next
	s.mu.Unlock()

	s.broadcast(Delta{Kind: DeltaDevices, DeviceID: deviceID})
	return nil
}

// Subscribe registers fn to receive delta events for mutations that happen
// after the call. The returned function removes the subscription.
//
// Callbacks run synchronously on the goroutine performing the mutation and
// must not call the mutating methods of the store.
func (s *Store) Subscribe(fn func(Delta)) func() {
	if fn == nil {
		return func() {}
	}

	s.mu.Lock()
	s.nextSubscriber++
	id := s.nextSubscriber
	if s.subscribers == nil {
		s.subscribers = make(map[uint64]func(Delta))
	}
	s.subscribers[id] = fn
	s.mu.Unlock()

	return func() {
		s.mu.Lock()
		delete(s.subscribers, id)
		s.mu.Unlock()
	}
}

// broadcast delivers a delta to every current subscriber. Subscribers run
// without the store lock held so they may read store state.
func (s *Store) broadcast(delta Delta) {
	s.mu.RLock()
	listeners := make([]func(Delta), 0, len(s.subscribers))
	for _, fn := range s.subscribers {
		listeners = append(listeners, fn)
	}
	s.mu.RUnlock()

	for _, fn := range listeners {
		fn(delta)
	}
}

// SubscriberCount returns the number of active subscribers for testing purposes.
func (s *Store) SubscriberCount() int {
	s.mu.RLock()
	count := len(s.subscribers)
	s.mu.RUnlock()
	return count
}

// reload refreshes the runtime cache from the persisted state files.
func (s *Store) reload() error {
	config, err := s.loadConfig()
	if err != nil {
		return err
	}
	deck, err := s.loadDeck()
	if err != nil {
		return err
	}
	devices, err := s.loadDevices()
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.config = config
	s.deck = deck
	s.devices = devices
	s.mu.Unlock()
	return nil
}

func validateConfig(cfg Config) error {
	if cfg.PublicBind != "" {
		if _, _, err := net.SplitHostPort(cfg.PublicBind); err != nil {
			return fmt.Errorf("store: invalid public bind address %q: %w", cfg.PublicBind, err)
		}
	}
	if cfg.AdminBind != "" {
		if _, _, err := net.SplitHostPort(cfg.AdminBind); err != nil {
			return fmt.Errorf("store: invalid admin bind address %q: %w", cfg.AdminBind, err)
		}
	}
	return nil
}

func (s *Store) loadConfig() (Config, error) {
	path := filepath.Join(s.dir, configFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return Config{}, fmt.Errorf("store: read config file: %w", err)
		}
		config := DefaultConfig()
		if err := s.writeConfig(config); err != nil {
			return Config{}, err
		}
		return config, nil
	}

	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return Config{}, fmt.Errorf("store: decode config file: %w", err)
	}
	return config, nil
}

func (s *Store) loadDeck() (domain.Deck, error) {
	path := filepath.Join(s.dir, deckFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return domain.Deck{}, fmt.Errorf("store: read deck file: %w", err)
		}
		deck := domain.Deck{}
		if err := s.writeDeck(deck); err != nil {
			return domain.Deck{}, err
		}
		return deck, nil
	}

	var deck domain.Deck
	if err := json.Unmarshal(data, &deck); err != nil {
		return domain.Deck{}, fmt.Errorf("store: decode deck file: %w", err)
	}
	return deck, nil
}

func (s *Store) loadDevices() (map[string]domain.Device, error) {
	path := filepath.Join(s.dir, pairingFileName)
	if err := fsutil.EnsurePrivateFile(path); err != nil {
		return nil, fmt.Errorf("store: secure pairing file: %w", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("store: read pairing file: %w", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		devices := map[string]domain.Device{}
		if err := s.writeDevices(devices); err != nil {
			return nil, err
		}
		return devices, nil
	}

	var devices map[string]domain.Device
	if err := json.Unmarshal(data, &devices); err != nil {
		return nil, fmt.Errorf("store: decode pairing file: %w", err)
	}
	if devices == nil {
		devices = map[string]domain.Device{}
	}
	return devices, nil
}

func (s *Store) writeConfig(config Config) error {
	data, err := marshalJSON(config)
	if err != nil {
		return fmt.Errorf("store: encode config: %w", err)
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(s.dir, configFileName), data, 0o600); err != nil {
		return fmt.Errorf("store: persist config: %w", err)
	}
	return nil
}

func (s *Store) writeDeck(deck domain.Deck) error {
	data, err := marshalJSON(deck)
	if err != nil {
		return fmt.Errorf("store: encode deck: %w", err)
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(s.dir, deckFileName), data, 0o600); err != nil {
		return fmt.Errorf("store: persist deck: %w", err)
	}
	return nil
}

func (s *Store) writeDevices(devices map[string]domain.Device) error {
	data, err := marshalJSON(devices)
	if err != nil {
		return fmt.Errorf("store: encode pairing map: %w", err)
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(s.dir, pairingFileName), data, 0o600); err != nil {
		return fmt.Errorf("store: persist pairing map: %w", err)
	}
	return nil
}

func marshalJSON(value any) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// removeStaleTempFiles deletes temporary files left behind by crashed writes.
// The names follow the ".*.tmp-*" pattern produced by fsutil.WriteFileAtomic.
func removeStaleTempFiles(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("store: read state directory: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		matched, err := filepath.Match(".*.tmp-*", name)
		if err != nil {
			return fmt.Errorf("store: match temporary file name %s: %w", name, err)
		}
		if !matched {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("store: remove stale temporary file %s: %w", name, err)
		}
	}
	return nil
}

func cloneDeck(deck domain.Deck) domain.Deck {
	out := deck
	if deck.Pages != nil {
		out.Pages = make([]domain.Page, len(deck.Pages))
		for i, page := range deck.Pages {
			out.Pages[i] = clonePage(page)
		}
	}
	if deck.Collections != nil {
		out.Collections = make([]domain.Collection, len(deck.Collections))
		for i, collection := range deck.Collections {
			out.Collections[i] = collection
			if collection.PageIDs != nil {
				out.Collections[i].PageIDs = append([]string(nil), collection.PageIDs...)
			}
		}
	}
	return out
}

func clonePage(page domain.Page) domain.Page {
	out := page
	if page.Widgets != nil {
		out.Widgets = make([]domain.MultiSpanWidget, len(page.Widgets))
		for i, widget := range page.Widgets {
			out.Widgets[i] = cloneWidget(widget)
		}
	}
	return out
}

func cloneWidget(widget domain.MultiSpanWidget) domain.MultiSpanWidget {
	out := widget
	if widget.LocalVars != nil {
		out.LocalVars = cloneAnyMap(widget.LocalVars)
	}
	if widget.FeedbackBindings != nil {
		out.FeedbackBindings = make([]domain.Feedback, len(widget.FeedbackBindings))
		for i, binding := range widget.FeedbackBindings {
			out.FeedbackBindings[i] = binding
			if binding.Style != nil {
				style := make(map[string]string, len(binding.Style))
				for name, value := range binding.Style {
					style[name] = value
				}
				out.FeedbackBindings[i].Style = style
			}
		}
	}
	if widget.Triggers != nil {
		out.Triggers = make([]domain.Trigger, len(widget.Triggers))
		for i, trigger := range widget.Triggers {
			out.Triggers[i] = trigger
			if trigger.Params != nil {
				out.Triggers[i].Params = cloneAnyMap(trigger.Params)
			}
		}
	}
	if widget.Actions != nil {
		out.Actions = make([]domain.WidgetAction, len(widget.Actions))
		for i, action := range widget.Actions {
			out.Actions[i] = action
			if action.Params != nil {
				out.Actions[i].Params = cloneAnyMap(action.Params)
			}
		}
	}
	return out
}

func cloneAnyMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneAnyValue(v)
	}
	return out
}

func cloneAnyValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneAnyMap(val)
	case []any:
		copied := make([]any, len(val))
		for i, item := range val {
			copied[i] = cloneAnyValue(item)
		}
		return copied
	default:
		return val
	}
}

func cloneDevices(devices map[string]domain.Device) map[string]domain.Device {
	out := make(map[string]domain.Device, len(devices))
	for id, device := range devices {
		out[id] = cloneDevice(device)
	}
	return out
}

func cloneDevice(device domain.Device) domain.Device {
	out := device
	if device.GrantedScopes != nil {
		out.GrantedScopes = append([]domain.Scope(nil), device.GrantedScopes...)
	}
	if device.RevokedAt != nil {
		revokedAt := *device.RevokedAt
		out.RevokedAt = &revokedAt
	}
	return out
}
