// Package legacy provides the Tier 3 (legacy) client UI with ES5 syntax enforcement.
package legacy

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed assets/*
var embeddedAssets embed.FS

// Assets returns the embedded legacy UI filesystem.
// The filesystem contains index.html, styles.css, and app.js.
func Assets() fs.FS {
	sub, _ := fs.Sub(embeddedAssets, "assets")
	return sub
}

// Handler returns an HTTP handler that serves the legacy UI at /legacy/.
// It serves index.html for /legacy/ and the static assets for /legacy/*.js, /legacy/*.css, etc.
func Handler() http.Handler {
	fsys := http.FS(Assets())
	fs := http.FileServer(fsys)
	// Strip the /legacy prefix
	return http.StripPrefix("/legacy/", fs)
}
