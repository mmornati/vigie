package server

import (
	"net/http"

	"github.com/mmornati/vigie/web"
)

// pageCSP lets the page load its own files and call its own server, and
// nothing else: no inline code, no other origin, no framing, no form target.
const pageCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
	"manifest-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// webFiles are the only files served, with their types: there is no
// directory to walk and no name taken from the request reaches the disk.
var webFiles = map[string]string{
	"index.html":            "text/html; charset=utf-8",
	"app.js":                "text/javascript; charset=utf-8",
	"page.js":               "text/javascript; charset=utf-8",
	"lib.js":                "text/javascript; charset=utf-8",
	"app.css":               "text/css; charset=utf-8",
	"manifest.webmanifest":  "application/manifest+json",
	"icon.svg":              "image/svg+xml",
	"icon-192.png":          "image/png",
	"icon-512.png":          "image/png",
	"icon-180.png":          "image/png",
	"icon-maskable-512.png": "image/png",
}

// registerWeb serves the page at "/" and its files under "/app/". The page
// is public and does nothing by itself: every check it asks for goes
// through POST /v1/check with a personal token.
func (s *Server) registerWeb() {
	file := func(name string) http.HandlerFunc {
		body, err := web.App.ReadFile("app/" + name)
		if err != nil {
			panic("server: embedded page file missing: " + name)
		}
		ctype := webFiles[name]
		return func(w http.ResponseWriter, _ *http.Request) {
			h := w.Header()
			h.Set("Content-Type", ctype)
			h.Set("Content-Security-Policy", pageCSP)
			h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
			_, _ = w.Write(body)
		}
	}
	s.mux.HandleFunc("GET /{$}", file("index.html"))
	for name := range webFiles {
		if name != "index.html" {
			s.mux.HandleFunc("GET /app/"+name, file(name))
		}
	}
}
