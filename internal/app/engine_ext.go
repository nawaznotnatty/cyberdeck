package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/feeds"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/network"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

// FleetHostView projects a FleetHostRef with a boolean indicating whether a credential is escrowed.
// It never exposes escrowed secret material.
type FleetHostView struct {
	domain.FleetHostRef
	HasCredential bool `json:"hasCredential"`
}

// StartBackground launches bounded background loops for audio peak sampling, Pomodoro timer ticks,
// and calendar polling, and tears them down cleanly on ctx.Done() or Close().
func (e *Engine) StartBackground(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	e.bgMu.Lock()
	if e.bgCancel != nil {
		e.bgMu.Unlock()
		return
	}
	bgCtx, cancel := context.WithCancel(ctx)
	e.bgCancel = cancel
	e.bgMu.Unlock()

	e.bgWG.Add(3)
	go func() {
		defer e.bgWG.Done()
		e.StartAudioPeakSampler(bgCtx)
	}()
	go func() {
		defer e.bgWG.Done()
		e.runFocusLoop(bgCtx)
	}()
	go func() {
		defer e.bgWG.Done()
		e.runCalendarLoop(bgCtx)
	}()
}

// Close terminates background loops and closes active OBS/MQTT integration clients.
func (e *Engine) Close() error {
	e.bgMu.Lock()
	cancel := e.bgCancel
	e.bgCancel = nil
	e.bgMu.Unlock()
	if cancel != nil {
		cancel()
	}
	e.CloseIntegrations()
	e.bgWG.Wait()
	return nil
}

// StartAudioPeakSampler polls AudioPeakProvider every 150ms whenever at least one hub client is connected
// and publishes audio.peak envelopes under ScopeTelemetryRead when peak changes by >= 0.01 or crosses 0.
func (e *Engine) StartAudioPeakSampler(ctx context.Context) {
	pp, ok := e.bundle.Audio.(providers.AudioPeakProvider)
	if !ok || pp == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()

	prevPeak := -1.0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if e.hub == nil || e.hub.Count() == 0 {
				continue
			}
			pCtx, cancel := context.WithTimeout(ctx, 120*time.Millisecond)
			pk, err := pp.OutputPeak(pCtx)
			cancel()
			if err != nil {
				continue
			}
			if pk.UpdatedAt.IsZero() {
				pk.UpdatedAt = time.Now().UTC()
			}
			crossedZero := prevPeak >= 0 && ((pk.Peak == 0) != (prevPeak == 0))
			if prevPeak < 0 || math.Abs(pk.Peak-prevPeak) >= 0.01 || crossedZero {
				prevPeak = pk.Peak
				e.mu.Lock()
				e.audioPeak = pk
				e.mu.Unlock()
				e.hub.Publish(transport.Envelope{Type: "audio.peak", Payload: pk}, domain.ScopeTelemetryRead)
			}
		}
	}
}

// QueryAudioPeak reads the latest output peak from AudioPeakProvider (or returns the cached peak).
func (e *Engine) QueryAudioPeak(ctx context.Context) providers.AudioPeak {
	if pp, ok := e.bundle.Audio.(providers.AudioPeakProvider); ok && pp != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		pCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		pk, err := pp.OutputPeak(pCtx)
		cancel()
		if err == nil {
			if pk.UpdatedAt.IsZero() {
				pk.UpdatedAt = time.Now().UTC()
			}
			e.mu.Lock()
			e.audioPeak = pk
			e.mu.Unlock()
			return pk
		}
	}
	return e.AudioPeak()
}

// AudioPeak returns the cached output audio peak snapshot.
func (e *Engine) AudioPeak() providers.AudioPeak {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.audioPeak
}

// RecomputeTally recomputes studio ON AIR / ON CALL / MUTED / agent / approval tally state
// and publishes tally.updated under ScopeHUDView when changed.
func (e *Engine) RecomputeTally() domain.TallyState {
	now := time.Now().UTC()
	e.mu.Lock()
	pending := 0
	for _, w := range e.approvals {
		if w.prompt.Status == "" || w.prompt.Status == "pending" {
			pending++
		}
	}
	running := 0
	for _, t := range e.agentTiles {
		if t.State == "running" {
			running++
		}
	}
	onCallProfile := false
	for _, p := range e.activeAudioProfiles {
		if strings.EqualFold(p, "call") {
			onCallProfile = true
			break
		}
	}
	next := domain.TallyState{
		OnAir:            e.tallyManualAir || e.obsState.Streaming || e.obsState.Recording,
		OnCall:           e.tallyManualCall || e.focus.InMeeting || onCallProfile,
		Muted:            e.tallyMuted,
		MicMuted:         e.tallyMicMuted,
		PendingApprovals: pending,
		AgentsRunning:    running,
		UpdatedAt:        now,
	}
	prev := e.tally
	changed := prev.OnAir != next.OnAir ||
		prev.OnCall != next.OnCall ||
		prev.Muted != next.Muted ||
		prev.MicMuted != next.MicMuted ||
		prev.PendingApprovals != next.PendingApprovals ||
		prev.AgentsRunning != next.AgentsRunning ||
		prev.UpdatedAt.IsZero()
	e.tally = next
	e.mu.Unlock()

	if changed && e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "tally.updated", Payload: next}, domain.ScopeHUDView)
	}
	return next
}

// Tally returns a snapshot of the current studio tally state.
func (e *Engine) Tally() domain.TallyState {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.tally
}

// SetTally applies explicit tally overrides (onAir, onCall, muted, micMuted) and recomputes tally.
func (e *Engine) SetTally(params map[string]any) domain.TallyState {
	e.mu.Lock()
	if v, ok := params["onAir"].(bool); ok {
		e.tallyManualAir = v
	}
	if v, ok := params["onCall"].(bool); ok {
		e.tallyManualCall = v
	}
	if v, ok := params["muted"].(bool); ok {
		e.tallyMuted = v
	}
	if v, ok := params["micMuted"].(bool); ok {
		e.tallyMicMuted = v
	}
	e.mu.Unlock()
	return e.RecomputeTally()
}

// SetGlyph validates and updates a 16x16 glyph animation sprite and publishes glyph.updated.
func (e *Engine) SetGlyph(anim domain.GlyphAnimation) (domain.GlyphAnimation, error) {
	if strings.TrimSpace(anim.TileID) == "" {
		anim.TileID = "default"
	}
	if err := anim.Validate(); err != nil {
		return domain.GlyphAnimation{}, err
	}
	anim.UpdatedAt = time.Now().UTC()
	cp := cloneGlyphAnimation(anim)
	e.mu.Lock()
	e.glyphs[anim.TileID] = cp
	e.mu.Unlock()

	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "glyph.updated", Payload: cloneGlyphAnimation(cp)}, domain.ScopeHUDView)
	}
	return cloneGlyphAnimation(cp), nil
}

// Glyphs returns a deep-copied snapshot of all active glyph animations.
func (e *Engine) Glyphs() map[string]domain.GlyphAnimation {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]domain.GlyphAnimation, len(e.glyphs))
	for k, v := range e.glyphs {
		out[k] = cloneGlyphAnimation(v)
	}
	return out
}

func cloneGlyphAnimation(a domain.GlyphAnimation) domain.GlyphAnimation {
	if len(a.Frames) > 0 {
		frames := make([]domain.GlyphFrame, len(a.Frames))
		for i, f := range a.Frames {
			if f.Pixels != nil {
				f.Pixels = append([]string(nil), f.Pixels...)
			}
			if f.Palette != nil {
				pal := make(map[string]string, len(f.Palette))
				for pk, pv := range f.Palette {
					pal[pk] = pv
				}
				f.Palette = pal
			}
			frames[i] = f
		}
		a.Frames = frames
	}
	return a
}

// GlyphPreset returns a built-in 16x16 sprite frame sequence for pulse, check, warn, rocket, or heart.
func GlyphPreset(name string) ([]domain.GlyphFrame, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "pulse":
		return []domain.GlyphFrame{
			{
				DurationMs: 300,
				Pixels: []string{
					"................",
					"................",
					"......####......",
					"....##....##....",
					"...#........#...",
					"..#...RRRR...#..",
					"..#..R....R..#..",
					".#..R..##..R..#.",
					".#..R..##..R..#.",
					"..#..R....R..#..",
					"..#...RRRR...#..",
					"...#........#...",
					"....##....##....",
					"......####......",
					"................",
					"................",
				},
			},
			{
				DurationMs: 300,
				Pixels: []string{
					"................",
					"......####......",
					"....##....##....",
					"...#........#...",
					"..#..RRRRRR..#..",
					"..#.R......R.#..",
					".#.R..####..R.#.",
					".#.R.######.R.#.",
					".#.R.######.R.#.",
					".#.R..####..R.#.",
					"..#.R......R.#..",
					"..#..RRRRRR..#..",
					"...#........#...",
					"....##....##....",
					"......####......",
					"................",
				},
			},
		}, true
	case "check":
		return []domain.GlyphFrame{
			{
				DurationMs: 500,
				Pixels: []string{
					"................",
					"....########....",
					"..##........##..",
					".#............#.",
					".#...........##.",
					"#...........###.",
					"#..........###..",
					"#.........###...",
					"#..##....###....",
					"#..###..###.....",
					".#..######.....#",
					".#...####......#",
					"..##..##.....##.",
					"....########....",
					"................",
					"................",
				},
			},
		}, true
	case "warn":
		return []domain.GlyphFrame{
			{
				DurationMs: 400,
				Pixels: []string{
					".......RR.......",
					"......RRRR......",
					"......R##R......",
					".....R.##.R.....",
					".....R.##.R.....",
					"....R..##..R....",
					"....R..##..R....",
					"...R...##...R...",
					"...R...##...R...",
					"..R....##....R..",
					"..R..........R..",
					".R.....RR.....R.",
					".R.....RR.....R.",
					"RRRRRRRRRRRRRRRR",
					"................",
					"................",
				},
			},
		}, true
	case "rocket":
		return []domain.GlyphFrame{
			{
				DurationMs: 250,
				Pixels: []string{
					".......##.......",
					"......####......",
					".....######.....",
					".....##RR##.....",
					"....###RR###....",
					"....########....",
					"....########....",
					"...##########...",
					"..############..",
					"..###.####.###..",
					".###..####..###.",
					".##...####...##.",
					"......R..R......",
					".....RR..RR.....",
					"......RRRR......",
					".......RR.......",
				},
			},
		}, true
	case "heart":
		return []domain.GlyphFrame{
			{
				DurationMs: 450,
				Pixels: []string{
					"................",
					"..RRRR....RRRR..",
					".RRRRRR..RRRRRR.",
					"RRRRRRRRRRRRRRRR",
					"RRRRRRRRRRRRRRRR",
					"RRRRRRRRRRRRRRRR",
					"RRRRRRRRRRRRRRRR",
					".RRRRRRRRRRRRRR.",
					"..RRRRRRRRRRRR..",
					"...RRRRRRRRRR...",
					"....RRRRRRRR....",
					".....RRRRRR.....",
					"......RRRR......",
					".......RR.......",
					"................",
					"................",
				},
			},
		}, true
	default:
		return nil, false
	}
}

// SetBeacon validates and updates a build/test beacon status and publishes beacon.updated.
func (e *Engine) SetBeacon(status domain.BeaconStatus) (domain.BeaconStatus, error) {
	if strings.TrimSpace(status.TileID) == "" {
		status.TileID = "default"
	}
	state := strings.ToLower(strings.TrimSpace(status.State))
	switch state {
	case "idle", "running", "pass", "fail":
		status.State = state
	default:
		return domain.BeaconStatus{}, fmt.Errorf("invalid beacon state %q (expected idle|running|pass|fail)", status.State)
	}
	now := time.Now().UTC()
	if status.StartedAt.IsZero() && state == "running" {
		status.StartedAt = now
	}
	status.UpdatedAt = now
	status.LastLine = TruncateUTF8(status.LastLine, 240)

	e.mu.Lock()
	e.beacons[status.TileID] = status
	e.mu.Unlock()

	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "beacon.updated", Payload: status}, domain.ScopeHUDView)
	}
	return status, nil
}

// Beacons returns a snapshot of all live build/test beacons.
func (e *Engine) Beacons() map[string]domain.BeaconStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]domain.BeaconStatus, len(e.beacons))
	for k, v := range e.beacons {
		out[k] = v
	}
	return out
}

// DailyAgentBudget queries today's UTC token and USD spend from SQLite WAL.
func (e *Engine) DailyAgentBudget(ctx context.Context) (domain.DailyAgentBudget, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if e.metrics == nil {
		return domain.DailyAgentBudget{
			Day:     time.Now().UTC().Format("2006-01-02"),
			ByModel: map[string]domain.AgentBudgetBucket{},
			ByAgent: map[string]domain.AgentBudgetBucket{},
		}, nil
	}
	return e.metrics.QueryDailyAgentBudget(ctx, time.Now().UTC())
}

// FleetHostsWithCredentialStatus returns Deck.FleetHosts enriched with hasCredential without leaking secrets.
func (e *Engine) FleetHostsWithCredentialStatus() []FleetHostView {
	deck := e.GetDeck()
	out := make([]FleetHostView, 0, len(deck.FleetHosts))
	e.mu.RLock()
	esc := e.escrow
	e.mu.RUnlock()
	for _, h := range deck.FleetHosts {
		hasCred := false
		if esc != nil && h.ID != "" {
			if _, ok := esc.GetSecret("fleet_cred_" + h.ID); ok {
				hasCred = true
			}
		}
		out = append(out, FleetHostView{
			FleetHostRef:  h,
			HasCredential: hasCred,
		})
	}
	return out
}

// ErrGitWidgetNotFound indicates widgetId was missing or did not match an allowlisted git_status widget.
var ErrGitWidgetNotFound = errors.New("allowlisted git_status widget not found")

// ReadGitStatus reads strictly read-only git status for an allowlisted git_status widget repoPath.
func (e *Engine) ReadGitStatus(ctx context.Context, widgetID string) (feeds.GitStatus, error) {
	widgetID = strings.TrimSpace(widgetID)
	if widgetID == "" || e.store == nil {
		return feeds.GitStatus{}, ErrGitWidgetNotFound
	}
	deck := e.store.GetDeck()
	repoDir, ok := resolveAllowlistedGitRepo(deck, widgetID)
	if !ok {
		return feeds.GitStatus{}, ErrGitWidgetNotFound
	}
	st := feeds.ReadGitStatus(ctx, repoDir)
	e.mu.Lock()
	cp := st
	e.gitStatus = &cp
	e.mu.Unlock()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "git.updated", Payload: st}, domain.ScopeTelemetryRead)
	}
	return st, nil
}

// LatestGitStatus returns the cached GitStatus if present.
func (e *Engine) LatestGitStatus() *feeds.GitStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.gitStatus == nil {
		return nil
	}
	cp := *e.gitStatus
	return &cp
}

func resolveAllowlistedGitRepo(deck domain.Deck, widgetID string) (string, bool) {
	check := func(w domain.MultiSpanWidget) (string, bool) {
		if w.ID != widgetID || w.Type != "git_status" {
			return "", false
		}
		if w.Config != nil {
			if raw, ok := w.Config["repoPath"].(string); ok && strings.TrimSpace(raw) != "" {
				return strings.TrimSpace(raw), true
			}
		}
		return "", false
	}
	for _, w := range deck.StickyWidgets {
		if p, ok := check(w); ok {
			return p, true
		}
	}
	for _, pg := range deck.Pages {
		for _, w := range pg.Widgets {
			if p, ok := check(w); ok {
				return p, true
			}
		}
	}
	return "", false
}

// SummarySnapshot returns a compact summary for cyberdeck tui and status --short.
func (e *Engine) SummarySnapshot() map[string]any {
	tel := e.LatestTelemetry()
	tiles := e.AgentTiles()
	running, blocked := 0, 0
	for _, t := range tiles {
		switch t.State {
		case "running":
			running++
		case "blocked":
			blocked++
		}
	}
	pending := 0
	for _, a := range e.ListApprovals() {
		if a.Status == "" || a.Status == "pending" {
			pending++
		}
	}
	return map[string]any{
		"cpuPercent":       tel.CPUPercent,
		"memPercent":       tel.MemPercent,
		"agentsRunning":    running,
		"agentsBlocked":    blocked,
		"pendingApprovals": pending,
		"beacons":          e.Beacons(),
		"hostState":        e.HostState(),
		"tally":            e.Tally(),
		"focus":            e.Focus(),
	}
}

func (e *Engine) execSnippetCommand(ctx context.Context, dev transport.DeviceContext, req transport.CommandRequest) (any, int, error) {
	if !dev.HasScope(domain.ScopeInputKeyboard) {
		return nil, http.StatusForbidden, errors.New("missing scope input:keyboard")
	}
	if e.store == nil {
		return nil, http.StatusServiceUnavailable, errors.New("store unavailable")
	}
	deck := e.store.GetDeck()
	snippetID := strings.TrimSpace(req.Target)
	var found *domain.SnippetDef
	for i := range deck.Snippets {
		if deck.Snippets[i].ID == snippetID {
			cp := deck.Snippets[i]
			found = &cp
			break
		}
	}
	if found == nil {
		return nil, http.StatusNotFound, fmt.Errorf("snippet %q not found", snippetID)
	}
	if len(found.Body) > domain.MaxSnippetBodyBytes {
		return nil, http.StatusBadRequest, errors.New("snippet body exceeds 4096 byte cap")
	}
	safetySwitch, _ := req.Params["safetySwitch"].(bool)
	if found.IsShell() || safetySwitch {
		if !dev.HasScope(domain.ScopeOpsAdmin) {
			return nil, http.StatusForbidden, errors.New("shell snippet requires scope ops:admin")
		}
		e.mu.RLock()
		verify := e.onArmVerify
		e.mu.RUnlock()
		if verify == nil || !verify(req.ArmToken, dev.Device.ID, domain.ScopeOpsAdmin) {
			return nil, http.StatusForbidden, errors.New("shell snippet requires ARMED interlock for ops:admin")
		}
	}
	if e.bundle.Input == nil {
		return nil, http.StatusServiceUnavailable, errors.New("input provider unavailable")
	}
	if err := e.bundle.Input.Inject(ctx, providers.InputEvent{Kind: "text", Text: found.Body}); err != nil {
		return nil, http.StatusServiceUnavailable, err
	}
	return map[string]any{"ok": true, "snippetId": found.ID, "shell": found.IsShell()}, http.StatusOK, nil
}

func (e *Engine) execWoLCommand(ctx context.Context, dev transport.DeviceContext, req transport.CommandRequest) (any, int, error) {
	if !dev.HasScope(domain.ScopeOpsAdmin) {
		return nil, http.StatusForbidden, errors.New("missing scope ops:admin")
	}
	e.mu.RLock()
	verify := e.onArmVerify
	e.mu.RUnlock()
	if verify == nil || !verify(req.ArmToken, dev.Device.ID, domain.ScopeOpsAdmin) {
		return nil, http.StatusForbidden, errors.New("wol.wake requires ARMED interlock for ops:admin")
	}
	return e.sendWoLFromParams(ctx, req.Target, req.Params)
}

func (e *Engine) sendWoLFromParams(ctx context.Context, target string, params map[string]any) (any, int, error) {
	hostID := strings.TrimSpace(target)
	if v, ok := params["hostId"].(string); ok && strings.TrimSpace(v) != "" {
		hostID = strings.TrimSpace(v)
	}
	mac, _ := params["mac"].(string)
	broadcast, _ := params["broadcast"].(string)
	port := 9
	if p, ok := params["port"].(float64); ok && p > 0 {
		port = int(p)
	}
	if hostID != "" && e.store != nil {
		for _, h := range e.store.GetDeck().FleetHosts {
			if h.ID == hostID {
				if mac == "" {
					mac = h.MAC
				}
				if broadcast == "" {
					broadcast = h.Broadcast
				}
				break
			}
		}
	}
	if strings.TrimSpace(mac) == "" {
		return nil, http.StatusBadRequest, errors.New("mac or hostId with mac is required")
	}
	if err := network.SendMagicPacket(ctx, mac, broadcast, port); err != nil {
		return nil, http.StatusBadRequest, err
	}
	return map[string]any{"ok": true, "mac": mac, "broadcast": broadcast}, http.StatusOK, nil
}

func (e *Engine) execSafetyCommand(ctx context.Context, dev transport.DeviceContext, req transport.CommandRequest) (any, int, error) {
	if !dev.HasScope(domain.ScopeOpsAdmin) {
		return nil, http.StatusForbidden, errors.New("missing scope ops:admin")
	}
	e.mu.RLock()
	verify := e.onArmVerify
	e.mu.RUnlock()
	if verify == nil || !verify(req.ArmToken, dev.Device.ID, domain.ScopeOpsAdmin) {
		return nil, http.StatusForbidden, errors.New("safety.exec requires ARMED interlock for ops:admin")
	}
	kind, _ := req.Params["kind"].(string)
	kind = strings.ToLower(strings.TrimSpace(kind))
	switch kind {
	case "wol", "wol.wake":
		return e.sendWoLFromParams(ctx, req.Target, req.Params)
	case "", "macro":
		deck := e.GetDeck()
		out, err := e.runMacroByID(ctx, deck, req.Target)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"ok": true, "output": out}, http.StatusOK, nil
	case "command":
		subAction, _ := req.Params["action"].(string)
		if subAction == "wol.wake" {
			return e.sendWoLFromParams(ctx, req.Target, req.Params)
		}
		if subAction == "page.select" && e.store != nil {
			if _, err := e.store.UpdateDeck(func(d *domain.Deck) error {
				d.ActivePageID = req.Target
				return nil
			}); err != nil {
				return nil, http.StatusBadRequest, err
			}
			return map[string]any{"ok": true, "activePageId": req.Target}, http.StatusOK, nil
		}
		deck := e.GetDeck()
		if _, ok := deck.MacroIndex()[req.Target]; ok {
			out, err := e.runMacroByID(ctx, deck, req.Target)
			if err != nil {
				return nil, http.StatusBadRequest, err
			}
			return map[string]any{"ok": true, "output": out}, http.StatusOK, nil
		}
		return nil, http.StatusBadRequest, fmt.Errorf("unsupported safety command target %q", req.Target)
	default:
		return nil, http.StatusBadRequest, fmt.Errorf("unsupported safety switch kind %q", kind)
	}
}

func (e *Engine) execWindowCommand(ctx context.Context, dev transport.DeviceContext, req transport.CommandRequest) (any, int, error) {
	if !dev.HasScope(domain.ScopeInputKeyboard) && !dev.HasScope(domain.ScopeMacrosExec) {
		return nil, http.StatusForbidden, errors.New("missing scope input:keyboard or macros:exec")
	}
	target := strings.ToLower(strings.TrimSpace(req.Target))
	switch target {
	case "focus":
		if e.bundle.Window == nil {
			return nil, http.StatusServiceUnavailable, errors.New("window provider unavailable")
		}
		appID, _ := req.Params["appId"].(string)
		if err := e.bundle.Window.FocusWindow(ctx, appID); err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"ok": true, "target": target}, http.StatusOK, nil
	case "close":
		if e.bundle.Window == nil {
			return nil, http.StatusServiceUnavailable, errors.New("window provider unavailable")
		}
		if err := e.bundle.Window.CloseActive(ctx); err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"ok": true, "target": target}, http.StatusOK, nil
	case "workspace":
		if e.bundle.Window == nil {
			return nil, http.StatusServiceUnavailable, errors.New("window provider unavailable")
		}
		wsTarget, _ := req.Params["workspace"].(string)
		if wsTarget == "" {
			wsTarget, _ = req.Params["target"].(string)
		}
		if err := e.bundle.Window.SwitchWorkspace(ctx, wsTarget); err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"ok": true, "target": target}, http.StatusOK, nil
	case "cycle":
		if e.bundle.Input == nil {
			return nil, http.StatusServiceUnavailable, errors.New("input provider unavailable")
		}
		key := "Alt+Tab"
		if dir, ok := req.Params["direction"].(float64); ok && dir < 0 {
			key = "Shift+Alt+Tab"
		}
		if err := e.bundle.Input.Inject(ctx, providers.InputEvent{Kind: "key", Key: key}); err != nil {
			return nil, http.StatusServiceUnavailable, err
		}
		return map[string]any{"ok": true, "target": target, "key": key}, http.StatusOK, nil
	default:
		return nil, http.StatusBadRequest, fmt.Errorf("unknown window command %q", req.Target)
	}
}
