package store

import (
	"sync"
	"testing"
	"time"

	"cyberdeck/internal/domain"
)

func TestSubscribeReceivesMutationDeltas(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	var mu sync.Mutex
	var deltas []Delta
	unsubscribe := s.Subscribe(func(d Delta) {
		mu.Lock()
		defer mu.Unlock()
		deltas = append(deltas, d)
	})

	if err := s.UpdateConfig(func(c *Config) error {
		c.DeckName = "Delta"
		return nil
	}); err != nil {
		t.Fatalf("UpdateConfig returned error: %v", err)
	}
	if err := s.UpdateDeck(func(d *domain.Deck) error {
		d.ID = "deck-1"
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck returned error: %v", err)
	}
	if err := s.UpsertDevice(domain.Device{DeviceID: "device-1"}); err != nil {
		t.Fatalf("UpsertDevice returned error: %v", err)
	}
	if err := s.RevokeDevice("device-1", time.Now().UTC()); err != nil {
		t.Fatalf("RevokeDevice returned error: %v", err)
	}

	mu.Lock()
	got := append([]Delta(nil), deltas...)
	mu.Unlock()

	want := []Delta{
		{Kind: DeltaConfig},
		{Kind: DeltaDeck},
		{Kind: DeltaDevices, DeviceID: "device-1"},
		{Kind: DeltaDevices, DeviceID: "device-1"},
	}
	if len(got) != len(want) {
		t.Fatalf("delta count mismatch: got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("delta mismatch at %d: got %+v, want %+v", i, got[i], want[i])
		}
	}

	unsubscribe()
	if err := s.UpdateConfig(func(c *Config) error {
		c.DeckName = "After"
		return nil
	}); err != nil {
		t.Fatalf("UpdateConfig returned error: %v", err)
	}

	mu.Lock()
	count := len(deltas)
	mu.Unlock()
	if count != len(want) {
		t.Fatalf("expected no deltas after unsubscribe, got %d", count)
	}
}

func TestFailedMutationBroadcastsNoDelta(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	var mu sync.Mutex
	count := 0
	s.Subscribe(func(Delta) {
		mu.Lock()
		defer mu.Unlock()
		count++
	})

	if err := s.UpdateConfig(func(c *Config) error {
		c.PublicBind = "not-an-address"
		return nil
	}); err == nil {
		t.Fatal("UpdateConfig expected error for invalid bind address")
	}
	if err := s.RevokeDevice("missing", time.Now().UTC()); err == nil {
		t.Fatal("RevokeDevice expected error for unknown device")
	}

	mu.Lock()
	got := count
	mu.Unlock()
	if got != 0 {
		t.Fatalf("expected no deltas for failed mutations, got %d", got)
	}
}

func TestConcurrentSubscribeAndMutate(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				unsubscribe := s.Subscribe(func(Delta) {})
				unsubscribe()
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				if err := s.UpdateConfig(func(c *Config) error {
					c.DeckName = "concurrent"
					return nil
				}); err != nil {
					t.Errorf("UpdateConfig returned error: %v", err)
					return
				}
			}
		}()
	}

	wg.Wait()
}
