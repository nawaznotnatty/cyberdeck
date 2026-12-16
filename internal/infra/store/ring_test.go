package store

import (
	"sync"
	"testing"
)

func TestRingBufferOverwritesOldestWhenFull(t *testing.T) {
	ring := NewRingBuffer[int](3)

	for i := 0; i < 5; i++ {
		ring.Push(i)
	}

	if ring.Len() != 3 {
		t.Fatalf("length mismatch: got %d, want 3", ring.Len())
	}

	got := ring.Snapshot()
	want := []int{2, 3, 4}
	if len(got) != len(want) {
		t.Fatalf("snapshot length mismatch: got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("snapshot mismatch: got %v, want %v", got, want)
		}
	}
}

func TestRingBufferSnapshotIsCopy(t *testing.T) {
	ring := NewRingBuffer[string](2)
	ring.Push("first")

	got := ring.Snapshot()
	got[0] = "mutated"

	if ring.Snapshot()[0] != "first" {
		t.Fatal("expected snapshot to be an independent copy")
	}
}

func TestRingBufferDefaultCapacity(t *testing.T) {
	ring := NewRingBuffer[int](0)
	if ring.Capacity() != defaultRingCapacity {
		t.Fatalf("capacity mismatch: got %d, want %d", ring.Capacity(), defaultRingCapacity)
	}

	negative := NewRingBuffer[int](-5)
	if negative.Capacity() != defaultRingCapacity {
		t.Fatalf("capacity mismatch: got %d, want %d", negative.Capacity(), defaultRingCapacity)
	}
}

func TestRingBufferConcurrentPushAndSnapshot(t *testing.T) {
	ring := NewRingBuffer[int](64)

	var wg sync.WaitGroup
	for writer := 0; writer < 4; writer++ {
		wg.Add(1)
		go func(writer int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				ring.Push(writer*1000 + i)
			}
		}(writer)
	}

	for reader := 0; reader < 4; reader++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				snapshot := ring.Snapshot()
				if len(snapshot) > ring.Capacity() {
					t.Errorf("snapshot exceeded capacity: %d", len(snapshot))
					return
				}
				_ = ring.Len()
			}
		}()
	}

	wg.Wait()

	if ring.Len() != 64 {
		t.Fatalf("expected buffer to be full, got %d", ring.Len())
	}
}
