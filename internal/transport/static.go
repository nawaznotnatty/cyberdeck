package transport

import (
	"embed"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
)

//go:embed all:static
var embeddedStatic embed.FS

var (
	legacyAndroidRE = regexp.MustCompile(`Android\s+([1-4]\.|5\.0)`)
	legacyIOSRE     = regexp.MustCompile(`OS\s+(?:[1-9]|1[0-2])_[0-9]`)
	oldChromeRE     = regexp.MustCompile(`Chrome/([1-4]?[0-9])\b`)
)

// IsLegacyUserAgent returns true for Android 4.4 (Chromium 30), iOS 9-12 Safari, and ancient WebViews.
func IsLegacyUserAgent(ua string) bool {
	if ua == "" {
		return false
	}
	if legacyAndroidRE.MatchString(ua) || legacyIOSRE.MatchString(ua) {
		return true
	}
	if m := oldChromeRE.FindStringSubmatch(ua); len(m) == 2 {
		return true
	}
	if strings.Contains(ua, "MSIE") || strings.Contains(ua, "Trident/") {
		return true
	}
	return false
}

// NewStaticHandler serves embedded /app/ (modern ES2020+), /legacy/ (strict ES5),
// and automatically routes / based on User-Agent capability detection.
func NewStaticHandler() http.Handler {
	sub, err := fs.Sub(embeddedStatic, "static")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileSrv := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/" {
			if r.URL.Query().Get("legacy") == "1" || IsLegacyUserAgent(r.UserAgent()) {
				http.Redirect(w, r, "/legacy/", http.StatusFound)
				return
			}
			http.Redirect(w, r, "/app/", http.StatusFound)
			return
		}
		if p == "/app" {
			http.Redirect(w, r, "/app/", http.StatusFound)
			return
		}
		if p == "/legacy" {
			http.Redirect(w, r, "/legacy/", http.StatusFound)
			return
		}
		fileSrv.ServeHTTP(w, r)
	})
}
