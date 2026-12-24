package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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

func TestRecordAgentUsageAndDailyBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	ms, err := OpenMetricStore(dir, 16)
	if err != nil {
		t.Fatalf("OpenMetricStore: %v", err)
	}

	day := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	prevDay := day.Add(-24 * time.Hour)
	staleDay := day.Add(-31 * 24 * time.Hour)

	// Stale row (>30 days old) will be pruned when a current row is inserted.
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-old",
		AgentName:  "Legacy",
		Model:      "old-model",
		TokensUsed: 500,
		CostUSD:    0.50,
		State:      "done",
		UpdatedAt:  staleDay,
	}); err != nil {
		t.Fatalf("RecordAgentUsage stale: %v", err)
	}

	// Previous UTC day row should not appear in day's budget.
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-claude",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		TokensUsed: 1000,
		CostUSD:    1.00,
		State:      "done",
		UpdatedAt:  prevDay,
	}); err != nil {
		t.Fatalf("RecordAgentUsage prevDay: %v", err)
	}

	// Reset on new day (tokens drop from 1000 -> 100; cost drops 1.00 -> 0.10): full 100 / 0.10 delta recorded.
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-claude",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		TokensUsed: 100,
		CostUSD:    0.10,
		State:      "running",
		UpdatedAt:  day,
	}); err != nil {
		t.Fatalf("RecordAgentUsage reset: %v", err)
	}

	// Monotonic increment on same run: 100 -> 250 (+150 tokens, +0.15 cost).
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-claude",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		TokensUsed: 250,
		CostUSD:    0.25,
		State:      "running",
		UpdatedAt:  day.Add(time.Minute),
	}); err != nil {
		t.Fatalf("RecordAgentUsage increment: %v", err)
	}

	// Duplicate snapshot (no change) must not double-count.
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-claude",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		TokensUsed: 250,
		CostUSD:    0.25,
		State:      "running",
		UpdatedAt:  day.Add(2 * time.Minute),
	}); err != nil {
		t.Fatalf("RecordAgentUsage duplicate: %v", err)
	}

	// Reset to 0 then jump to 80 on a second tile.
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-codex",
		AgentName:  "Codex",
		Model:      "gpt-5",
		TokensUsed: 400,
		CostUSD:    0.40,
		State:      "done",
		UpdatedAt:  day.Add(3 * time.Minute),
	}); err != nil {
		t.Fatalf("RecordAgentUsage codex 1: %v", err)
	}
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-codex",
		AgentName:  "Codex",
		Model:      "gpt-5",
		TokensUsed: 0,
		CostUSD:    0,
		State:      "running",
		UpdatedAt:  day.Add(4 * time.Minute),
	}); err != nil {
		t.Fatalf("RecordAgentUsage codex reset zero: %v", err)
	}
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-codex",
		AgentName:  "Codex",
		Model:      "gpt-5",
		TokensUsed: 80,
		CostUSD:    0.08,
		State:      "done",
		UpdatedAt:  day.Add(5 * time.Minute),
	}); err != nil {
		t.Fatalf("RecordAgentUsage codex 2: %v", err)
	}

	if err := ms.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Reopen MetricStore to verify lastTileTokens/lastTileCost seeding across restarts.
	ms2, err := OpenMetricStore(dir, 16)
	if err != nil {
		t.Fatalf("reopen OpenMetricStore: %v", err)
	}
	defer ms2.Close()

	// tile-claude ended at 250 / 0.25; reporting 350 / 0.35 after restart must add +100 / +0.10.
	if err := ms2.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-claude",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		TokensUsed: 350,
		CostUSD:    0.35,
		State:      "done",
		UpdatedAt:  day.Add(10 * time.Minute),
	}); err != nil {
		t.Fatalf("RecordAgentUsage after reopen: %v", err)
	}

	budget, err := ms2.QueryDailyAgentBudget(ctx, day)
	if err != nil {
		t.Fatalf("QueryDailyAgentBudget: %v", err)
	}
	if budget.Day != "2026-06-15" {
		t.Fatalf("budget.Day = %q, want 2026-06-15", budget.Day)
	}
	// Claude: 100 + 150 + 100 = 350; Codex: 400 + 80 = 480; Total = 830.
	if budget.TotalTokens != 830 {
		t.Fatalf("budget.TotalTokens = %d, want 830", budget.TotalTokens)
	}
	// Claude: 0.35 + Codex: 0.48 = 0.83.
	if math.Abs(budget.TotalCostUSD-0.83) > 1e-6 {
		t.Fatalf("budget.TotalCostUSD = %v, want 0.83", budget.TotalCostUSD)
	}
	if budget.ByModel["claude-sonnet"].Tokens != 350 || budget.ByModel["gpt-5"].Tokens != 480 {
		t.Fatalf("unexpected ByModel breakdown: %+v", budget.ByModel)
	}
	if budget.ByAgent["Claude"].Tokens != 350 || budget.ByAgent["Codex"].Tokens != 480 {
		t.Fatalf("unexpected ByAgent breakdown: %+v", budget.ByAgent)
	}

	// Verify 30-day retention pruned the stale row from staleDay.
	staleBudget, err := ms2.QueryDailyAgentBudget(ctx, staleDay)
	if err != nil {
		t.Fatalf("QueryDailyAgentBudget staleDay: %v", err)
	}
	if staleBudget.TotalTokens != 0 {
		t.Fatalf("expected >30d stale agent_usage row pruned, got %d tokens", staleBudget.TotalTokens)
	}
}

func TestRecordAgentUsageFailedInsertPreservesBaseline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	ms, err := OpenMetricStore(dir, 16)
	if err != nil {
		t.Fatalf("OpenMetricStore: %v", err)
	}
	defer ms.Close()

	day := time.Date(2026, 6, 16, 12, 0, 0, 0, time.UTC)

	// 1. Seed initial baseline: 400 tokens, $0.40.
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-retry",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		TokensUsed: 400,
		CostUSD:    0.40,
		State:      "done",
		UpdatedAt:  day,
	}); err != nil {
		t.Fatalf("initial RecordAgentUsage: %v", err)
	}

	// 2. Simulate a reset (100 < 400) with a canceled context so INSERT fails.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if err := ms.RecordAgentUsage(canceledCtx, domain.AgentTileStatus{
		TileID:     "tile-retry",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		TokensUsed: 100,
		CostUSD:    0.10,
		State:      "running",
		UpdatedAt:  day.Add(time.Minute),
	}); err == nil {
		t.Fatal("expected canceled RecordAgentUsage to fail")
	}

	// 3. Retry with valid context and exact same reset snapshot: must record +100 / +0.10.
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-retry",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		TokensUsed: 100,
		CostUSD:    0.10,
		State:      "running",
		UpdatedAt:  day.Add(2 * time.Minute),
	}); err != nil {
		t.Fatalf("retry RecordAgentUsage after reset failure: %v", err)
	}

	// 4. Simulate failed incremental update (100 -> 250) then retry.
	if err := ms.RecordAgentUsage(canceledCtx, domain.AgentTileStatus{
		TileID:     "tile-retry",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		TokensUsed: 250,
		CostUSD:    0.25,
		State:      "running",
		UpdatedAt:  day.Add(3 * time.Minute),
	}); err == nil {
		t.Fatal("expected canceled incremental RecordAgentUsage to fail")
	}
	if err := ms.RecordAgentUsage(ctx, domain.AgentTileStatus{
		TileID:     "tile-retry",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		TokensUsed: 250,
		CostUSD:    0.25,
		State:      "done",
		UpdatedAt:  day.Add(4 * time.Minute),
	}); err != nil {
		t.Fatalf("retry incremental RecordAgentUsage: %v", err)
	}

	budget, err := ms.QueryDailyAgentBudget(ctx, day)
	if err != nil {
		t.Fatalf("QueryDailyAgentBudget: %v", err)
	}
	// Expected: 400 + 100 + 150 = 650 tokens; 0.40 + 0.10 + 0.15 = 0.65 USD.
	if budget.TotalTokens != 650 {
		t.Fatalf("budget.TotalTokens = %d, want 650", budget.TotalTokens)
	}
	if math.Abs(budget.TotalCostUSD-0.65) > 1e-6 {
		t.Fatalf("budget.TotalCostUSD = %v, want 0.65", budget.TotalCostUSD)
	}
}

func TestSecretEscrowCRUDAndConcurrency(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	esc, _, _, err := OpenSecretEscrow(dir)
	if err != nil {
		t.Fatalf("OpenSecretEscrow: %v", err)
	}

	if err := esc.SetSecret("", "nope"); err == nil {
		t.Fatal("expected empty key SetSecret to fail")
	}
	if err := esc.SetSecret("obs_password", "obs-pass-1"); err != nil {
		t.Fatalf("SetSecret obs_password: %v", err)
	}
	if err := esc.SetSecret("mqtt_password", "mqtt-pass-2"); err != nil {
		t.Fatalf("SetSecret mqtt_password: %v", err)
	}
	if err := esc.SetSecret("caldav_password", "caldav-pass-3"); err != nil {
		t.Fatalf("SetSecret caldav_password: %v", err)
	}
	if err := esc.SetSecret("fleet_cred_node1", "fleet-tok-4"); err != nil {
		t.Fatalf("SetSecret fleet_cred_node1: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "secrets.enc.json"))
	if err != nil {
		t.Fatalf("read secrets.enc.json: %v", err)
	}
	for _, plain := range []string{"obs-pass-1", "mqtt-pass-2", "caldav-pass-3", "fleet-tok-4"} {
		if strings.Contains(string(raw), plain) {
			t.Fatalf("plaintext secret %q leaked on disk", plain)
		}
	}

	if v, ok := esc.GetSecret("mqtt_password"); !ok || v != "mqtt-pass-2" {
		t.Fatalf("GetSecret(mqtt_password) = (%q, %v)", v, ok)
	}
	if err := esc.DeleteSecret("mqtt_password"); err != nil {
		t.Fatalf("DeleteSecret: %v", err)
	}
	if _, ok := esc.GetSecret("mqtt_password"); ok {
		t.Fatal("expected deleted secret to be absent")
	}
	// Idempotent delete for missing key.
	if err := esc.DeleteSecret("missing_key"); err != nil {
		t.Fatalf("DeleteSecret missing_key: %v", err)
	}

	// Concurrent SetSecret / GetSecret / HMACKey access under -race.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			k := fmt.Sprintf("worker_%d", i)
			if err := esc.SetSecret(k, "val-"+k); err != nil {
				t.Errorf("concurrent SetSecret: %v", err)
				return
			}
			if got, ok := esc.GetSecret(k); !ok || got != "val-"+k {
				t.Errorf("concurrent GetSecret(%q) = (%q, %v)", k, got, ok)
			}
			if len(esc.HMACKey()) != 32 {
				t.Errorf("unexpected HMACKey length")
			}
		}()
	}
	wg.Wait()

	if _, err := esc.Rotate(); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if v, ok := esc.GetSecret("obs_password"); !ok || v != "obs-pass-1" {
		t.Fatalf("GetSecret(obs_password) after Rotate = (%q, %v)", v, ok)
	}
}

func TestSecretEscrowFailClosedAndRotateRollback(t *testing.T) {
	t.Parallel()

	// 1. Corrupt recovery.key must fail closed without overwriting the file.
	corruptDir := t.TempDir()
	keyPath := filepath.Join(corruptDir, "recovery.key")
	const corruptContent = "not-valid-hex-key\n"
	if err := os.WriteFile(keyPath, []byte(corruptContent), 0o600); err != nil {
		t.Fatalf("write corrupt key: %v", err)
	}
	if _, _, _, err := OpenSecretEscrow(corruptDir); err == nil {
		t.Fatal("expected OpenSecretEscrow to fail closed on corrupt recovery.key")
	}
	after, _ := os.ReadFile(keyPath)
	if string(after) != corruptContent {
		t.Fatalf("corrupt recovery.key was overwritten: got %q", string(after))
	}

	// Short hex key (16 bytes) must also fail closed.
	shortDir := t.TempDir()
	shortKeyPath := filepath.Join(shortDir, "recovery.key")
	shortHex := strings.Repeat("ab", 16) + "\n"
	if err := os.WriteFile(shortKeyPath, []byte(shortHex), 0o600); err != nil {
		t.Fatalf("write short key: %v", err)
	}
	if _, _, _, err := OpenSecretEscrow(shortDir); err == nil {
		t.Fatal("expected OpenSecretEscrow to fail closed on wrong-length recovery.key")
	}

	// 2. loadLocked rejects unsupported envelope version and bad nonce size.
	verDir := t.TempDir()
	escVer, _, _, err := OpenSecretEscrow(verDir)
	if err != nil {
		t.Fatalf("OpenSecretEscrow verDir: %v", err)
	}
	_ = os.WriteFile(filepath.Join(verDir, "secrets.enc.json"), []byte(`{"v":99,"salt":"AAAA","nonce":"AAAAAAAAAAAAAAAA","ct":"AAAA"}`), 0o600)
	if _, err := escVer.Load(); err == nil || !strings.Contains(err.Error(), "version") {
		t.Fatalf("expected version error, got %v", err)
	}
	_ = os.WriteFile(filepath.Join(verDir, "secrets.enc.json"), []byte(`{"v":1,"salt":"AAAA","nonce":"AAAA","ct":"AAAA"}`), 0o600)
	if _, err := escVer.Load(); err == nil || !strings.Contains(err.Error(), "nonce") {
		t.Fatalf("expected nonce length error, got %v", err)
	}

	// 3. Rotate failure writing keyPath rolls back encPath and leaves in-memory key valid.
	rotDir := t.TempDir()
	escRot, _, _, err := OpenSecretEscrow(rotDir)
	if err != nil {
		t.Fatalf("OpenSecretEscrow rotDir: %v", err)
	}
	if err := escRot.Save(map[string]string{"token": "keep-me"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	origEnc, err := os.ReadFile(escRot.encPath)
	if err != nil {
		t.Fatalf("read orig enc: %v", err)
	}
	// Replace keyPath with a directory so atomic rename onto keyPath fails after encPath is written.
	if err := os.Remove(escRot.keyPath); err != nil {
		t.Fatalf("remove keyPath: %v", err)
	}
	if err := os.Mkdir(escRot.keyPath, 0o700); err != nil {
		t.Fatalf("mkdir keyPath: %v", err)
	}
	if _, err := escRot.Rotate(); err == nil {
		t.Fatal("expected Rotate to fail when keyPath cannot be replaced")
	}
	rolledBackEnc, err := os.ReadFile(escRot.encPath)
	if err != nil {
		t.Fatalf("read rolled back enc: %v", err)
	}
	if string(rolledBackEnc) != string(origEnc) {
		t.Fatal("expected encPath rolled back to original bytes after Rotate keyPath write failure")
	}
	loaded, err := escRot.Load()
	if err != nil || loaded["token"] != "keep-me" {
		t.Fatalf("expected old key + rolled-back secrets readable after failed Rotate, got %v err=%v", loaded, err)
	}
}

func TestStoreImportUTF8RevokedScopesAndPrecheck(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := New(dir, 2)
	if err != nil {
		t.Fatalf("New store: %v", err)
	}

	// AddNote UTF-8 rune-safe truncation (4096 bytes of 3-byte runes = 1365 runes = 4095 bytes).
	longText := strings.Repeat("⌘", 2000)
	note, err := st.AddNote(longText)
	if err != nil {
		t.Fatalf("AddNote: %v", err)
	}
	if len(note.Text) > 4096 || len(note.Text)%3 != 0 {
		t.Fatalf("AddNote split multi-byte UTF-8 rune: len=%d", len(note.Text))
	}

	// Import UTF-8 truncation + concurrent reads under -race.
	bundle := ExportBundle{
		Version: 1,
		Deck:    st.GetDeck(),
		Notes:   []domain.NoteEntry{{ID: "n1", Text: longText, CreatedAt: time.Now().UTC()}},
	}
	bundle.Deck.Name = "Imported Deck"
	rawBundle, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = st.GetDeck()
				_ = st.ListNotes()
			}
		}()
	}
	for i := 0; i < 5; i++ {
		if err := st.Import(rawBundle); err != nil {
			t.Fatalf("Import #%d: %v", i, err)
		}
	}
	wg.Wait()
	notes := st.ListNotes()
	if len(notes) != 1 || len(notes[0].Text) > 4096 || len(notes[0].Text)%3 != 0 {
		t.Fatalf("Import split multi-byte UTF-8 rune: %+v", notes)
	}

	// UpdateDeviceScopes must reject revoked devices.
	dev := domain.PairedDevice{ID: "dev-rev", Name: "Old", Type: "tablet", Scopes: domain.DefaultNonOwnerScopes(), Revoked: true}
	if err := st.UpsertDevice(dev); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	if _, err := st.UpdateDeviceScopes("dev-rev", domain.AllScopes()); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("expected revoked device scope update error, got %v", err)
	}

	// UpdateDeckWithPrecheck aborts without running fn or hook when precheck fails.
	hookCalls := 0
	st.SetDeckUpdateHook(func(domain.Deck) { hookCalls++ })
	fnCalled := false
	if _, err := st.UpdateDeckWithPrecheck(func(d domain.Deck) error {
		d.Name = "PrecheckMutated"
		return fmt.Errorf("blocked by precheck")
	}, func(d *domain.Deck) error {
		fnCalled = true
		return nil
	}); err == nil {
		t.Fatal("expected precheck failure")
	}
	if fnCalled || hookCalls != 0 || st.GetDeck().Name != "Imported Deck" {
		t.Fatalf("precheck failure had side effects: fnCalled=%v hookCalls=%d name=%q", fnCalled, hookCalls, st.GetDeck().Name)
	}
	saved, err := st.UpdateDeckWithPrecheck(func(d domain.Deck) error {
		if d.Name != "Imported Deck" {
			return fmt.Errorf("unexpected name %q", d.Name)
		}
		return nil
	}, func(d *domain.Deck) error {
		d.Name = "Precheck Passed"
		return nil
	})
	if err != nil || saved.Name != "Precheck Passed" || hookCalls != 1 {
		t.Fatalf("UpdateDeckWithPrecheck success path failed: saved=%q hookCalls=%d err=%v", saved.Name, hookCalls, err)
	}
}
