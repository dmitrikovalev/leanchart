// Package web serves the web build that deploy/build.sh copies into dist/
// before compiling (go:embed cannot reach outside its package directory).
package web

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// dist holds the Vite build. Only the tracked .gitkeep is there until the
// first web build.
//
//go:embed all:dist
var dist embed.FS

// Handler serves the embedded web build.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the directory is embedded above, so this cannot happen
	}
	return handler(sub)
}

// handler serves files from fsys and answers every other path with
// index.html, so client-side URLs survive a reload. A missing asset (a
// stale hashed file, a favicon) is a 404, never the page: a script tag that
// receives HTML fails in a confusing way. Paths with other dots (a symbol
// such as BRK.A) still get the page.
func handler(fsys fs.FS) http.Handler {
	index, indexErr := fs.ReadFile(fsys, "index.html")
	files := http.FileServerFS(fsys)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if p != "" && p != "index.html" {
			if isFile(fsys, p) {
				if strings.HasPrefix(p, "assets/") {
					// Vite puts content-hashed files here: safe to cache forever.
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
			if isAssetPath(p) {
				http.NotFound(w, r)
				return
			}
		}

		if indexErr != nil {
			http.Error(w,
				"The web build is not embedded in this binary. Run deploy/build.sh, or use the Vite dev server (npm --prefix web run dev).",
				http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// The page names hashed assets, so it must be revalidated after a deploy.
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}

// isFile reports whether p is a regular, non-hidden file in fsys.
func isFile(fsys fs.FS, p string) bool {
	if strings.HasPrefix(path.Base(p), ".") {
		return false
	}
	st, err := fs.Stat(fsys, p)
	return err == nil && st.Mode().IsRegular()
}

// isAssetPath reports whether p names a static file rather than a page.
func isAssetPath(p string) bool {
	if strings.HasPrefix(p, "assets/") || strings.HasPrefix(path.Base(p), ".") {
		return true
	}
	switch path.Ext(p) {
	case ".js", ".mjs", ".css", ".map", ".ico", ".png", ".svg", ".jpg", ".webp", ".woff", ".woff2", ".wasm", ".json", ".txt", ".webmanifest":
		return true
	}
	return false
}
