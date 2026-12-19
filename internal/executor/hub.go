// Package executor lets a central Vigie server hand the reading of a shop
// to another Vigie on a different network (plan 2.4).
//
// The executor opens the connection: it asks the central server for work,
// reads the shop with its own guarded fetcher and sends the report back.
// Nothing listens on the executor's side, and the only order it can receive
// is "check this address".
package executor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/mmornati/vigie/internal/check"
)

// Timings of the exchange.
const (
	// PollWait is how long a poll is held open when there is no work.
	PollWait = 25 * time.Second
	// JobWait bounds a remote check, from the request to the report.
	JobWait = 45 * time.Second
	// seenFor is how long after its last poll an executor counts as present.
	seenFor = 2 * PollWait
	// maxWaiting bounds the checks waiting for an executor.
	maxWaiting = 8
)

// ErrNoExecutor means no executor asked for work recently.
var ErrNoExecutor = errors.New("executor: none connected")

// ErrFailed means the executor could not produce a report.
var ErrFailed = errors.New("executor: the remote check failed")

// Job is the one order an executor can receive.
type Job struct {
	ID string `json:"id"`
	// URL is the address to check, as the person's client gave it.
	URL string `json:"url"`
}

type pending struct {
	job      Job
	executor string // who took it; "" while it waits
	done     chan *check.Report
}

// Hub queues checks for the executors that poll it.
type Hub struct {
	mu      sync.Mutex
	seen    time.Time
	queue   chan *pending
	waiting map[string]*pending
	now     func() time.Time
}

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{queue: make(chan *pending, maxWaiting), waiting: map[string]*pending{}, now: time.Now}
}

// Available reports whether an executor polled recently.
func (h *Hub) Available() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.seen.IsZero() && h.now().Sub(h.seen) < seenFor
}

// Do has an executor check rawURL and returns its report as received: the
// caller decides what of it to believe.
func (h *Hub) Do(ctx context.Context, rawURL string) (*check.Report, error) {
	if !h.Available() {
		return nil, ErrNoExecutor
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	p := &pending{job: Job{ID: hex.EncodeToString(id), URL: rawURL}, done: make(chan *check.Report, 1)}
	h.mu.Lock()
	h.waiting[p.job.ID] = p
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.waiting, p.job.ID)
		h.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, JobWait)
	defer cancel()
	select {
	case h.queue <- p:
	default:
		return nil, ErrNoExecutor // too many checks already wait
	}
	select {
	case rep := <-p.done:
		if rep == nil {
			return nil, ErrFailed
		}
		return rep, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Next waits for work on behalf of the executor named by its token id. ok is
// false when there was none in time.
func (h *Hub) Next(ctx context.Context, executor string) (job Job, ok bool) {
	h.touch()
	defer h.touch()
	wait := time.NewTimer(PollWait)
	defer wait.Stop()
	for {
		select {
		case p := <-h.queue:
			h.mu.Lock()
			_, live := h.waiting[p.job.ID]
			if live {
				p.executor = executor
			}
			h.mu.Unlock()
			if !live {
				continue // the caller gave up while the job waited
			}
			return p.job, true
		case <-wait.C:
			return Job{}, false
		case <-ctx.Done():
			return Job{}, false
		}
	}
}

func (h *Hub) touch() {
	h.mu.Lock()
	h.seen = h.now()
	h.mu.Unlock()
}

// Finish delivers the outcome of a job; rep is nil when the executor failed.
// It reports whether the job was waiting for this executor: an answer to an
// unknown job, or to a job given to another executor, is dropped.
func (h *Hub) Finish(executor, id string, rep *check.Report) bool {
	h.mu.Lock()
	p, ok := h.waiting[id]
	if ok && p.executor == executor {
		delete(h.waiting, id)
	} else {
		ok = false
	}
	h.mu.Unlock()
	if ok {
		p.done <- rep
	}
	return ok
}
