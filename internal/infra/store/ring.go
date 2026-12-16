package store

import "sync"

// defaultRingCapacity is used when a non-positive capacity is requested.
const defaultRingCapacity = 1024

// RingBuffer is a bounded, mutex-guarded buffer that overwrites its oldest
// entry once it is full.
type RingBuffer[T any] struct {
	mu       sync.RWMutex
	capacity int
	items    []T
	start    int
	size     int
}

// NewRingBuffer returns a ring buffer holding at most capacity entries. A
// capacity of zero or less yields the default capacity of 1024.
func NewRingBuffer[T any](capacity int) *RingBuffer[T] {
	if capacity <= 0 {
		capacity = defaultRingCapacity
	}
	return &RingBuffer[T]{
		capacity: capacity,
		items:    make([]T, capacity),
	}
}

// Capacity returns the maximum number of entries retained by the buffer.
func (r *RingBuffer[T]) Capacity() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.capacity
}

// Push appends v to the buffer, overwriting the oldest entry when the buffer
// is full.
func (r *RingBuffer[T]) Push(v T) {
	r.mu.Lock()
	defer r.mu.Unlock()

	index := (r.start + r.size) % r.capacity
	r.items[index] = v
	if r.size < r.capacity {
		r.size++
		return
	}
	r.start = (r.start + 1) % r.capacity
}

// Len returns the number of entries currently held by the buffer.
func (r *RingBuffer[T]) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.size
}

// Snapshot returns a copy of the buffered entries ordered oldest to newest.
func (r *RingBuffer[T]) Snapshot() []T {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]T, 0, r.size)
	for i := 0; i < r.size; i++ {
		out = append(out, r.items[(r.start+i)%r.capacity])
	}
	return out
}
