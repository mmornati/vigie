package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/ratelimit"
)

// Routes of the exchange on the central server.
const (
	PollPath   = "/v1/executor/poll"
	ResultPath = "/v1/executor/result"
)

var reExecutorToken = regexp.MustCompile(`^vx_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$`)

// Result is what an executor sends back.
type Result struct {
	ID string `json:"id"`
	// Report is absent when the check could not be run.
	Report *check.Report `json:"report,omitempty"`
	// Pages is the start of the text of the pages read, by kind, when the
	// job asked for it and this executor's owner allows it.
	Pages map[string]string `json:"pages,omitempty"`
}

const (
	workers = 2
	// perHour bounds what a central server can make this executor read,
	// whatever it asks.
	perHour      = 120
	maxJobBytes  = 8 << 10
	backoffFirst = 5 * time.Second
	backoffMax   = 2 * time.Minute
)

// Client is the executor's side: it asks a central server for work.
type Client struct {
	central string
	token   string
	http    *http.Client
	// Check reads a shop; it must apply the address policy itself.
	Check func(ctx context.Context, rawURL string) (*check.Report, error)
	Log   *slog.Logger
	// Excerpts allows page text to be sent to the central server when it
	// asks for it. Off, a report is codes and numbers only.
	Excerpts bool
	// Version is the version this executor runs, told to the central
	// server so that its operator can see a mismatch.
	Version string
	limit   *ratelimit.Limiter
}

// NewClient validates the central server's address. It must be https, or a
// loopback address for tests: the token is never sent in clear.
func NewClient(central, token string, checkFn func(context.Context, string) (*check.Report, error), log *slog.Logger) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(central))
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("executor: the central address must look like https://vigie.example")
	}
	host := u.Hostname()
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return nil, errors.New("executor: the central address must use https")
	}
	if !reExecutorToken.MatchString(token) {
		return nil, errors.New("executor: the token is not an executor token (vx_…)")
	}
	return &Client{
		central: u.Scheme + "://" + u.Host,
		token:   token,
		Check:   checkFn,
		Log:     log,
		limit:   ratelimit.New(perHour, time.Hour),
		http: &http.Client{
			Timeout: PollWait + 15*time.Second,
			// The token goes to the configured address and nowhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Run asks for work until ctx is cancelled.
func (c *Client) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.work(ctx)
		}()
	}
	wg.Wait()
}

func (c *Client) work(ctx context.Context) {
	backoff := backoffFirst
	for ctx.Err() == nil {
		asked := time.Now()
		job, ok, err := c.poll(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			c.Log.Warn("cannot reach the central server", "error", err.Error(), "retry_s", int(backoff.Seconds()))
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return
			}
			backoff = min(backoff*2, backoffMax)
			continue
		}
		backoff = backoffFirst
		if !ok {
			// An honest server holds an empty poll for seconds. One that
			// answers at once is not allowed to make this loop spin.
			if time.Since(asked) < time.Second && !pause(ctx, time.Second) {
				return
			}
			continue
		}
		res := Result{ID: job.ID}
		start := time.Now()
		allowed, _ := c.limit.Hit("jobs", start)
		if !allowed && !pause(ctx, 2*time.Second) {
			return
		}
		if allowed {
			jctx, cancel := context.WithTimeout(ctx, JobWait-5*time.Second)
			rep, cerr := c.Check(jctx, job.URL)
			cancel()
			if cerr == nil {
				res.Report = rep
				if c.Excerpts && job.Excerpts && rep != nil {
					res.Pages = rep.Pages
				}
			}
		}
		// What was read is not logged: the outcome and the time are.
		c.Log.Info("job", "done", res.Report != nil, "ms", time.Since(start).Milliseconds())
		if err := c.send(ctx, res); err != nil && ctx.Err() == nil {
			c.Log.Warn("cannot send the result", "error", err.Error())
		}
	}
}

func (c *Client) post(ctx context.Context, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.central+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	if c.Version != "" {
		req.Header.Set("X-Vigie-Version", c.Version)
	}
	return c.http.Do(req)
}

func (c *Client) poll(ctx context.Context) (Job, bool, error) {
	resp, err := c.post(ctx, PollPath, []byte("{}"))
	if err != nil {
		return Job{}, false, errors.New(redact(err))
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return Job{}, false, nil
	case http.StatusOK:
	default:
		return Job{}, false, fmt.Errorf("status %d", resp.StatusCode)
	}
	var job Job
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJobBytes)).Decode(&job); err != nil || job.ID == "" || job.URL == "" {
		return Job{}, false, errors.New("unexpected answer")
	}
	return job, true, nil
}

func (c *Client) send(ctx context.Context, res Result) error {
	body, err := json.Marshal(res)
	if err != nil {
		return err
	}
	resp, err := c.post(ctx, ResultPath, body)
	if err != nil {
		return errors.New(redact(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// redact keeps an error's cause and drops the address it names.
func redact(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Op + ": " + ue.Err.Error()
	}
	return err.Error()
}

// pause waits for d and reports whether the work goes on.
func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}
