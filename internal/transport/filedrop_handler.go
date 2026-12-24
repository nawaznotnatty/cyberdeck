package transport

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// FileDropHandler provides sandboxed HTTP upload, listing, and download handlers
// backed by a FeedsProvider file-drop implementation.
type FileDropHandler struct {
	provider providers.FeedsProvider
	maxBytes int64
	logger   *slog.Logger
}

// NewFileDropHandler constructs a FileDropHandler enforcing maxBytes on multipart uploads.
func NewFileDropHandler(prov providers.FeedsProvider, maxBytes int64, logger *slog.Logger) *FileDropHandler {
	if maxBytes <= 0 {
		maxBytes = 50 << 20
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &FileDropHandler{provider: prov, maxBytes: maxBytes, logger: logger}
}

// ServeList handles GET /api/v1/files.
func (h *FileDropHandler) ServeList(w http.ResponseWriter, _ *http.Request) {
	files, err := h.provider.ListFiles()
	if err != nil {
		h.logger.Error("list drop files failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to list files")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"files": files})
}

// ServeUpload handles POST /api/v1/files/upload with strict body size caps.
func (h *FileDropHandler) ServeUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, h.maxBytes+(1<<20))
	if err := r.ParseMultipartForm(2 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(w, http.StatusRequestEntityTooLarge, "multipart payload too large")
			return
		}
		WriteError(w, http.StatusBadRequest, "invalid multipart payload")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	file, header, err := r.FormFile("file")
	if err != nil {
		WriteError(w, http.StatusBadRequest, "missing file field")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, h.maxBytes+1))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(w, http.StatusRequestEntityTooLarge, "file too large")
			return
		}
		WriteError(w, http.StatusBadRequest, "failed to read file")
		return
	}
	if int64(len(data)) > h.maxBytes {
		WriteError(w, http.StatusRequestEntityTooLarge, "file too large")
		return
	}
	entry, err := h.provider.SaveFile(header.Filename, data)
	if err != nil {
		h.logger.Warn("drop file upload rejected", "error", err)
		WriteError(w, http.StatusBadRequest, "file rejected")
		return
	}
	WriteJSON(w, http.StatusOK, entry)
}

// ServeDownload handles GET /api/v1/files/{name} with sandboxed attachment headers.
func (h *FileDropHandler) ServeDownload(w http.ResponseWriter, r *http.Request, name string) {
	path, err := h.provider.OpenFilePath(name)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "file rejected or missing")
		return
	}
	base := filepath.Base(path)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, base))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	http.ServeFile(w, r, path)
}
