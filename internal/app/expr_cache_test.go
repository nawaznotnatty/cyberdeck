package app

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

func TestExprCacheHitMissAndSHA256KeyStability(t *testing.T) {
	t.Parallel()
	k1 := ExprCacheKey("telemetry.cpu >= 80")
	k2 := ExprCacheKey("telemetry.cpu >= 80")
	k3 := ExprCacheKey("telemetry.cpu >= 85")
	if len(k1) != 64 || k1 != k2 {
		t.Fatalf("expected stable 64-hex sha256 key, got %q vs %q", k1, k2)
	}
	if k1 == k3 {
		t.Fatalf("expected distinct keys for distinct expressions")
	}

	c := NewExprCache()
	lookup := func(id string) (any, error) {
		if id == "telemetry.cpu" {
			return 88.0, nil
		}
		return nil, nil
	}

	v1, err := EvalExpressionCached(c, "w-1", "telemetry.cpu >= 80 ? 'HOT' : 'OK'", lookup)
	if err != nil || v1 != "HOT" {
		t.Fatalf("first eval = (%v, %v), want HOT", v1, err)
	}
	st := c.Stats()
	if st.Misses != 1 || st.Hits != 0 || st.Entries != 1 || st.Widgets != 1 {
		t.Fatalf("unexpected stats after miss: %+v", st)
	}

	for i := 0; i < 5; i++ {
		v2, err := EvalExpressionCached(c, "w-1", "telemetry.cpu >= 80 ? 'HOT' : 'OK'", lookup)
		if err != nil || v2 != "HOT" {
			t.Fatalf("cached eval #%d = (%v, %v), want HOT", i, v2, err)
		}
	}
	st = c.Stats()
	if st.Misses != 1 || st.Hits != 5 || st.Entries != 1 || st.Widgets != 1 {
		t.Fatalf("unexpected stats after hits: %+v", st)
	}
}

func TestExprCacheBoundedFIFOEviction(t *testing.T) {
	t.Parallel()
	c := NewExprCache()
	total := maxExprCacheEntries + 64
	for i := 0; i < total; i++ {
		src := fmt.Sprintf("telemetry.cpu + %d", i)
		wid := fmt.Sprintf("w-%d", i)
		if _, err := EvalExpressionCached(c, wid, src, func(string) (any, error) { return 1.0, nil }); err != nil {
			t.Fatalf("eval #%d: %v", i, err)
		}
	}
	st := c.Stats()
	if st.Entries != maxExprCacheEntries {
		t.Fatalf("Entries = %d, want bounded %d", st.Entries, maxExprCacheEntries)
	}
	if st.Widgets != maxExprCacheEntries {
		t.Fatalf("Widgets = %d, want pruned %d", st.Widgets, maxExprCacheEntries)
	}
	// Oldest expression should be evicted; newest should hit.
	if _, ok := c.Get(ExprCacheKey("telemetry.cpu + 0")); ok {
		t.Fatal("expected oldest entry (i=0) to be evicted")
	}
	if _, ok := c.Get(ExprCacheKey(fmt.Sprintf("telemetry.cpu + %d", total-1))); !ok {
		t.Fatal("expected newest entry to remain cached")
	}
}

func TestExprCacheWidgetScopedInvalidation(t *testing.T) {
	t.Parallel()
	c := NewExprCache()
	lookup := func(string) (any, error) { return 10.0, nil }

	sharedSrc := "telemetry.cpu + 1"
	w1OnlySrc := "telemetry.cpu + 2"
	if _, err := EvalExpressionCached(c, "w-1", sharedSrc, lookup); err != nil {
		t.Fatal(err)
	}
	if _, err := EvalExpressionCached(c, "w-1", w1OnlySrc, lookup); err != nil {
		t.Fatal(err)
	}
	if _, err := EvalExpressionCached(c, "w-2", sharedSrc, lookup); err != nil {
		t.Fatal(err)
	}
	if st := c.Stats(); st.Entries != 2 || st.Widgets != 2 {
		t.Fatalf("unexpected pre-invalidation stats: %+v", st)
	}

	c.InvalidateWidget("w-1")
	if _, ok := c.Get(ExprCacheKey(w1OnlySrc)); ok {
		t.Fatal("expected w-1 exclusive key to be evicted")
	}
	if _, ok := c.Get(ExprCacheKey(sharedSrc)); !ok {
		t.Fatal("expected shared key still referenced by w-2 to remain cached")
	}
	if st := c.Stats(); st.Entries != 1 || st.Widgets != 1 {
		t.Fatalf("unexpected post-invalidation stats: %+v", st)
	}
}

func TestEngineAutomaticExprCacheInvalidationOnDeckUpdate(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	hub := transport.NewHub(16)
	eng := NewEngine(st, nil, hub, providers.Bundle{}, nil)

	eng.UpdateTelemetry(context.Background(), domain.TelemetrySnapshot{CPUPercent: 50, MemPercent: 25})
	s1 := eng.ExprCacheStats()
	if s1.Entries == 0 || s1.Misses == 0 {
		t.Fatalf("expected initial recompute to populate exprCache, got %+v", s1)
	}

	// Second recompute without deck change must hit cache cleanly.
	eng.RecomputeCachedState()
	s2 := eng.ExprCacheStats()
	if s2.Hits <= s1.Hits {
		t.Fatalf("expected cache hits to increase on steady deck, got before=%+v after=%+v", s1, s2)
	}

	// Updating deck bumps Version/UpdatedAt and triggers automatic cache invalidation.
	deck := st.GetDeck()
	deck.Version++
	deck.UpdatedAt = time.Now().UTC().Add(time.Second)
	if err := st.SaveDeck(deck); err != nil {
		t.Fatalf("SaveDeck: %v", err)
	}
	eng.RecomputeCachedState()
	s3 := eng.ExprCacheStats()
	if s3.Misses <= s2.Misses {
		t.Fatalf("expected misses to increase after automatic deck-update invalidation: before=%+v after=%+v", s2, s3)
	}

	// Explicit invalidation clears entries.
	eng.InvalidateExprCache()
	if s4 := eng.ExprCacheStats(); s4.Entries != 0 || s4.Widgets != 0 {
		t.Fatalf("expected empty cache after InvalidateExprCache, got %+v", s4)
	}
}

func TestExprCacheConcurrentRace(t *testing.T) {
	t.Parallel()
	c := NewExprCache()
	lookup := func(id string) (any, error) {
		if id == "telemetry.cpu" {
			return 42.0, nil
		}
		return 1.0, nil
	}

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				wid := fmt.Sprintf("w-%d", gid%6)
				src := fmt.Sprintf("telemetry.cpu >= %d ? 'HIGH' : 'LOW'", i%40)
				if _, err := EvalExpressionCached(c, wid, src, lookup); err != nil {
					t.Errorf("EvalExpressionCached: %v", err)
					return
				}
				if i%15 == 0 {
					c.InvalidateWidget(wid)
				}
				if i%40 == 0 {
					_ = c.Stats()
				}
			}
		}(g)
	}
	wg.Wait()
}
