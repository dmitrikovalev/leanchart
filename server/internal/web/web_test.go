package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(h http.Handler, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestHandlerServesBuildWithSPAFallback(t *testing.T) {
	h := handler(fstest.MapFS{
		"index.html":       {Data: []byte("<!doctype html>app")},
		"assets/app-1a.js": {Data: []byte("console.log(1)")},
		".gitkeep":         {Data: nil},
	})

	for _, target := range []string{"/", "/index.html", "/v/v_demo", "/?tf=15m", "/c/BRK.A"} {
		rec := get(h, target)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "app") {
			t.Errorf("%s: status %d, body %q", target, rec.Code, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: Cache-Control = %q, want no-cache", target, cc)
		}
	}

	rec := get(h, "/assets/app-1a.js")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("asset: status %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}

	for _, target := range []string{"/assets/missing.js", "/assets/x", "/.gitkeep", "/favicon.ico", "/app.css"} {
		if rec := get(h, target); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", target, rec.Code)
		}
	}
}

func TestHandlerWithoutBuildSaysSo(t *testing.T) {
	h := handler(fstest.MapFS{".gitkeep": {Data: nil}})
	if rec := get(h, "/"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", rec.Code)
	}
}

func TestEmbeddedHandlerBuilds(t *testing.T) {
	// Whatever dist/ holds (the placeholder or a real build), the handler answers.
	if rec := get(Handler(), "/"); rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d", rec.Code)
	}
}
