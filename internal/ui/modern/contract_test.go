package modern

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestContractModernHandlerServesSelfContainedBundle(t *testing.T) {
	h := Handler()

	// 1. HTML entry at /app/
	req := httptest.NewRequest(http.MethodGet, "/app/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /app/ = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	if !strings.Contains(strings.ToLower(html), "<!doctype html>") {
		t.Fatal("GET /app/ missing <!doctype html>")
	}
	if strings.Contains(html, "https://") || strings.Contains(html, "http://") {
		t.Fatal("modern HTML must be self-contained with zero external CDN links")
	}

	// 2. CSS stylesheet at /app/styles.css
	req = httptest.NewRequest(http.MethodGet, "/app/styles.css", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(rec.Body.Bytes()) == 0 {
		t.Fatalf("GET /app/styles.css = %d (%d bytes), want 200 non-empty", rec.Code, len(rec.Body.Bytes()))
	}

	// 3. JS app at /app/app.js with all Tier 1 protocol endpoints & armed interlock
	req = httptest.NewRequest(http.MethodGet, "/app/app.js", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(rec.Body.Bytes()) == 0 {
		t.Fatalf("GET /app/app.js = %d (%d bytes), want 200 non-empty", rec.Code, len(rec.Body.Bytes()))
	}
	js := rec.Body.String()
	for _, want := range []string{"/api/v1/ws", "/api/v1/events", "/api/v1/poll", "/api/v1/manifest", "/api/v1/actions", "armed"} {
		if !strings.Contains(js, want) {
			t.Fatalf("modern app.js missing required Tier 1 protocol token %q", want)
		}
	}
	if strings.Contains(js, "eval(") || strings.Contains(js, "new Function(") {
		t.Fatal("modern app.js must not use eval() or new Function()")
	}

	// 4. Unknown asset returns 404
	req = httptest.NewRequest(http.MethodGet, "/app/does-not-exist.js", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /app/does-not-exist.js = %d, want 404", rec.Code)
	}
}
