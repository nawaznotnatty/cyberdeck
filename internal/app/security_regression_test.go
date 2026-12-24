package app

import (
	"context"
	"errors"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

type errStateAudio struct {
	stateErr error
}

func (f *errStateAudio) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true}
}
func (f *errStateAudio) State(context.Context) (providers.AudioState, error) {
	return providers.AudioState{}, f.stateErr
}
func (f *errStateAudio) SetMasterVolume(context.Context, float64) error { return nil }
func (f *errStateAudio) SetMasterMute(context.Context, bool) error      { return nil }
func (f *errStateAudio) SetAppVolume(context.Context, string, float64) error {
	return nil
}
func (f *errStateAudio) SetAppMute(context.Context, string, bool) error { return nil }

func TestStateSyncScopeFilteringAndHighRiskAllowlist(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	if _, err := st.UpdateDeck(func(d *domain.Deck) error {
		d.Macros = append(d.Macros, domain.MacroDef{ID: "hr", Label: "HR", Command: "echo", HighRisk: true})
		d.AllowlistedMCP = append(d.AllowlistedMCP, "hr")
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck: %v", err)
	}

	eng := NewEngine(st, nil, transport.NewHub(16), providers.Bundle{}, nil)

	noScope := transport.DeviceContext{Device: domain.PairedDevice{ID: "d0"}}
	if _, code, _ := eng.HandleCommand(context.Background(), noScope, transport.CommandRequest{Action: "state.sync"}); code != http.StatusForbidden {
		t.Fatalf("expected 403 for state.sync without hud:view, got %d", code)
	}

	hudOnly := transport.DeviceContext{Device: domain.PairedDevice{ID: "d1"}, Scopes: []domain.Scope{domain.ScopeHUDView}}
	raw, code, err := eng.HandleCommand(context.Background(), hudOnly, transport.CommandRequest{Action: "state.sync"})
	if err != nil || code != http.StatusOK {
		t.Fatalf("state.sync hudOnly: code=%d err=%v", code, err)
	}
	m := raw.(map[string]any)
	if _, ok := m["audioPeak"]; ok {
		t.Fatal("hud:view-only state.sync must omit audioPeak")
	}
	if _, ok := m["agentBudget"]; ok {
		t.Fatal("hud:view-only state.sync must omit agentBudget")
	}

	telDev := transport.DeviceContext{Device: domain.PairedDevice{ID: "d2"}, Scopes: domain.DefaultNonOwnerScopes()}
	rawTel, code, err := eng.HandleCommand(context.Background(), telDev, transport.CommandRequest{Action: "state.sync"})
	if err != nil || code != http.StatusOK {
		t.Fatalf("state.sync telemetry: code=%d err=%v", code, err)
	}
	mTel := rawTel.(map[string]any)
	if _, ok := mTel["audioPeak"]; !ok {
		t.Fatal("telemetry:read state.sync must include audioPeak")
	}
	if _, ok := mTel["agentBudget"]; !ok {
		t.Fatal("telemetry:read state.sync must include agentBudget")
	}

	if _, err := eng.ExecuteAllowlistedAction(context.Background(), "hr"); err == nil {
		t.Fatal("expected ExecuteAllowlistedAction to reject high-risk macro")
	}
}

func TestAudioValidationAndTallyPreserveOnStateErr(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	aud := &errStateAudio{stateErr: errors.New("pipewire gone")}
	eng := NewEngine(st, nil, transport.NewHub(8), providers.Bundle{Audio: aud}, nil)
	eng.SetTally(map[string]any{"muted": true})

	dev := transport.DeviceContext{Device: domain.PairedDevice{ID: "d1"}, Scopes: []domain.Scope{domain.ScopeAudioWrite}}
	for _, bad := range []float64{math.NaN(), math.Inf(1), -0.1, 1.6} {
		if _, code, err := eng.HandleCommand(context.Background(), dev, transport.CommandRequest{
			Action: "audio.set",
			Params: map[string]any{"volume": bad},
		}); err == nil || code != http.StatusBadRequest {
			t.Fatalf("expected 400 for volume %v, got code=%d err=%v", bad, code, err)
		}
	}

	if _, code, err := eng.HandleCommand(context.Background(), dev, transport.CommandRequest{
		Action: "audio.set",
		Params: map[string]any{"volume": 0.5},
	}); err != nil || code != http.StatusOK {
		t.Fatalf("audio.set valid failed: code=%d err=%v", code, err)
	}
	if !eng.Tally().Muted {
		t.Fatal("expected tallyMuted to remain true when Audio.State returns an error")
	}
}

func TestExprOverflowShortCircuitEscapesAndVarFallback(t *testing.T) {
	t.Parallel()
	if got := toString(math.Inf(1)); got != "+Inf" {
		t.Fatalf("toString(+Inf) = %q", got)
	}
	if got := toString(math.NaN()); got != "NaN" {
		t.Fatalf("toString(NaN) = %q", got)
	}
	if got := toString(1e20); got != "1e+20" {
		t.Fatalf("toString(1e20) = %q", got)
	}

	called := false
	lookup := func(id string) (any, error) {
		if id == "bad.side" {
			called = true
			return nil, errors.New("should not be evaluated")
		}
		return false, nil
	}
	for _, expr := range []string{
		"false && bad.side",
		"true || bad.side",
		"false ? bad.side : 42",
		"true ? 42 : bad.side",
	} {
		v, err := EvalExpression(expr, lookup)
		if err != nil {
			t.Fatalf("%q failed: %v", expr, err)
		}
		if called {
			t.Fatalf("%q did not short-circuit", expr)
		}
		_ = v
	}

	escVal, err := EvalExpression(`"a\nb\tc\r\"\'\\"`, nil)
	if err != nil || escVal != "a\nb\tc\r\"'\\" {
		t.Fatalf("string escape mismatch: got %q err=%v", escVal, err)
	}

	vars, errs := ResolveExpressionVarsCached(
		map[string]string{"msg": "var.custom + '!'"},
		func(id string) any {
			if id == "var.custom" {
				return "hello"
			}
			return nil
		},
		nil,
		nil,
	)
	if len(errs) != 0 || vars["msg"] != "hello!" {
		t.Fatalf("var.* baseLookup fallback failed: vars=%v errs=%v", vars, errs)
	}
}

func TestApprovalContextCancelPublishesResolved(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	hub := transport.NewHub(16)
	eng := NewEngine(st, nil, hub, providers.Bundle{}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = eng.RequestApproval(ctx, "Cancel test", "detail", "mcp", 5*time.Second)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	<-done

	_, evs := hub.PollSince(context.Background(), 0, domain.AllScopes(), 0)
	sawResolved := false
	for _, ev := range evs {
		if ev.Type == "approval.resolved" {
			sawResolved = true
		}
	}
	if !sawResolved {
		t.Fatalf("expected approval.resolved event on ctx.Done(), got %+v", evs)
	}
}
