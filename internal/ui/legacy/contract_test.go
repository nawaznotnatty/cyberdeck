package legacy

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestContractLegacyES5GatePassesEmbeddedAssets(t *testing.T) {
	assets := Assets()
	if assets == nil {
		t.Fatal("Assets() returned nil")
	}

	jsCount := 0
	err := fs.WalkDir(assets, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".js") {
			return nil
		}
		jsCount++
		raw, err := fs.ReadFile(assets, path)
		if err != nil {
			return err
		}
		if len(raw) == 0 {
			t.Fatalf("embedded legacy JS %q is empty", path)
		}
		violations := CheckES5(path, string(raw))
		if len(violations) > 0 {
			t.Fatalf("ES5 CI GATE FAILED for %s: %+v", path, violations)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir: %v", err)
	}
	if jsCount == 0 {
		t.Fatal("no embedded .js files found in legacy Assets()")
	}
}

func TestContractLegacyES5GateRejectsES2015Tokens(t *testing.T) {
	// Every single ES2015+ construct listed in ADR 0005 must be rejected with file+line+token.
	badSnippets := []struct {
		name string
		code string
	}{
		{"const", "var a = 1;\nconst b = 2;\n"},
		{"let", "function f() {\n  let x = 3;\n  return x;\n}\n"},
		{"arrow", "var fn = function() { return 1; };\nvar bad = (x) => x + 1;\n"},
		{"template_literal", "var msg = `hello ${name}`;\n"},
		{"class", "class Widget {\n  constructor() {}\n}\n"},
		{"spread", "var arr = [...other];\n"},
		{"optional_chaining", "var v = obj?.nested;\n"},
		{"nullish_coalescing", "var v = a ?? b;\n"},
		{"async_await", "async function load() { return await fetch('/x'); }\n"},
		{"import_export", "import x from './x.js';\nexport var y = 1;\n"},
	}

	for _, tc := range badSnippets {
		t.Run(tc.name, func(t *testing.T) {
			vs := CheckES5("bad.js", tc.code)
			if len(vs) == 0 {
				t.Fatalf("CheckES5 failed to reject ES2015+ construct %q in:\n%s", tc.name, tc.code)
			}
			if vs[0].File != "bad.js" || vs[0].Line < 1 || vs[0].Token == "" {
				t.Fatalf("violation missing file/line/token metadata: %+v", vs[0])
			}
		})
	}

	// Comments and string literals mentioning ES2015 keywords must NOT cause false positives.
	clean := `/* const let class => */
// async await import export
var msg = "const let => class ` + "`" + ` ?. ?? ...";
var status = 'ok';
function init() {
  var xhr = new XMLHttpRequest();
  return xhr;
}
`
	if vs := CheckES5("clean.js", clean); len(vs) != 0 {
		t.Fatalf("CheckES5 reported false positives on valid ES5: %+v", vs)
	}
}

func TestContractLegacyHandlerAndTransportDegradation(t *testing.T) {
	h := Handler()

	req := httptest.NewRequest(http.MethodGet, "/legacy/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /legacy/ = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	if !strings.Contains(strings.ToLower(html), "<html") || !strings.Contains(html, "app.js") {
		t.Fatalf("GET /legacy/ missing HTML shell or app.js reference")
	}
	if strings.Contains(html, "https://") || strings.Contains(html, "http://") {
		t.Fatal("legacy HTML must not load external CDN resources")
	}

	req = httptest.NewRequest(http.MethodGet, "/legacy/app.js", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /legacy/app.js = %d, want 200", rec.Code)
	}
	js := rec.Body.String()
	// ADR 0005 / PROTOCOL §4: Tier 2 legacy must feature-detect SSE and fall back to XHR long-poll.
	for _, want := range []string{"EventSource", "XMLHttpRequest", "/api/v1/events", "/api/v1/poll"} {
		if !strings.Contains(js, want) {
			t.Fatalf("legacy app.js missing required progressive transport token %q", want)
		}
	}
}
