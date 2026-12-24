package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/app"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/demo"
)

func createDemoTempDir() (string, error) {
	return os.MkdirTemp("", "cyberdeck-demo-*")
}

func demoProviderBundle(configDir string) providers.Bundle {
	return demo.NewBundle(filepath.Join(configDir, "drops"))
}

func seedDemoDeckIfFresh(st *store.Store) error {
	if st == nil {
		return nil
	}
	_, err := st.UpdateDeck(func(d *domain.Deck) error {
		d.Name = "Cyberdeck Demo Studio"
		d.Columns = 6
		d.Rows = 6
		demoPage := domain.Page{
			ID:      "demo-studio",
			Title:   "DEMO",
			Columns: 6,
			Rows:    6,
			Widgets: []domain.MultiSpanWidget{
				{
					ID:      "demo-tally-vu",
					Type:    "tally_vu",
					Title:   "STUDIO TALLY + VU",
					Col:     2,
					Row:     0,
					ColSpan: 2,
					RowSpan: 1,
					Scope:   domain.ScopeTelemetryRead,
				},
				{
					ID:      "demo-beacon",
					Type:    "beacon",
					Title:   "BUILD BEACON",
					Col:     4,
					Row:     0,
					ColSpan: 2,
					RowSpan: 1,
					Scope:   domain.ScopeHUDView,
					Config:  map[string]any{"command": "go test -race ./cmd/..."},
				},
				{
					ID:      "demo-control-strip",
					Type:    "control_strip",
					Title:   "CONTEXT STRIP",
					Col:     0,
					Row:     1,
					ColSpan: 4,
					RowSpan: 1,
					Scope:   domain.ScopeInputKeyboard,
				},
				{
					ID:      "demo-dial",
					Type:    "dial",
					Title:   "ROTARY DIAL",
					Col:     4,
					Row:     1,
					ColSpan: 1,
					RowSpan: 1,
					Scope:   domain.ScopeAudioWrite,
					Config:  map[string]any{"mode": "volume", "target": "master"},
					Action:  &domain.WidgetAction{Kind: "audio", Target: "master"},
				},
				{
					ID:      "demo-safety-switch",
					Type:    "safety_switch",
					Title:   "SAFETY GUARD",
					Col:     5,
					Row:     1,
					ColSpan: 1,
					RowSpan: 1,
					Scope:   domain.ScopeOpsAdmin,
					Action:  &domain.WidgetAction{Kind: "macro", Target: "demo_deploy_ping"},
				},
				{
					ID:      "demo-fleet-swimlane",
					Type:    "fleet_swimlane",
					Title:   "AI AGENT FLEET",
					Col:     0,
					Row:     2,
					ColSpan: 3,
					RowSpan: 2,
					Scope:   domain.ScopeHUDView,
					Config:  map[string]any{"dailyBudgetUsd": 10},
				},
				{
					ID:      "demo-meeting-bar",
					Type:    "meeting_bar",
					Title:   "MEETING & FOCUS",
					Col:     3,
					Row:     2,
					ColSpan: 3,
					RowSpan: 1,
					Scope:   domain.ScopeHUDView,
				},
				{
					ID:      "demo-git-status",
					Type:    "git_status",
					Title:   "GIT CHURN",
					Col:     3,
					Row:     3,
					ColSpan: 2,
					RowSpan: 1,
					Scope:   domain.ScopeTelemetryRead,
					Config:  map[string]any{"repoPath": "."},
				},
				{
					ID:      "demo-glyph",
					Type:    "glyph_matrix",
					Title:   "GLYPH 16X16",
					Col:     5,
					Row:     3,
					ColSpan: 1,
					RowSpan: 1,
					Scope:   domain.ScopeHUDView,
				},
				{
					ID:      "demo-split-flap",
					Type:    "split_flap",
					Title:   "SOLARI BOARD",
					Col:     0,
					Row:     4,
					ColSpan: 4,
					RowSpan: 2,
					Scope:   domain.ScopeHUDView,
				},
				{
					ID:      "demo-core-matrix",
					Type:    "core_matrix",
					Title:   "CPU CORES",
					Col:     4,
					Row:     4,
					ColSpan: 2,
					RowSpan: 1,
					Scope:   domain.ScopeTelemetryRead,
				},
				{
					ID:      "demo-snippet-vault",
					Type:    "snippet_vault",
					Title:   "SNIPPET VAULT",
					Col:     4,
					Row:     5,
					ColSpan: 2,
					RowSpan: 1,
					Scope:   domain.ScopeInputKeyboard,
				},
			},
		}
		d.Pages = append([]domain.Page{demoPage}, d.Pages...)
		d.ActivePageID = demoPage.ID
		d.Macros = append(d.Macros, domain.MacroDef{
			ID:       "demo_deploy_ping",
			Label:    "DEMO SAFETY PING",
			Command:  "internal:note:Safety switch fired in demo mode",
			HighRisk: true,
		})
		d.AllowlistedMCP = append(d.AllowlistedMCP, "demo_deploy_ping")
		d.Snippets = []domain.SnippetDef{
			{ID: "git-status", Title: "Git Status", Body: "git status -sb", Category: "git"},
			{ID: "go-test-race", Title: "Go Test Race", Body: "go test -race -count=1 ./...", Category: "build"},
			{ID: "demo-deploy", Title: "Deploy Staging", Body: "make deploy-staging", Category: "ops", Shell: true, Tags: []string{"shell"}},
		}
		return nil
	})
	return err
}

type demoLoopTiming struct {
	tickInterval     time.Duration
	approvalInterval time.Duration
	approvalTimeout  time.Duration
}

func startDemoLoop(ctx context.Context, engine *app.Engine, logger *slog.Logger) func() {
	return startDemoLoopWithTiming(ctx, engine, logger, demoLoopTiming{
		tickInterval:     3 * time.Second,
		approvalInterval: 45 * time.Second,
		approvalTimeout:  30 * time.Second,
	})
}

func startDemoLoopWithTiming(ctx context.Context, engine *app.Engine, logger *slog.Logger, timing demoLoopTiming) func() {
	if engine == nil {
		return func() {}
	}
	if timing.tickInterval <= 0 {
		timing.tickInterval = 3 * time.Second
	}
	if timing.approvalInterval <= 0 {
		timing.approvalInterval = 45 * time.Second
	}
	if timing.approvalTimeout <= 0 {
		timing.approvalTimeout = 30 * time.Second
	}

	seedInitialDemoState(ctx, engine)

	var wg sync.WaitGroup
	var approvalInFlight atomic.Bool

	wg.Add(1)
	go func() {
		defer wg.Done()
		pulseTicker := time.NewTicker(timing.tickInterval)
		approvalTicker := time.NewTicker(timing.approvalInterval)
		defer pulseTicker.Stop()
		defer approvalTicker.Stop()

		presets := []string{"pulse", "rocket", "check", "heart", "warn"}
		beaconCycle := []struct {
			state    string
			exitCode int
			lastLine string
		}{
			{state: "running", exitCode: 0, lastLine: "Running ./cmd/cyberdeck unit & race suite..."},
			{state: "pass", exitCode: 0, lastLine: "ok  github.com/nawaznotnatty/cyberdeck/cmd/cyberdeck (1.42s)"},
			{state: "pass", exitCode: 0, lastLine: "PASS: all 6 CGO_ENABLED=0 targets verified"},
			{state: "fail", exitCode: 1, lastLine: "FAIL: TestSimulatedRegression (expected 200, got 503)"},
		}
		var step uint64

		for {
			select {
			case <-ctx.Done():
				return
			case <-pulseTicker.C:
				step++
				pulseDemoStep(ctx, engine, step, presets, beaconCycle)
			case <-approvalTicker.C:
				if approvalInFlight.Load() || hasPendingApproval(engine.ListApprovals()) {
					continue
				}
				approvalInFlight.Store(true)
				wg.Add(1)
				go func(seq uint64) {
					defer wg.Done()
					defer approvalInFlight.Store(false)
					res, err := engine.RequestApprovalWithTool(
						ctx,
						"Demo: Approve staging push?",
						fmt.Sprintf("Claude agent requested approval (#%d) to push feat/hud-v2", seq),
						"demo-agent",
						"bash",
						map[string]any{
							"command": "git push origin feat/hud-v2",
							"cwd":     "/workspace/cyberdeck",
							"remote":  "origin",
							"branch":  "feat/hud-v2",
							"dryRun":  false,
							"attempt": seq,
						},
						timing.approvalTimeout,
					)
					if err == nil && logger != nil {
						logger.Info("demo approval resolved", "id", res.ID, "status", res.Status)
					}
				}(step)
			}
		}
	}()

	return wg.Wait
}

func seedInitialDemoState(ctx context.Context, engine *app.Engine) {
	engine.SetTileStatusContext(ctx, domain.AgentTileStatus{
		TileID:      "agent-claude",
		State:       "running",
		Progress:    42,
		Message:     "Wiring demo telemetry lanes",
		Badge:       "LIVE",
		AgentName:   "Claude",
		Model:       "claude-sonnet-4",
		Repo:        "cyberdeck",
		Branch:      "feat/hud-v2",
		CurrentTool: "Edit cmd/cyberdeck/demo.go",
		TokensUsed:  18400,
		TokenLimit:  200000,
		CostUSD:     0.42,
		Steps: []domain.AgentStep{
			{At: time.Now().UTC(), Label: "Read SPEC.md", Status: "done"},
			{At: time.Now().UTC(), Label: "Implement demo loop", Status: "running"},
		},
	})
	engine.SetTileStatusContext(ctx, domain.AgentTileStatus{
		TileID:      "agent-codex",
		State:       "running",
		Progress:    68,
		Message:     "Verifying watch beacon & TUI",
		Badge:       "TEST",
		AgentName:   "Codex",
		Model:       "gpt-5-codex",
		Repo:        "cyberdeck",
		Branch:      "feat/cli-tui",
		CurrentTool: "go test -race ./cmd/cyberdeck",
		TokensUsed:  12100,
		TokenLimit:  128000,
		CostUSD:     0.28,
		Steps: []domain.AgentStep{
			{At: time.Now().UTC(), Label: "Build TUI renderer", Status: "done"},
			{At: time.Now().UTC(), Label: "Run race suite", Status: "running"},
		},
	})
	engine.SetTileStatusContext(ctx, domain.AgentTileStatus{
		TileID:      "agent-gemini",
		State:       "idle",
		Progress:    100,
		Message:     "Awaiting next audit pass",
		Badge:       "IDLE",
		AgentName:   "Gemini",
		Model:       "gemini-2.5-pro",
		Repo:        "cyberdeck",
		Branch:      "main",
		CurrentTool: "Audit ES5 legacy parity",
		TokensUsed:  9600,
		TokenLimit:  1000000,
		CostUSD:     0.14,
		Steps: []domain.AgentStep{
			{At: time.Now().UTC(), Label: "Verify ES5 bundle", Status: "done"},
		},
	})

	if frames, ok := app.GlyphPreset("pulse"); ok {
		_, _ = engine.SetGlyph(domain.GlyphAnimation{TileID: "demo-glyph", Name: "pulse", Loop: true, Frames: frames})
		_, _ = engine.SetGlyph(domain.GlyphAnimation{TileID: "default", Name: "pulse", Loop: true, Frames: frames})
	}
	_, _ = engine.SetBeacon(domain.BeaconStatus{
		TileID:     "demo-beacon",
		State:      "pass",
		Command:    "go test -race ./cmd/...",
		ExitCode:   0,
		DurationMs: 1420,
		LastLine:   "ok  github.com/nawaznotnatty/cyberdeck/cmd/cyberdeck 1.42s",
	})
	_, _ = engine.SetBeacon(domain.BeaconStatus{
		TileID:     "default",
		State:      "pass",
		Command:    "go test -race ./cmd/...",
		ExitCode:   0,
		DurationMs: 1420,
		LastLine:   "ok  github.com/nawaznotnatty/cyberdeck/cmd/cyberdeck 1.42s",
	})
	engine.RecomputeTally()
}

func pulseDemoStep(
	ctx context.Context,
	engine *app.Engine,
	step uint64,
	presets []string,
	beaconCycle []struct {
		state    string
		exitCode int
		lastLine string
	},
) {
	claudeProg := int((step*15 + 42) % 101)
	codexState := "running"
	if step%5 == 0 {
		codexState = "blocked"
	}
	geminiState := "idle"
	if step%3 == 0 {
		geminiState = "running"
	}

	engine.SetTileStatusContext(ctx, domain.AgentTileStatus{
		TileID:      "agent-claude",
		State:       "running",
		Progress:    claudeProg,
		Message:     fmt.Sprintf("Streaming synthetic patch #%d", step),
		Badge:       "LIVE",
		AgentName:   "Claude",
		Model:       "claude-sonnet-4",
		Repo:        "cyberdeck",
		Branch:      "feat/hud-v2",
		CurrentTool: "Edit internal/app/engine.go",
		TokensUsed:  18400 + int64(step*350),
		TokenLimit:  200000,
		CostUSD:     0.42 + float64(step)*0.01,
	})
	engine.SetTileStatusContext(ctx, domain.AgentTileStatus{
		TileID:      "agent-codex",
		State:       codexState,
		Progress:    int((step*19 + 68) % 101),
		Message:     fmt.Sprintf("Check cycle #%d", step),
		Badge:       "TEST",
		AgentName:   "Codex",
		Model:       "gpt-5-codex",
		Repo:        "cyberdeck",
		Branch:      "feat/cli-tui",
		CurrentTool: "go test -race ./...",
		TokensUsed:  12100 + int64(step*240),
		TokenLimit:  128000,
		CostUSD:     0.28 + float64(step)*0.01,
	})
	engine.SetTileStatusContext(ctx, domain.AgentTileStatus{
		TileID:      "agent-gemini",
		State:       geminiState,
		Progress:    int((step*11 + 25) % 101),
		Message:     fmt.Sprintf("Telemetry sweep #%d", step),
		Badge:       "SYNC",
		AgentName:   "Gemini",
		Model:       "gemini-2.5-pro",
		Repo:        "cyberdeck",
		Branch:      "main",
		CurrentTool: "Inspect web/legacy",
		TokensUsed:  9600 + int64(step*180),
		TokenLimit:  1000000,
		CostUSD:     0.14 + float64(step)*0.005,
	})

	preset := presets[int(step)%len(presets)]
	if frames, ok := app.GlyphPreset(preset); ok {
		_, _ = engine.SetGlyph(domain.GlyphAnimation{TileID: "demo-glyph", Name: preset, Loop: true, Frames: frames})
		_, _ = engine.SetGlyph(domain.GlyphAnimation{TileID: "default", Name: preset, Loop: true, Frames: frames})
	}

	b := beaconCycle[int(step)%len(beaconCycle)]
	_, _ = engine.SetBeacon(domain.BeaconStatus{
		TileID:     "demo-beacon",
		State:      b.state,
		Command:    "go test -race ./cmd/...",
		ExitCode:   b.exitCode,
		DurationMs: int64(850 + (step%7)*180),
		LastLine:   b.lastLine,
	})
	_, _ = engine.SetBeacon(domain.BeaconStatus{
		TileID:     "default",
		State:      b.state,
		Command:    "go test -race ./cmd/...",
		ExitCode:   b.exitCode,
		DurationMs: int64(850 + (step%7)*180),
		LastLine:   b.lastLine,
	})

	engine.SetTally(map[string]any{
		"onAir": step%4 == 1,
	})
}

func hasPendingApproval(approvals []domain.ApprovalPrompt) bool {
	for _, a := range approvals {
		if a.Status == "" || a.Status == "pending" {
			return true
		}
	}
	return false
}
