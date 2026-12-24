package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func do(method, path, ifNoneMatch string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://jangkar.test/", nil)
	r.URL.Path = path
	if ifNoneMatch != "" {
		r.Header.Set("If-None-Match", ifNoneMatch)
	}
	w := httptest.NewRecorder()
	Handler().ServeHTTP(w, r)
	return w
}

func TestServesAssets(t *testing.T) {
	for path, wantType := range map[string]string{
		"/":                            "text/html; charset=utf-8",
		"/app.css":                     "text/css; charset=utf-8",
		"/app.js":                      "text/javascript; charset=utf-8",
		"/logika.js":                   "text/javascript; charset=utf-8",
		"/favicon.svg":                 "image/svg+xml",
		"/fonts/jangkar-naskah.woff2":  "font/woff2",
		"/fonts/OFL.txt":               "text/plain; charset=utf-8",
		"/fonts/GUST-FONT-LICENSE.txt": "text/plain; charset=utf-8",
	} {
		w := do(http.MethodGet, path, "")
		if w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Errorf("GET %s = %d with %d bytes", path, w.Code, w.Body.Len())
		}
		if got := w.Header().Get("Content-Type"); got != wantType {
			t.Errorf("GET %s Content-Type = %q, want %q", path, got, wantType)
		}
		if w.Header().Get("Cache-Control") == "" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s headers = %v", path, w.Header())
		}

		etag := w.Header().Get("ETag")
		if c := do(http.MethodGet, path, etag); etag == "" || c.Code != http.StatusNotModified || c.Body.Len() != 0 {
			t.Errorf("GET %s with ETag %q = %d with %d bytes, want an empty 304", path, etag, c.Code, c.Body.Len())
		}
		if h := do(http.MethodHead, path, ""); h.Code != http.StatusOK || h.Body.Len() != 0 {
			t.Errorf("HEAD %s = %d with %d bytes", path, h.Code, h.Body.Len())
		}
	}
}

func TestUnknownPathsAre404(t *testing.T) {
	for _, path := range []string{
		"", "/index.html", "/static/", "/static/app.js", "/fonts", "/fonts/", "/tidak-ada",
		"/../web.go", "/web.go", "/test/logika.test.mjs", "//app.js", "/api/ask",
	} {
		w := do(http.MethodGet, path, "")
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %q = %d, want 404", path, w.Code)
		}
		if strings.Contains(w.Body.String(), "href") {
			t.Errorf("GET %q lists a directory: %s", path, w.Body)
		}
	}
}

func TestRejectsOtherMethods(t *testing.T) {
	w := do(http.MethodPost, "/", "")
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST / = %d, Allow %q", w.Code, w.Header().Get("Allow"))
	}
}

// The parent sends a CSP without 'unsafe-inline', so inline code or an
// external URL in the markup would break the page only in the browser.
func TestMarkupIsCSPSafe(t *testing.T) {
	banned := map[string]*regexp.Regexp{
		"inline script":     regexp.MustCompile(`<script(?:[^>]*)>\s*[^<\s]`),
		"inline style":      regexp.MustCompile(`<style|\sstyle=`),
		"event attribute":   regexp.MustCompile(`\son[a-z]+=`),
		"external resource": regexp.MustCompile(`(?:src|href)="(?:https?:)?//|url\(\s*["']?(?:https?:)?//|@import`),
		"unsafe DOM sink":   regexp.MustCompile(`innerHTML|outerHTML|insertAdjacentHTML|document\.write|\beval\(`),
		"browser storage":   regexp.MustCompile(`localStorage|sessionStorage|indexedDB|document\.cookie`),
	}
	files, err := fs.Glob(static, "static/*.*")
	if err != nil || len(files) == 0 {
		t.Fatalf("files = %v, err = %v", files, err)
	}
	for _, name := range files {
		body, err := static.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for what, re := range banned {
			if m := re.Find(body); m != nil {
				t.Errorf("%s contains %s: %q", name, what, m)
			}
		}
	}
}
