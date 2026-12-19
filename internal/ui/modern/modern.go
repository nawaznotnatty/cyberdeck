// Package modern provides the Tier 1 modern client HTTP handler and embedded assets.
package modern

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed assets/*
var embeddedAssets embed.FS

// Assets returns the embedded assets filesystem for the modern client.
func Assets() fs.FS {
	subFS, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		panic(fmt.Sprintf("failed to create assets sub-FS: %v", err))
	}
	return subFS
}

// Handler returns an http.Handler that serves the modern client bundle at /app/.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only serve paths under /app/
		if !strings.HasPrefix(r.URL.Path, "/app/") {
			http.NotFound(w, r)
			return
		}

		// Strip /app prefix
		assetPath := strings.TrimPrefix(r.URL.Path, "/app/")

		// Default to index.html for root
		if assetPath == "" || assetPath == "/" {
			assetPath = "index.html"
		}

		// Serve the asset
		data, err := fs.ReadFile(Assets(), assetPath)
		if err != nil {
			http.NotFound(w, r)
			return
		}

		// Set appropriate Content-Type
		switch {
		case strings.HasSuffix(assetPath, ".html"):
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		case strings.HasSuffix(assetPath, ".css"):
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		case strings.HasSuffix(assetPath, ".js"):
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		case strings.HasSuffix(assetPath, ".json"):
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
		case strings.HasSuffix(assetPath, ".png"):
			w.Header().Set("Content-Type", "image/png")
		case strings.HasSuffix(assetPath, ".svg"):
			w.Header().Set("Content-Type", "image/svg+xml")
		case strings.HasSuffix(assetPath, ".woff2"):
			w.Header().Set("Content-Type", "font/woff2")
		case strings.HasSuffix(assetPath, ".woff"):
			w.Header().Set("Content-Type", "font/woff")
		}

		w.WriteHeader(http.StatusOK)
		w.Write(data)
	})
}
