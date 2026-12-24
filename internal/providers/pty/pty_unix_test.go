//go:build !windows

package pty

import (
	"context"
	"testing"
	"time"
)

func TestUnixPTYCloseIdempotentAndCancel(t *testing.T) {
	t.Parallel()
	p := New()
	if !p.Capability().Available {
		t.Skip("/dev/ptmx unavailable")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sess, err := p.Start(ctx, "/bin/sh", 80, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := sess.Write([]byte("sleep 30 &\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	if err := sess.Close(); err != nil {
		t.Logf("first Close returned: %v", err)
	}
	// Second Close must be safe and return immediately via sync.Once.
	done := make(chan struct{})
	go func() {
		_ = sess.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("second Close hung or was not idempotent")
	}
}
