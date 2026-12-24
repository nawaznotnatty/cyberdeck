package app

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
)

const maxExprCacheEntries = 512

// ExprCacheStats reports hit/miss counters and occupancy for ExprCache.
type ExprCacheStats struct {
	Hits    int64 `json:"hits"`
	Misses  int64 `json:"misses"`
	Entries int   `json:"entries"`
	Widgets int   `json:"widgets"`
}

// ExprCache is a thread-safe, bounded (512) compiled-token cache keyed by sha256(src).
// Cached []token slices are strictly immutable: parser only reads elements by index.
type ExprCache struct {
	mu       sync.Mutex
	byKey    map[string][]token
	order    []string
	byWidget map[string]map[string]struct{}
	hits     int64
	misses   int64
}

// NewExprCache constructs an empty bounded expression token cache.
func NewExprCache() *ExprCache {
	return &ExprCache{
		byKey:    make(map[string][]token),
		byWidget: make(map[string]map[string]struct{}),
	}
}

// ExprCacheKey computes the deterministic SHA-256 cache key for an expression source string.
func ExprCacheKey(src string) string {
	sum := sha256.Sum256([]byte(src))
	return hex.EncodeToString(sum[:])
}

func (c *ExprCache) ensureInitLocked() {
	if c.byKey == nil {
		c.byKey = make(map[string][]token)
	}
	if c.byWidget == nil {
		c.byWidget = make(map[string]map[string]struct{})
	}
}

// Get retrieves immutable tokenized expression tokens by key.
func (c *ExprCache) Get(key string) ([]token, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	toks, ok := c.byKey[key]
	if !ok {
		c.misses++
		return nil, false
	}
	c.hits++
	return toks, true
}

// Put stores immutable tokenized expression tokens under key, evicting oldest entries (FIFO) at capacity.
func (c *ExprCache) Put(key string, toks []token) {
	if key == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	if _, exists := c.byKey[key]; exists {
		c.byKey[key] = toks
		return
	}

	for len(c.byKey) >= maxExprCacheEntries && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		if _, ok := c.byKey[oldest]; ok {
			delete(c.byKey, oldest)
			c.pruneKeyFromWidgetsLocked(oldest)
		}
	}
	if cap(c.order) > 2*maxExprCacheEntries && len(c.order) <= maxExprCacheEntries {
		c.order = append([]string(nil), c.order...)
	}

	c.byKey[key] = toks
	c.order = append(c.order, key)
}

func (c *ExprCache) pruneKeyFromWidgetsLocked(key string) {
	for widgetID, keys := range c.byWidget {
		if _, ok := keys[key]; ok {
			delete(keys, key)
			if len(keys) == 0 {
				delete(c.byWidget, widgetID)
			}
		}
	}
}

// RegisterWidget associates a cache key with widgetID for widget-scoped invalidation.
func (c *ExprCache) RegisterWidget(widgetID, key string) {
	if widgetID == "" || key == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()
	set := c.byWidget[widgetID]
	if set == nil {
		set = make(map[string]struct{})
		c.byWidget[widgetID] = set
	}
	set[key] = struct{}{}
}

// InvalidateWidget removes widgetID's associations and evicts any unshared keys from the cache.
func (c *ExprCache) InvalidateWidget(widgetID string) {
	if widgetID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	keys, ok := c.byWidget[widgetID]
	if !ok {
		return
	}
	delete(c.byWidget, widgetID)

	evictedAny := false
	for key := range keys {
		if !c.isKeyReferencedLocked(key) {
			delete(c.byKey, key)
			evictedAny = true
		}
	}
	if evictedAny && len(c.order) > 0 {
		compacted := c.order[:0]
		for _, k := range c.order {
			if _, stillCached := c.byKey[k]; stillCached {
				compacted = append(compacted, k)
			}
		}
		c.order = compacted
	}
}

func (c *ExprCache) isKeyReferencedLocked(key string) bool {
	for _, keys := range c.byWidget {
		if _, ok := keys[key]; ok {
			return true
		}
	}
	return false
}

// InvalidateAll clears all cached expression tokens and widget registrations.
func (c *ExprCache) InvalidateAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.byKey = make(map[string][]token)
	c.order = nil
	c.byWidget = make(map[string]map[string]struct{})
}

// Stats returns a snapshot of cache hits, misses, cached entries, and registered widgets.
func (c *ExprCache) Stats() ExprCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return ExprCacheStats{
		Hits:    c.hits,
		Misses:  c.misses,
		Entries: len(c.byKey),
		Widgets: len(c.byWidget),
	}
}

// EvalExpressionCached evaluates src using cache when non-nil, registering widgetID for invalidation.
// When cache is nil, it falls back to EvalExpression.
func EvalExpressionCached(cache *ExprCache, widgetID, src string, lookup func(string) (any, error)) (any, error) {
	if strings.TrimSpace(src) == "" {
		return nil, nil
	}
	if cache == nil {
		return EvalExpression(src, lookup)
	}
	key := ExprCacheKey(src)
	toks, ok := cache.Get(key)
	if !ok {
		var err error
		toks, err = tokenize(src)
		if err != nil {
			return nil, err
		}
		cache.Put(key, toks)
	}
	if widgetID != "" {
		cache.RegisterWidget(widgetID, key)
	}
	return evalTokens(toks, lookup)
}
