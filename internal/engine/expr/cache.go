package expr

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"sync"
)

// Cache is a thread-safe cache for compiled expressions.
// Keys are computed as hash(source + sorted schema vars).
type Cache struct {
	mu       sync.RWMutex
	byKey    map[string]*cachedEntry
	byWidget map[string]map[string]bool // widgetID -> key -> true
	hits     int
	misses   int
}

// cachedEntry holds a compiled expression and its schema.
type cachedEntry struct {
	expr   *CompiledExpr
	schema VarSchema
}

// NewCache creates a new compiled expression cache.
func NewCache() *Cache {
	return &Cache{
		byKey:    make(map[string]*cachedEntry),
		byWidget: make(map[string]map[string]bool),
	}
}

// hashKey computes a deterministic cache key from source and schema.
// The schema is sorted to ensure consistent ordering regardless of map iteration order.
func hashKey(source string, schema VarSchema) string {
	// Sort schema keys for deterministic hashing
	keys := make([]string, 0, len(schema))
	for k := range schema {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var sb strings.Builder
	sb.WriteString(source)
	for _, k := range keys {
		sb.WriteByte('\x00')
		sb.WriteString(k)
		sb.WriteByte(':')
		sb.WriteString(kindName(schema[k]))
	}

	h := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(h[:])
}

// Get retrieves a compiled expression from the cache by key and schema.
// Returns the compiled expression and true if found, nil and false otherwise.
func (c *Cache) Get(key string, schema VarSchema) (*CompiledExpr, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.byKey[key]
	if !ok {
		c.misses++
		return nil, false
	}

	// Verify schema matches (in case of schema evolution)
	if !schemasEqual(entry.schema, schema) {
		c.misses++
		return nil, false
	}

	c.hits++
	return entry.expr, true
}

// Set stores a compiled expression in the cache.
func (c *Cache) Set(key string, schema VarSchema, expr *CompiledExpr) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.byKey[key] = &cachedEntry{
		expr:   expr,
		schema: schema,
	}
}

// Invalidate removes all cached entries for a specific widget.
func (c *Cache) Invalidate(widgetID string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Evict every explicitly registered key before removing the widget index.
	if keys := c.byWidget[widgetID]; keys != nil {
		for key := range keys {
			delete(c.byKey, key)
		}
	}

	// Preserve support for legacy callers that encoded the widget ID in the key.
	for key := range c.byKey {
		if strings.HasPrefix(key, widgetID+":") || key == widgetID {
			delete(c.byKey, key)
		}
	}

	delete(c.byWidget, widgetID)
}

// InvalidateAll clears all cached expressions.
func (c *Cache) InvalidateAll() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.byKey = make(map[string]*cachedEntry)
	c.byWidget = make(map[string]map[string]bool)
	c.hits = 0
	c.misses = 0
}

// ComputeCacheKey computes a deterministic cache key from source and schema.
// This is a public wrapper around hashKey for callers that need to compute keys
// before checking the cache.
func ComputeCacheKey(source string, schema VarSchema) string {
	return hashKey(source, schema)
}

// Stats returns the number of cache hits and misses.
func (c *Cache) Stats() (hits, misses int) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.hits, c.misses
}

// Size returns the number of entries in the cache.
func (c *Cache) Size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return len(c.byKey)
}

// RegisterWidget tracks that a key belongs to a widget.
func (c *Cache) RegisterWidget(widgetID, key string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.byWidget[widgetID] == nil {
		c.byWidget[widgetID] = make(map[string]bool)
	}
	c.byWidget[widgetID][key] = true
}

// RemoveWidget removes a widget and all its cached entries.
func (c *Cache) RemoveWidget(widgetID string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Remove all entries for this widget
	if keys, ok := c.byWidget[widgetID]; ok {
		for key := range keys {
			delete(c.byKey, key)
		}
		delete(c.byWidget, widgetID)
	}
}

// schemasEqual compares two schemas for equality.
func schemasEqual(a, b VarSchema) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
