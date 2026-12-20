package server

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/config"
	"github.com/mmornati/vigie/internal/executor"
)

const execToken = "vx_0e0e0e0e_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type fakeExecVerifier struct{}

func (fakeExecVerifier) VerifyExecutor(_ context.Context, tok string) (string, bool) {
	return "0e0e0e0e", tok == execToken
}

type fakeExecLog struct {
	mu      sync.Mutex
	version string
	seen    int
	jobs    []bool
}

func (l *fakeExecLog) ExecutorSeen(_ context.Context, _, version string, _ time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen, l.version = l.seen+1, version
	return nil
}

func (l *fakeExecLog) ExecutorJob(_ context.Context, _ string, ok bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.jobs = append(l.jobs, ok)
	return nil
}

var execLog = &fakeExecLog{}

func executorServer(t *testing.T) (*executor.Hub, *httptest.Server) {
	t.Helper()
	hub := executor.NewHub()
	api := &API{
		Checker:          &fakeChecker{},
		Verifier:         fakeVerifier{tokens: map[string]string{goodToken: "0a1b2c3d"}},
		Executors:        hub,
		ExecutorVerifier: fakeExecVerifier{},
		ExecutorLog:      execLog,
	}
	srv := httptest.NewServer(New(config.Config{CheckDeadline: time.Second}, slog.New(slog.NewTextHandler(io.Discard, nil)), api).Handler())
	t.Cleanup(srv.Close)
	return hub, srv
}

func execPost(t *testing.T, srv *httptest.Server, path, token, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestExecutorRoutesNeedAnExecutorToken(t *testing.T) {
	_, srv := executorServer(t)
	for _, path := range []string{executor.PollPath, executor.ResultPath} {
		for name, tok := range map[string]string{"no token": "", "a person's token": goodToken, "garbage": "vx_nope"} {
			if resp := execPost(t, srv, path, tok, `{}`); resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s with %s: %d", path, name, resp.StatusCode)
			}
		}
	}
	// And an executor's token runs no check.
	if resp := execPost(t, srv, "/v1/check", execToken, `{"url":"https://shop.example.com/"}`); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("an executor token ran a check: %d", resp.StatusCode)
	}
	if resp := execPost(t, srv, executor.ResultPath, execToken, `{"id":"deadbeef"}`); resp.StatusCode != http.StatusNotFound {
		t.Errorf("an answer to an unknown job: %d", resp.StatusCode)
	}
}

func TestExecutorRoutesAbsentWithoutAHub(t *testing.T) {
	hn := newHarness(t)
	req := httptest.NewRequest(http.MethodPost, executor.PollPath, bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Authorization", "Bearer "+execToken)
	rec := httptest.NewRecorder()
	hn.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("poll route without a hub: %d", rec.Code)
	}
}

// The whole exchange: a client asks for work over HTTP, runs the check it
// is given and sends the report back to the caller waiting on the hub.
func TestAnExecutorTakesAJobAndReturnsItsReport(t *testing.T) {
	hub, srv := executorServer(t)
	var asked atomic.Value
	client, err := executor.NewClient(srv.URL, execToken, func(_ context.Context, rawURL string) (*check.Report, error) {
		asked.Store(rawURL)
		return &check.Report{Domain: "shop.example.com", Reachable: true, Platform: "shopify", Pages: map[string]string{"home": "text of the page"}}, nil
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	client.Version = "v9.9.9"
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { client.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	deadline := time.Now().Add(5 * time.Second)
	for !hub.Available() {
		if time.Now().After(deadline) {
			t.Fatal("the executor never asked for work")
		}
		time.Sleep(5 * time.Millisecond)
	}
	reads, err := hub.Do(context.Background(), "https://shop.example.com/products/x", true)
	if err != nil || len(reads) != 1 {
		t.Fatal(len(reads), err)
	}
	rep := reads[0].Report
	// The server asked for page text; the owner of this executor did not
	// allow it.
	if len(reads[0].Pages) != 0 || rep.Pages != nil {
		t.Errorf("page text left the executor without its owner's word: %v", reads[0].Pages)
	}
	if rep.Domain != "shop.example.com" || rep.Platform != "shopify" || asked.Load() != "https://shop.example.com/products/x" {
		t.Errorf("report %+v, asked %v", rep, asked.Load())
	}
	// The server noted that the executor is there, what it runs and that
	// its job ended well. The count is read after the result was posted.
	deadline = time.Now().Add(5 * time.Second)
	for {
		execLog.mu.Lock()
		seen, version, jobs := execLog.seen, execLog.version, append([]bool(nil), execLog.jobs...)
		execLog.mu.Unlock()
		if seen > 0 && version == "v9.9.9" && len(jobs) == 1 && jobs[0] {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status noted: seen=%d version=%q jobs=%v", seen, version, jobs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// With its owner's word, an executor sends page text, and only when asked.
func TestAnExecutorSendsPageTextWhenAllowedAndAsked(t *testing.T) {
	hub, srv := executorServer(t)
	client, err := executor.NewClient(srv.URL, execToken, func(context.Context, string) (*check.Report, error) {
		return &check.Report{Reachable: true, Pages: map[string]string{"home": "text of the page"}}, nil
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	client.Excerpts = true
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { client.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(5 * time.Second); !hub.Available(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the executor never asked for work")
		}
	}
	for asked, want := range map[bool]string{true: "text of the page", false: ""} {
		reads, err := hub.Do(context.Background(), "https://shop.example.com/", asked)
		if err != nil || len(reads) != 1 || reads[0].Pages["home"] != want {
			t.Errorf("asked=%v: %+v %v", asked, reads, err)
		}
	}
}
