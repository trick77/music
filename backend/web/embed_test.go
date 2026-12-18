package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

const shell = `<!doctype html><html><head><title>Music</title></head><body><div id="root"></div></body></html>`

// built is a dist the way Vite leaves it, whatever the embedded one holds: a
// fresh clone has only .gitkeep, ship check builds the UI before go test.
func built() *SPA {
	return New(fstest.MapFS{
		"index.html":           {Data: []byte(shell)},
		"sw.js":                {Data: []byte("// sw")},
		"icon.svg":             {Data: []byte("<svg/>")},
		"manifest.webmanifest": {Data: []byte("{}")},
		"assets/index-abc1.js": {Data: []byte("console.log(1)")},
	})
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
	return rr
}

// The shell, sw.js and the manifest must always be revalidated. embed.FS has a
// zero ModTime, so without an explicit Cache-Control there is no validator at all
// and browsers heuristically cache them, pinning clients to a stale bundle after a
// deploy. A missing /assets/ file is rewritten to the shell, so it must inherit
// the shell's no-cache, never the immutable of the URL it was requested as.
func TestSPA_statusAndCacheControl(t *testing.T) {
	const immutable = "public, max-age=31536000, immutable"
	for _, tc := range []struct {
		path, cache, body string
		status            int
	}{
		{"/", "no-cache", shell, 200},
		{"/library", "no-cache", shell, 200},
		{"/song/abc", "no-cache", shell, 200},
		{"/assets/index-DEADBEEF.js", "no-cache", shell, 200},
		{"/index.html", "no-cache", "", 301}, // http.FileServer canonicalises it to /
		{"/sw.js", "no-cache", "// sw", 200},
		{"/manifest.webmanifest", "no-cache", "{}", 200},
		{"/icon.svg", "no-cache", "<svg/>", 200},
		{"/assets/index-abc1.js", immutable, "console.log(1)", 200},
	} {
		rr := get(built(), tc.path)
		if rr.Code != tc.status || rr.Body.String() != tc.body {
			t.Errorf("%s = %d %q, want %d %q", tc.path, rr.Code, rr.Body, tc.status, tc.body)
		}
		if got := rr.Header().Get("Cache-Control"); got != tc.cache {
			t.Errorf("%s Cache-Control = %q, want %q", tc.path, got, tc.cache)
		}
	}
}

// A distroless image has no /etc/mime.types, so the manifest's type must come
// from the binary.
func TestSPA_manifestType(t *testing.T) {
	if got := get(built(), "/manifest.webmanifest").Header().Get("Content-Type"); got != "application/manifest+json" {
		t.Errorf("Content-Type = %q", got)
	}
}

// Music ships neither favicon.ico nor favicon.svg on purpose, so both probes must
// 404 rather than reach the SPA fallback — which would answer an icon request with
// the whole index.html at 200. /favicon.svg is the path the tab icon used before it
// was renamed to /icon.svg, and it is still in caches and bookmarks.
func TestSPA_retiredIconPathsAreNotTheSPAShell(t *testing.T) {
	for _, path := range []string{"/favicon.ico", "/favicon.svg"} {
		for name, h := range map[string]*SPA{"built": built(), "embedded": Embedded()} {
			if rr := get(h, path); rr.Code != http.StatusNotFound || strings.Contains(rr.Body.String(), "<html") {
				t.Errorf("%s, %s = %d %q, want a bare 404", name, path, rr.Code, rr.Body)
			}
		}
	}
}

// An unbuilt dist (only .gitkeep) answers navigation routes with the placeholder
// and a 503, not a directory listing or a blank 200, and never cached: the next
// build has a UI.
func TestSPA_unbuiltServesThePlaceholder(t *testing.T) {
	h := New(fstest.MapFS{".gitkeep": {}})
	for _, path := range []string{"/", "/library", "/index.html"} {
		rr := get(h, path)
		if rr.Code != http.StatusServiceUnavailable || !strings.Contains(rr.Body.String(), "built without its UI") {
			t.Errorf("%s = %d %q, want 503 and the placeholder", path, rr.Code, rr.Body)
		}
		if got := rr.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s Cache-Control = %q, want no-store", path, got)
		}
	}
	if _, err := h.IndexHTML(); err == nil {
		t.Error("IndexHTML of an unbuilt dist = no error")
	}
}

// The embedded dist, as this binary has it: the shell when the UI was built, the
// placeholder's 503 when not.
func TestEmbedded(t *testing.T) {
	want := http.StatusServiceUnavailable
	if _, err := os.Stat("dist/index.html"); err == nil {
		want = http.StatusOK
	}
	if rr := get(Embedded(), "/"); rr.Code != want {
		t.Errorf("/ = %d, want %d", rr.Code, want)
	}
	// The shell carries the anchor the share-meta layer injects after.
	if index, err := Embedded().IndexHTML(); err == nil && !strings.Contains(strings.ToLower(string(index)), "</title>") {
		t.Errorf("the built shell has no </title>: %.200q", index)
	}
}

// HasFile decides whether the share-meta layer may wrap a path in HTML: real files
// are true, SPA routes (and the root) are false — otherwise a real asset like
// /icon.svg would be served as an HTML document.
func TestHasFile_distinguishesAssetsFromSPARoutes(t *testing.T) {
	for path, want := range map[string]bool{
		"/index.html":               true,
		"index.html":                true, // callers may pass an untrimmed path
		"/icon.svg":                 true,
		"/assets/index-abc1.js":     true,
		"/":                         false,
		"/library":                  false,
		"/song/abc":                 false,
		"/assets/index-DEADBEEF.js": false,
		"":                          false,
	} {
		if got := built().HasFile(path); got != want {
			t.Errorf("HasFile(%q) = %v, want %v", path, got, want)
		}
	}
}
