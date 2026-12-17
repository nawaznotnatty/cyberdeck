package expr

import (
	"sync"
	"testing"
)

func TestNewCache(t *testing.T) {
	t.Helper()
	c := NewCache()
	if c == nil {
		t.Fatal("NewCache returned nil")
	}
	if c.Size() != 0 {
		t.Errorf("expected empty cache, got %d entries", c.Size())
	}
}

func TestHashKey(t *testing.T) {
	t.Helper()
	tests := []struct {
		name   string
		source string
		schema VarSchema
	}{
		{
			name:   "empty source and schema",
			source: "",
			schema: nil,
		},
		{
			name:   "simple source",
			source: "x + y",
			schema: VarSchema{"x": KindNumber, "y": KindNumber},
		},
		{
			name:   "source with different variable names same types",
			source: "x + y",
			schema: VarSchema{"x": KindNumber, "y": KindNumber},
		},
		{
			name:   "source with string variable",
			source: "name == 'test'",
			schema: VarSchema{"name": KindString},
		},
		{
			name:   "source with mixed types",
			source: "flag && count > 0",
			schema: VarSchema{"flag": KindBool, "count": KindNumber},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key1 := hashKey(tt.source, tt.schema)
			key2 := hashKey(tt.source, tt.schema)
			if key1 != key2 {
				t.Errorf("hashKey not deterministic: got %q then %q", key1, key2)
			}
			if key1 == "" {
				t.Error("hashKey returned empty string")
			}
		})
	}
}

func TestHashKeyDeterministic(t *testing.T) {
	t.Helper()
	schema1 := VarSchema{"z": KindNumber, "a": KindBool, "m": KindString}
	schema2 := VarSchema{"a": KindBool, "m": KindString, "z": KindNumber}
	source := "test expression"

	key1 := hashKey(source, schema1)
	key2 := hashKey(source, schema2)

	if key1 != key2 {
		t.Errorf("hashKey should produce same key for same schema regardless of map iteration order: got %q vs %q", key1, key2)
	}
}

func TestValueKindString(t *testing.T) {
	t.Helper()
	tests := []struct {
		kind     ValueKind
		expected string
	}{
		{KindNumber, "number"},
		{KindBool, "bool"},
		{KindString, "string"},
		{ValueKind(99), "unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.expected, func(t *testing.T) {
			t.Helper()
			got := tt.kind.String()
			if got != tt.expected {
				t.Errorf("kind.String() = %q, want %q", got, tt.expected)
			}
		})
	}
}

func TestCacheHit(t *testing.T) {
	t.Helper()
	c := NewCache()

	expr, err := Compile("1", nil)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	c.Set(expr.Key(), VarSchema{}, expr)

	got, ok := c.Get(expr.Key(), VarSchema{})
	if !ok {
		t.Fatal("expected cache hit")
	}
	if got != expr {
		t.Error("got expression doesn't match")
	}
}

func TestCacheMiss(t *testing.T) {
	t.Helper()
	c := NewCache()

	_, ok := c.Get("nonexistent", VarSchema{})
	if ok {
		t.Fatal("expected cache miss")
	}
}

func TestCachePut(t *testing.T) {
	t.Helper()
	c := NewCache()

	source := "x + y"
	schema := VarSchema{"x": KindNumber, "y": KindNumber}
	expr, err := Compile(source, schema)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	c.Set(expr.Key(), schema, expr)

	// Verify by constructing the same key
	got, ok := c.Get(expr.Key(), schema)
	if !ok {
		t.Fatal("expected cache hit after Put")
	}
	if got != expr {
		t.Error("got expression doesn't match")
	}
}

func TestCacheInvalidate(t *testing.T) {
	t.Helper()
	c := NewCache()

	source1 := "1"
	source2 := "2"
	source3 := "3"

	expr1, err1 := Compile(source1, nil)
	expr2, err2 := Compile(source2, nil)
	expr3, err3 := Compile(source3, nil)
	if err1 != nil || err2 != nil || err3 != nil {
		t.Fatalf("Compile() errors: %v, %v, %v", err1, err2, err3)
	}

	key1 := "widget1:" + expr1.Key()
	key2 := "widget1:" + expr2.Key()
	key3 := "widget2:" + expr3.Key()

	c.Set(key1, VarSchema{}, expr1)
	c.Set(key2, VarSchema{}, expr2)
	c.Set(key3, VarSchema{}, expr3)

	c.Invalidate("widget1")

	// widget1 entries should be gone
	if _, ok := c.Get(key1, VarSchema{}); ok {
		t.Error("expected widget1 entry to be invalidated")
	}
	if _, ok := c.Get(key2, VarSchema{}); ok {
		t.Error("expected widget1 entry to be invalidated")
	}

	// widget2 should still exist
	if _, ok := c.Get(key3, VarSchema{}); !ok {
		t.Error("expected widget2 entry to still exist")
	}
}

func TestCacheInvalidateWidget(t *testing.T) {
	t.Helper()
	c := NewCache()

	// Register widget entries
	expr1, err := Compile("1 + 2", nil)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	expr2, err := Compile("x + y", VarSchema{"x": KindNumber, "y": KindNumber})
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	// Register widget associations
	c.RegisterWidget("widget1", expr1.Key())
	c.RegisterWidget("widget1", expr2.Key())

	c.Set(expr1.Key(), VarSchema{}, expr1)
	c.Set(expr2.Key(), VarSchema{"x": KindNumber, "y": KindNumber}, expr2)

	// Verify both are cached
	if _, ok := c.Get(expr1.Key(), VarSchema{}); !ok {
		t.Error("expected expr1 in cache")
	}
	if _, ok := c.Get(expr2.Key(), VarSchema{"x": KindNumber, "y": KindNumber}); !ok {
		t.Error("expected expr2 in cache")
	}

	// Invalidate widget1
	c.RemoveWidget("widget1")

	// Both entries should be gone
	if _, ok := c.Get(expr1.Key(), VarSchema{}); ok {
		t.Error("expected expr1 to be evicted after RemoveWidget")
	}
	if _, ok := c.Get(expr2.Key(), VarSchema{"x": KindNumber, "y": KindNumber}); ok {
		t.Error("expected expr2 to be evicted after RemoveWidget")
	}
}

func TestCacheInvalidateAll(t *testing.T) {
	t.Helper()
	c := NewCache()

	expr1, err1 := Compile("1", nil)
	expr2, err2 := Compile("2", nil)
	if err1 != nil || err2 != nil {
		t.Fatalf("Compile() errors: %v, %v", err1, err2)
	}

	c.Set(expr1.Key(), VarSchema{}, expr1)
	c.Set(expr2.Key(), VarSchema{}, expr2)

	c.InvalidateAll()

	if c.Size() != 0 {
		t.Errorf("expected empty cache after InvalidateAll, got %d entries", c.Size())
	}
}

func TestCacheStats(t *testing.T) {
	t.Helper()
	c := NewCache()

	expr, err := Compile("1", nil)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	c.Set(expr.Key(), VarSchema{}, expr)

	// First hit
	c.Get(expr.Key(), VarSchema{})
	hits1, misses1 := c.Stats()

	// Second hit
	c.Get(expr.Key(), VarSchema{})
	hits2, _ := c.Stats()

	if hits2 < hits1+1 {
		t.Errorf("hits should increase after each Get: got %d then %d", hits1, hits2)
	}
	if misses1 != 0 {
		t.Errorf("expected 0 misses after first lookup, got %d", misses1)
	}
}

func TestCacheStatsMiss(t *testing.T) {
	t.Helper()
	c := NewCache()

	// First miss
	c.Get("nonexistent", VarSchema{})
	hits1, misses1 := c.Stats()

	// Second miss
	c.Get("nonexistent", VarSchema{})
	hits2, misses2 := c.Stats()

	if hits1 != hits2 {
		t.Errorf("hits should remain 0: got %d then %d", hits1, hits2)
	}
	if misses2 < misses1+1 {
		t.Errorf("misses should increase after each Get: got %d then %d", misses1, misses2)
	}
}

func TestCacheConcurrent(t *testing.T) {
	t.Helper()
	c := NewCache()

	var wg sync.WaitGroup
	numGoroutines := 100
	numOps := 100

	// Writers
	for i := 0; i < numGoroutines/2; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < numOps; j++ {
				key := "widget" + string(rune('A'+id%26)) + ":key" + string(rune('A'+j%26))
				expr, _ := Compile("test", nil)
				c.Set(key, VarSchema{}, expr)
			}
		}(i)
	}

	// Readers
	for i := 0; i < numGoroutines/2; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < numOps; j++ {
				key := "widget" + string(rune('A'+id%26)) + ":key" + string(rune('A'+j%26))
				c.Get(key, VarSchema{})
			}
		}(i)
	}

	// Invalidators
	for i := 0; i < numGoroutines/4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < numOps/10; j++ {
				c.Invalidate("widget" + string(rune('A'+id%26)))
			}
		}(i)
	}

	wg.Wait()

	// Just verify cache is still usable after concurrent access
	c.Get("nonexistent", VarSchema{}) // Should not panic
}

func TestCacheSetUpdatesExisting(t *testing.T) {
	t.Helper()
	c := NewCache()

	expr1, err1 := Compile("1", nil)
	expr2, err2 := Compile("2", nil)
	if err1 != nil || err2 != nil {
		t.Fatalf("Compile() errors: %v, %v", err1, err2)
	}

	c.Set(expr1.Key(), VarSchema{}, expr1)
	c.Set(expr1.Key(), VarSchema{}, expr2)

	got, ok := c.Get(expr1.Key(), VarSchema{})
	if !ok {
		t.Fatal("expected cache hit")
	}
	if got != expr2 {
		t.Errorf("expected expr2, got %v", got)
	}
}

func TestCacheZeroReparsing(t *testing.T) {
	t.Helper()
	// Test that Cache.Get returns the compiled expression without re-parsing
	// by verifying the cached entry is returned directly
	c := NewCache()

	expr, err := Compile("x + y * 3", VarSchema{"x": KindNumber, "y": KindNumber})
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	c.Set(expr.Key(), VarSchema{"x": KindNumber, "y": KindNumber}, expr)

	// Multiple Gets should all return the same compiled expression
	for i := 0; i < 100; i++ {
		got, ok := c.Get(expr.Key(), VarSchema{"x": KindNumber, "y": KindNumber})
		if !ok {
			t.Fatalf("cache miss on iteration %d", i)
		}
		if got != expr {
			t.Fatalf("expected same compiled expression on iteration %d", i)
		}
	}

	// Stats should show 100 hits, 0 misses
	hits, misses := c.Stats()
	if hits != 100 {
		t.Errorf("expected 100 hits, got %d", hits)
	}
	if misses != 0 {
		t.Errorf("expected 0 misses, got %d", misses)
	}
}

func TestCacheSchemaMismatch(t *testing.T) {
	t.Helper()
	c := NewCache()

	expr, err := Compile("x + y", VarSchema{"x": KindNumber, "y": KindNumber})
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	c.Set(expr.Key(), VarSchema{"x": KindNumber, "y": KindNumber}, expr)

	// Different schema should result in miss
	_, ok := c.Get(expr.Key(), VarSchema{"x": KindBool, "y": KindBool})
	if ok {
		t.Error("expected cache miss for schema mismatch")
	}

	// Same schema should hit
	_, ok = c.Get(expr.Key(), VarSchema{"x": KindNumber, "y": KindNumber})
	if !ok {
		t.Error("expected cache hit for matching schema")
	}
}
