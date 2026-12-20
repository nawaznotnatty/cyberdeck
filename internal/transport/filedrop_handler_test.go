package transport

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

type stubDropProvider struct {
	dir string
}

func (s stubDropProvider) Capability() providers.CapabilityInfo { return providers.CapabilityInfo{} }
func (s stubDropProvider) Fetch(context.Context) (providers.FeedSnapshot, error) {
	return providers.FeedSnapshot{}, nil
}
func (s stubDropProvider) ReadClipboard(context.Context) (string, error) { return "", nil }
func (s stubDropProvider) WriteClipboard(context.Context, string) error  { return nil }
func (s stubDropProvider) RunMacro(context.Context, providers.MacroAction) (string, error) {
	return "", nil
}
func (s stubDropProvider) ListFiles() ([]providers.FileEntry, error) {
	return []providers.FileEntry{{Name: "ok.txt", Size: 2}}, nil
}
func (s stubDropProvider) SaveFile(name string, data []byte) (providers.FileEntry, error) {
	if strings.Contains(name, "..") {
		return providers.FileEntry{}, errors.New("traversal")
	}
	if err := os.WriteFile(filepath.Join(s.dir, name), data, 0o600); err != nil {
		return providers.FileEntry{}, err
	}
	return providers.FileEntry{Name: name, Size: int64(len(data))}, nil
}
func (s stubDropProvider) OpenFilePath(name string) (string, error) {
	if strings.Contains(name, "..") {
		return "", errors.New("traversal")
	}
	return filepath.Join(s.dir, name), nil
}

func TestFileDropHandlerHeadersAndSizeCap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := NewFileDropHandler(stubDropProvider{dir: dir}, 16, nil)

	// Upload valid file.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "note.txt")
	_, _ = fw.Write([]byte("hello"))
	_ = mw.Close()
	req := httptest.NewRequest("POST", "/api/v1/files/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeUpload(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Reject oversized file (> 16 bytes).
	body.Reset()
	mw = multipart.NewWriter(&body)
	fw, _ = mw.CreateFormFile("file", "big.txt")
	_, _ = fw.Write(bytes.Repeat([]byte("a"), 32))
	_ = mw.Close()
	reqBig := httptest.NewRequest("POST", "/api/v1/files/upload", &body)
	reqBig.Header.Set("Content-Type", mw.FormDataContentType())
	recBig := httptest.NewRecorder()
	h.ServeUpload(recBig, reqBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized file, got %d", recBig.Code)
	}

	// Download enforces nosniff + sandbox CSP + attachment disposition.
	recDL := httptest.NewRecorder()
	h.ServeDownload(recDL, httptest.NewRequest("GET", "/api/v1/files/note.txt", nil), "note.txt")
	if recDL.Code != http.StatusOK {
		t.Fatalf("download status=%d", recDL.Code)
	}
	if recDL.Header().Get("Content-Security-Policy") != "sandbox" ||
		recDL.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(recDL.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("missing sandbox headers: %+v", recDL.Header())
	}
}
