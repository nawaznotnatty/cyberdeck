package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

func TestExpressionEngineAndCycleProtection(t *testing.T) {
	t.Parallel()
	lookup := func(id string) (any, error) {
		switch id {
		case "telemetry.cpu":
			return 85.6, nil
		case "telemetry.mem":
			return 42.0, nil
		default:
			return nil, nil
		}
	}
	v, err := EvalExpression("telemetry.cpu >= 80 ? 'HOT:' + round(telemetry.cpu, 0) : 'OK'", lookup)
	if err != nil || v != "HOT:86" {
		t.Fatalf("got %v (err=%v), want HOT:86", v, err)
	}
	b, err := EvalExpression("telemetry.cpu > 80 && telemetry.mem < 50", lookup)
	if err != nil || b != true {
		t.Fatalf("got %v (err=%v), want true", b, err)
	}

	// Cycle detection.
	exprs := map[string]string{
		"a": "var.b + 1",
		"b": "var.a + 1",
		"c": "round(telemetry.cpu, 0)",
	}
	limiter := NewExprRateLimiter(2)
	vars, errs := ResolveExpressionVars(exprs, func(s string) any { return 85.6 }, limiter)
	if errs["a"] == nil && errs["b"] == nil {
		t.Fatalf("expected circular dependency error, got errs=%v vars=%v", errs, vars)
	}
	if vars["c"] != 86.0 {
		t.Fatalf("expected non-cyclic var c=86, got %v", vars["c"])
	}

	// Rate limiter caps rapid re-evaluation.
	allowed1, _ := limiter.Allow("k", time.Unix(10, 0))
	allowed2, _ := limiter.Allow("k", time.Unix(10, 0))
	allowed3, _ := limiter.Allow("k", time.Unix(10, 0))
	if !allowed1 || !allowed2 || allowed3 {
		t.Fatalf("expected rate limit on 3rd eval: %v %v %v", allowed1, allowed2, allowed3)
	}
}

func TestFeedbackSubscribeUnsubscribeLeakFree(t *testing.T) {
	t.Parallel()
	tr := NewCollectorTracker()
	tr.Subscribe("client-1", []string{"cpu", "gpu", "cpu"})
	tr.Subscribe("client-2", []string{"cpu"})
	if tr.RefCount("cpu") != 2 || tr.RefCount("gpu") != 1 {
		t.Fatalf("unexpected refcounts: %v", tr.ActiveMetrics())
	}
	tr.Subscribe("client-1", []string{"mem"})
	if tr.IsActive("gpu") || tr.RefCount("cpu") != 1 || tr.RefCount("mem") != 1 {
		t.Fatalf("expected gpu deactivated on resubscribe: %v", tr.ActiveMetrics())
	}
	tr.Unsubscribe("client-1")
	tr.Unsubscribe("client-2")
	if len(tr.ActiveMetrics()) != 0 {
		t.Fatalf("expected zero leaked metric subscriptions, got %v", tr.ActiveMetrics())
	}
}

func TestEngineStickyProfilesTriggersAndWindowRouter(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	deck := st.GetDeck()
	deck.Pages[1].ActiveAppRule = "code"
	deck.StickyWidgets[0].ProfileOverrides = map[string]domain.GridPlacement{
		"phone": {Col: 0, Row: 0, ColSpan: 2, RowSpan: 1},
	}
	deck.Collections = append(deck.Collections, domain.TriggerCollection{
		ID: "col-test", Name: "Test", Enabled: true,
		Triggers: []domain.Trigger{
			{
				ID: "tr-loop", Enabled: true, Event: "on_client_connect", MaxLoops: 3,
				Actions: []domain.TriggerStep{{Kind: "set_var", Target: "last_event", Value: "connected"}},
			},
		},
	})
	if err := st.SaveDeck(deck); err != nil {
		t.Fatalf("SaveDeck: %v", err)
	}

	hub := transport.NewHub(32)
	eng := NewEngine(st, nil, hub, providers.Bundle{}, nil)

	// Sticky widget resolves on second page too.
	_, widgets := ResolvePageWidgets(st.GetDeck(), "control", "phone")
	foundSticky := false
	for _, w := range widgets {
		if w.ID == "sticky-clock" && w.Sticky {
			foundSticky = true
		}
	}
	if !foundSticky {
		t.Fatal("expected sticky widget on page 'control'")
	}

	// Telemetry triggers cached feedback + high-CPU alert trigger.
	eng.UpdateTelemetry(context.Background(), domain.TelemetrySnapshot{CPUPercent: 95, MemPercent: 50})
	tiles := eng.AgentTiles()
	if tiles["agent-1"].State != "blocked" {
		t.Fatalf("expected high-cpu trigger to mark agent-1 blocked, got %+v", tiles["agent-1"])
	}

	// Active window auto-routes page.
	eng.SetActiveWindow(context.Background(), providers.WindowInfo{AppID: "VSCode", Title: "main.go"})
	if st.GetDeck().ActivePageID != "control" {
		t.Fatalf("expected active-window router to switch to 'control', got %q", st.GetDeck().ActivePageID)
	}

	// Allowlist enforcement.
	if _, err := eng.ExecuteAllowlistedAction(context.Background(), "not_allowed"); err == nil {
		t.Fatal("expected non-allowlisted action to be rejected")
	}
	eng.FireEvent(context.Background(), "on_client_connect", nil)
	if got := eng.lookupCachedIdent("var.last_event"); got != "connected" {
		t.Fatalf("expected trigger set_var last_event=connected, got %v", got)
	}

	// Verify least-privilege guest restrictions on HandleCommand.
	guest := transport.DeviceContext{
		Device: domain.PairedDevice{ID: "dev-guest", Owner: false, Scopes: domain.DefaultNonOwnerScopes()},
		Scopes: domain.DefaultNonOwnerScopes(),
	}
	for _, req := range []transport.CommandRequest{
		{Action: "page.select", Target: "overview"},
		{Action: "approval.respond", Target: "apr-1", Params: map[string]any{"approved": true}},
		{Action: "note.create", Params: map[string]any{"text": "spam"}},
	} {
		if _, code, err := eng.HandleCommand(context.Background(), guest, req); err == nil || code != 403 {
			t.Fatalf("expected 403 for guest %s, got code=%d err=%v", req.Action, code, err)
		}
	}

	// Verify HighRisk macro requires ARMED interlock even with macros:exec.
	d2 := st.GetDeck()
	d2.Macros = append(d2.Macros, domain.MacroDef{ID: "danger", Label: "Danger", Command: "echo", Args: []string{"hi"}, HighRisk: true})
	_ = st.SaveDeck(d2)
	eng.SetArmVerifier(func(tok, devID string, scope domain.Scope) bool {
		return tok == "ok-arm" && scope == domain.ScopeOpsAdmin
	})
	macroDev := transport.DeviceContext{
		Device: domain.PairedDevice{ID: "dev-m", Scopes: []domain.Scope{domain.ScopeMacrosExec}},
		Scopes: []domain.Scope{domain.ScopeMacrosExec},
	}
	if _, code, err := eng.HandleCommand(context.Background(), macroDev, transport.CommandRequest{Action: "macro.exec", Target: "danger"}); err == nil || code != 403 {
		t.Fatalf("expected 403 for unarmed high-risk macro, got code=%d err=%v", code, err)
	}
}

type fakeFeeds struct {
	clip string
	err  error
}

func (f *fakeFeeds) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true}
}
func (f *fakeFeeds) Fetch(context.Context) (providers.FeedSnapshot, error) {
	return providers.FeedSnapshot{}, nil
}
func (f *fakeFeeds) ReadClipboard(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.clip, nil
}
func (f *fakeFeeds) WriteClipboard(_ context.Context, text string) error {
	if f.err != nil {
		return f.err
	}
	f.clip = text
	return nil
}
func (f *fakeFeeds) ListFiles() ([]providers.FileEntry, error) { return nil, nil }
func (f *fakeFeeds) SaveFile(string, []byte) (providers.FileEntry, error) {
	return providers.FileEntry{}, nil
}
func (f *fakeFeeds) OpenFilePath(string) (string, error) { return "", nil }
func (f *fakeFeeds) RunMacro(context.Context, providers.MacroAction) (string, error) {
	return "ran", nil
}

type fakeMirror struct{}

func (fakeMirror) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true}
}
func (fakeMirror) Displays() []string                                    { return []string{"DP-1", "HDMI-A-1"} }
func (fakeMirror) CaptureJPEG(context.Context, int, int) ([]byte, error) { return nil, nil }

func TestEngineNewFeaturesClipboardMacrosFeedbacksAndTiles(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	ff := &fakeFeeds{clip: strings.Repeat("é", 40000)} // > 65536 bytes UTF-8
	hub := transport.NewHub(32)
	eng := NewEngine(st, nil, hub, providers.Bundle{Feeds: ff, Mirror: fakeMirror{}}, nil)

	// Feedback boolean LabelFormat.
	w := domain.MultiSpanWidget{
		ID: "w-fb",
		Feedbacks: []domain.Feedback{{
			ID: "fb1", Kind: "boolean", Expression: "telemetry.netRx > 100",
			TrueStyle: "ok", FalseStyle: "muted", LabelFormat: "RX:{val}",
		}},
	}
	fbs := EvaluateWidgetFeedbacks(w, func(id string) any {
		if id == "telemetry.netRx" {
			return 512.0
		}
		return nil
	})
	if len(fbs) != 1 || fbs[0].Style != "ok" || fbs[0].Label != "RX:true" {
		t.Fatalf("unexpected feedback result: %+v", fbs)
	}

	// Clipboard scope enforcement + UTF-8 truncation cap.
	guest := transport.DeviceContext{Device: domain.PairedDevice{ID: "g1"}, Scopes: domain.DefaultNonOwnerScopes()}
	if _, code, err := eng.HandleCommand(context.Background(), guest, transport.CommandRequest{Action: "clipboard.read"}); err == nil || code != 403 {
		t.Fatalf("expected 403 on clipboard.read for guest, got %d %v", code, err)
	}
	kbd := transport.DeviceContext{Device: domain.PairedDevice{ID: "k1"}, Scopes: []domain.Scope{domain.ScopeInputKeyboard}}
	rawRead, code, err := eng.HandleCommand(context.Background(), kbd, transport.CommandRequest{Action: "clipboard.read"})
	if err != nil || code != 200 {
		t.Fatalf("clipboard.read failed: %d %v", code, err)
	}
	rm := rawRead.(map[string]any)
	if !rm["truncated"].(bool) || len(rm["text"].(string)) > 65536 {
		t.Fatalf("expected truncated <= 65536B clipboard read, got len=%d truncated=%v", len(rm["text"].(string)), rm["truncated"])
	}
	if _, code, err := eng.HandleCommand(context.Background(), kbd, transport.CommandRequest{Action: "clipboard.write", Params: map[string]any{"text": strings.Repeat("a", 65537)}}); err == nil || code != 400 {
		t.Fatalf("expected 400 for >64KB clipboard.write, got %d %v", code, err)
	}
	if _, code, err := eng.HandleCommand(context.Background(), kbd, transport.CommandRequest{Action: "clipboard.write", Params: map[string]any{"text": "hello"}}); err != nil || code != 200 || ff.clip != "hello" {
		t.Fatalf("clipboard.write failed: code=%d err=%v clip=%q", code, err, ff.clip)
	}
	ff.err = errors.New("xclip missing")
	if _, code, err := eng.HandleCommand(context.Background(), kbd, transport.CommandRequest{Action: "clipboard.read"}); err == nil || code != 503 {
		t.Fatalf("expected 503 when clipboard unavailable, got %d %v", code, err)
	}

	// mirror.displays requires mirror:view.
	if _, code, _ := eng.HandleCommand(context.Background(), guest, transport.CommandRequest{Action: "mirror.displays"}); code != 403 {
		t.Fatalf("expected 403 for guest mirror.displays, got %d", code)
	}
	md := transport.DeviceContext{Device: domain.PairedDevice{ID: "m1"}, Scopes: []domain.Scope{domain.ScopeMirrorView}}
	dispOut, code, err := eng.HandleCommand(context.Background(), md, transport.CommandRequest{Action: "mirror.displays"})
	if err != nil || code != 200 || len(dispOut.(map[string]any)["displays"].([]string)) != 2 {
		t.Fatalf("unexpected mirror.displays result: %d %v %+v", code, err, dispOut)
	}

	// Transitive HighRisk ARMED interlock on nested macro steps.
	d := st.GetDeck()
	d.Macros = append(d.Macros,
		domain.MacroDef{ID: "leaf-danger", Label: "Leaf", Command: "echo", HighRisk: true},
		domain.MacroDef{ID: "wrapper", Label: "Wrap", Steps: []domain.MacroStep{
			{Kind: "note", Target: "before-step"},
			{Kind: "delay", DelayMs: 1},
			{Kind: "macro", Target: "leaf-danger"},
		}},
	)
	if err := st.SaveDeck(d); err != nil {
		t.Fatalf("SaveDeck: %v", err)
	}
	eng.SetArmVerifier(func(tok, devID string, scope domain.Scope) bool {
		return tok == "arm-yes" && scope == domain.ScopeOpsAdmin
	})
	macOnlyDev := transport.DeviceContext{Device: domain.PairedDevice{ID: "d1"}, Scopes: []domain.Scope{domain.ScopeMacrosExec}}
	if _, code, _ := eng.HandleCommand(context.Background(), macOnlyDev, transport.CommandRequest{Action: "macro.exec", Target: "wrapper", ArmToken: "arm-yes"}); code != 403 {
		t.Fatalf("expected 403 for device lacking ops:admin even with armToken, got %d", code)
	}
	macDev := transport.DeviceContext{Device: domain.PairedDevice{ID: "d1"}, Scopes: []domain.Scope{domain.ScopeMacrosExec, domain.ScopeOpsAdmin}}
	if _, code, _ := eng.HandleCommand(context.Background(), macDev, transport.CommandRequest{Action: "macro.exec", Target: "wrapper"}); code != 403 {
		t.Fatalf("expected 403 for transitive unarmed high-risk macro, got %d", code)
	}
	if _, code, err := eng.HandleCommand(context.Background(), macDev, transport.CommandRequest{Action: "macro.exec", Target: "wrapper", ArmToken: "arm-yes"}); err != nil || code != 200 {
		t.Fatalf("expected 200 for armed transitive macro, got %d %v", code, err)
	}

	// Tile step cap + ClearTileStatus + SendNotification + state.sync feedbacks/vars.
	eng.SetTileStatus(domain.AgentTileStatus{TileID: "t1", State: "running", AgentName: "A"})
	for i := 0; i < 6; i++ {
		eng.AppendTileStep("t1", "milestone", "done")
	}
	if len(eng.AgentTiles()["t1"].Steps) != 5 {
		t.Fatalf("expected 5 steps cap, got %d", len(eng.AgentTiles()["t1"].Steps))
	}
	eng.SendNotification("Heads up", "Build done", "ok")
	if !eng.ClearTileStatus("t1") {
		t.Fatal("expected ClearTileStatus to return true")
	}
	if eng.ClearTileStatus("t1") {
		t.Fatal("expected second ClearTileStatus to return false")
	}
	syncRaw, code, err := eng.HandleCommand(context.Background(), guest, transport.CommandRequest{Action: "state.sync"})
	if err != nil || code != 200 {
		t.Fatalf("state.sync failed: %d %v", code, err)
	}
	sm := syncRaw.(map[string]any)
	if _, ok := sm["feedbacks"]; !ok {
		t.Fatalf("state.sync missing feedbacks: %+v", sm)
	}
	if _, ok := sm["vars"]; !ok {
		t.Fatalf("state.sync missing vars: %+v", sm)
	}
	if _, ok := sm["audioProfiles"]; !ok {
		t.Fatalf("state.sync missing audioProfiles: %+v", sm)
	}
	if _, ok := sm["activeAudioProfile"]; !ok {
		t.Fatalf("state.sync missing activeAudioProfile: %+v", sm)
	}
}

type fakeAudioProvider struct {
	state         providers.AudioState
	stateErr      error
	masterVolErr  error
	masterMuteErr error
	appVolErr     map[string]error
	appMuteErr    map[string]error
}

func (f *fakeAudioProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "fake-audio"}
}

func (f *fakeAudioProvider) State(context.Context) (providers.AudioState, error) {
	if f.stateErr != nil {
		return providers.AudioState{}, f.stateErr
	}
	cp := f.state
	cp.Apps = append([]providers.AudioApp(nil), f.state.Apps...)
	return cp, nil
}

func (f *fakeAudioProvider) SetMasterVolume(_ context.Context, vol float64) error {
	if f.masterVolErr != nil {
		return f.masterVolErr
	}
	f.state.MasterVolume = vol
	return nil
}

func (f *fakeAudioProvider) SetMasterMute(_ context.Context, muted bool) error {
	if f.masterMuteErr != nil {
		return f.masterMuteErr
	}
	f.state.MasterMuted = muted
	return nil
}

func (f *fakeAudioProvider) SetAppVolume(_ context.Context, appID string, vol float64) error {
	if err := f.appVolErr[appID]; err != nil {
		return err
	}
	for i := range f.state.Apps {
		if f.state.Apps[i].ID == appID {
			f.state.Apps[i].Volume = vol
			return nil
		}
	}
	return errors.New("app not found")
}

func (f *fakeAudioProvider) SetAppMute(_ context.Context, appID string, muted bool) error {
	if err := f.appMuteErr[appID]; err != nil {
		return err
	}
	for i := range f.state.Apps {
		if f.state.Apps[i].ID == appID {
			f.state.Apps[i].Muted = muted
			return nil
		}
	}
	return errors.New("app not found")
}

func TestAudioProfilesApplyRulesWarningsAndEvents(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.New(dir, 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	fa := &fakeAudioProvider{
		state: providers.AudioState{
			MasterVolume: 0.50,
			MasterMuted:  false,
			OutputDevice: "alsa_output.pci",
			Apps: []providers.AudioApp{
				{ID: "10", Name: "Mozilla Firefox", Volume: 0.90, Muted: false},
				{ID: "22", Name: "Discord Voice", Volume: 0.80, Muted: false},
			},
		},
		appMuteErr: map[string]error{"22": errors.New("transient pipewire error")},
	}
	hub := transport.NewHub(32)
	eng := NewEngine(st, nil, hub, providers.Bundle{Audio: fa}, nil)

	// Default seeded profiles exist (focus, call, stream).
	profiles, active := eng.ListAudioProfiles("dev-a")
	if len(profiles) != 3 || active != "" {
		t.Fatalf("expected 3 default profiles and empty active, got len=%d active=%q", len(profiles), active)
	}

	// Update "call" profile with per-app rules: exact AppID, case-insensitive Name substring, and unmatched app.
	_, err = eng.SaveAudioProfileSnapshot(context.Background(), "call", "Call", "", &domain.AudioRoutingProfile{
		ID:           "call",
		Name:         "Call",
		MasterVolume: 0.70,
		MasterMuted:  false,
		Apps: []domain.AudioAppRule{
			{AppID: "10", Name: "Browser", Volume: 0.20, Muted: true},
			{AppID: "999", Name: "discord", Volume: 1.00, Muted: false}, // falls back to case-insensitive Name substring
			{Name: "OBS Studio", Volume: 0.50, Muted: false},            // unmatched -> warning
		},
	})
	if err != nil {
		t.Fatalf("SaveAudioProfileSnapshot explicit: %v", err)
	}

	// Apply Focus, Call, Stream across per-client devices and verify hub envelopes.
	_, seqBefore := hub.PollSince(context.Background(), 0, []domain.Scope{domain.ScopeHUDView}, 0)
	_ = seqBefore
	seq := uint64(0)
	if s, _ := hub.PollSince(context.Background(), 0, []domain.Scope{domain.ScopeHUDView}, 0); s > 0 {
		seq = s
	}

	stFocus, warnFocus, err := eng.ApplyAudioProfile(context.Background(), "dev-a", "Focus")
	if err != nil {
		t.Fatalf("ApplyAudioProfile focus: %v", err)
	}
	if len(warnFocus) != 0 || stFocus.MasterVolume != 0.35 || stFocus.MasterMuted {
		t.Fatalf("unexpected focus state: %+v warnings=%v", stFocus, warnFocus)
	}

	stCall, warnCall, err := eng.ApplyAudioProfile(context.Background(), "dev-b", "call")
	if err != nil {
		t.Fatalf("ApplyAudioProfile call: %v", err)
	}
	if stCall.MasterVolume != 0.70 {
		t.Fatalf("expected call masterVolume 0.70, got %v", stCall.MasterVolume)
	}
	if fa.state.Apps[0].Volume != 0.20 || !fa.state.Apps[0].Muted {
		t.Fatalf("expected Firefox muted at 0.20, got %+v", fa.state.Apps[0])
	}
	if fa.state.Apps[1].Volume != 1.00 {
		t.Fatalf("expected Discord volume 1.00 via substring match, got %+v", fa.state.Apps[1])
	}
	// Expect 2 warnings: one for Discord SetAppMute error, one for unmatched OBS Studio.
	if len(warnCall) != 2 {
		t.Fatalf("expected 2 warnings on call apply, got %v", warnCall)
	}

	stStream, _, err := eng.ApplyAudioProfile(context.Background(), "dev-a", "stream")
	if err != nil {
		t.Fatalf("ApplyAudioProfile stream: %v", err)
	}
	if stStream.MasterVolume != 0.85 {
		t.Fatalf("expected stream masterVolume 0.85, got %v", stStream.MasterVolume)
	}

	// Verify per-client active tracking isolation.
	if _, gotA := eng.ListAudioProfiles("dev-a"); gotA != "stream" {
		t.Fatalf("expected dev-a active=stream, got %q", gotA)
	}
	if _, gotB := eng.ListAudioProfiles("dev-b"); gotB != "call" {
		t.Fatalf("expected dev-b active=call, got %q", gotB)
	}
	syncA := eng.StateSyncPayload("dev-a")
	if syncA["activeAudioProfile"] != "stream" {
		t.Fatalf("expected StateSyncPayload dev-a activeAudioProfile=stream, got %v", syncA["activeAudioProfile"])
	}

	// Verify audio.profile.applied envelopes were published.
	_, envs := hub.PollSince(context.Background(), seq, []domain.Scope{domain.ScopeHUDView}, 0)
	appliedCount := 0
	for _, env := range envs {
		if env.Type == "audio.profile.applied" {
			appliedCount++
		}
	}
	if appliedCount != 3 {
		t.Fatalf("expected 3 audio.profile.applied envelopes, got %d", appliedCount)
	}

	// Missing profile returns ErrAudioProfileNotFound.
	if _, _, err := eng.ApplyAudioProfile(context.Background(), "dev-a", "nonexistent"); !errors.Is(err, ErrAudioProfileNotFound) {
		t.Fatalf("expected ErrAudioProfileNotFound, got %v", err)
	}

	// Unavailable audio provider returns ErrAudioProviderUnavailable.
	engNoAudio := NewEngine(st, nil, hub, providers.Bundle{}, nil)
	if _, _, err := engNoAudio.ApplyAudioProfile(context.Background(), "dev-a", "focus"); !errors.Is(err, ErrAudioProviderUnavailable) {
		t.Fatalf("expected ErrAudioProviderUnavailable, got %v", err)
	}
}

func TestAudioProfileSnapshotPersistenceAndDelete(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.New(dir, 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	fa := &fakeAudioProvider{
		state: providers.AudioState{
			MasterVolume: 0.62,
			MasterMuted:  true,
			OutputDevice: "hdmi-out",
			Apps: []providers.AudioApp{
				{ID: "7", Name: "Spotify", Volume: 0.45, Muted: false},
			},
		},
	}
	hub := transport.NewHub(32)
	eng := NewEngine(st, nil, hub, providers.Bundle{Audio: fa}, nil)

	// Validation rejects invalid explicit profiles.
	for _, bad := range []*domain.AudioRoutingProfile{
		{ID: "", Name: "NoID", MasterVolume: 0.5},
		{ID: "bad-name", Name: "", MasterVolume: 0.5},
		{ID: "bad-vol", Name: "BadVol", MasterVolume: 1.75},
		{ID: "bad-app", Name: "BadApp", MasterVolume: 0.5, Apps: []domain.AudioAppRule{{Name: "X", Volume: -0.1}}},
	} {
		if _, err := eng.SaveAudioProfileSnapshot(context.Background(), bad.ID, bad.Name, "", bad); err == nil {
			t.Fatalf("expected validation error for profile %+v", bad)
		}
	}

	// Live snapshot capture saves atomically via store.UpdateDeck.
	snap, err := eng.SaveAudioProfileSnapshot(context.Background(), "late-night", "Late Night", "dev-1", nil)
	if err != nil {
		t.Fatalf("SaveAudioProfileSnapshot live: %v", err)
	}
	if snap.MasterVolume != 0.62 || !snap.MasterMuted || snap.OutputDevice != "hdmi-out" || len(snap.Apps) != 1 || snap.Apps[0].Name != "Spotify" {
		t.Fatalf("unexpected live snapshot: %+v", snap)
	}

	// Snapshot update on existing profile preserves Name if omitted.
	fa.state.MasterVolume = 0.25
	updatedSnap, err := eng.SaveAudioProfileSnapshot(context.Background(), "late-night", "", "", nil)
	if err != nil {
		t.Fatalf("SaveAudioProfileSnapshot update: %v", err)
	}
	if updatedSnap.Name != "Late Night" || updatedSnap.ClientID != "dev-1" || updatedSnap.MasterVolume != 0.25 {
		t.Fatalf("expected preserved Name/ClientID and updated volume, got %+v", updatedSnap)
	}

	// Verify atomic persistence across store reopen.
	reopened, err := store.New(dir, 2)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	foundPersisted := false
	for _, ap := range reopened.GetDeck().AudioProfiles {
		if ap.ID == "late-night" && ap.MasterVolume == 0.25 {
			foundPersisted = true
		}
	}
	if !foundPersisted {
		t.Fatalf("late-night snapshot not persisted to deck.json: %+v", reopened.GetDeck().AudioProfiles)
	}

	// Apply, then delete custom profile -> clears activeAudioProfiles and publishes deck.updated.
	if _, _, err := eng.ApplyAudioProfile(context.Background(), "dev-1", "late-night"); err != nil {
		t.Fatalf("apply late-night: %v", err)
	}
	seq, _ := hub.PollSince(context.Background(), 0, []domain.Scope{domain.ScopeHUDView}, 0)
	if err := eng.DeleteAudioProfile(context.Background(), "late-night"); err != nil {
		t.Fatalf("DeleteAudioProfile: %v", err)
	}
	if _, active := eng.ListAudioProfiles("dev-1"); active != "" {
		t.Fatalf("expected active profile cleared after delete, got %q", active)
	}
	_, envs := hub.PollSince(context.Background(), seq, []domain.Scope{domain.ScopeHUDView}, 0)
	hasDeckUpdated := false
	for _, env := range envs {
		if env.Type == "deck.updated" {
			hasDeckUpdated = true
		}
	}
	if !hasDeckUpdated {
		t.Fatal("expected deck.updated envelope on DeleteAudioProfile")
	}
	if err := eng.DeleteAudioProfile(context.Background(), "late-night"); !errors.Is(err, ErrAudioProfileNotFound) {
		t.Fatalf("expected ErrAudioProfileNotFound on second delete, got %v", err)
	}
}

func TestMacroAudioProfileStepsAndCommandScopes(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	fa := &fakeAudioProvider{
		state: providers.AudioState{MasterVolume: 0.50, MasterMuted: true},
	}
	hub := transport.NewHub(32)
	eng := NewEngine(st, nil, hub, providers.Bundle{Audio: fa}, nil)

	// Register macros using both Target="profile"+Args and shorthand Target="profile:<id>".
	if _, err := st.UpdateDeck(func(d *domain.Deck) error {
		d.Macros = append(d.Macros,
			domain.MacroDef{
				ID:    "macro-focus",
				Label: "Focus Audio",
				Steps: []domain.MacroStep{{Kind: "audio", Target: "profile", Args: []string{"focus"}}},
			},
			domain.MacroDef{
				ID:    "macro-stream",
				Label: "Stream Audio",
				Steps: []domain.MacroStep{{Kind: "audio", Target: "profile:stream"}},
			},
			domain.MacroDef{
				ID:    "macro-missing-profile",
				Label: "Missing Audio Profile",
				Steps: []domain.MacroStep{{Kind: "audio", Target: "profile:does-not-exist"}},
			},
		)
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck macros: %v", err)
	}

	macDev := transport.DeviceContext{
		Device: domain.PairedDevice{ID: "mac-1", Scopes: []domain.Scope{domain.ScopeMacrosExec}},
		Scopes: []domain.Scope{domain.ScopeMacrosExec},
	}
	if _, code, err := eng.HandleCommand(context.Background(), macDev, transport.CommandRequest{Action: "macro.exec", Target: "macro-focus"}); err != nil || code != 200 {
		t.Fatalf("macro-focus failed: code=%d err=%v", code, err)
	}
	if fa.state.MasterVolume != 0.35 || fa.state.MasterMuted {
		t.Fatalf("expected macro-focus to apply 0.35 unmuted, got %+v", fa.state)
	}
	if _, activeDefault := eng.ListAudioProfiles(""); activeDefault != "focus" {
		t.Fatalf("expected default active profile 'focus' after macro, got %q", activeDefault)
	}

	if _, code, err := eng.HandleCommand(context.Background(), macDev, transport.CommandRequest{Action: "macro.exec", Target: "macro-stream"}); err != nil || code != 200 {
		t.Fatalf("macro-stream failed: code=%d err=%v", code, err)
	}
	if fa.state.MasterVolume != 0.85 {
		t.Fatalf("expected macro-stream to apply 0.85, got %+v", fa.state)
	}

	if _, code, err := eng.HandleCommand(context.Background(), macDev, transport.CommandRequest{Action: "macro.exec", Target: "macro-missing-profile"}); err == nil || code != 400 {
		t.Fatalf("expected 400 error propagation for missing profile in macro, got code=%d err=%v", code, err)
	}

	// Scope enforcement: guest has hud:view + telemetry:read (no audio:write).
	guest := transport.DeviceContext{
		Device: domain.PairedDevice{ID: "guest-1", Scopes: domain.DefaultNonOwnerScopes()},
		Scopes: domain.DefaultNonOwnerScopes(),
	}
	noScopes := transport.DeviceContext{
		Device: domain.PairedDevice{ID: "none-1"},
	}

	// audio.profiles.list requires hud:view.
	if _, code, err := eng.HandleCommand(context.Background(), noScopes, transport.CommandRequest{Action: "audio.profiles.list"}); err == nil || code != 403 {
		t.Fatalf("expected 403 on audio.profiles.list without hud:view, got code=%d err=%v", code, err)
	}
	listRaw, code, err := eng.HandleCommand(context.Background(), guest, transport.CommandRequest{Action: "audio.profiles.list"})
	if err != nil || code != 200 {
		t.Fatalf("expected 200 on audio.profiles.list with hud:view, got code=%d err=%v", code, err)
	}
	listMap := listRaw.(map[string]any)
	if len(listMap["profiles"].([]domain.AudioRoutingProfile)) != 3 || listMap["activeProfile"] != "stream" {
		t.Fatalf("unexpected audio.profiles.list response: %+v", listMap)
	}

	// audio:write required for apply, save, delete.
	for _, req := range []transport.CommandRequest{
		{Action: "audio.profile.apply", Target: "focus"},
		{Action: "audio.profile.save", Target: "custom", Params: map[string]any{"name": "Custom", "masterVolume": 0.4}},
		{Action: "audio.profile.delete", Target: "focus"},
	} {
		if _, code, err := eng.HandleCommand(context.Background(), guest, req); err == nil || code != 403 {
			t.Fatalf("expected 403 for guest on %s, got code=%d err=%v", req.Action, code, err)
		}
	}

	// Authorized audio:write command roundtrip.
	audioDev := transport.DeviceContext{
		Device: domain.PairedDevice{ID: "aud-1", Scopes: []domain.Scope{domain.ScopeHUDView, domain.ScopeAudioWrite}},
		Scopes: []domain.Scope{domain.ScopeHUDView, domain.ScopeAudioWrite},
	}
	if _, code, err := eng.HandleCommand(context.Background(), audioDev, transport.CommandRequest{
		Action: "audio.profile.save",
		Target: "studio",
		Params: map[string]any{"name": "Studio", "masterVolume": 0.65, "masterMuted": false},
	}); err != nil || code != 200 {
		t.Fatalf("audio.profile.save explicit failed: code=%d err=%v", code, err)
	}
	applyRaw, code, err := eng.HandleCommand(context.Background(), audioDev, transport.CommandRequest{
		Action: "audio.profile.apply",
		Target: "studio",
	})
	if err != nil || code != 200 {
		t.Fatalf("audio.profile.apply failed: code=%d err=%v", code, err)
	}
	applyMap := applyRaw.(map[string]any)
	if applyMap["profileId"] != "studio" || fa.state.MasterVolume != 0.65 {
		t.Fatalf("unexpected apply response: %+v state=%+v", applyMap, fa.state)
	}
	if _, code, err := eng.HandleCommand(context.Background(), audioDev, transport.CommandRequest{
		Action: "audio.profile.delete",
		Target: "studio",
	}); err != nil || code != 200 {
		t.Fatalf("audio.profile.delete failed: code=%d err=%v", code, err)
	}
}

func TestAudioProfileSaveProfileIDParamAndEmptyRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.New(dir, 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	fa := &fakeAudioProvider{
		state: providers.AudioState{MasterVolume: 0.45, MasterMuted: false},
	}
	hub := transport.NewHub(32)
	eng := NewEngine(st, nil, hub, providers.Bundle{Audio: fa}, nil)

	audioDev := transport.DeviceContext{
		Device: domain.PairedDevice{ID: "aud-1", Scopes: []domain.Scope{domain.ScopeHUDView, domain.ScopeAudioWrite}},
		Scopes: []domain.Scope{domain.ScopeHUDView, domain.ScopeAudioWrite},
	}

	// audio.profile.save with profileId param and empty Target.
	savedRaw, code, err := eng.HandleCommand(context.Background(), audioDev, transport.CommandRequest{
		Action: "audio.profile.save",
		Params: map[string]any{
			"profileId":    "late-podcast",
			"name":         "Late Podcast",
			"masterVolume": 0.55,
			"masterMuted":  true,
		},
	})
	if err != nil || code != 200 {
		t.Fatalf("audio.profile.save via profileId failed: code=%d err=%v", code, err)
	}
	savedProf, ok := savedRaw.(domain.AudioRoutingProfile)
	if !ok || savedProf.ID != "late-podcast" || savedProf.Name != "Late Podcast" || savedProf.MasterVolume != 0.55 || !savedProf.MasterMuted {
		t.Fatalf("unexpected saved profile: %#v", savedRaw)
	}

	// Delete all audio profiles and verify explicit empty slice round-trips on store reopen.
	profiles, _ := eng.ListAudioProfiles("aud-1")
	for _, ap := range profiles {
		if _, code, err := eng.HandleCommand(context.Background(), audioDev, transport.CommandRequest{
			Action: "audio.profile.delete",
			Params: map[string]any{"profileId": ap.ID},
		}); err != nil || code != 200 {
			t.Fatalf("audio.profile.delete(%q) failed: code=%d err=%v", ap.ID, code, err)
		}
	}

	reopened, err := store.New(dir, 2)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	got := reopened.GetDeck().AudioProfiles
	if got == nil || len(got) != 0 {
		t.Fatalf("expected explicit empty audioProfiles preserved across reopen, got %#v", got)
	}
}
