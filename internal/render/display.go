package render

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"
)

// ScheduleEntry defines a scheduled page render with sleep and lock durations.
type ScheduleEntry struct {
	Cron                    string `json:"cron"`
	PageID                  string `json:"page_id"`
	SleepAfterRenderSeconds int    `json:"sleep_after_render_seconds"`
	LockDurationSeconds     int    `json:"lock_duration_seconds"`
}

// DisplaySchedule holds the schedule configuration for a display.
type DisplaySchedule struct {
	DisplayID string          `json:"display_id"`
	Schedules []ScheduleEntry `json:"schedules"`
}

// DisplayStatus represents the current state of a display.
type DisplayStatus struct {
	DisplayID   string    `json:"display_id"`
	Status      string    `json:"status"` // "unlocked", "locked", "sleeping"
	LastChanged time.Time `json:"last_changed"`
	LockUntil   time.Time `json:"lock_until,omitempty"`
	SleepUntil  time.Time `json:"sleep_until,omitempty"`
}

// DisplayManager manages display schedules and states.
// It is safe for concurrent use by multiple goroutines.
type DisplayManager struct {
	mu        sync.RWMutex
	schedules map[string]DisplaySchedule
	statuses  map[string]DisplayStatus
}

// NewDisplayManager creates a new DisplayManager.
func NewDisplayManager() *DisplayManager {
	return &DisplayManager{
		schedules: make(map[string]DisplaySchedule),
		statuses:  make(map[string]DisplayStatus),
	}
}

// SetSchedule sets the display schedule for a display ID.
func (dm *DisplayManager) SetSchedule(sched DisplaySchedule) error {
	if sched.DisplayID == "" {
		return errors.New("display_id is required")
	}
	dm.mu.Lock()
	defer dm.mu.Unlock()
	dm.schedules[sched.DisplayID] = sched
	// Initialize status if not present
	if _, ok := dm.statuses[sched.DisplayID]; !ok {
		dm.statuses[sched.DisplayID] = DisplayStatus{
			DisplayID:   sched.DisplayID,
			Status:      "unlocked",
			LastChanged: time.Now(),
		}
	}
	return nil
}

// GetSchedule returns the display schedule for a display ID.
func (dm *DisplayManager) GetSchedule(displayID string) (DisplaySchedule, bool) {
	dm.mu.RLock()
	defer dm.mu.RUnlock()
	sched, ok := dm.schedules[displayID]
	return sched, ok
}

// Status returns the current display status.
func (dm *DisplayManager) Status(displayID string) DisplayStatus {
	dm.mu.RLock()
	defer dm.mu.RUnlock()
	if st, ok := dm.statuses[displayID]; ok {
		return st
	}
	return DisplayStatus{
		DisplayID:   displayID,
		Status:      "unlocked",
		LastChanged: time.Now(),
	}
}

// Lock sets the display status to locked.
func (dm *DisplayManager) Lock(displayID string) DisplayStatus {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	st := dm.statuses[displayID]
	st.DisplayID = displayID
	st.Status = "locked"
	st.LastChanged = time.Now()
	st.LockUntil = time.Now().Add(2 * time.Hour) // default lock duration
	dm.statuses[displayID] = st
	return st
}

// Sleep sets the display status to sleeping.
func (dm *DisplayManager) Sleep(displayID string) DisplayStatus {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	st := dm.statuses[displayID]
	st.DisplayID = displayID
	st.Status = "sleeping"
	st.LastChanged = time.Now()
	st.SleepUntil = time.Now().Add(1 * time.Hour) // default sleep duration
	dm.statuses[displayID] = st
	return st
}

// Unlock sets the display status to unlocked.
func (dm *DisplayManager) Unlock(displayID string) DisplayStatus {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	st := dm.statuses[displayID]
	st.DisplayID = displayID
	st.Status = "unlocked"
	st.LastChanged = time.Now()
	st.LockUntil = time.Time{}
	st.SleepUntil = time.Time{}
	dm.statuses[displayID] = st
	return st
}

// HandleGetDisplay handles GET /api/display?display_id=...
func (dm *DisplayManager) HandleGetDisplay(w http.ResponseWriter, r *http.Request) {
	displayID := r.URL.Query().Get("display_id")
	if displayID == "" {
		http.Error(w, "display_id query parameter required", http.StatusBadRequest)
		return
	}
	st := dm.Status(displayID)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(st)
}

// HandleLock handles POST /api/display/lock/{display_id}
func (dm *DisplayManager) HandleLock(w http.ResponseWriter, r *http.Request, displayID string) {
	if displayID == "" {
		http.Error(w, "display_id path parameter required", http.StatusBadRequest)
		return
	}
	st := dm.Lock(displayID)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(st)
}

// HandleSleep handles POST /api/display/sleep/{display_id}
func (dm *DisplayManager) HandleSleep(w http.ResponseWriter, r *http.Request, displayID string) {
	if displayID == "" {
		http.Error(w, "display_id path parameter required", http.StatusBadRequest)
		return
	}
	st := dm.Sleep(displayID)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(st)
}
