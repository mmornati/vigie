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
	"slices"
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
	// maxWaiting bounds the jobs waiting for an executor.
	maxWaiting = 8
	// maxReaders is how many executors read one site, at the same time.
	maxReaders = 2
	// grace is how long the answer of the others is waited for once one
	// executor has read the site.
	grace = 5 * time.Second
)

// ErrNoExecutor means no executor asked for work recently.
var ErrNoExecutor = errors.New("executor: none connected")

// ErrFailed means no executor could produce a report.
var ErrFailed = errors.New("executor: the remote check failed")

// Job is the one order an executor can receive.
type Job struct {
	ID string `json:"id"`
	// URL is the address to check, as the person's client gave it.
	URL string `json:"url"`
	// Excerpts asks for the start of the text of the pages read, for the
	// models of the central server. An executor whose owner did not allow
	// it ignores it.
	Excerpts bool `json:"excerpts,omitempty"`
}

// request is one check, given to as many executors as it has jobs.
type request struct {
	taken map[string]bool // by executor: none reads the same site twice
	done  chan check.RemoteRead
}

type pending struct {
	job      Job
	req      *request
	executor string // who took it; "" while it waits
}

// Hub queues checks for the executors that poll it.
type Hub struct {
	mu      sync.Mutex
	seen    map[string]time.Time // last poll, by executor
	queue   []*pending
	waiting map[string]*pending
	wake    chan struct{} // closed and replaced when jobs are queued
	now     func() time.Time
}

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{seen: map[string]time.Time{}, waiting: map[string]*pending{}, wake: make(chan struct{}), now: time.Now}
}

// Available reports whether an executor polled recently.
func (h *Hub) Available() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.present() > 0
}

// present counts the executors that polled recently and forgets the others.
// h.mu is held.
func (h *Hub) present() int {
	for id, at := range h.seen {
		if h.now().Sub(at) >= seenFor {
			delete(h.seen, id)
		}
	}
	return len(h.seen)
}

// Do has up to maxReaders executors check rawURL at the same time and
// returns what they sent as received: the caller decides what of it to
// believe. It waits for all of them, but not long for the last ones once the
// site was read.
func (h *Hub) Do(ctx context.Context, rawURL string, excerpts bool) ([]check.RemoteRead, error) {
	jobs, err := h.enqueue(rawURL, excerpts)
	if err != nil {
		return nil, err
	}
	defer h.forget(jobs)
	ctx, cancel := context.WithTimeout(ctx, JobWait)
	defer cancel()
	var (
		reads []check.RemoteRead
		last  <-chan time.Time
	)
	for range jobs {
		select {
		case read := <-jobs[0].req.done:
			if read.Report != nil {
				reads = append(reads, read)
			}
			// Nobody took the other job while this one was being done: its
			// executor is gone or busy.
			if last == nil && ((read.Report != nil && read.Report.Reachable) || h.untaken(jobs)) {
				timer := time.NewTimer(grace)
				defer timer.Stop()
				last = timer.C
			}
			continue
		case <-last:
		case <-ctx.Done():
		}
		break
	}
	switch {
	case len(reads) > 0:
		return reads, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	}
	return nil, ErrFailed
}

// enqueue adds one job per executor present, within the limits.
func (h *Hub) enqueue(rawURL string, excerpts bool) ([]*pending, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := min(h.present(), maxReaders, maxWaiting-len(h.queue))
	if n <= 0 {
		return nil, ErrNoExecutor // or too many checks already wait
	}
	req := &request{taken: map[string]bool{}, done: make(chan check.RemoteRead, n)}
	jobs := make([]*pending, n)
	for i := range jobs {
		id := make([]byte, 16)
		if _, err := rand.Read(id); err != nil {
			return nil, err
		}
		jobs[i] = &pending{job: Job{ID: hex.EncodeToString(id), URL: rawURL, Excerpts: excerpts}, req: req}
	}
	for _, p := range jobs {
		h.waiting[p.job.ID] = p
	}
	h.queue = append(h.queue, jobs...)
	close(h.wake)
	h.wake = make(chan struct{})
	return jobs, nil
}

// forget drops what is left of a request, taken or not.
func (h *Hub) forget(jobs []*pending) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range jobs {
		delete(h.waiting, p.job.ID)
	}
	h.queue = slices.DeleteFunc(h.queue, func(p *pending) bool { return p.req == jobs[0].req })
}

// untaken reports whether one of jobs is still queued.
func (h *Hub) untaken(jobs []*pending) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range jobs {
		if p.executor == "" {
			return true
		}
	}
	return false
}

// Next waits for work on behalf of the executor named by its token id. ok is
// false when there was none in time.
func (h *Hub) Next(ctx context.Context, executor string) (job Job, ok bool) {
	h.touch(executor)
	defer h.touch(executor)
	wait := time.NewTimer(PollWait)
	defer wait.Stop()
	for {
		job, wake := h.take(executor)
		if wake == nil {
			return job, true
		}
		select {
		case <-wake:
		case <-wait.C:
			return Job{}, false
		case <-ctx.Done():
			return Job{}, false
		}
	}
}

// take gives executor the first job it may do. When there is none it returns
// the channel that closes when jobs are added.
func (h *Hub) take(executor string) (Job, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, p := range h.queue {
		if p.req.taken[executor] {
			continue // another executor is to give a second reading
		}
		p.req.taken[executor], p.executor = true, executor
		h.queue = slices.Delete(h.queue, i, i+1)
		return p.job, nil
	}
	return Job{}, h.wake
}

func (h *Hub) touch(executor string) {
	h.mu.Lock()
	h.seen[executor] = h.now()
	h.mu.Unlock()
}

// Finish delivers the outcome of a job; the report is nil when the executor
// failed. It reports whether the job was waiting for this executor: an
// answer to an unknown job, or to a job given to another executor, is
// dropped.
func (h *Hub) Finish(executor, id string, read check.RemoteRead) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.waiting[id]
	if !ok || p.executor != executor {
		return false
	}
	delete(h.waiting, id)
	p.req.done <- read // one place per job: never blocks
	return true
}
