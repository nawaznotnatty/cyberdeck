package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

var (
	// ErrAudioProfileNotFound indicates the requested audio routing profile does not exist.
	ErrAudioProfileNotFound = errors.New("audio profile not found")
	// ErrAudioProviderUnavailable indicates no host audio provider is currently active.
	ErrAudioProviderUnavailable = errors.New("audio provider unavailable")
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
		if step.Target != "" && e.store != nil {
			_, _ = e.store.UpdateDeck(func(d *domain.Deck) error {
				d.ActivePageID = step.Target
				return nil
			})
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
			if err := e.bundle.Audio.SetMasterMute(ctx, muted); err == nil {
				e.mu.Lock()
				e.tallyMuted = muted
				e.mu.Unlock()
				e.RecomputeTally()
			}
		}
	case "set_glyph":
		tileID := strings.TrimSpace(step.Target)
		if tileID == "" {
			tileID = "default"
		}
		preset := ""
		if s, ok := step.Value.(string); ok {
			preset = s
		} else if m, ok := step.Value.(map[string]any); ok {
			preset, _ = m["preset"].(string)
		} else if step.Params != nil {
			preset, _ = step.Params["preset"].(string)
		}
		if frames, ok := GlyphPreset(preset); ok {
			_, _ = e.SetGlyph(domain.GlyphAnimation{
				TileID: tileID,
				Name:   preset,
				Loop:   true,
				Frames: frames,
			})
		} else if m, ok := step.Value.(map[string]any); ok {
			if raw, err := json.Marshal(m); err == nil {
				var anim domain.GlyphAnimation
				if json.Unmarshal(raw, &anim) == nil {
					if anim.TileID == "" {
						anim.TileID = tileID
					}
					_, _ = e.SetGlyph(anim)
				}
			}
		}
	case "set_beacon":
		tileID := strings.TrimSpace(step.Target)
		if tileID == "" {
			tileID = "default"
		}
		src := step.Params
		if m, ok := step.Value.(map[string]any); ok {
			src = m
		}
		if src != nil {
			st, _ := src["state"].(string)
			cmd, _ := src["command"].(string)
			lastLine, _ := src["lastLine"].(string)
			exitCode := parseIntParam(src, "exitCode")
			durMs := int64(parseIntParam(src, "durationMs"))
			_, _ = e.SetBeacon(domain.BeaconStatus{
				TileID:     tileID,
				State:      st,
				Command:    cmd,
				ExitCode:   exitCode,
				DurationMs: durMs,
				LastLine:   lastLine,
			})
		} else if s, ok := step.Value.(string); ok && s != "" {
			_, _ = e.SetBeacon(domain.BeaconStatus{
				TileID: tileID,
				State:  s,
			})
		}
	case "macro.exec":
		_, _ = e.ExecuteAllowlistedAction(ctx, step.Target)
	case "notify":
		if e.hub != nil {
			e.hub.Publish(transport.Envelope{
				Type:    "notify",
				Payload: map[string]any{"message": toString(step.Value), "target": step.Target},
			}, domain.ScopeHUDView)
		}
	}
}

// ExecuteAllowlistedAction executes an action strictly if its ID is in Deck.AllowlistedMCP
// and does not require ARMED interlock.
func (e *Engine) ExecuteAllowlistedAction(ctx context.Context, actionID string) (string, error) {
	if e.store == nil {
		return "", errors.New("store unavailable")
	}
	deck := e.store.GetDeck()
	if !slices.Contains(deck.AllowlistedMCP, actionID) {
		return "", fmt.Errorf("action %q is not allowlisted", actionID)
	}
	highRisk, err := macroRequiresArm(actionID, 0, make(map[string]bool), deck.MacroIndex())
	if err != nil {
		return "", err
	}
	if highRisk {
		return "", fmt.Errorf("high-risk action %q requires ARMED ops:admin interlock", actionID)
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
			case "glyph":
				tileID := strings.TrimSpace(step.Target)
				preset := ""
				if len(step.Args) > 0 {
					preset = strings.TrimSpace(step.Args[0])
				}
				if preset == "" {
					if _, ok := GlyphPreset(tileID); ok {
						preset = tileID
						tileID = "default"
					}
				}
				if tileID == "" {
					tileID = "default"
				}
				if preset == "" {
					preset = "pulse"
				}
				frames, ok := GlyphPreset(preset)
				if !ok {
					return "", fmt.Errorf("unknown glyph preset %q", preset)
				}
				if _, err := e.SetGlyph(domain.GlyphAnimation{
					TileID: tileID,
					Name:   preset,
					Loop:   true,
					Frames: frames,
				}); err != nil {
					return "", err
				}
				outputs = append(outputs, "glyph:"+tileID+":"+preset)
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
	if step.Target == "profile" {
		if len(step.Args) == 0 || strings.TrimSpace(step.Args[0]) == "" {
			return errors.New("audio profile step requires profile id argument")
		}
		_, _, err := e.ApplyAudioProfile(ctx, "", strings.TrimSpace(step.Args[0]))
		return err
	}
	if strings.HasPrefix(step.Target, "profile:") {
		profileID := strings.TrimSpace(strings.TrimPrefix(step.Target, "profile:"))
		if profileID == "" {
			return errors.New("audio profile step requires profile id")
		}
		_, _, err := e.ApplyAudioProfile(ctx, "", profileID)
		return err
	}
	if e.bundle.Audio == nil {
		return nil
	}
	switch step.Target {
	case "ToggleMute":
		st, err := e.bundle.Audio.State(ctx)
		if err != nil {
			return err
		}
		if err := e.bundle.Audio.SetMasterMute(ctx, !st.MasterMuted); err != nil {
			return err
		}
		e.mu.Lock()
		e.tallyMuted = !st.MasterMuted
		e.mu.Unlock()
		e.RecomputeTally()
		return nil
	case "mute", "unmute":
		muted := step.Target == "mute"
		if len(step.Args) > 0 && step.Args[0] != "" && step.Args[0] != "master" {
			return e.bundle.Audio.SetAppMute(ctx, step.Args[0], muted)
		}
		if err := e.bundle.Audio.SetMasterMute(ctx, muted); err != nil {
			return err
		}
		e.mu.Lock()
		e.tallyMuted = muted
		e.mu.Unlock()
		e.RecomputeTally()
		return nil
	case "volume":
		if len(step.Args) == 0 {
			return errors.New("audio volume step requires value argument")
		}
		vol, err := strconv.ParseFloat(step.Args[0], 64)
		if err != nil || math.IsNaN(vol) || math.IsInf(vol, 0) {
			return fmt.Errorf("invalid volume %q", step.Args[0])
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
			if vol, err := strconv.ParseFloat(step.Args[0], 64); err == nil && !math.IsNaN(vol) && !math.IsInf(vol, 0) {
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
		if _, err := e.store.UpdateDeck(func(d *domain.Deck) error {
			d.ActivePageID = req.Target
			return nil
		}); err != nil {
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
		if hrErr != nil {
			return nil, http.StatusBadRequest, hrErr
		}
		if highRisk {
			if !dev.HasScope(domain.ScopeOpsAdmin) {
				return nil, http.StatusForbidden, errors.New("missing scope ops:admin")
			}
			e.mu.RLock()
			verify := e.onArmVerify
			e.mu.RUnlock()
			if verify == nil || !verify(req.ArmToken, dev.Device.ID, domain.ScopeOpsAdmin) {
				return nil, http.StatusForbidden, errors.New("high-risk macro requires ARMED interlock for ops:admin")
			}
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
			if math.IsNaN(vol) || math.IsInf(vol, 0) || vol < 0 || vol > 1.5 {
				return nil, http.StatusBadRequest, fmt.Errorf("audio volume %v out of range [0.0..1.5]", vol)
			}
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
		st, stErr := e.bundle.Audio.State(ctx)
		if stErr == nil {
			e.mu.Lock()
			e.tallyMuted = st.MasterMuted
			e.mu.Unlock()
			e.RecomputeTally()
		}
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

	case "audio.profiles.list":
		if !dev.HasScope(domain.ScopeHUDView) {
			return nil, http.StatusForbidden, errors.New("missing scope hud:view")
		}
		profiles, active := e.ListAudioProfiles(dev.Device.ID)
		return map[string]any{
			"profiles":      profiles,
			"activeProfile": active,
		}, http.StatusOK, nil

	case "audio.profile.apply":
		if !dev.HasScope(domain.ScopeAudioWrite) {
			return nil, http.StatusForbidden, errors.New("missing scope audio:write")
		}
		profileID := strings.TrimSpace(req.Target)
		if profileID == "" {
			if v, ok := req.Params["profileId"].(string); ok {
				profileID = strings.TrimSpace(v)
			} else if v, ok := req.Params["id"].(string); ok {
				profileID = strings.TrimSpace(v)
			}
		}
		if profileID == "" {
			return nil, http.StatusBadRequest, errors.New("audio profile id is required")
		}
		st, warnings, err := e.ApplyAudioProfile(ctx, dev.Device.ID, profileID)
		if err != nil {
			if errors.Is(err, ErrAudioProfileNotFound) {
				return nil, http.StatusNotFound, err
			}
			if errors.Is(err, ErrAudioProviderUnavailable) {
				return nil, http.StatusServiceUnavailable, err
			}
			return nil, http.StatusBadRequest, err
		}
		_, appliedID := e.ListAudioProfiles(dev.Device.ID)
		if appliedID == "" {
			appliedID = profileID
		}
		return map[string]any{
			"profileId":  appliedID,
			"audioState": st,
			"warnings":   warnings,
		}, http.StatusOK, nil

	case "audio.profile.save":
		if !dev.HasScope(domain.ScopeAudioWrite) {
			return nil, http.StatusForbidden, errors.New("missing scope audio:write")
		}
		id := strings.TrimSpace(req.Target)
		if id == "" {
			if v, ok := req.Params["profileId"].(string); ok {
				id = strings.TrimSpace(v)
			}
		}
		if id == "" {
			if v, ok := req.Params["id"].(string); ok {
				id = strings.TrimSpace(v)
			}
		}
		name, _ := req.Params["name"].(string)
		clientID, _ := req.Params["clientId"].(string)
		explicit, err := parseExplicitAudioProfile(req.Params)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		saved, err := e.SaveAudioProfileSnapshot(ctx, id, name, clientID, explicit)
		if err != nil {
			if errors.Is(err, ErrAudioProviderUnavailable) {
				return nil, http.StatusServiceUnavailable, err
			}
			return nil, http.StatusBadRequest, err
		}
		return saved, http.StatusOK, nil

	case "audio.profile.delete":
		if !dev.HasScope(domain.ScopeAudioWrite) {
			return nil, http.StatusForbidden, errors.New("missing scope audio:write")
		}
		id := strings.TrimSpace(req.Target)
		if id == "" {
			if v, ok := req.Params["id"].(string); ok {
				id = strings.TrimSpace(v)
			} else if v, ok := req.Params["profileId"].(string); ok {
				id = strings.TrimSpace(v)
			}
		}
		if id == "" {
			return nil, http.StatusBadRequest, errors.New("audio profile id is required")
		}
		if err := e.DeleteAudioProfile(ctx, id); err != nil {
			if errors.Is(err, ErrAudioProfileNotFound) {
				return nil, http.StatusNotFound, err
			}
			return nil, http.StatusBadRequest, err
		}
		return map[string]any{"deleted": id}, http.StatusOK, nil

	case "media.cmd":
		if !dev.HasScope(domain.ScopeAudioWrite) {
			return nil, http.StatusForbidden, errors.New("missing scope audio:write")
		}
		if e.bundle.Media == nil {
			return nil, http.StatusServiceUnavailable, errors.New("media provider unavailable")
		}
		val, ok := req.Params["value"].(float64)
		if ok && (math.IsNaN(val) || math.IsInf(val, 0)) {
			return nil, http.StatusBadRequest, fmt.Errorf("media value %v must be finite", val)
		}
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
		errCollectionNotFound := errors.New("collection not found")
		if _, err := e.store.UpdateDeck(func(d *domain.Deck) error {
			found := false
			for i := range d.Collections {
				if d.Collections[i].ID == req.Target {
					d.Collections[i].Enabled = enabled
					found = true
				}
			}
			if !found {
				return errCollectionNotFound
			}
			return nil
		}); err != nil {
			if errors.Is(err, errCollectionNotFound) {
				return nil, http.StatusNotFound, err
			}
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
		if !dev.HasScope(domain.ScopeHUDView) {
			return nil, http.StatusForbidden, errors.New("missing scope hud:view")
		}
		return e.StateSyncPayloadForScopes(dev.Device.ID, dev.Scopes), http.StatusOK, nil

	case "snippet.exec":
		return e.execSnippetCommand(ctx, dev, req)

	case "wol.wake":
		return e.execWoLCommand(ctx, dev, req)

	case "safety.exec":
		return e.execSafetyCommand(ctx, dev, req)

	case "focus.cmd":
		act := strings.TrimSpace(req.Target)
		if act == "" {
			act, _ = req.Params["action"].(string)
		}
		if strings.EqualFold(act, "status") || act == "" {
			if !dev.HasScope(domain.ScopeHUDView) {
				return nil, http.StatusForbidden, errors.New("missing scope hud:view")
			}
			return e.Focus(), http.StatusOK, nil
		}
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		st, err := e.SetFocusAction(ctx, act, req.Params)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return st, http.StatusOK, nil

	case "tally.set":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		return e.SetTally(req.Params), http.StatusOK, nil

	case "obs.cmd":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		snap, code, err := e.ExecOBSCommand(ctx, req.Target, req.Params)
		if err != nil {
			return nil, code, err
		}
		return snap, http.StatusOK, nil

	case "mqtt.scene":
		if !dev.HasScope(domain.ScopeMacrosExec) {
			return nil, http.StatusForbidden, errors.New("missing scope macros:exec")
		}
		sceneID := strings.TrimSpace(req.Target)
		if sceneID == "" {
			sceneID, _ = req.Params["sceneId"].(string)
		}
		snap, code, err := e.ExecMQTTScene(ctx, sceneID)
		if err != nil {
			return nil, code, err
		}
		return snap, http.StatusOK, nil

	case "window.cmd":
		return e.execWindowCommand(ctx, dev, req)

	case "git.status":
		if !dev.HasScope(domain.ScopeTelemetryRead) {
			return nil, http.StatusForbidden, errors.New("missing scope telemetry:read")
		}
		widgetID, _ := req.Params["widgetId"].(string)
		if widgetID == "" {
			widgetID = req.Target
		}
		st, err := e.ReadGitStatus(ctx, widgetID)
		if err != nil {
			if errors.Is(err, ErrGitWidgetNotFound) {
				return nil, http.StatusNotFound, err
			}
			return nil, http.StatusBadRequest, err
		}
		return st, http.StatusOK, nil

	default:
		return nil, http.StatusBadRequest, fmt.Errorf("unknown action: %q", req.Action)
	}
}

// ApplyAudioProfile looks up a named audio routing profile, applies master and best-effort per-app
// volume/mute rules, records the active profile for deviceID, and broadcasts audio.profile.applied.
func (e *Engine) ApplyAudioProfile(ctx context.Context, deviceID, profileID string) (providers.AudioState, []string, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return providers.AudioState{}, nil, errors.New("audio profile id is required")
	}
	deck := e.GetDeck()
	var profile *domain.AudioRoutingProfile
	for i := range deck.AudioProfiles {
		if deck.AudioProfiles[i].ID == profileID {
			cp := cloneAudioProfile(deck.AudioProfiles[i])
			profile = &cp
			break
		}
	}
	if profile == nil {
		for i := range deck.AudioProfiles {
			if strings.EqualFold(deck.AudioProfiles[i].ID, profileID) {
				cp := cloneAudioProfile(deck.AudioProfiles[i])
				profile = &cp
				break
			}
		}
	}
	if profile == nil {
		return providers.AudioState{}, nil, fmt.Errorf("%w: %q", ErrAudioProfileNotFound, profileID)
	}
	if e.bundle.Audio == nil {
		return providers.AudioState{}, nil, ErrAudioProviderUnavailable
	}
	if err := e.bundle.Audio.SetMasterVolume(ctx, profile.MasterVolume); err != nil {
		return providers.AudioState{}, nil, err
	}
	if err := e.bundle.Audio.SetMasterMute(ctx, profile.MasterMuted); err != nil {
		return providers.AudioState{}, nil, err
	}

	warnings := []string{}
	st, stErr := e.bundle.Audio.State(ctx)
	haveLiveState := stErr == nil
	if len(profile.Apps) > 0 {
		if stErr != nil {
			warnings = append(warnings, fmt.Sprintf("unable to query audio apps: %v", stErr))
		} else {
			for _, rule := range profile.Apps {
				matched := matchAudioApps(st.Apps, rule)
				if len(matched) == 0 {
					label := strings.TrimSpace(rule.Name)
					if label == "" {
						label = strings.TrimSpace(rule.AppID)
					}
					warnings = append(warnings, fmt.Sprintf("app %q not active", label))
					continue
				}
				for _, app := range matched {
					if err := e.bundle.Audio.SetAppVolume(ctx, app.ID, rule.Volume); err != nil {
						warnings = append(warnings, fmt.Sprintf("set volume for %q (%s): %v", app.Name, app.ID, err))
					}
					if err := e.bundle.Audio.SetAppMute(ctx, app.ID, rule.Muted); err != nil {
						warnings = append(warnings, fmt.Sprintf("set mute for %q (%s): %v", app.Name, app.ID, err))
					}
				}
			}
			if refreshed, err := e.bundle.Audio.State(ctx); err == nil {
				st = refreshed
			}
		}
	} else if stErr != nil {
		st = providers.AudioState{
			MasterVolume: profile.MasterVolume,
			MasterMuted:  profile.MasterMuted,
			OutputDevice: profile.OutputDevice,
		}
		haveLiveState = true
	}

	key := strings.TrimSpace(deviceID)
	if key == "" {
		key = "default"
	}
	e.mu.Lock()
	e.activeAudioProfiles[key] = profile.ID
	if haveLiveState {
		e.tallyMuted = st.MasterMuted
	}
	e.mu.Unlock()
	e.RecomputeTally()

	if e.hub != nil {
		e.hub.Publish(transport.Envelope{
			Type: "audio.profile.applied",
			Payload: map[string]any{
				"deviceId":   key,
				"profileId":  profile.ID,
				"profile":    cloneAudioProfile(*profile),
				"audioState": st,
				"warnings":   warnings,
			},
		}, domain.ScopeHUDView)
	}
	return st, warnings, nil
}

// SaveAudioProfileSnapshot creates or updates an audio routing profile either from an explicit
// definition or by snapshotting the live host AudioState, persisting atomically via Store.UpdateDeck.
func (e *Engine) SaveAudioProfileSnapshot(ctx context.Context, id, name, clientID string, explicit *domain.AudioRoutingProfile) (domain.AudioRoutingProfile, error) {
	if e.store == nil {
		return domain.AudioRoutingProfile{}, errors.New("store unavailable")
	}
	id = strings.TrimSpace(id)
	name = strings.TrimSpace(name)
	clientID = strings.TrimSpace(clientID)

	var prof domain.AudioRoutingProfile
	if explicit != nil {
		prof = cloneAudioProfile(*explicit)
		if id != "" {
			prof.ID = id
		} else {
			prof.ID = strings.TrimSpace(prof.ID)
		}
		if prof.ID == "" {
			return domain.AudioRoutingProfile{}, errors.New("audio profile id is required")
		}
		if name != "" {
			prof.Name = name
		} else {
			prof.Name = strings.TrimSpace(prof.Name)
		}
		if prof.Name == "" {
			return domain.AudioRoutingProfile{}, errors.New("audio profile name is required")
		}
		if clientID != "" {
			prof.ClientID = clientID
		} else {
			prof.ClientID = strings.TrimSpace(prof.ClientID)
		}
		if err := validateAudioProfileInput(prof); err != nil {
			return domain.AudioRoutingProfile{}, err
		}
	} else {
		if id == "" {
			return domain.AudioRoutingProfile{}, errors.New("audio profile id is required")
		}
		if e.bundle.Audio == nil {
			return domain.AudioRoutingProfile{}, ErrAudioProviderUnavailable
		}
		st, err := e.bundle.Audio.State(ctx)
		if err != nil {
			return domain.AudioRoutingProfile{}, err
		}
		apps := make([]domain.AudioAppRule, 0, len(st.Apps))
		for _, a := range st.Apps {
			apps = append(apps, domain.AudioAppRule{
				AppID:  a.ID,
				Name:   a.Name,
				Volume: clampAudioVolume(a.Volume),
				Muted:  a.Muted,
			})
		}
		prof = domain.AudioRoutingProfile{
			ID:           id,
			Name:         name,
			ClientID:     clientID,
			MasterVolume: clampAudioVolume(st.MasterVolume),
			MasterMuted:  st.MasterMuted,
			OutputDevice: st.OutputDevice,
			Apps:         apps,
		}
	}
	prof.UpdatedAt = time.Now().UTC()

	var saved domain.AudioRoutingProfile
	updatedDeck, err := e.store.UpdateDeck(func(d *domain.Deck) error {
		idx := -1
		for i := range d.AudioProfiles {
			if d.AudioProfiles[i].ID == prof.ID || strings.EqualFold(d.AudioProfiles[i].ID, prof.ID) {
				idx = i
				break
			}
		}
		if idx >= 0 {
			prof.ID = d.AudioProfiles[idx].ID
			if explicit == nil {
				if prof.Name == "" {
					prof.Name = d.AudioProfiles[idx].Name
				}
				if prof.ClientID == "" {
					prof.ClientID = d.AudioProfiles[idx].ClientID
				}
			}
			d.AudioProfiles[idx] = cloneAudioProfile(prof)
		} else {
			if prof.Name == "" {
				prof.Name = prof.ID
			}
			d.AudioProfiles = append(d.AudioProfiles, cloneAudioProfile(prof))
		}
		saved = cloneAudioProfile(prof)
		return nil
	})
	if err != nil {
		return domain.AudioRoutingProfile{}, err
	}

	e.RecomputeCachedState()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "deck.updated", Payload: updatedDeck}, domain.ScopeHUDView)
	}
	return saved, nil
}

// DeleteAudioProfile removes an audio routing profile atomically via Store.UpdateDeck.
func (e *Engine) DeleteAudioProfile(ctx context.Context, id string) error {
	_ = ctx
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("audio profile id is required")
	}
	if e.store == nil {
		return errors.New("store unavailable")
	}
	var deletedID string
	updatedDeck, err := e.store.UpdateDeck(func(d *domain.Deck) error {
		idx := -1
		for i := range d.AudioProfiles {
			if d.AudioProfiles[i].ID == id || strings.EqualFold(d.AudioProfiles[i].ID, id) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("%w: %q", ErrAudioProfileNotFound, id)
		}
		deletedID = d.AudioProfiles[idx].ID
		d.AudioProfiles = append(d.AudioProfiles[:idx], d.AudioProfiles[idx+1:]...)
		if d.AudioProfiles == nil {
			d.AudioProfiles = []domain.AudioRoutingProfile{}
		}
		return nil
	})
	if err != nil {
		return err
	}

	e.mu.Lock()
	for k, v := range e.activeAudioProfiles {
		if v == deletedID || strings.EqualFold(v, deletedID) {
			delete(e.activeAudioProfiles, k)
		}
	}
	e.mu.Unlock()

	e.RecomputeCachedState()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "deck.updated", Payload: updatedDeck}, domain.ScopeHUDView)
	}
	return nil
}

func matchAudioApps(apps []providers.AudioApp, rule domain.AudioAppRule) []providers.AudioApp {
	var matched []providers.AudioApp
	if rule.AppID != "" {
		for _, a := range apps {
			if a.ID == rule.AppID {
				matched = append(matched, a)
			}
		}
		if len(matched) > 0 {
			return matched
		}
	}
	needle := strings.ToLower(strings.TrimSpace(rule.Name))
	if needle != "" {
		for _, a := range apps {
			if strings.Contains(strings.ToLower(a.Name), needle) {
				matched = append(matched, a)
			}
		}
	}
	return matched
}

func validateAudioProfileInput(prof domain.AudioRoutingProfile) error {
	if math.IsNaN(prof.MasterVolume) || math.IsInf(prof.MasterVolume, 0) || prof.MasterVolume < 0 || prof.MasterVolume > 1.5 {
		return fmt.Errorf("audioProfile %q masterVolume %v out of range [0.0..1.5]", prof.ID, prof.MasterVolume)
	}
	for i, app := range prof.Apps {
		if strings.TrimSpace(app.Name) == "" && strings.TrimSpace(app.AppID) == "" {
			return fmt.Errorf("audioProfile %q app[%d] requires name or appId", prof.ID, i)
		}
		if math.IsNaN(app.Volume) || math.IsInf(app.Volume, 0) || app.Volume < 0 || app.Volume > 1.5 {
			return fmt.Errorf("audioProfile %q app[%d] volume %v out of range [0.0..1.5]", prof.ID, i, app.Volume)
		}
	}
	return nil
}

func parseExplicitAudioProfile(params map[string]any) (*domain.AudioRoutingProfile, error) {
	if len(params) == 0 {
		return nil, nil
	}
	if rawProf, ok := params["profile"]; ok && rawProf != nil {
		b, err := json.Marshal(rawProf)
		if err != nil {
			return nil, fmt.Errorf("invalid audio profile payload: %w", err)
		}
		var prof domain.AudioRoutingProfile
		if err := json.Unmarshal(b, &prof); err != nil {
			return nil, fmt.Errorf("invalid audio profile payload: %w", err)
		}
		return &prof, nil
	}
	hasExplicitField := false
	for _, k := range []string{"masterVolume", "masterMuted", "apps", "outputDevice"} {
		if _, ok := params[k]; ok {
			hasExplicitField = true
			break
		}
	}
	if !hasExplicitField {
		return nil, nil
	}
	b, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("invalid audio profile params: %w", err)
	}
	var prof domain.AudioRoutingProfile
	if err := json.Unmarshal(b, &prof); err != nil {
		return nil, fmt.Errorf("invalid audio profile params: %w", err)
	}
	return &prof, nil
}

func clampAudioVolume(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1.5 {
		return 1.5
	}
	return v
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
