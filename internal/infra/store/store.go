package store

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

// ExportBundle is the portable JSON format used for backups and export/import.
type ExportBundle struct {
	Version    int                   `json:"version"`
	ExportedAt time.Time             `json:"exportedAt"`
	Deck       domain.Deck           `json:"deck"`
	Devices    []domain.PairedDevice `json:"devices"`
	Notes      []domain.NoteEntry    `json:"notes"`
}

// Store persists deck configuration, paired devices, and notes atomically with rolling backups.
type Store struct {
	mu           sync.RWMutex
	deckMu       sync.Mutex
	dir          string
	backupDir    string
	maxBackups   int
	deck         domain.Deck
	devices      map[string]domain.PairedDevice
	credIndex    map[string]string // SHA-256 credential hash -> device ID
	notes        []domain.NoteEntry
	onDeckUpdate func(domain.Deck)
}

// New opens or initializes stateDir with a zero-config default deck on first boot.
func New(stateDir string, maxBackups int) (*Store, error) {
	if maxBackups <= 0 {
		maxBackups = 10
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create state dir: %w", err)
	}
	backupDir := filepath.Join(stateDir, "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return nil, fmt.Errorf("create backup dir: %w", err)
	}
	s := &Store{
		dir:        stateDir,
		backupDir:  backupDir,
		maxBackups: maxBackups,
		devices:    make(map[string]domain.PairedDevice),
		credIndex:  make(map[string]string),
	}
	if err := s.loadDeck(); err != nil {
		return nil, err
	}
	if err := s.loadDevices(); err != nil {
		return nil, err
	}
	if err := s.loadNotes(); err != nil {
		return nil, err
	}
	return s, nil
}

// SetDeckUpdateHook registers a listener invoked after atomic deck persistence succeeds.
func (s *Store) SetDeckUpdateHook(fn func(domain.Deck)) {
	s.mu.Lock()
	s.onDeckUpdate = fn
	s.mu.Unlock()
}

// Dir returns the store root directory.
func (s *Store) Dir() string {
	return s.dir
}

// GetDeck returns a deep copy of the cached authoritative deck.
func (s *Store) GetDeck() domain.Deck {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneDeck(s.deck)
}

// SaveDeck executes: validate -> write temp file -> fsync -> atomic rename -> update cache -> publish delta.
func (s *Store) SaveDeck(deck domain.Deck) error {
	s.deckMu.Lock()
	saved, hook, err := s.saveDeckLocked(deck)
	s.deckMu.Unlock()
	if err != nil {
		return err
	}
	if hook != nil {
		hook(saved)
	}
	return nil
}

// UpdateDeck serializes read-modify-validate-atomic-save operations on the authoritative deck.
func (s *Store) UpdateDeck(fn func(*domain.Deck) error) (domain.Deck, error) {
	if fn == nil {
		return domain.Deck{}, errors.New("deck update callback is nil")
	}
	return s.UpdateDeckWithPrecheck(nil, fn)
}

// UpdateDeckWithPrecheck holds deckMu across reading the current deck, running precheck,
// applying fn, and atomically saving the deck, then invokes the update hook after unlocking.
func (s *Store) UpdateDeckWithPrecheck(precheck func(domain.Deck) error, fn func(*domain.Deck) error) (domain.Deck, error) {
	s.deckMu.Lock()
	cur := s.GetDeck()
	if precheck != nil {
		if err := precheck(cloneDeck(cur)); err != nil {
			s.deckMu.Unlock()
			return domain.Deck{}, err
		}
	}
	if fn != nil {
		if err := fn(&cur); err != nil {
			s.deckMu.Unlock()
			return domain.Deck{}, err
		}
	}
	saved, hook, err := s.saveDeckLocked(cur)
	s.deckMu.Unlock()
	if err != nil {
		return domain.Deck{}, err
	}
	if hook != nil {
		hook(cloneDeck(saved))
	}
	return saved, nil
}

func (s *Store) saveDeckLocked(deck domain.Deck) (domain.Deck, func(domain.Deck), error) {
	if err := deck.Validate(); err != nil {
		return domain.Deck{}, nil, fmt.Errorf("validate deck: %w", err)
	}
	deck.UpdatedAt = time.Now().UTC()
	if deck.Version <= 0 {
		deck.Version = 1
	}
	raw, err := json.MarshalIndent(deck, "", "  ")
	if err != nil {
		return domain.Deck{}, nil, fmt.Errorf("marshal deck: %w", err)
	}
	path := filepath.Join(s.dir, "deck.json")
	if err := WriteFileAtomic(path, raw, 0o600); err != nil {
		return domain.Deck{}, nil, fmt.Errorf("persist deck: %w", err)
	}
	saved := cloneDeck(deck)
	s.mu.Lock()
	s.deck = saved
	hook := s.onDeckUpdate
	s.mu.Unlock()
	return cloneDeck(saved), hook, nil
}

// ListDevices returns all paired devices (public view without credential hashes).
func (s *Store) ListDevices() []domain.PublicDevice {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.PublicDevice, 0, len(s.devices))
	for _, d := range s.devices {
		out = append(out, d.Public())
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].PairedAt.Before(out[j].PairedAt)
	})
	return out
}

// DeviceCount returns the count of non-revoked paired devices.
func (s *Store) DeviceCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, d := range s.devices {
		if !d.Revoked {
			n++
		}
	}
	return n
}

// mutateDevicesLocked clones, mutates, validates/marshals, and atomically persists devices.json while holding s.mu.
func (s *Store) mutateDevicesLocked(fn func(snapshot map[string]domain.PairedDevice) error) error {
	snapshot := make(map[string]domain.PairedDevice, len(s.devices)+1)
	for k, v := range s.devices {
		snapshot[k] = v
	}
	if err := fn(snapshot); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(s.dir, "devices.json"), raw, 0o600); err != nil {
		return err
	}
	s.devices = snapshot
	s.rebuildCredIndexLocked()
	return nil
}

func (s *Store) rebuildCredIndexLocked() {
	idx := make(map[string]string, len(s.devices))
	for id, d := range s.devices {
		if !d.Revoked && d.CredentialHash != "" {
			idx[d.CredentialHash] = id
		}
	}
	s.credIndex = idx
}

// UpsertDevice validates and atomically persists a paired device record.
func (s *Store) UpsertDevice(dev domain.PairedDevice) error {
	if strings.TrimSpace(dev.ID) == "" {
		return errors.New("device id is required")
	}
	scopes, err := domain.NormalizeScopes(dev.Scopes)
	if err != nil {
		return err
	}
	dev.Scopes = scopes

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mutateDevicesLocked(func(snapshot map[string]domain.PairedDevice) error {
		snapshot[dev.ID] = dev
		return nil
	})
}

// GetDevice fetches a device record by ID.
func (s *Store) GetDevice(id string) (domain.PairedDevice, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.devices[id]
	return d, ok
}

// AuthenticateCredential finds a non-revoked device matching rawToken using an indexed SHA-256 lookup
// verified with constant-time comparison.
func (s *Store) AuthenticateCredential(rawToken string) (domain.PairedDevice, bool) {
	if rawToken == "" {
		return domain.PairedDevice{}, false
	}
	want := security.HashToken(rawToken)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if devID, ok := s.credIndex[want]; ok {
		if d, exists := s.devices[devID]; exists && !d.Revoked && subtle.ConstantTimeCompare([]byte(want), []byte(d.CredentialHash)) == 1 {
			return d, true
		}
	}
	return domain.PairedDevice{}, false
}

// UpdateDeviceScopes replaces scopes for an existing device atomically.
func (s *Store) UpdateDeviceScopes(id string, scopes []domain.Scope) (domain.PublicDevice, error) {
	norm, err := domain.NormalizeScopes(scopes)
	if err != nil {
		return domain.PublicDevice{}, err
	}
	var updated domain.PublicDevice
	s.mu.Lock()
	err = s.mutateDevicesLocked(func(snapshot map[string]domain.PairedDevice) error {
		dev, ok := snapshot[id]
		if !ok {
			return errors.New("device not found")
		}
		if dev.Revoked {
			return errors.New("device is revoked")
		}
		dev.Scopes = norm
		snapshot[id] = dev
		updated = dev.Public()
		return nil
	})
	s.mu.Unlock()
	if err != nil {
		return domain.PublicDevice{}, err
	}
	return updated, nil
}

// RevokeDevice marks a device revoked and persists atomically.
func (s *Store) RevokeDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mutateDevicesLocked(func(snapshot map[string]domain.PairedDevice) error {
		dev, ok := snapshot[id]
		if !ok {
			return errors.New("device not found")
		}
		dev.Revoked = true
		dev.CredentialHash = ""
		snapshot[id] = dev
		return nil
	})
}

// ListNotes returns quick Markdown notes newest first.
func (s *Store) ListNotes() []domain.NoteEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.NoteEntry, len(s.notes))
	copy(out, s.notes)
	return out
}

// AddNote appends a bounded note entry atomically.
func (s *Store) AddNote(text string) (domain.NoteEntry, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return domain.NoteEntry{}, errors.New("note text is empty")
	}
	if len(text) > 4096 {
		text = truncateUTF8(text, 4096)
	}
	id, err := security.RandomHex(6)
	if err != nil {
		return domain.NoteEntry{}, err
	}
	entry := domain.NoteEntry{ID: id, Text: text, CreatedAt: time.Now().UTC()}
	s.mu.Lock()
	next := append([]domain.NoteEntry{entry}, s.notes...)
	if len(next) > 200 {
		next = next[:200]
	}
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		s.mu.Unlock()
		return domain.NoteEntry{}, err
	}
	if err := WriteFileAtomic(filepath.Join(s.dir, "notes.json"), raw, 0o600); err != nil {
		s.mu.Unlock()
		return domain.NoteEntry{}, err
	}
	s.notes = next
	s.mu.Unlock()
	return entry, nil
}

// Export serializes deck, devices, and notes as a portable backup bundle.
func (s *Store) Export() ([]byte, error) {
	s.mu.RLock()
	bundle := ExportBundle{
		Version:    1,
		ExportedAt: time.Now().UTC(),
		Deck:       cloneDeck(s.deck),
		Notes:      append([]domain.NoteEntry(nil), s.notes...),
	}
	for _, d := range s.devices {
		bundle.Devices = append(bundle.Devices, d)
	}
	s.mu.RUnlock()
	return json.MarshalIndent(bundle, "", "  ")
}

// Import validates all bundle sections completely before writing atomically.
func (s *Store) Import(data []byte) error {
	var bundle ExportBundle
	if err := json.Unmarshal(data, &bundle); err != nil {
		return fmt.Errorf("decode backup bundle: %w", err)
	}
	if err := bundle.Deck.Validate(); err != nil {
		return fmt.Errorf("invalid deck in bundle: %w", err)
	}
	if len(bundle.Notes) > 200 {
		return errors.New("backup bundle exceeds 200 notes limit")
	}
	for i := range bundle.Notes {
		if len(bundle.Notes[i].Text) > 4096 {
			bundle.Notes[i].Text = truncateUTF8(bundle.Notes[i].Text, 4096)
		}
	}
	devMap := make(map[string]domain.PairedDevice, len(bundle.Devices))
	for _, d := range bundle.Devices {
		if strings.TrimSpace(d.ID) == "" {
			continue
		}
		norm, err := domain.NormalizeScopes(d.Scopes)
		if err != nil {
			return fmt.Errorf("invalid device %q scopes in bundle: %w", d.ID, err)
		}
		d.Scopes = norm
		devMap[d.ID] = d
	}
	bundle.Deck.UpdatedAt = time.Now().UTC()
	if bundle.Deck.Version <= 0 {
		bundle.Deck.Version = 1
	}
	rawDeck, err := json.MarshalIndent(bundle.Deck, "", "  ")
	if err != nil {
		return err
	}
	rawDevs, err := json.MarshalIndent(devMap, "", "  ")
	if err != nil {
		return err
	}
	rawNotes, err := json.MarshalIndent(bundle.Notes, "", "  ")
	if err != nil {
		return err
	}
	deckPath := filepath.Join(s.dir, "deck.json")
	devPath := filepath.Join(s.dir, "devices.json")
	notesPath := filepath.Join(s.dir, "notes.json")

	type fileSnapshot struct {
		path    string
		data    []byte
		existed bool
	}
	readSnap := func(path string) (fileSnapshot, error) {
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return fileSnapshot{path: path, existed: false}, nil
		}
		if err != nil {
			return fileSnapshot{}, err
		}
		return fileSnapshot{path: path, data: b, existed: true}, nil
	}
	rollback := func(snaps ...fileSnapshot) {
		for _, sn := range snaps {
			if sn.existed {
				_ = fsutil.WriteFileAtomic(sn.path, sn.data, 0o600)
			} else {
				_ = os.Remove(sn.path)
			}
		}
	}

	s.deckMu.Lock()
	s.mu.Lock()
	prevDeck, err := readSnap(deckPath)
	if err != nil {
		s.mu.Unlock()
		s.deckMu.Unlock()
		return err
	}
	prevDev, err := readSnap(devPath)
	if err != nil {
		s.mu.Unlock()
		s.deckMu.Unlock()
		return err
	}
	prevNotes, err := readSnap(notesPath)
	if err != nil {
		s.mu.Unlock()
		s.deckMu.Unlock()
		return err
	}
	if err := fsutil.WriteFileAtomic(deckPath, rawDeck, 0o600); err != nil {
		s.mu.Unlock()
		s.deckMu.Unlock()
		return err
	}
	if err := fsutil.WriteFileAtomic(devPath, rawDevs, 0o600); err != nil {
		rollback(prevDeck)
		s.mu.Unlock()
		s.deckMu.Unlock()
		return err
	}
	if err := fsutil.WriteFileAtomic(notesPath, rawNotes, 0o600); err != nil {
		rollback(prevDev, prevDeck)
		s.mu.Unlock()
		s.deckMu.Unlock()
		return err
	}
	_ = prevNotes
	s.deck = cloneDeck(bundle.Deck)
	s.devices = devMap
	s.rebuildCredIndexLocked()
	s.notes = append([]domain.NoteEntry(nil), bundle.Notes...)
	hook := s.onDeckUpdate
	s.mu.Unlock()
	s.deckMu.Unlock()
	if hook != nil {
		hook(cloneDeck(bundle.Deck))
	}
	return nil
}

// CreateBackup writes a timestamped snapshot and prunes backups exceeding maxBackups.
func (s *Store) CreateBackup() (BackupInfo, error) {
	data, err := s.Export()
	if err != nil {
		return BackupInfo{}, err
	}
	name := fmt.Sprintf("backup-%s.json", time.Now().UTC().Format("20060102T150405.000000000Z"))
	path := filepath.Join(s.backupDir, name)
	for i := 1; ; i++ {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			break
		}
		name = fmt.Sprintf("backup-%s-%d.json", time.Now().UTC().Format("20060102T150405.000000000Z"), i)
		path = filepath.Join(s.backupDir, name)
	}
	if err := WriteFileAtomic(path, data, 0o600); err != nil {
		return BackupInfo{}, err
	}
	s.pruneBackups()
	info, err := os.Stat(path)
	if err != nil {
		return BackupInfo{}, err
	}
	return BackupInfo{Name: name, Size: info.Size(), CreatedAt: info.ModTime().UTC()}, nil
}

// ListBackups lists retained rolling backups newest first.
func (s *Store) ListBackups() ([]BackupInfo, error) {
	entries, err := os.ReadDir(s.backupDir)
	if err != nil {
		return nil, err
	}
	var out []BackupInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, BackupInfo{Name: e.Name(), Size: info.Size(), CreatedAt: info.ModTime().UTC()})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name > out[j].Name
	})
	return out, nil
}

// RestoreBackup restores a named backup safely preventing path traversal and symlink escapes.
func (s *Store) RestoreBackup(name string) error {
	if !strings.HasSuffix(name, ".json") {
		return errors.New("invalid backup name")
	}
	resolved, err := fsutil.NewSandboxDir(s.backupDir).ResolveRead(name)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return err
	}
	return s.Import(data)
}

func (s *Store) pruneBackups() {
	list, err := s.ListBackups()
	if err != nil || len(list) <= s.maxBackups {
		return
	}
	for _, old := range list[s.maxBackups:] {
		_ = os.Remove(filepath.Join(s.backupDir, old.Name))
	}
}

func (s *Store) loadDeck() error {
	path := filepath.Join(s.dir, "deck.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		def := DefaultDeck()
		return s.SaveDeck(def)
	}
	if err != nil {
		return err
	}
	var deck domain.Deck
	if err := json.Unmarshal(raw, &deck); err != nil {
		return fmt.Errorf("parse deck.json: %w", err)
	}
	if deck.AudioProfiles == nil {
		deck.AudioProfiles = domain.DefaultAudioProfiles()
	}
	if err := deck.Validate(); err != nil {
		return fmt.Errorf("invalid deck.json: %w", err)
	}
	s.deck = deck
	return nil
}

func (s *Store) loadDevices() error {
	path := filepath.Join(s.dir, "devices.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	m := make(map[string]domain.PairedDevice)
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("parse devices.json: %w", err)
	}
	for id, dev := range m {
		norm, err := domain.NormalizeScopes(dev.Scopes)
		if err != nil {
			return fmt.Errorf("invalid scopes for device %q in devices.json: %w", id, err)
		}
		dev.Scopes = norm
		m[id] = dev
	}
	s.devices = m
	s.rebuildCredIndexLocked()
	return nil
}

func (s *Store) loadNotes() error {
	path := filepath.Join(s.dir, "notes.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var notes []domain.NoteEntry
	if err := json.Unmarshal(raw, &notes); err != nil {
		return fmt.Errorf("parse notes.json: %w", err)
	}
	s.notes = notes
	return nil
}

// WriteFileAtomic persists data safely using temp file -> fsync -> atomic rename.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return fsutil.WriteFileAtomic(path, data, perm)
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for n < len(s) {
		_, size := utf8.DecodeRuneInString(s[n:])
		if n+size > maxBytes {
			break
		}
		n += size
	}
	return s[:n]
}

func cloneDeck(d domain.Deck) domain.Deck {
	return domain.CloneDeck(d)
}

// DefaultDeck creates a clean zero-config industrial monochrome deck on first boot.
func DefaultDeck() domain.Deck {
	return domain.Deck{
		Version:       1,
		Name:          "Cyberdeck Primary",
		Theme:         "dark",
		ClockMode:     "dotmatrix",
		Columns:       6,
		Rows:          4,
		ActivePageID:  "overview",
		AudioProfiles: domain.DefaultAudioProfiles(),
		StickyWidgets: []domain.MultiSpanWidget{
			{
				ID:      "sticky-clock",
				Type:    "clock",
				Title:   "CLOCK",
				Col:     0,
				Row:     0,
				ColSpan: 2,
				RowSpan: 1,
				Sticky:  true,
				Scope:   domain.ScopeHUDView,
				Config:  map[string]any{"format": "24h", "mode": "dotmatrix"},
			},
		},
		Expressions: []domain.ExpressionVar{
			{Name: "cpu_high", Expression: "telemetry.cpu >= 80"},
			{Name: "mem_label", Expression: "round(telemetry.mem, 0) + '%'"},
		},
		AllowlistedMCP: []string{"media_play_pause", "mute_toggle", "lock_note"},
		Macros: []domain.MacroDef{
			{ID: "media_play_pause", Label: "PLAY / PAUSE", Command: "internal:media:PlayPause"},
			{ID: "mute_toggle", Label: "MUTE AUDIO", Command: "internal:audio:ToggleMute"},
			{ID: "lock_note", Label: "STATUS PING", Command: "internal:note:Ping from deck"},
		},
		Collections: []domain.TriggerCollection{
			{
				ID:      "system-alerts",
				Name:    "System Alerts",
				Enabled: true,
				Triggers: []domain.Trigger{
					{
						ID:        "high-cpu-badge",
						Name:      "High CPU Alert",
						Enabled:   true,
						Event:     "on_metric_threshold",
						Condition: "telemetry.cpu >= 90",
						MaxLoops:  1,
						Actions: []domain.TriggerStep{
							{Kind: "set_tile", Target: "agent-1", Value: map[string]any{"state": "blocked", "message": "CPU >= 90%", "badge": "THERM"}},
						},
					},
				},
			},
		},
		Pages: []domain.Page{
			{
				ID:      "overview",
				Title:   "HUD",
				Columns: 6,
				Rows:    4,
				Widgets: []domain.MultiSpanWidget{
					{
						ID:      "cpu-spark",
						Type:    "sparkline",
						Title:   "CPU LOAD",
						Col:     2,
						Row:     0,
						ColSpan: 2,
						RowSpan: 1,
						Scope:   domain.ScopeTelemetryRead,
						Config:  map[string]any{"metric": "cpu", "unit": "%", "maxPoints": 60},
						Feedbacks: []domain.Feedback{
							{ID: "fb-cpu-hot", Kind: "boolean", Metric: "cpu", Expression: "telemetry.cpu >= 80", TrueStyle: "alert", FalseStyle: "ok"},
						},
					},
					{
						ID:      "mem-gauge",
						Type:    "gauge",
						Title:   "MEMORY",
						Col:     4,
						Row:     0,
						ColSpan: 1,
						RowSpan: 1,
						Scope:   domain.ScopeTelemetryRead,
						Config:  map[string]any{"metric": "mem", "unit": "%"},
					},
					{
						ID:      "disk-gauge",
						Type:    "gauge",
						Title:   "DISK",
						Col:     5,
						Row:     0,
						ColSpan: 1,
						RowSpan: 1,
						Scope:   domain.ScopeTelemetryRead,
						Config:  map[string]any{"metric": "disk", "unit": "%"},
					},
					{
						ID:      "agent-1",
						Type:    "agent_status",
						Title:   "AGENT DECK",
						Col:     0,
						Row:     1,
						ColSpan: 2,
						RowSpan: 1,
						Scope:   domain.ScopeHUDView,
						Config:  map[string]any{"state": "idle", "message": "Ready for MCP updates"},
					},
					{
						ID:      "media-1",
						Type:    "media",
						Title:   "MEDIA",
						Col:     2,
						Row:     1,
						ColSpan: 2,
						RowSpan: 1,
						Scope:   domain.ScopeHUDView,
					},
					{
						ID:      "vol-fader",
						Type:    "fader",
						Title:   "MASTER VOL",
						Col:     4,
						Row:     1,
						ColSpan: 2,
						RowSpan: 1,
						Scope:   domain.ScopeAudioWrite,
						Action:  &domain.WidgetAction{Kind: "audio", Target: "master"},
					},
					{
						ID:      "btn-play",
						Type:    "button",
						Title:   "PLAY / PAUSE",
						Col:     0,
						Row:     2,
						ColSpan: 1,
						RowSpan: 1,
						Scope:   domain.ScopeMacrosExec,
						Action:  &domain.WidgetAction{Kind: "macro", Target: "media_play_pause"},
					},
					{
						ID:      "btn-mute",
						Type:    "toggle",
						Title:   "MUTE",
						Col:     1,
						Row:     2,
						ColSpan: 1,
						RowSpan: 1,
						Scope:   domain.ScopeAudioWrite,
						Action:  &domain.WidgetAction{Kind: "macro", Target: "mute_toggle"},
					},
					{
						ID:      "feed-1",
						Type:    "feed",
						Title:   "FEEDS / RADAR",
						Col:     2,
						Row:     2,
						ColSpan: 2,
						RowSpan: 2,
						Scope:   domain.ScopeTelemetryRead,
					},
					{
						ID:      "notes-1",
						Type:    "notes",
						Title:   "INBOX NOTES",
						Col:     4,
						Row:     2,
						ColSpan: 2,
						RowSpan: 2,
						Scope:   domain.ScopeHUDView,
					},
					{
						ID:      "gpu-gauge",
						Type:    "gauge",
						Title:   "GPU",
						Col:     0,
						Row:     3,
						ColSpan: 1,
						RowSpan: 1,
						Scope:   domain.ScopeTelemetryRead,
						Config:  map[string]any{"metric": "gpu", "unit": "%"},
					},
					{
						ID:      "files-1",
						Type:    "files",
						Title:   "FILE DROP",
						Col:     1,
						Row:     3,
						ColSpan: 1,
						RowSpan: 1,
						Scope:   domain.ScopeHUDView,
					},
				},
			},
			{
				ID:      "control",
				Title:   "CTRL",
				Columns: 6,
				Rows:    4,
				Widgets: []domain.MultiSpanWidget{
					{
						ID:      "mixer-1",
						Type:    "mixer",
						Title:   "APP MIXER",
						Col:     2,
						Row:     0,
						ColSpan: 4,
						RowSpan: 2,
						Scope:   domain.ScopeAudioWrite,
					},
					{
						ID:      "touchpad-1",
						Type:    "touchpad",
						Title:   "TOUCHPAD",
						Col:     0,
						Row:     1,
						ColSpan: 2,
						RowSpan: 3,
						Scope:   domain.ScopeInputPointer,
					},
					{
						ID:      "mirror-1",
						Type:    "mirror",
						Title:   "MIRROR",
						Col:     2,
						Row:     2,
						ColSpan: 4,
						RowSpan: 2,
						Scope:   domain.ScopeMirrorView,
					},
				},
			},
			{
				ID:      "ops",
				Title:   "OPS",
				Columns: 6,
				Rows:    4,
				Widgets: []domain.MultiSpanWidget{
					{
						ID:      "pty-1",
						Type:    "terminal",
						Title:   "HOST SHELL",
						Col:     0,
						Row:     1,
						ColSpan: 6,
						RowSpan: 3,
						Scope:   domain.ScopeTerminalPTY,
					},
				},
			},
		},
	}
}
