package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

const (
	agentUsageRetention  = 30 * 24 * time.Hour
	maxTrackedAgentTiles = 1024
)

func loadLatestAgentTileTotals(db *sql.DB) (map[string]int64, map[string]float64, map[string]time.Time, error) {
	lastTokens := make(map[string]int64)
	lastCost := make(map[string]float64)
	lastSeen := make(map[string]time.Time)
	rows, err := db.Query(`
		SELECT a.tile_id, a.tokens_total, a.cost_total, a.ts
		FROM agent_usage a
		INNER JOIN (
			SELECT tile_id, MAX(id) AS max_id
			FROM agent_usage
			GROUP BY tile_id
		) latest ON a.id = latest.max_id
	`)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var tileID string
		var tokens int64
		var cost float64
		var ts int64
		if err := rows.Scan(&tileID, &tokens, &cost, &ts); err != nil {
			return nil, nil, nil, err
		}
		lastTokens[tileID] = tokens
		lastCost[tileID] = cost
		lastSeen[tileID] = time.UnixMilli(ts).UTC()
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	return lastTokens, lastCost, lastSeen, nil
}

// RecordAgentUsage computes monotonic token/cost deltas per tile_id across restarts/resets
// and persists positive usage increments to the SQLite WAL agent_usage table (30-day retention).
func (m *MetricStore) RecordAgentUsage(ctx context.Context, tile domain.AgentTileStatus) error {
	tileID := strings.TrimSpace(tile.TileID)
	if tileID == "" {
		return nil
	}
	tokensTotal := tile.TokensUsed
	if tokensTotal < 0 {
		tokensTotal = 0
	}
	costTotal := tile.CostUSD
	if math.IsNaN(costTotal) || math.IsInf(costTotal, 0) || costTotal < 0 {
		costTotal = 0
	}
	tsTime := tile.UpdatedAt
	if tsTime.IsZero() {
		tsTime = time.Now().UTC()
	} else {
		tsTime = tsTime.UTC()
	}

	m.agentMu.Lock()
	defer m.agentMu.Unlock()

	if m.lastTileTokens == nil {
		m.lastTileTokens = make(map[string]int64)
	}
	if m.lastTileCost == nil {
		m.lastTileCost = make(map[string]float64)
	}
	if m.lastTileSeen == nil {
		m.lastTileSeen = make(map[string]time.Time)
	}
	setTileTotals := func(id string, tokens int64, cost float64, at time.Time) {
		if _, exists := m.lastTileTokens[id]; !exists && len(m.lastTileTokens) >= maxTrackedAgentTiles {
			oldestID := ""
			var oldestAt time.Time
			for k := range m.lastTileTokens {
				seen := m.lastTileSeen[k]
				if oldestID == "" || seen.Before(oldestAt) {
					oldestID = k
					oldestAt = seen
				}
			}
			if oldestID != "" {
				delete(m.lastTileTokens, oldestID)
				delete(m.lastTileCost, oldestID)
				delete(m.lastTileSeen, oldestID)
			}
		}
		m.lastTileTokens[id] = tokens
		m.lastTileCost[id] = cost
		m.lastTileSeen[id] = at
	}

	if tokensTotal == 0 && costTotal == 0 {
		setTileTotals(tileID, 0, 0, tsTime)
		return nil
	}

	prevTokens := m.lastTileTokens[tileID]
	prevCost := m.lastTileCost[tileID]

	tokensDelta := tokensTotal - prevTokens
	if tokensDelta < 0 {
		tokensDelta = tokensTotal
	}
	costDelta := costTotal - prevCost
	if costDelta < 0 {
		costDelta = costTotal
	}

	if tokensDelta <= 0 && costDelta <= 0 {
		return nil
	}

	m.mu.RLock()
	db := m.db
	m.mu.RUnlock()

	if db == nil {
		setTileTotals(tileID, tokensTotal, costTotal, tsTime)
		return nil
	}

	if _, err := db.ExecContext(ctx,
		`INSERT INTO agent_usage(ts, tile_id, agent_name, model, repo, branch, tokens_delta, tokens_total, cost_delta, cost_total, state)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		tsTime.UnixMilli(),
		tileID,
		tile.AgentName,
		tile.Model,
		tile.Repo,
		tile.Branch,
		tokensDelta,
		tokensTotal,
		costDelta,
		costTotal,
		tile.State,
	); err != nil {
		return err
	}

	setTileTotals(tileID, tokensTotal, costTotal, tsTime)

	m.agentInserts++
	shouldPrune := m.lastAgentPrune.IsZero() ||
		tsTime.Sub(m.lastAgentPrune) >= metricPruneInterval ||
		tsTime.Before(m.lastAgentPrune) ||
		m.agentInserts%metricPruneEveryCalls == 0
	if shouldPrune {
		m.lastAgentPrune = tsTime
		cutoff := tsTime.Add(-agentUsageRetention).UnixMilli()
		if _, err := db.ExecContext(ctx, `DELETE FROM agent_usage WHERE ts < ?`, cutoff); err != nil {
			return fmt.Errorf("prune agent usage: %w", err)
		}
	}
	return nil
}

// QueryDailyAgentBudget aggregates token and USD cost deltas for the UTC day containing dayUTC.
func (m *MetricStore) QueryDailyAgentBudget(ctx context.Context, dayUTC time.Time) (domain.DailyAgentBudget, error) {
	if dayUTC.IsZero() {
		dayUTC = time.Now().UTC()
	}
	day := dayUTC.UTC()
	dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	dayEnd := dayStart.Add(24 * time.Hour)

	out := domain.DailyAgentBudget{
		Day:     dayStart.Format("2006-01-02"),
		ByModel: make(map[string]domain.AgentBudgetBucket),
		ByAgent: make(map[string]domain.AgentBudgetBucket),
	}

	m.mu.RLock()
	db := m.db
	m.mu.RUnlock()
	if db == nil {
		return out, nil
	}

	rows, err := db.QueryContext(ctx,
		`SELECT model, agent_name, COALESCE(SUM(tokens_delta), 0), COALESCE(SUM(cost_delta), 0)
		 FROM agent_usage
		 WHERE ts >= ? AND ts < ?
		 GROUP BY model, agent_name`,
		dayStart.UnixMilli(), dayEnd.UnixMilli(),
	)
	if err != nil {
		return out, err
	}
	defer rows.Close()

	for rows.Next() {
		var model, agentName string
		var tokens int64
		var cost float64
		if err := rows.Scan(&model, &agentName, &tokens, &cost); err != nil {
			return out, err
		}
		out.TotalTokens += tokens
		out.TotalCostUSD += cost

		mKey := strings.TrimSpace(model)
		if mKey == "" {
			mKey = "unknown"
		}
		mb := out.ByModel[mKey]
		mb.Tokens += tokens
		mb.CostUSD += cost
		out.ByModel[mKey] = mb

		aKey := strings.TrimSpace(agentName)
		if aKey == "" {
			aKey = "unknown"
		}
		ab := out.ByAgent[aKey]
		ab.Tokens += tokens
		ab.CostUSD += cost
		out.ByAgent[aKey] = ab
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, nil
}
