package transport

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestContractLegacyES5GateRejectsES2015Tokens(t *testing.T) {
	t.Parallel()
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
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vs := CheckES5("bad.js", tc.code)
			if len(vs) == 0 {
				t.Fatalf("CheckES5 failed to reject ES2015+ construct %q in:\n%s", tc.name, tc.code)
			}
			if vs[0].File != "bad.js" || vs[0].Line < 1 || vs[0].Token == "" {
				t.Fatalf("violation missing file/line/token metadata: %+v", vs[0])
			}
		})
	}

	// Comments, string literals, and member properties mentioning ES2015 keywords must not trigger false positives.
	clean := `/* const let class => */
// async await import export
var msg = "const let => class ` + "`" + ` ?. ?? ...";
var status = 'ok';
var obj = { k: 1 };
var x = obj.const + obj.let;
function init() {
  var xhr = new XMLHttpRequest();
  return xhr;
}
`
	if vs := CheckES5("clean.js", clean); len(vs) != 0 {
		t.Fatalf("CheckES5 reported false positives on valid ES5: %+v", vs)
	}
}

func TestContractLegacyES5GateAllowsRegexLiterals(t *testing.T) {
	t.Parallel()
	// Regex literals containing quotes, backticks, arrows, or escaped slashes must not corrupt quote state.
	cleanWithRegex := `
function sanitize(s) {
  var re1 = /['"` + "`" + `]|=>/g;
  var re2 = /[a-z\/"']+const|let/;
  var re3 = /class\s+foo/i;
  if (re1.test(s) || re2.test(s)) {
    return s.replace(/['"]+/g, "");
  }
  return s;
}
function branchRegex(flag, a, b) {
  var div = a / b;
  return flag ? /['"` + "`" + `]|=>/ : /async|await/;
}
var tail = "still valid ES5";
`
	if vs := CheckES5("regex.js", cleanWithRegex); len(vs) != 0 {
		t.Fatalf("CheckES5 false positive on regex literals: %+v", vs)
	}

	// Division must NOT enter regex mode, so a subsequent ES2015 keyword is still caught.
	divThenConst := "var ratio = total / count;\nconst bad = 1;\n"
	vs := CheckES5("div_const.js", divThenConst)
	if len(vs) == 0 || vs[0].Token != "const" || vs[0].Line != 2 {
		t.Fatalf("expected 'const' violation on line 2 after division, got %+v", vs)
	}
}

func requireOrSkipEmbeddedWeb(t *testing.T) fs.FS {
	t.Helper()
	sub, err := fs.Sub(embeddedStatic, "static")
	if err == nil {
		if _, errLegacy := fs.Stat(sub, "legacy/legacy.js"); errLegacy == nil {
			if _, errApp := fs.Stat(sub, "app/index.html"); errApp == nil {
				return sub
			}
		}
	}
	if os.Getenv("CYBERDECK_REQUIRE_EMBEDDED_WEB") == "1" || strings.EqualFold(os.Getenv("CI"), "true") {
		t.Fatalf("embedded web assets (static/legacy/legacy.js, static/app/index.html) missing while CYBERDECK_REQUIRE_EMBEDDED_WEB=1 or CI=true; run 'npm --prefix web run verify'")
	}
	t.Skip("skipping embedded web check on bare checkout (run 'npm --prefix web run verify' or set CYBERDECK_REQUIRE_EMBEDDED_WEB=1)")
	return nil
}

func TestContractLegacyES5GatePassesEmbeddedAssets(t *testing.T) {
	t.Parallel()
	sub := requireOrSkipEmbeddedWeb(t)
	legacyFS, err := fs.Sub(sub, "legacy")
	if err != nil {
		t.Fatalf("fs.Sub(legacy): %v", err)
	}
	jsCount := 0
	err = fs.WalkDir(legacyFS, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(path, ".js") {
			return nil
		}
		jsCount++
		raw, readErr := fs.ReadFile(legacyFS, path)
		if readErr != nil {
			return readErr
		}
		if len(raw) == 0 {
			t.Fatalf("embedded legacy JS %q is empty", path)
		}
		if vs := CheckES5(path, string(raw)); len(vs) > 0 {
			t.Fatalf("ES5 gate failed for embedded %s: %+v", path, vs)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir(legacy): %v", err)
	}
	if jsCount == 0 {
		t.Fatal("expected at least 1 embedded legacy .js file")
	}
}

func TestStaticHandlerServesAppAndLegacy(t *testing.T) {
	t.Parallel()
	_ = requireOrSkipEmbeddedWeb(t)
	h := securityHeaders(publicCSP, NewStaticHandler())

	for _, path := range []string{"/app/", "/legacy/"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, rec.Code)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("GET %s X-Content-Type-Options = %q, want nosniff", path, got)
		}
		if !strings.Contains(strings.ToUpper(rec.Body.String()), "CYBERDECK") {
			t.Fatalf("GET %s body missing CYBERDECK", path)
		}
	}

	redirectCases := []struct {
		name string
		path string
		ua   string
		want string
	}{
		{"modern chrome", "/", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36", "/app/"},
		{"empty ua", "/", "", "/app/"},
		{"legacy query override", "/?legacy=1", "Mozilla/5.0 Chrome/131.0.0.0", "/legacy/"},
		{"android 4.4", "/", "Mozilla/5.0 (Linux; Android 4.4.4; Nexus 7) AppleWebKit/537.36 Chrome/30.0.0.0 Safari/537.36", "/legacy/"},
		{"ios 10", "/", "Mozilla/5.0 (iPad; CPU OS 10_3_3 like Mac OS X) AppleWebKit/603.3.8 Mobile/14G60", "/legacy/"},
		{"msie", "/", "Mozilla/5.0 (compatible; MSIE 10.0; Windows NT 6.1; Trident/6.0)", "/legacy/"},
		{"app slashless", "/app", "", "/app/"},
		{"legacy slashless", "/legacy", "", "/legacy/"},
	}
	for _, tc := range redirectCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.ua != "" {
				req.Header.Set("User-Agent", tc.ua)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusFound {
				t.Fatalf("GET %s (ua=%q) = %d, want 302", tc.path, tc.ua, rec.Code)
			}
			if loc := rec.Header().Get("Location"); loc != tc.want {
				t.Fatalf("GET %s Location = %q, want %q", tc.path, loc, tc.want)
			}
		})
	}
}
