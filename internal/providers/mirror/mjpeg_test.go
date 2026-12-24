package mirror

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

type fakeMirror struct {
	data []byte
	err  error
}

func (f fakeMirror) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: f.err == nil, Backend: "fake"}
}
func (f fakeMirror) Displays() []string { return []string{"test-0"} }
func (f fakeMirror) CaptureJPEG(ctx context.Context, maxW, quality int) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.data, nil
}

func TestStreamMJPEG(t *testing.T) {
	t.Parallel()

	t.Run("nil provider returns 501", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/mirror/stream", nil)
		StreamMJPEG(nil, rec, req)
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("got %d, want 501", rec.Code)
		}
	})

	t.Run("capture error returns 503", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/mirror/stream", nil)
		StreamMJPEG(fakeMirror{err: errors.New("no display")}, rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d, want 503", rec.Code)
		}
	})

	t.Run("streams valid multipart jpeg frame", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // stops after first frame
		jpegBytes := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/mirror/stream?w=640&fps=5", nil).WithContext(ctx)
		StreamMJPEG(fakeMirror{data: jpegBytes}, rec, req)
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "multipart/x-mixed-replace") {
			t.Fatalf("unexpected content-type: %q", rec.Header().Get("Content-Type"))
		}
		if !bytes.Contains(rec.Body.Bytes(), jpegBytes) {
			t.Fatalf("stream output missing JPEG frame bytes")
		}
	})

	t.Run("rejects viewer beyond max concurrent cap", func(t *testing.T) {
		activeMJPEGViewers.Store(maxMJPEGViewers)
		defer activeMJPEGViewers.Store(0)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/mirror/stream", nil)
		StreamMJPEG(fakeMirror{data: []byte{0xFF, 0xD8}}, rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d, want 503 when viewer cap full", rec.Code)
		}
	})
}
