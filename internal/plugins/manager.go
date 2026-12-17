// Package plugins manages plugin discovery, lifecycle, and IPC coordination.
package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"cyberdeck/internal/domain"
)

// PluginState represents the runtime state of a plugin.
type PluginState string

const (
	// PluginStateAvailable indicates the plugin is running and healthy.
	PluginStateAvailable PluginState = "available"
	// PluginStateUnavailable indicates the plugin is not running or has errored.
	PluginStateUnavailable PluginState = "unavailable"
	// PluginStateStaleness indicates the plugin's widgets are showing stale data.
	PluginStateStaleness PluginState = "stale"
)

// Manifest defines the structure of a plugin's manifest.json file.
type Manifest struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Exec         string            `json:"exec"`
	ContextGrant map[string]string `json:"context_grant,omitempty"` // page_id -> widget_id scopes
	Scopes       []domain.Scope    `json:"scopes"`
	Entrypoint   string            `json:"entrypoint,omitempty"` // optional, defaults to Exec
}

// Plugin represents a discovered plugin with its manifest and runtime state.
type Plugin struct {
	Name       string
	Manifest   Manifest
	State      PluginState
	Violations int
	FilePath   string // Path to manifest.json
}

// Manager manages plugin discovery and state.
type Manager struct {
	mu         sync.RWMutex
	plugins    map[string]*Plugin
	stateDir   string
	safeMode   bool
	violations map[string]int
}

// NewManager creates a new plugin Manager.
func NewManager(stateDir string, safeMode bool) *Manager {
	return &Manager{
		plugins:    make(map[string]*Plugin),
		stateDir:   stateDir,
		safeMode:   safeMode,
		violations: make(map[string]int),
	}
}

// Discover scans the stateDir/plugins directory for available plugins.
// If safeMode is true, no plugins are loaded.
func (m *Manager) Discover() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.safeMode {
		m.plugins = make(map[string]*Plugin)
		return nil
	}

	pluginsDir := filepath.Join(m.stateDir, "plugins")
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		if os.IsNotExist(err) {
			m.plugins = make(map[string]*Plugin)
			return nil
		}
		return fmt.Errorf("plugins: read plugins directory: %w", err)
	}

	m.plugins = make(map[string]*Plugin)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pluginDir := filepath.Join(pluginsDir, entry.Name())
		manifestPath := filepath.Join(pluginDir, "manifest.json")

		data, err := os.ReadFile(manifestPath)
		if err != nil {
			continue // Skip plugins without valid manifest
		}

		var manifest Manifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			continue // Skip plugins with invalid manifest
		}

		if manifest.Name == "" {
			continue
		}

		m.plugins[manifest.Name] = &Plugin{
			Name:       manifest.Name,
			Manifest:   manifest,
			State:      PluginStateAvailable,
			FilePath:   manifestPath,
			Violations: 0,
		}
	}

	return nil
}

// Plugins returns a copy of the currently discovered plugins.
func (m *Manager) Plugins() []*Plugin {
	m.mu.RLock()
	defer m.mu.RUnlock()

	plugins := make([]*Plugin, 0, len(m.plugins))
	for _, p := range m.plugins {
		plugins = append(plugins, &Plugin{
			Name:       p.Name,
			Manifest:   p.Manifest,
			State:      p.State,
			Violations: p.Violations,
			FilePath:   p.FilePath,
		})
	}
	return plugins
}

// Get retrieves a specific plugin by name. Returns nil if not found.
func (m *Manager) Get(name string) *Plugin {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if p, ok := m.plugins[name]; ok {
		return &Plugin{
			Name:       p.Name,
			Manifest:   p.Manifest,
			State:      p.State,
			Violations: p.Violations,
			FilePath:   p.FilePath,
		}
	}
	return nil
}

// SetState updates a plugin's state.
func (m *Manager) SetState(name string, state PluginState) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if p, ok := m.plugins[name]; ok {
		p.State = state
	}
}

// RecordViolation increments the violation count for a plugin and returns
// whether the plugin should be disconnected (MaxViolations reached).
func (m *Manager) RecordViolation(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	p, ok := m.plugins[name]
	if !ok {
		return false
	}

	p.Violations++
	return p.Violations >= MaxViolations
}

// ResetViolations resets the violation count for a plugin.
func (m *Manager) ResetViolations(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if p, ok := m.plugins[name]; ok {
		p.Violations = 0
	}
}

// Violations returns the current violation count for a plugin.
func (m *Manager) Violations(name string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if p, ok := m.plugins[name]; ok {
		return p.Violations
	}
	return 0
}

// SetAvailable marks a plugin as available again after successful operation.
func (m *Manager) SetAvailable(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if p, ok := m.plugins[name]; ok {
		p.State = PluginStateAvailable
		p.Violations = 0
	}
}

// SetUnavailable marks a plugin as unavailable.
func (m *Manager) SetUnavailable(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if p, ok := m.plugins[name]; ok {
		p.State = PluginStateUnavailable
		p.Violations = MaxViolations // Prevent reconnection
	}
}

// StateDir returns the base state directory.
func (m *Manager) StateDir() string {
	return m.stateDir
}

// SafeMode returns whether safe mode is enabled.
func (m *Manager) SafeMode() bool {
	return m.safeMode
}

// PluginWithContextGrant holds a plugin and its granted context.
type PluginWithContextGrant struct {
	Plugin *Plugin
	Grant  map[string]string // page_id -> widget_id scopes
}
