package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

// SetTileStatus updates an agent_status tile and broadcasts the delta to connected clients.
// If status.Steps is empty and the tile already exists, existing Steps are preserved.
func (e *Engine) SetTileStatus(status domain.AgentTileStatus) domain.AgentTileStatus {
	return e.SetTileStatusContext(context.Background(), status)
}

// SetTileStatusContext updates an agent_status tile, persists positive usage deltas to SQLite WAL,
// recomputes studio tally state, and broadcasts the delta to connected clients.
func (e *Engine) SetTileStatusContext(ctx context.Context, status domain.AgentTileStatus) domain.AgentTileStatus {
	if ctx == nil {
		ctx = context.Background()
	}
	if status.TileID == "" {
		status.TileID = "agent-1"
	}
	if status.State == "" {
		status.State = "idle"
	}
	if status.Progress < 0 {
		status.Progress = 0
	}
	if status.Progress > 100 {
		status.Progress = 100
	}
	status.UpdatedAt = time.Now().UTC()
	e.mu.Lock()
	if len(status.Steps) == 0 {
		if prev, ok := e.agentTiles[status.TileID]; ok && len(prev.Steps) > 0 {
			status.Steps = append([]domain.AgentStep(nil), prev.Steps...)
		}
	} else {
		steps := append([]domain.AgentStep(nil), status.Steps...)
		if len(steps) > 5 {
			steps = steps[len(steps)-5:]
		}
		status.Steps = steps
	}
	e.agentTiles[status.TileID] = status
	out := cloneAgentTile(status)
	e.mu.Unlock()

	if e.metrics != nil && (out.TokensUsed > 0 || out.CostUSD > 0) {
		if err := e.metrics.RecordAgentUsage(ctx, out); err == nil && e.hub != nil {
			if budget, bErr := e.metrics.QueryDailyAgentBudget(ctx, time.Now().UTC()); bErr == nil {
				e.hub.Publish(transport.Envelope{Type: "budget.updated", Payload: budget}, domain.ScopeTelemetryRead)
			}
		}
	}
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "agent.status", Payload: out}, domain.ScopeHUDView)
	}
	e.RecomputeTally()
	return out
}

// AppendTileStep appends a milestone step (max 5 ring) to an agent tile and broadcasts the update.
func (e *Engine) AppendTileStep(tileID, label, stepStatus string) domain.AgentTileStatus {
	if strings.TrimSpace(tileID) == "" {
		tileID = "agent-1"
	}
	if strings.TrimSpace(stepStatus) == "" {
		stepStatus = "done"
	}
	if utf8.RuneCountInString(label) > 120 {
		runes := []rune(label)
		label = string(runes[:120])
	}
	now := time.Now().UTC()
	e.mu.Lock()
	tile, ok := e.agentTiles[tileID]
	if !ok {
		tile = domain.AgentTileStatus{
			TileID: tileID,
			State:  "idle",
		}
	}
	steps := append([]domain.AgentStep(nil), tile.Steps...)
	steps = append(steps, domain.AgentStep{
		At:     now,
		Label:  label,
		Status: stepStatus,
	})
	if len(steps) > 5 {
		steps = steps[len(steps)-5:]
	}
	tile.Steps = steps
	tile.UpdatedAt = now
	e.agentTiles[tileID] = tile
	out := cloneAgentTile(tile)
	e.mu.Unlock()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "agent.status", Payload: out}, domain.ScopeHUDView)
	}
	return out
}

// ClearTileStatus removes an agent tile and emits agent.cleared if it existed.
func (e *Engine) ClearTileStatus(tileID string) bool {
	e.mu.Lock()
	_, ok := e.agentTiles[tileID]
	if ok {
		delete(e.agentTiles, tileID)
	}
	e.mu.Unlock()
	if ok && e.hub != nil {
		e.hub.Publish(transport.Envelope{
			Type:    "agent.cleared",
			Payload: map[string]string{"tileId": tileID},
		}, domain.ScopeHUDView)
	}
	if ok {
		e.RecomputeTally()
	}
	return ok
}

// TruncateUTF8 truncates s to at most maxBytes without splitting a multi-byte UTF-8 rune.
func TruncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// ActiveAgentTiles returns agent tiles updated within maxAge plus any running or blocked tiles.
func (e *Engine) ActiveAgentTiles(maxAge time.Duration) map[string]domain.AgentTileStatus {
	tiles := e.AgentTiles()
	cutoff := time.Now().UTC().Add(-maxAge)
	filtered := make(map[string]domain.AgentTileStatus, len(tiles))
	for k, t := range tiles {
		if t.UpdatedAt.IsZero() || t.UpdatedAt.After(cutoff) || t.State == "running" || t.State == "blocked" {
			filtered[k] = t
		}
	}
	return filtered
}

// SendNotification broadcasts a normalized, rune-safe notification toast envelope to clients with hud:view,
// or buffers non-alert notifications up to 32 items when Pomodoro focus batching is active.
func (e *Engine) SendNotification(title, message, level string) {
	title = TruncateUTF8(title, 120)
	message = TruncateUTF8(message, 512)
	switch strings.TrimSpace(level) {
	case "info", "ok", "warn", "alert":
		level = strings.TrimSpace(level)
	default:
		level = "info"
	}
	e.dispatchNotification(title, message, level)
}

func cloneAgentTile(t domain.AgentTileStatus) domain.AgentTileStatus {
	if len(t.Steps) > 0 {
		t.Steps = append([]domain.AgentStep(nil), t.Steps...)
	}
	return t
}

// AgentTiles returns a snapshot of all live agent tile statuses.
func (e *Engine) AgentTiles() map[string]domain.AgentTileStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]domain.AgentTileStatus, len(e.agentTiles))
	for k, v := range e.agentTiles {
		out[k] = cloneAgentTile(v)
	}
	return out
}

const (
	maxApprovalToolNameBytes = 256
	maxApprovalToolArgsBytes = 8 * 1024
)

func sanitizeApprovalToolArgs(toolArgs any) any {
	if toolArgs == nil {
		return nil
	}
	raw, err := json.Marshal(toolArgs)
	if err != nil {
		return map[string]any{
			"_unserializable": true,
			"preview":         TruncateUTF8(fmt.Sprintf("%v", toolArgs), 1024),
		}
	}
	if string(raw) == "null" {
		return nil
	}
	if len(raw) <= maxApprovalToolArgsBytes {
		var cloned any
		if err := json.Unmarshal(raw, &cloned); err == nil {
			return cloned
		}
		return string(raw)
	}
	// Cap serialized ToolArgs strictly at <= 8 KiB so oversized payloads cannot bloat Hub or clients.
	const overheadBudget = 256
	previewBytes := maxApprovalToolArgsBytes - overheadBudget
	for previewBytes >= 0 {
		truncated := map[string]any{
			"_truncated":    true,
			"originalBytes": len(raw),
			"preview":       TruncateUTF8(string(raw), previewBytes),
		}
		if enc, encErr := json.Marshal(truncated); encErr == nil && len(enc) <= maxApprovalToolArgsBytes {
			return truncated
		}
		if previewBytes == 0 {
			break
		}
		previewBytes -= 512
		if previewBytes < 0 {
			previewBytes = 0
		}
	}
	return map[string]any{
		"_truncated":    true,
		"originalBytes": len(raw),
	}
}

// RequestApproval pushes an Approve/Deny prompt to paired decks and waits up to timeout.
func (e *Engine) RequestApproval(ctx context.Context, title, detail, source string, timeout time.Duration) (domain.ApprovalPrompt, error) {
	return e.RequestApprovalWithTool(ctx, title, detail, source, "", nil, timeout)
}

// RequestApprovalWithTool pushes an Approve/Deny prompt with optional tool metadata to paired decks and waits up to timeout.
func (e *Engine) RequestApprovalWithTool(ctx context.Context, title, detail, source, toolName string, toolArgs any, timeout time.Duration) (domain.ApprovalPrompt, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > 120*time.Second {
		timeout = 120 * time.Second
	}
	id, err := security.RandomHex(8)
	if err != nil {
		return domain.ApprovalPrompt{}, err
	}
	toolName = TruncateUTF8(strings.TrimSpace(toolName), maxApprovalToolNameBytes)
	sanitizedArgs := sanitizeApprovalToolArgs(toolArgs)
	now := time.Now().UTC()
	w := &approvalWaiter{
		prompt: domain.ApprovalPrompt{
			ID:        "apr-" + id,
			Title:     title,
			Detail:    detail,
			Source:    source,
			ToolName:  toolName,
			ToolArgs:  sanitizedArgs,
			CreatedAt: now,
			ExpiresAt: now.Add(timeout),
			Status:    "pending",
		},
		done: make(chan struct{}),
	}
	promptCopy := w.prompt
	e.mu.Lock()
	// Prune resolved approval prompts older than 5 minutes to prevent unbounded map growth.
	cutoff := now.Add(-5 * time.Minute)
	for k, existing := range e.approvals {
		if existing.prompt.Status != "pending" && existing.prompt.ExpiresAt.Before(cutoff) {
			delete(e.approvals, k)
		}
	}
	e.approvals[promptCopy.ID] = w
	e.mu.Unlock()

	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "approval.request", Payload: promptCopy}, domain.ScopeHUDView)
	}
	e.RecomputeTally()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-w.done:
		e.mu.RLock()
		res := w.prompt
		e.mu.RUnlock()
		e.RecomputeTally()
		return res, nil
	case <-timer.C:
		e.mu.Lock()
		if w.prompt.Status == "pending" {
			w.prompt.Status = "timeout"
			close(w.done)
		}
		res := w.prompt
		e.mu.Unlock()
		if e.hub != nil {
			e.hub.Publish(transport.Envelope{Type: "approval.resolved", Payload: res}, domain.ScopeHUDView)
		}
		e.RecomputeTally()
		return res, nil
	case <-ctx.Done():
		transitioned := false
		e.mu.Lock()
		if w.prompt.Status == "pending" {
			w.prompt.Status = "denied"
			w.prompt.Reason = "context cancelled"
			close(w.done)
			transitioned = true
		}
		res := w.prompt
		e.mu.Unlock()
		if transitioned && e.hub != nil {
			e.hub.Publish(transport.Envelope{Type: "approval.resolved", Payload: res}, domain.ScopeHUDView)
		}
		e.RecomputeTally()
		return res, ctx.Err()
	}
}

// RespondApproval resolves a pending MCP approval request from a paired deck.
func (e *Engine) RespondApproval(id, deviceID string, approved bool, reason string) (domain.ApprovalPrompt, error) {
	e.mu.Lock()
	w, ok := e.approvals[id]
	if !ok {
		e.mu.Unlock()
		return domain.ApprovalPrompt{}, errors.New("approval prompt not found")
	}
	if w.prompt.Status != "pending" {
		res := w.prompt
		e.mu.Unlock()
		return res, errors.New("approval already resolved")
	}
	if approved {
		w.prompt.Status = "approved"
	} else {
		w.prompt.Status = "denied"
	}
	w.prompt.DeviceID = deviceID
	w.prompt.Reason = reason
	res := w.prompt
	close(w.done)
	e.mu.Unlock()
	if e.hub != nil {
		e.hub.Publish(transport.Envelope{Type: "approval.resolved", Payload: res}, domain.ScopeHUDView)
	}
	e.RecomputeTally()
	return res, nil
}

// ListApprovals returns active and recent approval prompts.
func (e *Engine) ListApprovals() []domain.ApprovalPrompt {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]domain.ApprovalPrompt, 0, len(e.approvals))
	for _, w := range e.approvals {
		out = append(out, w.prompt)
	}
	return out
}
