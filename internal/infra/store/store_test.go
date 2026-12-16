package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"cyberdeck/internal/domain"
)

func TestOpenCreatesDefaultsAndSecuresPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	for _, name := range []string{configFileName, deckFileName, pairingFileName} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("expected %s to exist: %v", name, err)
		}
	}

	config := s.Config()
	if config.PublicBind != "0.0.0.0:8443" {
		t.Fatalf("public bind mismatch: got %q", config.PublicBind)
	}
	if config.AdminBind != "127.0.0.1:8444" {
		t.Fatalf("admin bind mismatch: got %q", config.AdminBind)
	}
	if config.DeckName == "" {
		t.Fatal("expected default deck name to be non-empty")
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("Stat returned error: %v", err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Fatalf("directory permission mismatch: got %o, want %o", got, 0o700)
		}

		pairingInfo, err := os.Stat(filepath.Join(dir, pairingFileName))
		if err != nil {
			t.Fatalf("Stat pairing file returned error: %v", err)
		}
		if got := pairingInfo.Mode().Perm(); got != 0o600 {
			t.Fatalf("pairing file permission mismatch: got %o, want %o", got, 0o600)
		}
	}
}

func TestOpenRemovesStrayTempFiles(t *testing.T) {
	dir := t.TempDir()
	stray := filepath.Join(dir, ".cyberdeck.json.tmp-123456")
	if err := os.WriteFile(stray, []byte("garbage"), 0o600); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	if _, err := os.Stat(stray); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected stray temp file to be removed, stat error: %v", err)
	}
	if s.Config().AdminBind != "127.0.0.1:8444" {
		t.Fatalf("expected defaults to load after temp cleanup, got %+v", s.Config())
	}
}

func TestConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	if err := s.UpdateConfig(func(c *Config) error {
		c.DeckName = "Operations"
		c.SafeMode = true
		c.PublicBind = "127.0.0.1:9443"
		c.AdminBind = "127.0.0.1:9444"
		return nil
	}); err != nil {
		t.Fatalf("UpdateConfig returned error: %v", err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen returned error: %v", err)
	}
	got := reopened.Config()
	if got.DeckName != "Operations" || !got.SafeMode || got.PublicBind != "127.0.0.1:9443" || got.AdminBind != "127.0.0.1:9444" {
		t.Fatalf("config round trip mismatch: got %+v", got)
	}
}

func TestDeckRoundTrip(t *testing.T) {
	dir := t.TempDir()

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	want := domain.Deck{
		ID:         "deck-1",
		Name:       "Primary",
		ActivePage: "page-1",
		Pages: []domain.Page{{
			ID:       "page-1",
			Title:    "Main",
			GridCols: 4,
			GridRows: 2,
			Widgets: []domain.MultiSpanWidget{{
				ID:         "widget-1",
				Title:      "CPU",
				Coord:      domain.Coordinate{Col: 1, Row: 2},
				Span:       domain.Span{Cols: 2, Rows: 1},
				WidgetType: "gauge",
				LocalVars:  map[string]any{"threshold": 90},
			}},
		}},
	}
	if err := s.UpdateDeck(func(d *domain.Deck) error {
		*d = want
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck returned error: %v", err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen returned error: %v", err)
	}
	got := reopened.Deck()
	if got.ID != want.ID || got.Name != want.Name || got.ActivePage != want.ActivePage {
		t.Fatalf("deck round trip mismatch: got %+v", got)
	}
	if len(got.Pages) != 1 || len(got.Pages[0].Widgets) != 1 {
		t.Fatalf("deck pages round trip mismatch: got %+v", got.Pages)
	}
	// LocalVars values are decoded from JSON, so numbers arrive as float64.
	if value := got.Pages[0].Widgets[0].LocalVars["threshold"]; value != float64(90) {
		t.Fatalf("widget local vars round trip mismatch: got %+v", got.Pages[0].Widgets[0].LocalVars)
	}
}

func TestDeckSnapshotIsIndependentOfCache(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	if err := s.UpdateDeck(func(d *domain.Deck) error {
		d.Pages = []domain.Page{{
			ID: "page-1",
			Widgets: []domain.MultiSpanWidget{{
				ID:        "widget-1",
				LocalVars: map[string]any{"threshold": float64(90), "nested": map[string]any{"deep": "value"}},
				Triggers: []domain.Trigger{{
					Event:  "on_press",
					Params: map[string]any{"action": "tap"},
				}},
			}},
		}}
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck returned error: %v", err)
	}

	snapshot := s.Deck()
	snapshot.Pages[0].Widgets[0].LocalVars["threshold"] = 1
	snapshot.Pages[0].Widgets[0].LocalVars["nested"].(map[string]any)["deep"] = "mutated"
	snapshot.Pages[0].Widgets[0].Triggers[0].Params["action"] = "mutated"

	fresh := s.Deck()
	if got := fresh.Pages[0].Widgets[0].LocalVars["threshold"]; got != float64(90) {
		t.Fatalf("cached local var mutated through snapshot: got %+v", got)
	}
	nested, ok := fresh.Pages[0].Widgets[0].LocalVars["nested"].(map[string]any)
	if !ok {
		t.Fatalf("cached nested local var missing: %+v", fresh.Pages[0].Widgets[0].LocalVars)
	}
	if nested["deep"] != "value" {
		t.Fatalf("cached nested local var mutated through snapshot: got %+v", nested["deep"])
	}
	if got := fresh.Pages[0].Widgets[0].Triggers[0].Params["action"]; got != "tap" {
		t.Fatalf("cached trigger params mutated through snapshot: got %+v", got)
	}
}

func TestDeviceRoundTripAndRevocation(t *testing.T) {
	dir := t.TempDir()

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	device := domain.Device{
		DeviceID:      "a4f2910d8e41bb02",
		DeviceName:    "Pixel 7 Deck",
		PublicKey:     "cHVia2V5",
		GrantedScopes: []domain.Scope{domain.ScopeHUDView, domain.ScopeTelemetryRead},
		PinnedAt:      time.Now().UTC(),
		ClientTier:    "modern",
	}
	if err := s.UpsertDevice(device); err != nil {
		t.Fatalf("UpsertDevice returned error: %v", err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen returned error: %v", err)
	}
	devices := reopened.Devices()
	if len(devices) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devices))
	}
	if devices[0].DeviceID != device.DeviceID || devices[0].PublicKey != device.PublicKey {
		t.Fatalf("device round trip mismatch: got %+v", devices[0])
	}
	if len(devices[0].GrantedScopes) != 2 {
		t.Fatalf("scope round trip mismatch: got %+v", devices[0].GrantedScopes)
	}

	revokedAt := time.Now().UTC().Truncate(time.Second)
	if err := reopened.RevokeDevice(device.DeviceID, revokedAt); err != nil {
		t.Fatalf("RevokeDevice returned error: %v", err)
	}
	stored, ok := reopened.Device(device.DeviceID)
	if !ok {
		t.Fatal("expected revoked device to remain present")
	}
	if stored.RevokedAt == nil || !stored.RevokedAt.Equal(revokedAt) {
		t.Fatalf("revocation timestamp mismatch: got %+v", stored.RevokedAt)
	}
	if err := reopened.RevokeDevice("unknown-device", revokedAt); err == nil {
		t.Fatal("RevokeDevice expected error for unknown device")
	}
}

func TestUpdateConfigRejectsInvalidCallback(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	before := s.Config()
	wantErr := errors.New("rejected")
	if err := s.UpdateConfig(func(c *Config) error { return wantErr }); err == nil {
		t.Fatal("UpdateConfig expected error from callback")
	}
	if s.Config() != before {
		t.Fatalf("failed update mutated config: got %+v, want %+v", s.Config(), before)
	}
}

func TestConcurrentMutationsAndReaders(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				if err := s.UpdateConfig(func(c *Config) error {
					c.DeckName = "deck"
					return nil
				}); err != nil {
					t.Errorf("UpdateConfig returned error: %v", err)
					return
				}
				if err := s.UpdateDeck(func(d *domain.Deck) error {
					d.ID = "deck-1"
					d.Pages = append(d.Pages, domain.Page{ID: "page"})
					return nil
				}); err != nil {
					t.Errorf("UpdateDeck returned error: %v", err)
					return
				}
				device := domain.Device{
					DeviceID:      "device-" + string(rune('a'+worker)),
					GrantedScopes: []domain.Scope{domain.ScopeHUDView},
				}
				if err := s.UpsertDevice(device); err != nil {
					t.Errorf("UpsertDevice returned error: %v", err)
					return
				}
				if err := s.RevokeDevice(device.DeviceID, time.Now().UTC()); err != nil {
					t.Errorf("RevokeDevice returned error: %v", err)
					return
				}
			}
		}(worker)
	}

	for reader := 0; reader < 4; reader++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				_ = s.Config()
				_ = s.Deck()
				_ = s.Devices()
				_, _ = s.Device("device-a")
			}
		}()
	}

	wg.Wait()
}

func TestDefaultDirUsesXDGConfigHome(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)

	got, err := DefaultDir()
	if err != nil {
		t.Fatalf("DefaultDir returned error: %v", err)
	}
	want := filepath.Join(base, "cyberdeck")
	if got != want {
		t.Fatalf("default dir mismatch: got %q, want %q", got, want)
	}
}

func TestDefaultDirFallsBackToHome(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")

	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("user home directory unavailable: %v", err)
	}

	got, err := DefaultDir()
	if err != nil {
		t.Fatalf("DefaultDir returned error: %v", err)
	}
	want := filepath.Join(home, ".config", "cyberdeck")
	if got != want {
		t.Fatalf("default dir mismatch: got %q, want %q", got, want)
	}
}
