package legacy

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDebugHandler(t *testing.T) {
	h := Handler()

	// Test root
	req := httptest.NewRequest(http.MethodGet, "/legacy/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	t.Logf("Root: status=%d, body contains html=%v, app.js=%v", rec.Code, strings.Contains(strings.ToLower(rec.Body.String()), "<html"), strings.Contains(rec.Body.String(), "app.js"))
	t.Logf("Body:\n%s", rec.Body.String())

	// Test app.js
	req = httptest.NewRequest(http.MethodGet, "/legacy/app.js", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	t.Logf("app.js: status=%d, len=%d", rec.Code, len(rec.Body.String()))

	// Test what Assets() returns
	assets := Assets()
	t.Logf("Assets type: %T", assets)

	// Walk the assets
	fs.WalkDir(assets, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		t.Logf("  Asset: %s (dir=%v)", path, d.IsDir())
		return nil
	})
}
