package app

import (
	"context"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/calendar"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

const maxBufferedNotifications = 32

type bufferedNotification struct {
	Title   string
	Message string
	Level   string
}

// Focus returns a snapshot of the current Pomodoro/focus/meeting state.
func (e *Engine) Focus() domain.FocusState {
	now := time.Now().UTC()
	e.mu.Lock()
	flushed, changed := e.advanceFocusLocked(now)
	st := e.cloneFocusLocked(now)
	e.mu.Unlock()

	if len(flushed) > 0 || changed {
		e.publishFocusAndFlushed(st, flushed)
	}
	return st
}

// SetFocusAction updates Pomodoro timer, notification batching, or meeting/call mode.
func (e *Engine) SetFocusAction(ctx context.Context, action string, params map[string]any) (domain.FocusState, error) {
	_ = ctx
	now := time.Now().UTC()
	act := strings.ToLower(strings.TrimSpace(action))
	switch act {
	case "", "status", "start", "pause", "reset", "toggle_batch", "call_mode", "end_meeting":
	default:
		return domain.FocusState{}, fmt.Errorf("unknown focus action %q", action)
	}

	e.mu.Lock()
	flushed, _ := e.advanceFocusLocked(now)

	if e.focus.WorkSec <= 0 {
		e.focus.WorkSec = 1500
	}
	if e.focus.BreakSec <= 0 {
		e.focus.BreakSec = 300
	}

	if v := parseIntParam(params, "workSec"); v > 0 {
		e.focus.WorkSec = clampInt(v, 1, 7200)
	} else if v := parseIntParam(params, "workMin"); v > 0 {
		e.focus.WorkSec = clampInt(v*60, 60, 7200)
	}
	if v := parseIntParam(params, "breakSec"); v > 0 {
		e.focus.BreakSec = clampInt(v, 1, 3600)
	} else if v := parseIntParam(params, "breakMin"); v > 0 {
		e.focus.BreakSec = clampInt(v*60, 60, 3600)
	}

	prevInMeeting := e.focus.InMeeting
	switch act {
	case "", "status":
		st := e.cloneFocusLocked(now)
		e.mu.Unlock()
		if len(flushed) > 0 {
			e.publishFocusAndFlushed(st, flushed)
		}
		return st, nil

	case "start":
		if e.focus.Mode == "work" && e.focus.EndsAt == nil && e.focus.RemainingSec > 0 {
			ends := now.Add(time.Duration(e.focus.RemainingSec) * time.Second)
			e.focus.EndsAt = &ends
		} else {
			e.focus.Mode = "work"
			e.focus.RemainingSec = e.focus.WorkSec
			ends := now.Add(time.Duration(e.focus.WorkSec) * time.Second)
			e.focus.EndsAt = &ends
		}

	case "pause":
		if e.focus.Mode == "work" || e.focus.Mode == "break" {
			if e.focus.EndsAt != nil {
				rem := int(math.Ceil(e.focus.EndsAt.Sub(now).Seconds()))
				if rem < 0 {
					rem = 0
				}
				e.focus.RemainingSec = rem
				e.focus.EndsAt = nil
			}
		}

	case "reset":
		if e.focus.Mode == "work" && len(e.bufferedNotifs) > 0 {
			flushed = append(flushed, e.bufferedNotifs...)
			e.bufferedNotifs = nil
			e.focus.BufferedCount = 0
		}
		e.focus.Mode = "idle"
		e.focus.RemainingSec = 0
		e.focus.EndsAt = nil

	case "toggle_batch":
		if b, ok := params["batchLowPriority"].(bool); ok {
			e.focus.BatchLowPriority = b
		} else {
			e.focus.BatchLowPriority = !e.focus.BatchLowPriority
		}
		if !e.focus.BatchLowPriority && len(e.bufferedNotifs) > 0 {
			flushed = append(flushed, e.bufferedNotifs...)
			e.bufferedNotifs = nil
			e.focus.BufferedCount = 0
		}

	case "call_mode":
		nextMeet := true
		if b, ok := params["inMeeting"].(bool); ok {
			nextMeet = b
		}
		e.focus.InMeeting = nextMeet
		e.manualInMeet = &nextMeet
		if !nextMeet && e.nextMeeting != nil {
			e.lastEndedMeet = e.nextMeeting.UID + "|" + e.nextMeeting.Start.UTC().Format(time.RFC3339)
		} else if nextMeet {
			e.lastEndedMeet = ""
		}

	case "end_meeting":
		e.focus.InMeeting = false
		v := false
		e.manualInMeet = &v
		if e.nextMeeting != nil {
			e.lastEndedMeet = e.nextMeeting.UID + "|" + e.nextMeeting.Start.UTC().Format(time.RFC3339)
		}

	default:
		e.mu.Unlock()
		return domain.FocusState{}, fmt.Errorf("unknown focus action %q", action)
	}

	st := e.cloneFocusLocked(now)
	e.mu.Unlock()

	e.publishFocusAndFlushed(st, flushed)
	if prevInMeeting != st.InMeeting {
		e.RecomputeTally()
	}
	return st, nil
}

func (e *Engine) dispatchNotification(title, message, level string) {
	now := time.Now().UTC()
	e.mu.Lock()
	flushed, changed := e.advanceFocusLocked(now)
	if level != "alert" && e.focus.Mode == "work" && e.focus.BatchLowPriority {
		if len(e.bufferedNotifs) >= maxBufferedNotifications {
			copy(e.bufferedNotifs, e.bufferedNotifs[1:])
			e.bufferedNotifs[len(e.bufferedNotifs)-1] = bufferedNotification{
				Title:   title,
				Message: message,
				Level:   level,
			}
		} else {
			e.bufferedNotifs = append(e.bufferedNotifs, bufferedNotification{
				Title:   title,
				Message: message,
				Level:   level,
			})
		}
		e.focus.BufferedCount = len(e.bufferedNotifs)
		st := e.cloneFocusLocked(now)
		e.mu.Unlock()
		e.publishFocusAndFlushed(st, flushed)
		return
	}
	var focusSnap *domain.FocusState
	if len(flushed) > 0 || changed {
		st := e.cloneFocusLocked(now)
		focusSnap = &st
	}
	e.mu.Unlock()

	if focusSnap != nil {
		e.publishFocusAndFlushed(*focusSnap, flushed)
	}
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{
			Type:    "notify",
			Payload: map[string]any{"title": title, "message": message, "level": level},
		}, domain.ScopeHUDView)
	}
}

// BufferedNotificationCount returns the count of low-priority notifications currently buffered.
func (e *Engine) BufferedNotificationCount() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return len(e.bufferedNotifs)
}

func (e *Engine) advanceFocusLocked(now time.Time) (flushed []bufferedNotification, changed bool) {
	if (e.focus.Mode != "work" && e.focus.Mode != "break") || e.focus.EndsAt == nil {
		return nil, false
	}
	if now.Before(*e.focus.EndsAt) {
		return nil, false
	}
	if e.focus.Mode == "work" {
		if len(e.bufferedNotifs) > 0 {
			flushed = append([]bufferedNotification(nil), e.bufferedNotifs...)
			e.bufferedNotifs = nil
			e.focus.BufferedCount = 0
		}
		if e.focus.BreakSec > 0 {
			e.focus.Mode = "break"
			e.focus.RemainingSec = e.focus.BreakSec
			ends := now.Add(time.Duration(e.focus.BreakSec) * time.Second)
			e.focus.EndsAt = &ends
		} else {
			e.focus.Mode = "idle"
			e.focus.RemainingSec = 0
			e.focus.EndsAt = nil
		}
		return flushed, true
	}

	// Break finished -> idle
	e.focus.Mode = "idle"
	e.focus.RemainingSec = 0
	e.focus.EndsAt = nil
	return nil, true
}

func (e *Engine) cloneFocusLocked(now time.Time) domain.FocusState {
	st := e.focus
	st.BufferedCount = len(e.bufferedNotifs)
	if st.EndsAt != nil {
		ends := *st.EndsAt
		st.EndsAt = &ends
		rem := int(math.Ceil(ends.Sub(now).Seconds()))
		if rem < 0 {
			rem = 0
		}
		st.RemainingSec = rem
	}
	if e.nextMeeting != nil {
		cp := *e.nextMeeting
		st.NextMeeting = &cp
	}
	return st
}

func (e *Engine) publishFocusAndFlushed(st domain.FocusState, flushed []bufferedNotification) {
	if e.hub == nil {
		return
	}
	e.hub.Publish(transport.Envelope{Type: "focus.update", Payload: st}, domain.ScopeHUDView)
	for _, n := range flushed {
		e.hub.Publish(transport.Envelope{
			Type:    "notify",
			Payload: map[string]any{"title": n.Title, "message": n.Message, "level": n.Level},
		}, domain.ScopeHUDView)
	}
}

func (e *Engine) runFocusLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			e.mu.Lock()
			flushed, changed := e.advanceFocusLocked(now.UTC())
			var st domain.FocusState
			if changed || len(flushed) > 0 {
				st = e.cloneFocusLocked(now.UTC())
			}
			e.mu.Unlock()
			if changed || len(flushed) > 0 {
				e.publishFocusAndFlushed(st, flushed)
			}
		}
	}
}

// NotifyCalendarConfigChanged wakes the background calendar poller after configuration changes.
func (e *Engine) NotifyCalendarConfigChanged() {
	select {
	case e.calWake <- struct{}{}:
	default:
	}
}

func (e *Engine) runCalendarLoop(ctx context.Context) {
	_ = e.RefreshCalendar(ctx, time.Now().UTC())
	for {
		pollSec := 120
		if cal := e.GetDeck().Calendar; cal != nil && cal.PollSec > 0 {
			pollSec = cal.PollSec
		}
		if pollSec < 30 {
			pollSec = 30
		} else if pollSec > 3600 {
			pollSec = 3600
		}
		timer := time.NewTimer(time.Duration(pollSec) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-e.calWake:
			timer.Stop()
			_ = e.RefreshCalendar(ctx, time.Now().UTC())
		case <-timer.C:
			_ = e.RefreshCalendar(ctx, time.Now().UTC())
		}
	}
}

// RefreshCalendar parses configured .ics files and optional CalDAV endpoint, updates nextMeeting,
// auto-flips inMeeting on active meetings, and emits a 2-minute upcoming meeting warning.
func (e *Engine) RefreshCalendar(ctx context.Context, now time.Time) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	deck := e.GetDeck()
	if deck.Calendar == nil {
		e.mu.Lock()
		hadNext := e.nextMeeting != nil
		e.nextMeeting = nil
		e.focus.NextMeeting = nil
		if e.manualInMeet == nil && e.focus.InMeeting {
			e.focus.InMeeting = false
			hadNext = true
		}
		st := e.cloneFocusLocked(now)
		e.mu.Unlock()
		if hadNext && e.hub != nil {
			e.hub.Publish(transport.Envelope{Type: "focus.update", Payload: st}, domain.ScopeHUDView)
			e.RecomputeTally()
		}
		return nil
	}

	var all []domain.CalendarEvent
	for i, p := range deck.Calendar.ICSPaths {
		if i >= domain.MaxICSPaths {
			break
		}
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			e.logger.Debug("calendar ics open skipped", "path", p, "error", err)
			continue
		}
		evs, parseErr := calendar.ParseICS(f, now, 48*time.Hour)
		_ = f.Close()
		if parseErr != nil {
			e.logger.Debug("calendar ics parse skipped", "path", p, "error", parseErr)
			continue
		}
		all = append(all, evs...)
	}

	if strings.TrimSpace(deck.Calendar.CalDAVURL) != "" {
		e.mu.RLock()
		esc := e.escrow
		e.mu.RUnlock()
		pw := ""
		if esc != nil {
			pw, _ = esc.GetSecret("caldav_password")
		}
		davEvs, err := calendar.FetchCalDAV(ctx, *deck.Calendar, pw, now)
		if err != nil {
			e.logger.Debug("calendar caldav fetch failed", "error", err)
		} else {
			all = append(all, davEvs...)
		}
	}

	sort.Slice(all, func(i, j int) bool {
		if !all[i].Start.Equal(all[j].Start) {
			return all[i].Start.Before(all[j].Start)
		}
		return all[i].UID < all[j].UID
	})

	var activeEv *domain.CalendarEvent
	var upcomingEv *domain.CalendarEvent
	for i := range all {
		ev := all[i]
		if !now.Before(ev.Start) && now.Before(ev.End) {
			if activeEv == nil {
				cp := ev
				activeEv = &cp
			}
			continue
		}
		if ev.Start.After(now) && upcomingEv == nil {
			cp := ev
			upcomingEv = &cp
		}
	}

	chosen := activeEv
	if chosen == nil {
		chosen = upcomingEv
	}

	var warnTitle, warnMsg string
	e.mu.Lock()
	prevInMeeting := e.focus.InMeeting
	prevNext := e.nextMeeting
	e.nextMeeting = chosen
	if chosen != nil {
		cp := *chosen
		e.focus.NextMeeting = &cp
	} else {
		e.focus.NextMeeting = nil
	}
	if activeEv != nil {
		activeKey := activeEv.UID + "|" + activeEv.Start.UTC().Format(time.RFC3339)
		if e.manualInMeet != nil && !*e.manualInMeet && e.lastEndedMeet != "" && e.lastEndedMeet != activeKey {
			e.manualInMeet = nil
			e.lastEndedMeet = ""
		}
		if e.manualInMeet == nil || *e.manualInMeet {
			e.focus.InMeeting = true
		}
	} else {
		e.lastEndedMeet = ""
		if e.manualInMeet == nil {
			e.focus.InMeeting = false
		}
	}
	if activeEv == nil && upcomingEv != nil {
		until := upcomingEv.Start.Sub(now)
		if until > 0 && until <= 2*time.Minute {
			alertKey := upcomingEv.UID + "|" + upcomingEv.Start.UTC().Format(time.RFC3339)
			if e.lastAlertMeet != alertKey {
				e.lastAlertMeet = alertKey
				warnTitle = "Upcoming Meeting"
				warnMsg = fmt.Sprintf("%s in %ds", upcomingEv.Summary, int(math.Ceil(until.Seconds())))
			}
		}
	}
	changed := (prevNext == nil) != (chosen == nil) ||
		(prevNext != nil && chosen != nil && (prevNext.UID != chosen.UID || !prevNext.Start.Equal(chosen.Start))) ||
		prevInMeeting != e.focus.InMeeting
	st := e.cloneFocusLocked(now)
	e.mu.Unlock()

	if warnTitle != "" {
		e.SendNotification(warnTitle, warnMsg, "warn")
	}
	if changed && e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "focus.update", Payload: st}, domain.ScopeHUDView)
	}
	if prevInMeeting != st.InMeeting {
		e.RecomputeTally()
	}
	return nil
}

// NextCalendarState returns the next/active meeting, inMeeting status, and full FocusState.
func (e *Engine) NextCalendarState() (*domain.CalendarEvent, bool, domain.FocusState) {
	st := e.Focus()
	return st.NextMeeting, st.InMeeting, st
}

func parseIntParam(params map[string]any, key string) int {
	if params == nil {
		return 0
	}
	switch v := params[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}
