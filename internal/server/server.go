// Package server exposes the Vigie HTTP API.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/mmornati/vigie/internal/config"
	"github.com/mmornati/vigie/internal/executor"
)

// maxBodyBytes caps every request body (plan 5.4).
const maxBodyBytes = 4 << 10

// Server is the HTTP front of Vigie.
type Server struct {
	cfg config.Config
	log *slog.Logger
	mux *http.ServeMux
}

// New wires the routes. Only explicitly registered method+path pairs exist;
// there is no documentation, debug or profiling endpoint.
//
// The check endpoint is registered only when an API with both a checker and
// a verifier is given: it cannot exist without authentication.
func New(cfg config.Config, log *slog.Logger, a *API) *Server {
	s := &Server{cfg: cfg, log: log, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	if a != nil && a.Checker != nil && a.Verifier != nil {
		api := newAPI(*a)
		s.mux.HandleFunc("POST /v1/check", api.handleCheck)
		if cfg.Web {
			s.registerWeb()
		}
		if a.Executors != nil && a.ExecutorVerifier != nil {
			s.mux.HandleFunc("POST "+executor.PollPath, api.handleExecutorPoll)
			s.mux.HandleFunc("POST "+executor.ResultPath, api.handleExecutorResult)
		}
	}
	return s
}

// Handler returns the full middleware chain.
func (s *Server) Handler() http.Handler {
	return recoverer(s.log, accessLog(s.log, securityHeaders(limitBody(s.mux))))
}

// Run serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.ListenAddr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

// Serve is Run on an existing listener (used by tests).
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		// A check may wait for a remote executor after its own attempt.
		WriteTimeout:   s.cfg.CheckDeadline + s.syncModelTime() + executor.JobWait + 10*time.Second,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 16 << 10,
		ErrorLog:       slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	s.log.Info("listening", "addr", ln.Addr().String())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		return err
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// writeJSON sends v as JSON. Encoding errors are impossible for the fixed
// types used here and are deliberately not reported to the client.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError sends a generic error body. Internal details never leave the server.
func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		// No Access-Control-Allow-* header is ever set: browsers must not let
		// web pages call this API (plan 5.4).
		next.ServeHTTP(w, r)
	})
}

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(maxBodyBytes)
		if r.URL.Path == executor.ResultPath {
			// A report is larger than a request for one.
			limit = maxResultBytes
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

func recoverer(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				log.Error("panic in handler", "panic", v)
				writeError(w, http.StatusInternalServerError, "internal_error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type tokenIDKey struct{}

// setTokenID records the authenticated token id for the access log.
func setTokenID(r *http.Request, id string) {
	if slot, ok := r.Context().Value(tokenIDKey{}).(*string); ok {
		*slot = id
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// accessLog writes one line per request. It deliberately leaves out the
// client address, the query, the body and the analysed URL: the log says
// that a token was used, never what its holder looked at (plan 5.6).
func accessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		var tokenID string
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		req := r.WithContext(context.WithValue(r.Context(), tokenIDKey{}, &tokenID))
		next.ServeHTTP(sw, req)
		// The pattern is a fixed string from the route table, never the path
		// the client sent.
		route := req.Pattern
		if route == "" {
			route = "unmatched"
		}
		// An executor asks for work twice a minute: only the polls that
		// handed out a job, or failed, are worth a line.
		if route == "POST "+executor.PollPath && sw.status == http.StatusNoContent {
			return
		}
		log.Info("request", "route", route, "status", sw.status, "ms", time.Since(start).Milliseconds(), "token", tokenID)
	})
}

// syncModelTime is how long a response may additionally wait for models.
func (s *Server) syncModelTime() time.Duration {
	if s.cfg.LLMBackground {
		return 0
	}
	return s.cfg.LLMTimeout
}
