package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	_ "modernc.org/sqlite"
)

const (
	metricPruneInterval   = 15 * time.Minute
	metricPruneEveryCalls = 60
)

// MetricStore combines a bounded in-memory ring buffer with pure-Go SQLite WAL persistence.
type MetricStore struct {
	mu                 sync.RWMutex
	agentMu            sync.Mutex
	ring               []domain.TelemetrySnapshot
	maxRing            int
	head               int
	count              int
	telemetryInserts   uint64
	lastTelemetryPrune time.Time
	agentInserts       uint64
	lastAgentPrune     time.Time
	lastTileTokens     map[string]int64
	lastTileCost       map[string]float64
	lastTileSeen       map[string]time.Time
	db                 *sql.DB
}

// OpenMetricStore initializes the ring buffer and SQLite WAL database under stateDir.
func OpenMetricStore(stateDir string, maxRing int) (*MetricStore, error) {
	if maxRing <= 0 {
		maxRing = 300
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create metric dir: %w", err)
	}
	dbPath := filepath.Join(stateDir, "metrics.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite metrics: %w", err)
	}
	db.SetMaxOpenConns(1)
	pragmas := []string{
		"PRAGMA auto_vacuum=INCREMENTAL;",
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=3000;",
		`CREATE TABLE IF NOT EXISTS telemetry (
			ts INTEGER PRIMARY KEY,
			cpu REAL NOT NULL,
			cpu_temp REAL NOT NULL,
			mem REAL NOT NULL,
			disk REAL NOT NULL,
			net_rx REAL NOT NULL,
			net_tx REAL NOT NULL,
			gpu REAL NOT NULL,
			gpu_temp REAL NOT NULL,
			battery REAL NOT NULL,
			load1 REAL NOT NULL
		);`,
		"CREATE INDEX IF NOT EXISTS idx_telemetry_ts ON telemetry(ts);",
		`CREATE TABLE IF NOT EXISTS agent_usage (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			tile_id TEXT NOT NULL,
			agent_name TEXT NOT NULL,
			model TEXT NOT NULL,
			repo TEXT NOT NULL,
			branch TEXT NOT NULL,
			tokens_delta INTEGER NOT NULL,
			tokens_total INTEGER NOT NULL,
			cost_delta REAL NOT NULL,
			cost_total REAL NOT NULL,
			state TEXT NOT NULL
		);`,
		"CREATE INDEX IF NOT EXISTS idx_agent_usage_ts ON agent_usage(ts);",
		"CREATE INDEX IF NOT EXISTS idx_agent_usage_tile ON agent_usage(tile_id, ts);",
	}
	for _, q := range pragmas {
		if _, err := db.Exec(q); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("init metric schema (%s): %w", q, err)
		}
	}
	lastTokens, lastCost, lastSeen, err := loadLatestAgentTileTotals(db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("seed agent usage totals: %w", err)
	}
	return &MetricStore{
		ring:           make([]domain.TelemetrySnapshot, maxRing),
		maxRing:        maxRing,
		lastTileTokens: lastTokens,
		lastTileCost:   lastCost,
		lastTileSeen:   lastSeen,
		db:             db,
	}, nil
}

// Record appends snap to the bounded ring buffer and persists it to SQLite WAL, pruning old rows.
func (m *MetricStore) Record(ctx context.Context, snap domain.TelemetrySnapshot) error {
	if snap.Timestamp.IsZero() {
		snap.Timestamp = time.Now().UTC()
	}
	m.mu.Lock()
	m.ring[m.head] = snap
	m.head = (m.head + 1) % m.maxRing
	if m.count < m.maxRing {
		m.count++
	}
	m.telemetryInserts++
	shouldPrune := m.lastTelemetryPrune.IsZero() ||
		snap.Timestamp.Sub(m.lastTelemetryPrune) >= metricPruneInterval ||
		snap.Timestamp.Before(m.lastTelemetryPrune) ||
		m.telemetryInserts%metricPruneEveryCalls == 0
	if shouldPrune {
		m.lastTelemetryPrune = snap.Timestamp
	}
	db := m.db
	m.mu.Unlock()

	if db == nil {
		return nil
	}
	ts := snap.Timestamp.UnixMilli()
	_, err := db.ExecContext(ctx,
		`INSERT OR REPLACE INTO telemetry(ts, cpu, cpu_temp, mem, disk, net_rx, net_tx, gpu, gpu_temp, battery, load1)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ts, snap.CPUPercent, snap.CPUTempC, snap.MemPercent, snap.DiskPercent,
		snap.NetRxBps, snap.NetTxBps, snap.GPUPercent, snap.GPUTempC, snap.BatteryPct, snap.Load1,
	)
	if err != nil {
		return err
	}
	if shouldPrune {
		// Retain last 24 hours.
		cutoff := snap.Timestamp.Add(-24 * time.Hour).UnixMilli()
		if _, err := db.ExecContext(ctx, `DELETE FROM telemetry WHERE ts < ?`, cutoff); err != nil {
			return fmt.Errorf("prune telemetry: %w", err)
		}
	}
	return nil
}

// Recent returns up to limit snapshots from the bounded in-memory ring buffer in chronological order.
func (m *MetricStore) Recent(limit int) []domain.TelemetrySnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.count == 0 {
		return nil
	}
	n := m.count
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]domain.TelemetrySnapshot, n)
	start := (m.head - n + m.maxRing) % m.maxRing
	for i := 0; i < n; i++ {
		out[i] = m.ring[(start+i)%m.maxRing]
	}
	return out
}

// QueryHistory returns up to limit historical samples from SQLite WAL starting from since.
func (m *MetricStore) QueryHistory(ctx context.Context, since time.Time, limit int) ([]domain.TelemetrySnapshot, error) {
	if limit <= 0 || limit > 600 {
		limit = 60
	}
	m.mu.RLock()
	db := m.db
	m.mu.RUnlock()
	if db == nil {
		return m.Recent(limit), nil
	}
	rows, err := db.QueryContext(ctx,
		`SELECT ts, cpu, cpu_temp, mem, disk, net_rx, net_tx, gpu, gpu_temp, battery, load1
		 FROM telemetry WHERE ts >= ? ORDER BY ts DESC LIMIT ?`,
		since.UnixMilli(), limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rev []domain.TelemetrySnapshot
	for rows.Next() {
		var ts int64
		var s domain.TelemetrySnapshot
		if err := rows.Scan(&ts, &s.CPUPercent, &s.CPUTempC, &s.MemPercent, &s.DiskPercent,
			&s.NetRxBps, &s.NetTxBps, &s.GPUPercent, &s.GPUTempC, &s.BatteryPct, &s.Load1); err != nil {
			return nil, err
		}
		s.Timestamp = time.UnixMilli(ts).UTC()
		s.Source = "sqlite"
		rev = append(rev, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Reverse into chronological order.
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev, nil
}

// Close closes the underlying SQLite handle cleanly.
func (m *MetricStore) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.db == nil {
		return nil
	}
	err := m.db.Close()
	m.db = nil
	return err
}
