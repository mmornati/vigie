package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/mmornati/vigie/internal/auth"
	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/executor"
)

// ExecutorVerifier authenticates remote executors. Their tokens are not the
// family's: neither kind is accepted for the other.
type ExecutorVerifier interface {
	VerifyExecutor(ctx context.Context, plaintext string) (id string, ok bool)
}

// ExecutorLog notes when executors ask for work and how their jobs end, so
// that the operator can see which ones are there. It is told nothing about
// the sites.
type ExecutorLog interface {
	ExecutorSeen(ctx context.Context, id, version string, now time.Time) error
	ExecutorJob(ctx context.Context, id string, ok bool) error
}

// VersionHeader carries the version an executor runs.
const VersionHeader = "X-Vigie-Version"

var reVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+-]{0,31}$`)

// seen notes an executor's poll. Failures are ignored: a status that could
// not be written must not stop the work.
func (a *api) seen(r *http.Request, id string) {
	if a.ExecutorLog == nil {
		return
	}
	version := r.Header.Get(VersionHeader)
	if !reVersion.MatchString(version) {
		version = ""
	}
	_ = a.ExecutorLog.ExecutorSeen(context.WithoutCancel(r.Context()), id, version, a.Now())
}

// maxResultBytes caps a report sent back by an executor, page excerpts
// included.
const maxResultBytes = 256 << 10

// executorID authenticates an executor, counting failures like the check
// endpoint does. It answers the request itself when it returns false.
func (a *api) executorID(w http.ResponseWriter, r *http.Request) (string, bool) {
	now := a.Now()
	ip := clientKey(r, a.TrustedProxies)
	token, ok := auth.Bearer(r.Header.Get("Authorization"))
	var id string
	if ok {
		id, ok = a.ExecutorVerifier.VerifyExecutor(r.Context(), token)
	}
	if !ok {
		// As on the check route: only failures are refused, never a valid
		// token that shares its address with them.
		if blocked, retry := a.authFails.Blocked(ip, now); blocked {
			tooMany(w, retry)
			return "", false
		}
		a.authFails.Hit(ip, now)
		w.Header().Set("WWW-Authenticate", `Bearer realm="vigie"`)
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return "", false
	}
	setTokenID(r, id)
	return id, true
}

// handleExecutorPoll is POST /v1/executor/poll: an executor asks for work
// and is answered with one job, or with 204 after executor.PollWait.
func (a *api) handleExecutorPoll(w http.ResponseWriter, r *http.Request) {
	id, ok := a.executorID(w, r)
	if !ok {
		return
	}
	// The body is read to its end so that the server notices an executor
	// that goes away while its poll is held open.
	_, _ = io.Copy(io.Discard, r.Body)
	// Noted when the poll starts and when it ends: an executor that is
	// connected is never more than one poll old.
	a.seen(r, id)
	job, ok := a.Executors.Next(r.Context(), id)
	a.seen(r, id)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// handleExecutorResult is POST /v1/executor/result: the report of a job, or
// its failure. An answer to a job this executor was not given is refused.
func (a *api) handleExecutorResult(w http.ResponseWriter, r *http.Request) {
	id, ok := a.executorID(w, r)
	if !ok {
		return
	}
	var res executor.Result
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&res); err != nil || res.ID == "" {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if !a.Executors.Finish(id, res.ID, check.RemoteRead{Report: res.Report, Pages: res.Pages}) {
		writeError(w, http.StatusNotFound, "unknown_job")
		return
	}
	if a.ExecutorLog != nil {
		_ = a.ExecutorLog.ExecutorJob(context.WithoutCancel(r.Context()), id, res.Report != nil)
	}
	w.WriteHeader(http.StatusNoContent)
}
