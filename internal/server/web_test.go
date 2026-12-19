package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/config"
)

func webHandler(t *testing.T, on bool) http.Handler {
	t.Helper()
	api := &API{Checker: &fakeChecker{}, Verifier: fakeVerifier{tokens: map[string]string{goodToken: "0a1b2c3d"}}}
	return New(config.Config{CheckDeadline: time.Second, Web: on}, slog.New(slog.NewTextHandler(io.Discard, nil)), api).Handler()
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestPageIsServedWithAStrictPolicy(t *testing.T) {
	h := webHandler(t, true)
	rec := get(h, "/")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") || !strings.Contains(rec.Body.String(), `src="/app/app.js"`) {
		t.Fatalf("page: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "connect-src 'self'", "frame-ancestors 'none'", "form-action 'none'", "base-uri 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("policy lacks %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "unsafe") || strings.Contains(csp, "*") || strings.Contains(csp, "http") {
		t.Errorf("policy too wide: %s", csp)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Referrer-Policy") != "no-referrer" || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("headers: %v", rec.Header())
	}
	for name, ctype := range webFiles {
		if name == "index.html" {
			continue
		}
		r := get(h, "/app/"+name)
		if r.Code != http.StatusOK || r.Header().Get("Content-Type") != ctype || r.Body.Len() == 0 {
			t.Errorf("%s: %d %q", name, r.Code, r.Header().Get("Content-Type"))
		}
	}
	// Only the listed files exist: no directory, no traversal, no other method.
	for _, path := range []string{"/app/", "/app", "/app/../embed.go", "/app/%2e%2e/embed.go", "/app/index.html", "/app/secret", "/index.html", "/favicon.ico"} {
		if r := get(h, path); r.Code == http.StatusOK {
			t.Errorf("%s answered 200", path)
		}
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("x")))
	if rec.Code == http.StatusOK {
		t.Error("POST / answered 200")
	}
}

// The page changes nothing about who may run a check.
func TestPageDoesNotOpenTheAPI(t *testing.T) {
	h := webHandler(t, true)
	req := httptest.NewRequest(http.MethodPost, "/v1/check", strings.NewReader(`{"url":"https://shop.example.com/"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("check without a token: %d", rec.Code)
	}
}

func TestPageCanBeTurnedOff(t *testing.T) {
	h := webHandler(t, false)
	for _, path := range []string{"/", "/app/app.js"} {
		if r := get(h, path); r.Code != http.StatusNotFound {
			t.Errorf("%s with the page off: %d", path, r.Code)
		}
	}
}
