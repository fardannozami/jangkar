// Package web serves the browser UI. The files are embedded in the binary, so
// the service needs no asset directory, build step or CDN at runtime.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"time"
)

//go:embed static
var static embed.FS

// contentTypes is explicit because mime.TypeByExtension depends on the host.
// A file with any other extension is a programming error and fails at startup.
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
}

type asset struct {
	body        []byte
	contentType string
	etag        string
	cache       string
}

// Handler serves the UI at "/" and its assets. Only embedded files exist:
// anything else, directories included, is a 404. The caller sets the
// Content-Security-Policy; the UI needs no more than default-src 'self'.
func Handler() http.Handler {
	assets := load()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, ok := assets[r.URL.Path]
		if !ok {
			http.Error(w, "Halaman tidak ditemukan.", http.StatusNotFound)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Metode tidak didukung.", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Content-Type", a.contentType)
		h.Set("Cache-Control", a.cache)
		h.Set("ETag", a.etag)
		h.Set("X-Content-Type-Options", "nosniff")
		// Answers If-None-Match, HEAD and Range. Embedded files have no mtime.
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.body))
	})
}

// load maps each URL path to its file, with "/" for index.html.
func load() map[string]asset {
	assets := make(map[string]asset)
	err := fs.WalkDir(static, "static", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ext := path.Ext(name)
		contentType, ok := contentTypes[ext]
		if !ok {
			panic("web: no content type for " + name)
		}
		body, err := static.ReadFile(name)
		if err != nil {
			return err
		}
		// File names carry no hash, so browsers must revalidate or a new
		// release could pair old scripts with new markup. Fonts are stable.
		cache := "no-cache"
		if ext == ".woff2" {
			cache = "public, max-age=2592000"
		}
		sum := sha256.Sum256(body)
		urlPath := name[len("static"):]
		if urlPath == "/index.html" {
			urlPath = "/"
		}
		assets[urlPath] = asset{body, contentType, `"` + hex.EncodeToString(sum[:16]) + `"`, cache}
		return nil
	})
	if err != nil {
		panic("web: reading embedded files: " + err.Error())
	}
	return assets
}
