package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

// FireEvent executes matching enabled triggers inside enabled collections with hard loop caps.
func (e *Engine) FireEvent(ctx context.Context, eventName string, eventData map[string]any) {
	deck := e.store.GetDeck()
	e.mu.RLock()
	cache := e.exprCache
	e.mu.RUnlock()
	for _, col := range deck.Collections {
		if !col.Enabled {
			continue
		}
		for _, tr := range col.Triggers {
			if !tr.Enabled || tr.Event != eventName {
				continue
			}
			if tr.Condition != "" {
				v, err := EvalExpressionCached(cache, "trigger:"+tr.ID, tr.Condition, func(ident string) (any, error) {
					if strings.HasPrefix(ident, "event.") {
						return eventData[strings.TrimPrefix(ident, "event.")], nil
					}
					return e.lookupCachedIdent(ident), nil
				})
				if err != nil || !toBool(v) {
					continue
				}
			}
			loops := tr.MaxLoops
			if loops <= 0 {
				loops = 1
			}
			if loops > 10 {
				loops = 10
			}
			for i := 0; i < loops; i++ {
				for _, step := range tr.Actions {
					e.execTriggerStep(ctx, step)
				}
			}
		}
	}
}

func (e *Engine) execTriggerStep(ctx context.Context, step domain.TriggerStep) {
	switch step.Kind {
	case "page.select":
		deck := e.store.GetDeck()
		if step.Target != "" {
			deck.ActivePageID = step.Target
			_ = e.store.SaveDeck(deck)
		}
	case "set_var":
		if step.Target != "" {
			e.mu.Lock()
			e.customVars[step.Target] = step.Value
			e.mu.Unlock()
		}
	case "set_tile":
		if m, ok := step.Value.(map[string]any); ok {
			st, _ := m["state"].(string)
			msg, _ := m["message"].(string)
			badge, _ := m["badge"].(string)
			prog := 0
			if f, ok := m["progress"].(float64); ok {
				prog = int(f)
			}
			e.SetTileStatus(domain.AgentTileStatus{
				TileID:   step.Target,
				State:    st,
				Progress: prog,
				Message:  msg,
				Badge:    badge,
			})
		}
	case "audio.mute":
		if e.bundle.Audio != nil {
			muted := toBool(step.Value)
			_ = e.bundle.Audio.SetMasterMute(ctx, muted)
		}
	case "macro.exec":
		_, _ = e.ExecuteAllowlistedAction(ctx, step.Target)
	case "notify":
		e.hub.Publish(transport.Envelope{
			Type:    "notify",
			Payload: map[string]any{"message": toString(step.Value), "target": step.Target},
		}, domain.ScopeHUDView)
	}
}

// ExecuteAllowlistedAction executes an action strictly if its ID is in Deck.AllowlistedMCP.
func (e *Engine) ExecuteAllowlistedAction(ctx context.Context, actionID string) (string, error) {
	deck := e.store.GetDeck()
	if !slices.Contains(deck.AllowlistedMCP, actionID) {
		return "", fmt.Errorf("action %q is not allowlisted", actionID)
	}
	return e.runMacroByID(ctx, deck, actionID)
}

func (e *Engine) addNoteAndPublish(text string) (domain.NoteEntry, error) {
	entry, err := e.store.AddNote(text)
	if err != nil {
		return domain.NoteEntry{}, err
	}
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "note.added", Payload: entry}, domain.ScopeHUDView)
	}
	return entry, nil
}

func (e *Engine) runMacroByID(ctx context.Context, deck domain.Deck, macroID string) (string, error) {
	budget := 10 * time.Second
	return e.runMacroByIDWithGuard(ctx, deck.MacroIndex(), macroID, 0, make(map[string]bool), &budget)
}

func macroRequiresArm(macroID string, depth int, visiting map[string]bool, macroMap map[string]domain.MacroDef) (bool, error) {
	if depth > 4 {
		return false, fmt.Errorf("macro %q exceeds max nesting depth 4", macroID)
	}
	if visiting[macroID] {
		return false, fmt.Errorf("macro cycle detected at %q", macroID)
	}
	m, ok := macroMap[macroID]
	if !ok {
		return false, nil
	}
	if m.HighRisk {
		return true, nil
	}
	visiting[macroID] = true
	defer delete(visiting, macroID)
	for _, step := range m.Steps {
		if step.Kind == "macro" && step.Target != "" {
			hr, err := macroRequiresArm(step.Target, depth+1, visiting, macroMap)
			if err != nil {
				return false, err
			}
			if hr {
				return true, nil
			}
		}
	}
	return false, nil
}

func (e *Engine) runMacroByIDWithGuard(ctx context.Context, macroMap map[string]domain.MacroDef, macroID string, depth int, visiting map[string]bool, remainingBudget *time.Duration) (string, error) {
	if depth > 4 {
		return "", fmt.Errorf("macro %q exceeds max nesting depth 4", macroID)
	}
	if visiting[macroID] {
		return "", fmt.Errorf("macro cycle detected at %q", macroID)
	}
	m, ok := macroMap[macroID]
	if !ok {
		return "", fmt.Errorf("macro %q not found", macroID)
	}
	visiting[macroID] = true
	defer delete(visiting, macroID)

	if len(m.Steps) > 0 {
		if len(m.Steps) > 16 {
			return "", fmt.Errorf("macro %q steps count %d exceeds max 16", m.ID, len(m.Steps))
		}
		outputs := make([]string, 0, len(m.Steps))
		for _, step := range m.Steps {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			switch step.Kind {
			case "macro":
				out, err := e.runMacroByIDWithGuard(ctx, macroMap, step.Target, depth+1, visiting, remainingBudget)
				if err != nil {
					return "", err
				}
				outputs = append(outputs, out)
			case "media":
				if e.bundle.Media != nil {
					val := 0.0
					if len(step.Args) > 0 {
						val, _ = strconv.ParseFloat(step.Args[0], 64)
					}
					if err := e.bundle.Media.Command(ctx, step.Target, val); err != nil {
						return "", err
					}
				}
				outputs = append(outputs, "media:"+step.Target)
			case "audio":
				if err := e.execMacroAudioStep(ctx, step); err != nil {
					return "", err
				}
				outputs = append(outputs, "audio:"+step.Target)
			case "note":
				entry, err := e.addNoteAndPublish(step.Target)
				if err != nil {
					return "", err
				}
				outputs = append(outputs, "note:"+entry.ID)
			case "delay":
				d := time.Duration(step.DelayMs) * time.Millisecond
				if d < 0 {
					d = 0
				}
				if d > 5*time.Second {
					d = 5 * time.Second
				}
				if d > *remainingBudget {
					d = *remainingBudget
				}
				if d > 0 {
					timer := time.NewTimer(d)
					select {
					case <-ctx.Done():
						timer.Stop()
						return "", ctx.Err()
					case <-timer.C:
						*remainingBudget -= d
					}
				}
				outputs = append(outputs, fmt.Sprintf("delay:%dms", d.Milliseconds()))
			default:
				return "", fmt.Errorf("unknown macro step kind %q", step.Kind)
			}
		}
		return strings.Join(outputs, ";"), nil
	}

	if strings.HasPrefix(m.Command, "internal:media:") && e.bundle.Media != nil {
		cmd := strings.TrimPrefix(m.Command, "internal:media:")
		if err := e.bundle.Media.Command(ctx, cmd, 0); err != nil {
			return "", err
		}
		return "media:" + cmd, nil
	}
	if strings.HasPrefix(m.Command, "internal:audio:") && e.bundle.Audio != nil {
		if strings.TrimPrefix(m.Command, "internal:audio:") == "ToggleMute" {
			st, err := e.bundle.Audio.State(ctx)
			if err != nil {
				return "", err
			}
			if err := e.bundle.Audio.SetMasterMute(ctx, !st.MasterMuted); err != nil {
				return "", err
			}
			return "audio:toggled", nil
		}
	}
	if strings.HasPrefix(m.Command, "internal:note:") {
		entry, err := e.addNoteAndPublish(strings.TrimPrefix(m.Command, "internal:note:"))
		if err != nil {
			return "", err
		}
		return "note:" + entry.ID, nil
	}
	if e.bundle.Feeds != nil {
		return e.bundle.Feeds.RunMacro(ctx, providers.MacroAction{
			ID:       m.ID,
			Label:    m.Label,
			Command:  m.Command,
			Args:     m.Args,
			HighRisk: m.HighRisk,
		})
	}
	return "executed:" + m.ID, nil
}

func (e *Engine) execMacroAudioStep(ctx context.Context, step domain.MacroStep) error {
	if e.bundle.Audio == nil {
		return nil
	}
	switch step.Target {
	case "ToggleMute":
		st, err := e.bundle.Audio.State(ctx)
		if err != nil {
			return err
		}
		return e.bundle.Audio.SetMasterMute(ctx, !st.MasterMuted)
	case "mute", "unmute":
		muted := step.Target == "mute"
		if len(step.Args) > 0 && step.Args[0] != "" && step.Args[0] != "master" {
			return e.bundle.Audio.SetAppMute(ctx, step.Args[0], muted)
		}
		return e.bundle.Audio.SetMasterMute(ctx, muted)
	case "volume":
		if len(step.Args) == 0 {
			return errors.New("audio volume step requires value argument")
		}
		vol, err := strconv.ParseFloat(step.Args[0], 64)
		if err != nil {
			return fmt.Errorf("invalid volume %q: %w", step.Args[0], err)
		}
		if vol < 0 {
			vol = 0
		} else if vol > 1 {
			vol = 1
		}
		if len(step.Args) >= 2 && step.Args[1] != "" && step.Args[1] != "master" {
			return e.bundle.Audio.SetAppVolume(ctx, step.Args[1], vol)
		}
		return e.bundle.Audio.SetMasterVolume(ctx, vol)
	default:
		if len(step.Args) > 0 {
			if vol, err := strconv.ParseFloat(step.Args[0], 64); err == nil {
				if vol < 0 {
					vol = 0
				} else if vol > 1 {
					vol = 1
				}
				if step.Target == "" || step.Target == "master" {
					return e.bundle.Audio.SetMasterVolume(ctx, vol)
				}
				return e.bundle.Audio.SetAppVolume(ctx, step.Target, vol)
			}
		}
		return nil
	}
}

// HandleCommand enforces per-action capability scopes and executes client commands.
func (e *Engine) HandleCommand(ctx context.Context, dev transport.DeviceContext, req transport.CommandRequest) (any, int, error) {
	switch req.Action {
	case "subscribe":
		var metrics []string
		if raw, ok := req.Params["metrics"].([]any); ok {
			for _, v := range raw {
				if s, ok := v.(string); ok {
					metrics = append(metrics, s)
				}
			}
		}
		e.tracker.Subscribe(dev.Device.ID, metrics)
		return map[string]any{"subscribed": metrics}, http.StatusOK, nil

	case "unsubscribe":
		e.tracker.Unsubscribe(dev.Device.ID)
		return map[string]any{"unsubscribed": true}, http.StatusOK, nil

	case "page.select":
		if !dev.HasScope(domain.ScopeOpsAdmin) {
			return nil, http.StatusForbidden, errors.New("missing scope ops:admin")
		}
		deck := e.store.GetDeck()
		deck.ActivePageID = req.Target
		if err := e.store.SaveDeck(deck); err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"activePageId": req.Target}, http.StatusOK, nil

	case "approval.respond":
		if !dev.Device.Owner && !dev.HasScope(domain.ScopeOpsAdmin) {
			return nil, http.StatusForbidden, errors.New("owner or ops:admin scope required to respond to approvals")
		}
		approved, _ := req.Params["approved"].(bool)
		reason, _ := req.Params["reason"].(string)
		res, err := e.RespondApproval(req.Target, dev.Device.ID, approved, reason)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return res, http.StatusOK, nil

	case "macro.exec":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		deck := e.store.GetDeck()
		highRisk, hrErr := macroRequiresArm(req.Target, 0, make(map[string]bool), deck.MacroIndex())
		if highRisk {
			e.mu.RLock()
			verify := e.onArmVerify
			e.mu.RUnlock()
			if verify == nil || !verify(req.ArmToken, dev.Device.ID, domain.ScopeOpsAdmin) {
				return nil, http.StatusForbidden, errors.New("high-risk macro requires ARMED interlock for ops:admin")
			}
		}
		if hrErr != nil {
			return nil, http.StatusBadRequest, hrErr
		}
		out, err := e.runMacroByID(ctx, deck, req.Target)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"output": out}, http.StatusOK, nil

	case "audio.set":
		if !dev.HasScope(domain.ScopeAudioWrite) {
			return nil, http.StatusForbidden, errors.New("missing scope audio:write")
		}
		if e.bundle.Audio == nil {
			return nil, http.StatusServiceUnavailable, errors.New("audio provider unavailable")
		}
		if vol, ok := req.Params["volume"].(float64); ok {
			if req.Target == "" || req.Target == "master" {
				if err := e.bundle.Audio.SetMasterVolume(ctx, vol); err != nil {
					return nil, http.StatusBadRequest, err
				}
			} else {
				if err := e.bundle.Audio.SetAppVolume(ctx, req.Target, vol); err != nil {
					return nil, http.StatusBadRequest, err
				}
			}
		}
		if muted, ok := req.Params["muted"].(bool); ok {
			if req.Target == "" || req.Target == "master" {
				if err := e.bundle.Audio.SetMasterMute(ctx, muted); err != nil {
					return nil, http.StatusBadRequest, err
				}
			} else {
				if err := e.bundle.Audio.SetAppMute(ctx, req.Target, muted); err != nil {
					return nil, http.StatusBadRequest, err
				}
			}
		}
		st, _ := e.bundle.Audio.State(ctx)
		return st, http.StatusOK, nil

	case "audio.state":
		if !dev.HasScope(domain.ScopeHUDView) {
			return nil, http.StatusForbidden, errors.New("missing scope hud:view")
		}
		if e.bundle.Audio == nil {
			return providers.AudioState{}, http.StatusOK, nil
		}
		st, err := e.bundle.Audio.State(ctx)
		if err != nil {
			return providers.AudioState{}, http.StatusOK, nil
		}
		return st, http.StatusOK, nil

	case "media.cmd":
		if !dev.HasScope(domain.ScopeAudioWrite) {
			return nil, http.StatusForbidden, errors.New("missing scope audio:write")
		}
		if e.bundle.Media == nil {
			return nil, http.StatusServiceUnavailable, errors.New("media provider unavailable")
		}
		val, _ := req.Params["value"].(float64)
		if err := e.bundle.Media.Command(ctx, req.Target, val); err != nil {
			return nil, http.StatusBadRequest, err
		}
		st, _ := e.bundle.Media.State(ctx)
		return st, http.StatusOK, nil

	case "media.state":
		if !dev.HasScope(domain.ScopeHUDView) {
			return nil, http.StatusForbidden, errors.New("missing scope hud:view")
		}
		if e.bundle.Media == nil {
			return providers.MediaState{Status: "Stopped"}, http.StatusOK, nil
		}
		st, err := e.bundle.Media.State(ctx)
		if err != nil {
			return providers.MediaState{Status: "Stopped"}, http.StatusOK, nil
		}
		return st, http.StatusOK, nil

	case "input.pointer":
		if !dev.HasScope(domain.ScopeInputPointer) {
			return nil, http.StatusForbidden, errors.New("missing scope input:pointer")
		}
		if e.bundle.Input == nil {
			return nil, http.StatusServiceUnavailable, errors.New("input provider unavailable")
		}
		dx, _ := req.Params["dx"].(float64)
		dy, _ := req.Params["dy"].(float64)
		btn, _ := req.Params["button"].(string)
		kind, _ := req.Params["kind"].(string)
		if kind == "" {
			kind = "move"
		}
		switch kind {
		case "move", "click", "scroll":
		default:
			return nil, http.StatusBadRequest, fmt.Errorf("invalid pointer kind %q", kind)
		}
		switch btn {
		case "", "left", "right", "middle":
		default:
			return nil, http.StatusBadRequest, fmt.Errorf("invalid pointer button %q", btn)
		}
		idx, idy := int(dx), int(dy)
		if kind == "scroll" {
			idx = clampInt(idx, -50, 50)
			idy = clampInt(idy, -50, 50)
		} else {
			idx = clampInt(idx, -500, 500)
			idy = clampInt(idy, -500, 500)
		}
		if err := e.bundle.Input.Inject(ctx, providers.InputEvent{Kind: kind, DX: idx, DY: idy, Button: btn}); err != nil {
			return nil, http.StatusServiceUnavailable, err
		}
		return map[string]any{"ok": true}, http.StatusOK, nil

	case "input.keyboard":
		if !dev.HasScope(domain.ScopeInputKeyboard) {
			return nil, http.StatusForbidden, errors.New("missing scope input:keyboard")
		}
		if e.bundle.Input == nil {
			return nil, http.StatusServiceUnavailable, errors.New("input provider unavailable")
		}
		key, _ := req.Params["key"].(string)
		text, _ := req.Params["text"].(string)
		if len(text) > 4096 {
			return nil, http.StatusBadRequest, errors.New("keyboard text exceeds 4096 byte cap")
		}
		kind := "key"
		if text != "" {
			kind = "text"
		}
		if err := e.bundle.Input.Inject(ctx, providers.InputEvent{Kind: kind, Key: key, Text: text}); err != nil {
			return nil, http.StatusServiceUnavailable, err
		}
		return map[string]any{"ok": true}, http.StatusOK, nil

	case "clipboard.read":
		if !dev.HasScope(domain.ScopeInputKeyboard) {
			return nil, http.StatusForbidden, errors.New("missing scope input:keyboard")
		}
		if e.bundle.Feeds == nil {
			return nil, http.StatusServiceUnavailable, errors.New("clipboard provider unavailable")
		}
		text, err := e.bundle.Feeds.ReadClipboard(ctx)
		if err != nil {
			return nil, http.StatusServiceUnavailable, errors.New("clipboard utility unavailable")
		}
		const maxClipboardBytes = 65536
		truncated := len(text) > maxClipboardBytes
		if truncated {
			text = TruncateUTF8(text, maxClipboardBytes)
		}
		return map[string]any{"text": text, "truncated": truncated}, http.StatusOK, nil

	case "clipboard.write":
		if !dev.HasScope(domain.ScopeInputKeyboard) {
			return nil, http.StatusForbidden, errors.New("missing scope input:keyboard")
		}
		text, ok := req.Params["text"].(string)
		if !ok || text == "" || len(text) > 65536 {
			return nil, http.StatusBadRequest, errors.New("clipboard text must be 1..65536 bytes")
		}
		if e.bundle.Feeds == nil {
			return nil, http.StatusServiceUnavailable, errors.New("clipboard provider unavailable")
		}
		if err := e.bundle.Feeds.WriteClipboard(ctx, text); err != nil {
			return nil, http.StatusServiceUnavailable, errors.New("clipboard utility unavailable")
		}
		return map[string]any{"ok": true, "bytes": len(text)}, http.StatusOK, nil

	case "mirror.displays":
		if !dev.HasScope(domain.ScopeMirrorView) {
			return nil, http.StatusForbidden, errors.New("missing scope mirror:view")
		}
		if e.bundle.Mirror == nil {
			return map[string]any{"displays": []string{}}, http.StatusOK, nil
		}
		displays := e.bundle.Mirror.Displays()
		if displays == nil {
			displays = []string{}
		}
		return map[string]any{"displays": displays}, http.StatusOK, nil

	case "trigger.toggle":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		enabled, _ := req.Params["enabled"].(bool)
		deck := e.store.GetDeck()
		found := false
		for i := range deck.Collections {
			if deck.Collections[i].ID == req.Target {
				deck.Collections[i].Enabled = enabled
				found = true
			}
		}
		if !found {
			return nil, http.StatusNotFound, errors.New("collection not found")
		}
		if err := e.store.SaveDeck(deck); err != nil {
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"id": req.Target, "enabled": enabled}, http.StatusOK, nil

	case "feeds.fetch":
		if !dev.HasScope(domain.ScopeTelemetryRead) {
			return nil, http.StatusForbidden, errors.New("missing scope telemetry:read")
		}
		if e.bundle.Feeds == nil {
			return providers.FeedSnapshot{}, http.StatusOK, nil
		}
		deck := e.store.GetDeck()
		if len(deck.ServiceProbes) > 0 {
			e.mu.RLock()
			synced := slices.Equal(e.lastSyncedProbes, deck.ServiceProbes)
			e.mu.RUnlock()
			if !synced {
				e.SyncServiceProbes(deck.ServiceProbes)
			}
		}
		snap, err := e.bundle.Feeds.Fetch(ctx)
		if err != nil {
			return nil, http.StatusBadGateway, err
		}
		return snap, http.StatusOK, nil

	case "plugin.invoke":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		e.mu.RLock()
		fn := e.onPluginInvoke
		e.mu.RUnlock()
		if fn == nil {
			return nil, http.StatusServiceUnavailable, errors.New("plugin host unavailable")
		}
		pluginID, _ := req.Params["pluginId"].(string)
		page, _ := req.Params["page"].(string)
		widgetID, _ := req.Params["widgetId"].(string)
		res, err := fn(ctx, pluginID, req.Target, dev.Device.ID, page, widgetID, req.Params)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return res, http.StatusOK, nil

	case "note.create":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		text, _ := req.Params["text"].(string)
		entry, err := e.addNoteAndPublish(text)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return entry, http.StatusOK, nil

	case "state.sync":
		return map[string]any{
			"agentTiles": e.AgentTiles(),
			"approvals":  e.ListApprovals(),
			"hostState":  e.HostState(),
			"window":     e.ActiveWindow(),
			"notes":      e.store.ListNotes(),
			"feedbacks":  e.CachedFeedbacks(),
			"vars":       e.CachedExprVars(),
		}, http.StatusOK, nil

	default:
		return nil, http.StatusBadRequest, fmt.Errorf("unknown action: %q", req.Action)
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
