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
	eng.SetArmVerifier(func(tok, devID string, scope domain.Scope) bool { return tok == "ok-arm" && scope == domain.ScopeOpsAdmin })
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

func (f *fakeFeeds) Capability() providers.CapabilityInfo { return providers.CapabilityInfo{Available: true} }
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
func (f *fakeFeeds) ListFiles() ([]providers.FileEntry, error)                { return nil, nil }
func (f *fakeFeeds) SaveFile(string, []byte) (providers.FileEntry, error)     { return providers.FileEntry{}, nil }
func (f *fakeFeeds) OpenFilePath(string) (string, error)                      { return "", nil }
func (f *fakeFeeds) RunMacro(context.Context, providers.MacroAction) (string, error) { return "ran", nil }

type fakeMirror struct{}

func (fakeMirror) Capability() providers.CapabilityInfo            { return providers.CapabilityInfo{Available: true} }
func (fakeMirror) Displays() []string                              { return []string{"DP-1", "HDMI-A-1"} }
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
	macDev := transport.DeviceContext{Device: domain.PairedDevice{ID: "d1"}, Scopes: []domain.Scope{domain.ScopeMacrosExec}}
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
}
