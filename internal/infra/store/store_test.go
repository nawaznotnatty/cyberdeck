package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

func TestAtomicStoreAndBackups(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := New(dir, 2)
	if err != nil {
		t.Fatalf("New store: %v", err)
	}
	hookFired := false
	st.SetDeckUpdateHook(func(d domain.Deck) {
		hookFired = true
	})

	deck := st.GetDeck()
	if err := deck.Validate(); err != nil {
		t.Fatalf("default deck invalid: %v", err)
	}
	deck.Name = "Renamed Deck"
	if err := st.SaveDeck(deck); err != nil {
		t.Fatalf("SaveDeck: %v", err)
	}
	if !hookFired {
		t.Fatal("expected deck update hook to fire")
	}

	// Ensure zero leftover temp files.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".cyberdeck-tmp-") {
			t.Fatalf("leftover temp file found: %s", e.Name())
		}
	}

	// Invalid deck must be rejected without corrupting state.
	bad := deck
	bad.Columns = 99
	if err := st.SaveDeck(bad); err == nil {
		t.Fatal("expected invalid deck to fail validation")
	}
	if got := st.GetDeck().Name; got != "Renamed Deck" {
		t.Fatalf("state corrupted after failed save: got %q", got)
	}

	// Create 3 backups with maxBackups=2 and verify pruning (zero sleeps needed).
	var last string
	for i := 0; i < 3; i++ {
		info, err := st.CreateBackup()
		if err != nil {
			t.Fatalf("CreateBackup #%d: %v", i, err)
		}
		last = info.Name
	}
	list, err := st.ListBackups()
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 pruned backups, got %d", len(list))
	}

	// Path traversal and symlink escape restore must fail.
	if err := st.RestoreBackup("../deck.json"); err == nil {
		t.Fatal("expected path traversal restore to fail")
	}
	outside := filepath.Join(t.TempDir(), "evil.json")
	_ = os.WriteFile(outside, []byte("{}"), 0o600)
	_ = os.Symlink(outside, filepath.Join(dir, "backups", "sym.json"))
	if err := st.RestoreBackup("sym.json"); err == nil {
		t.Fatal("expected symlink backup restore to fail")
	}

	// Atomic Import must reject invalid device scopes without mutating current deck.
	badBundle := []byte(`{"version":1,"deck":{"name":"Hijacked","columns":6,"rows":4,"pages":[{"id":"p1","title":"P","widgets":[]}]},"devices":[{"id":"d1","scopes":["bad:scope"]}]}`)
	if err := st.Import(badBundle); err == nil {
		t.Fatal("expected Import with invalid device scope to fail")
	}
	if got := st.GetDeck().Name; got != "Renamed Deck" {
		t.Fatalf("Import partially mutated deck to %q", got)
	}

	// Mutate then restore.
	deck.Name = "Changed Again"
	_ = st.SaveDeck(deck)
	if err := st.RestoreBackup(last); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	if got := st.GetDeck().Name; got != "Renamed Deck" {
		t.Fatalf("expected restored deck name, got %q", got)
	}
}

func TestSecretEscrow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	esc, key1, gen, err := OpenSecretEscrow(dir)
	if err != nil || !gen || key1 == "" {
		t.Fatalf("OpenSecretEscrow: gen=%v err=%v", gen, err)
	}
	if err := esc.Save(map[string]string{"ha_token": "secret-val"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "secrets.enc.json"))
	if err != nil {
		t.Fatalf("read encrypted file: %v", err)
	}
	if strings.Contains(string(raw), "secret-val") {
		t.Fatal("plaintext secret leaked in secrets.enc.json")
	}
	key2, err := esc.Rotate()
	if err != nil || key2 == key1 {
		t.Fatalf("Rotate failed: err=%v", err)
	}
	loaded, err := esc.Load()
	if err != nil || loaded["ha_token"] != "secret-val" {
		t.Fatalf("Load after rotate failed: loaded=%v err=%v", loaded, err)
	}
}

func TestMetricStoreSQLiteWAL(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ms, err := OpenMetricStore(dir, 3)
	if err != nil {
		t.Fatalf("OpenMetricStore: %v", err)
	}
	defer ms.Close()

	base := time.Now().UTC().Add(-10 * time.Second)
	for i := 0; i < 5; i++ {
		if err := ms.Record(context.Background(), domain.TelemetrySnapshot{
			Timestamp:  base.Add(time.Duration(i) * time.Second),
			CPUPercent: float64(10 + i*10),
			MemPercent: 50,
		}); err != nil {
			t.Fatalf("Record #%d: %v", i, err)
		}
	}
	ring := ms.Recent(10)
	if len(ring) != 3 {
		t.Fatalf("expected ring buffer capped at 3, got %d", len(ring))
	}
	if ring[0].CPUPercent != 30 || ring[2].CPUPercent != 50 {
		t.Fatalf("unexpected ring contents: %+v", ring)
	}
	hist, err := ms.QueryHistory(context.Background(), base.Add(-time.Minute), 10)
	if err != nil {
		t.Fatalf("QueryHistory: %v", err)
	}
	if len(hist) != 5 {
		t.Fatalf("expected 5 sqlite rows, got %d", len(hist))
	}
}

func TestStoreDeckNewFieldsCloneAndValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := New(dir, 2)
	if err != nil {
		t.Fatalf("New store: %v", err)
	}

	deck := st.GetDeck()
	deck.ServiceProbes = []domain.ServiceProbe{
		{ID: "sp-1", Name: "API", Target: "http://127.0.0.1:9443/healthz"},
	}
	deck.Macros = append(deck.Macros, domain.MacroDef{
		ID:    "combo",
		Label: "Combo",
		Steps: []domain.MacroStep{
			{Kind: "note", Target: "step-1"},
			{Kind: "delay", DelayMs: 50},
		},
	})
	if err := st.SaveDeck(deck); err != nil {
		t.Fatalf("SaveDeck with new fields: %v", err)
	}

	// Mutating returned GetDeck() copy must not mutate cached store deck.
	got := st.GetDeck()
	if len(got.ServiceProbes) != 1 || got.ServiceProbes[0].Name != "API" {
		t.Fatalf("unexpected serviceProbes: %+v", got.ServiceProbes)
	}
	got.ServiceProbes[0].Name = "Mutated"
	got.Macros[len(got.Macros)-1].Steps[0].Target = "mutated"
	again := st.GetDeck()
	if again.ServiceProbes[0].Name != "API" || again.Macros[len(again.Macros)-1].Steps[0].Target != "step-1" {
		t.Fatalf("cloneDeck failed to isolate nested slices: %+v", again)
	}

	// Export + Import roundtrip preserves new fields.
	exported, err := st.Export()
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	st2, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("New st2: %v", err)
	}
	if err := st2.Import(exported); err != nil {
		t.Fatalf("Import: %v", err)
	}
	imported := st2.GetDeck()
	if len(imported.ServiceProbes) != 1 || imported.ServiceProbes[0].Target != "http://127.0.0.1:9443/healthz" {
		t.Fatalf("imported serviceProbes mismatch: %+v", imported.ServiceProbes)
	}
	if len(imported.Macros) != len(deck.Macros) || len(imported.Macros[len(imported.Macros)-1].Steps) != 2 {
		t.Fatalf("imported macro steps mismatch: %+v", imported.Macros)
	}

	// Invalid ServiceProbe and cyclic MacroDef.Steps are rejected atomically.
	bad := st.GetDeck()
	bad.ServiceProbes = []domain.ServiceProbe{{Name: "Bad", Target: "ftp://invalid"}}
	if err := st.SaveDeck(bad); err == nil {
		t.Fatal("expected invalid service probe to fail SaveDeck")
	}
	bad2 := st.GetDeck()
	bad2.Macros = append(bad2.Macros, domain.MacroDef{
		ID:    "loop",
		Steps: []domain.MacroStep{{Kind: "macro", Target: "loop"}},
	})
	if err := st.SaveDeck(bad2); err == nil {
		t.Fatal("expected cyclic macro steps to fail SaveDeck")
	}
}

func TestStoreBackupPruningAndCorruptRejection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := New(dir, 2)
	if err != nil {
		t.Fatalf("New store: %v", err)
	}
	deck := st.GetDeck()
	deck.Name = "Baseline Deck"
	if err := st.SaveDeck(deck); err != nil {
		t.Fatalf("SaveDeck: %v", err)
	}

	// Non-json entries and subdirectories in backups/ must be ignored by ListBackups and not break pruning.
	_ = os.WriteFile(filepath.Join(dir, "backups", "README.txt"), []byte("ignore"), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, "backups", "nested.json"), 0o700)

	created := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		info, err := st.CreateBackup()
		if err != nil {
			t.Fatalf("CreateBackup #%d: %v", i, err)
		}
		created = append(created, info.Name)
	}

	list, err := st.ListBackups()
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 retained backups, got %d (%+v)", len(list), list)
	}
	// ListBackups returns newest-first (descending lexicographical order).
	if list[0].Name <= list[1].Name {
		t.Fatalf("expected backups sorted newest-first, got %q then %q", list[0].Name, list[1].Name)
	}
	// Oldest 3 backups must have been deleted from disk.
	for _, oldName := range created[:3] {
		if _, err := os.Stat(filepath.Join(dir, "backups", oldName)); !os.IsNotExist(err) {
			t.Fatalf("expected pruned backup %q to be removed, stat err=%v", oldName, err)
		}
	}

	// Corrupt/invalid backup restore cases must fail without mutating state.
	_ = os.WriteFile(filepath.Join(dir, "backups", "corrupt.json"), []byte("{not valid json"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "backups", "bad-deck.json"), []byte(`{"version":1,"deck":{"name":"Bad","columns":99,"rows":4,"pages":[{"id":"p1","title":"P","widgets":[]}]}}`), 0o600)
	for _, name := range []string{"", "not-json.txt", "missing.json", "corrupt.json", "bad-deck.json"} {
		if err := st.RestoreBackup(name); err == nil {
			t.Fatalf("expected RestoreBackup(%q) to fail", name)
		}
	}
	if got := st.GetDeck().Name; got != "Baseline Deck" {
		t.Fatalf("corrupt backup restore mutated deck name to %q", got)
	}
}

func TestAudioProfileHydrationNilVsExplicitEmpty(t *testing.T) {
	t.Parallel()

	// 1. DefaultDeck seeds DefaultAudioProfiles.
	stDefault, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("New default store: %v", err)
	}
	if len(stDefault.GetDeck().AudioProfiles) != 3 {
		t.Fatalf("expected DefaultDeck to have 3 audio profiles, got %d", len(stDefault.GetDeck().AudioProfiles))
	}

	// 2. Legacy deck.json without audioProfiles field hydrates DefaultAudioProfiles.
	legacyDir := t.TempDir()
	legacyDeck := map[string]any{
		"version":      1,
		"name":         "Legacy Deck",
		"theme":        "dark",
		"clockMode":    "dotmatrix",
		"columns":      6,
		"rows":         4,
		"activePageId": "p1",
		"pages": []map[string]any{
			{
				"id":      "p1",
				"title":   "Main",
				"columns": 6,
				"rows":    4,
				"widgets": []any{},
			},
		},
	}
	rawLegacy, err := json.Marshal(legacyDeck)
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "deck.json"), rawLegacy, 0o600); err != nil {
		t.Fatalf("write legacy deck.json: %v", err)
	}
	stLegacy, err := New(legacyDir, 2)
	if err != nil {
		t.Fatalf("New legacy store: %v", err)
	}
	if len(stLegacy.GetDeck().AudioProfiles) != 3 {
		t.Fatalf("expected legacy nil audioProfiles to hydrate 3 defaults, got %d", len(stLegacy.GetDeck().AudioProfiles))
	}

	// 3. Explicit empty audioProfiles: [] is preserved (not overwritten with defaults).
	emptyDir := t.TempDir()
	legacyDeck["audioProfiles"] = []any{}
	rawEmpty, err := json.Marshal(legacyDeck)
	if err != nil {
		t.Fatalf("marshal empty audioProfiles: %v", err)
	}
	if err := os.WriteFile(filepath.Join(emptyDir, "deck.json"), rawEmpty, 0o600); err != nil {
		t.Fatalf("write empty deck.json: %v", err)
	}
	stEmpty, err := New(emptyDir, 2)
	if err != nil {
		t.Fatalf("New empty-profiles store: %v", err)
	}
	gotEmpty := stEmpty.GetDeck().AudioProfiles
	if gotEmpty == nil || len(gotEmpty) != 0 {
		t.Fatalf("expected explicit empty audioProfiles [] preserved, got %#v", gotEmpty)
	}

	// 4. Persisting explicit empty []domain.AudioRoutingProfile{} via UpdateDeck and SaveDeck
	// writes "audioProfiles": [] to deck.json and does not re-seed defaults on reopen.
	persistDir := t.TempDir()
	stPersist, err := New(persistDir, 2)
	if err != nil {
		t.Fatalf("New persist store: %v", err)
	}
	if _, err := stPersist.UpdateDeck(func(d *domain.Deck) error {
		d.AudioProfiles = []domain.AudioRoutingProfile{}
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck empty audioProfiles: %v", err)
	}
	rawUpdated, err := os.ReadFile(filepath.Join(persistDir, "deck.json"))
	if err != nil {
		t.Fatalf("read deck.json after UpdateDeck: %v", err)
	}
	if !strings.Contains(string(rawUpdated), `"audioProfiles": []`) {
		t.Fatalf("expected deck.json after UpdateDeck to retain \"audioProfiles\": [], got:\n%s", rawUpdated)
	}
	reopenedUpdate, err := New(persistDir, 2)
	if err != nil {
		t.Fatalf("reopen store after UpdateDeck: %v", err)
	}
	if got := reopenedUpdate.GetDeck().AudioProfiles; got == nil || len(got) != 0 {
		t.Fatalf("expected reopened AudioProfiles != nil && len == 0 after UpdateDeck, got %#v", got)
	}

	// Also verify SaveDeck directly with explicit empty slice.
	dSave := reopenedUpdate.GetDeck()
	dSave.AudioProfiles = []domain.AudioRoutingProfile{}
	if err := reopenedUpdate.SaveDeck(dSave); err != nil {
		t.Fatalf("SaveDeck empty audioProfiles: %v", err)
	}
	rawSaved, err := os.ReadFile(filepath.Join(persistDir, "deck.json"))
	if err != nil {
		t.Fatalf("read deck.json after SaveDeck: %v", err)
	}
	if !strings.Contains(string(rawSaved), `"audioProfiles": []`) {
		t.Fatalf("expected deck.json after SaveDeck to retain \"audioProfiles\": [], got:\n%s", rawSaved)
	}
	reopenedSave, err := New(persistDir, 2)
	if err != nil {
		t.Fatalf("reopen store after SaveDeck: %v", err)
	}
	if got := reopenedSave.GetDeck().AudioProfiles; got == nil || len(got) != 0 {
		t.Fatalf("expected reopened AudioProfiles != nil && len == 0 after SaveDeck, got %#v", got)
	}
}

func TestUpdateDeckSerializationAndValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := New(dir, 2)
	if err != nil {
		t.Fatalf("New store: %v", err)
	}

	// Rejected callback or invalid deck leaves stored deck untouched.
	if _, err := st.UpdateDeck(func(d *domain.Deck) error {
		d.Columns = 99
		return nil
	}); err == nil {
		t.Fatal("expected invalid deck mutation in UpdateDeck to fail")
	}
	if st.GetDeck().Columns != 6 {
		t.Fatalf("expected columns unchanged at 6, got %d", st.GetDeck().Columns)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.UpdateDeck(func(d *domain.Deck) error {
				id := fmt.Sprintf("custom-%02d", i)
				d.AudioProfiles = append(d.AudioProfiles, domain.AudioRoutingProfile{
					ID:           id,
					Name:         id,
					MasterVolume: 0.5,
				})
				return nil
			})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent UpdateDeck error: %v", err)
	}

	got := st.GetDeck()
	// 3 defaults + 16 concurrent additions = 19 profiles (zero lost updates).
	if len(got.AudioProfiles) != 3+workers {
		t.Fatalf("expected %d audio profiles after concurrent UpdateDeck, got %d", 3+workers, len(got.AudioProfiles))
	}

	// Re-open store from disk to verify persisted deck.json matches in-memory state.
	reopened, err := New(dir, 2)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if len(reopened.GetDeck().AudioProfiles) != 3+workers {
		t.Fatalf("reopened store has %d audio profiles, expected %d", len(reopened.GetDeck().AudioProfiles), 3+workers)
	}
}
