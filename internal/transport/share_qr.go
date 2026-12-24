package transport

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/discovery"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

const (
	maxShareEntries   = 64
	shareTTL          = 5 * time.Minute
	maxShareTextBytes = 64 * 1024
	maxShareFileBytes = 10 << 20 // 10 MiB
)

type shareEntry struct {
	token     string
	text      string
	fileName  string
	filePath  string
	singleUse bool
	createdAt time.Time
	expiresAt time.Time
}

type shareStore struct {
	mu      sync.Mutex
	entries map[string]shareEntry
}

func newShareStore() *shareStore {
	return &shareStore{
		entries: make(map[string]shareEntry),
	}
}

func (st *shareStore) put(entry shareEntry) {
	now := time.Now().UTC()
	st.mu.Lock()
	defer st.mu.Unlock()
	for k, v := range st.entries {
		if !now.Before(v.expiresAt) {
			delete(st.entries, k)
		}
	}
	for len(st.entries) >= maxShareEntries {
		var oldestKey string
		var oldestCreated time.Time
		for k, v := range st.entries {
			if oldestKey == "" || v.createdAt.Before(oldestCreated) {
				oldestKey = k
				oldestCreated = v.createdAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(st.entries, oldestKey)
	}
	st.entries[entry.token] = entry
}

func (st *shareStore) get(token string) (shareEntry, bool) {
	if !isHex64(token) {
		return shareEntry{}, false
	}
	now := time.Now().UTC()
	st.mu.Lock()
	defer st.mu.Unlock()
	for k, v := range st.entries {
		if !now.Before(v.expiresAt) {
			delete(st.entries, k)
		}
	}
	var matched shareEntry
	matchedKey := ""
	found := false
	for k, v := range st.entries {
		if subtle.ConstantTimeCompare([]byte(token), []byte(v.token)) == 1 {
			matched = v
			matchedKey = k
			found = true
		}
	}
	if found && matched.singleUse {
		delete(st.entries, matchedKey)
	}
	return matched, found
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (s *Server) handleShareQRCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text      string `json:"text"`
		File      string `json:"file"`
		SingleUse *bool  `json:"singleUse"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	hasText := body.Text != ""
	hasFile := strings.TrimSpace(body.File) != ""
	if !hasText && !hasFile {
		WriteError(w, http.StatusBadRequest, "text or file is required")
		return
	}
	if hasText && hasFile {
		WriteError(w, http.StatusBadRequest, "specify either text or file, not both")
		return
	}

	var entry shareEntry
	if hasText {
		if len(body.Text) > maxShareTextBytes {
			WriteError(w, http.StatusBadRequest, "text exceeds 64 KiB cap")
			return
		}
		entry.text = body.Text
	} else {
		if s.OnOpenShareFile == nil {
			WriteError(w, http.StatusNotImplemented, "file drop sandbox unavailable")
			return
		}
		cleanName, err := fsutil.SanitizeName(strings.TrimSpace(body.File), 180)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "invalid file name")
			return
		}
		resolved, err := s.OnOpenShareFile(cleanName)
		if err != nil {
			WriteError(w, http.StatusNotFound, "shared file not found")
			return
		}
		fi, err := os.Stat(resolved)
		if err != nil || !fi.Mode().IsRegular() {
			WriteError(w, http.StatusNotFound, "shared file not found")
			return
		}
		if fi.Size() > maxShareFileBytes {
			WriteError(w, http.StatusRequestEntityTooLarge, "shared file exceeds 10 MiB limit")
			return
		}
		entry.fileName = cleanName
		entry.filePath = resolved
	}

	hosts := s.advertisedHosts()
	if len(hosts) == 0 {
		WriteError(w, http.StatusServiceUnavailable, "no reachable LAN or Tailscale IP detected for QR share")
		return
	}
	tok, err := security.RandomHex(32)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to generate share token")
		return
	}

	scheme := "https"
	if s.cfg.AllowLegacyHTTP {
		scheme = "http"
	}
	shareURL := fmt.Sprintf("%s://%s/api/v1/share/%s", scheme, hosts[0], tok)

	pngBytes, err := discovery.RenderQRPNG(shareURL, 256)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to render share QR")
		return
	}

	now := time.Now().UTC()
	entry.token = tok
	if body.SingleUse != nil {
		entry.singleUse = *body.SingleUse
	} else {
		// Text share tokens default to single-use; file downloads allow retries/range requests.
		entry.singleUse = hasText
	}
	entry.createdAt = now
	entry.expiresAt = now.Add(shareTTL)
	s.shares.put(entry)

	WriteJSON(w, http.StatusOK, map[string]any{
		"token":        tok,
		"url":          shareURL,
		"singleUse":    entry.singleUse,
		"qrPngDataUri": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
		"expiresAt":    entry.expiresAt,
	})
}

func (s *Server) handleShareGet(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimSpace(r.PathValue("token"))
	entry, ok := s.shares.get(tok)
	if !ok {
		dc, authed := s.authenticateRequest(r, true)
		if !authed {
			WriteError(w, http.StatusUnauthorized, "invalid or expired share token")
			return
		}
		if !dc.HasScope(domain.ScopeHUDView) {
			WriteError(w, http.StatusForbidden, "missing required scope: hud:view")
			return
		}
		WriteError(w, http.StatusNotFound, "share token not found or expired")
		return
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "no-store")

	if entry.filePath != "" {
		resolved := entry.filePath
		if s.OnOpenShareFile != nil {
			rPath, err := s.OnOpenShareFile(entry.fileName)
			if err != nil {
				WriteError(w, http.StatusNotFound, "shared file unavailable")
				return
			}
			resolved = rPath
		}
		f, err := os.Open(resolved)
		if err != nil {
			WriteError(w, http.StatusNotFound, "shared file unavailable")
			return
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxShareFileBytes {
			WriteError(w, http.StatusNotFound, "shared file unavailable")
			return
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(entry.fileName)))
		http.ServeContent(w, r, entry.fileName, fi.ModTime(), f)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(entry.text))
}
