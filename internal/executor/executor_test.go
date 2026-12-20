package executor

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/check"
)

func TestHubWithoutExecutorAnswersAtOnce(t *testing.T) {
	h := NewHub()
	start := time.Now()
	if _, err := h.Do(context.Background(), "https://shop.example.com/", false); !errors.Is(err, ErrNoExecutor) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Error("a hub with no executor must not wait")
	}
}

func TestHubHandsAJobToOneExecutorAndTakesItsAnswerOnly(t *testing.T) {
	h := NewHub()
	h.touch("aaaa0001") // an executor polled a moment ago
	got := make(chan []check.RemoteRead, 1)
	go func() {
		rep, _ := h.Do(context.Background(), "https://shop.example.com/", false)
		got <- rep
	}()
	job, ok := h.Next(context.Background(), "aaaa0001")
	if !ok || job.URL != "https://shop.example.com/" || len(job.ID) != 32 {
		t.Fatalf("job = %+v ok=%v", job, ok)
	}
	if h.Finish("bbbb0002", job.ID, check.RemoteRead{Report: &check.Report{Domain: "evil.example"}}) {
		t.Error("another executor answered the job")
	}
	if h.Finish("aaaa0001", "0000", check.RemoteRead{Report: &check.Report{}}) {
		t.Error("an unknown job was answered")
	}
	if !h.Finish("aaaa0001", job.ID, check.RemoteRead{Report: &check.Report{Domain: "shop.example.com"}}) {
		t.Fatal("the executor that took the job could not answer it")
	}
	if rep := <-got; len(rep) != 1 || rep[0].Report.Domain != "shop.example.com" {
		t.Errorf("report = %+v", rep)
	}
	if h.Finish("aaaa0001", job.ID, check.RemoteRead{Report: &check.Report{}}) {
		t.Error("a job was answered twice")
	}
}

func TestHubReportsAFailedJobAndForgetsAnAbandonedOne(t *testing.T) {
	h := NewHub()
	h.touch("aaaa0001")
	errc := make(chan error, 1)
	go func() {
		_, err := h.Do(context.Background(), "https://shop.example.com/", false)
		errc <- err
	}()
	job, _ := h.Next(context.Background(), "aaaa0001")
	h.Finish("aaaa0001", job.ID, check.RemoteRead{})
	if err := <-errc; !errors.Is(err, ErrFailed) {
		t.Errorf("failed job: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, err := h.Do(ctx, "https://gone.example.com/", false)
		errc <- err
	}()
	queued := func() int { h.mu.Lock(); defer h.mu.Unlock(); return len(h.queue) }
	for queued() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-errc
	short, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	if job, ok := h.Next(short, "aaaa0001"); ok {
		t.Errorf("an abandoned job was handed out: %+v", job)
	}
}

func TestHubForgetsAnExecutorThatStoppedAsking(t *testing.T) {
	h := NewHub()
	now := time.Unix(1_800_000_000, 0)
	h.now = func() time.Time { return now }
	h.touch("aaaa0001")
	if !h.Available() {
		t.Fatal("an executor that just polled is available")
	}
	now = now.Add(seenFor + time.Second)
	if h.Available() {
		t.Error("an executor silent for too long still counts")
	}
}

func TestClientRefusesAnUnsafeCentralAddress(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	token := "vx_0a1b2c3d_" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	for _, central := range []string{"http://vigie.example", "ftp://vigie.example", "https://user:pw@vigie.example", "https://vigie.example/path", "https://vigie.example/?a=b", "", "vigie.example"} {
		if _, err := NewClient(central, token, nil, log); err == nil {
			t.Errorf("%q accepted", central)
		}
	}
	for _, central := range []string{"https://vigie.example", "https://vigie.example/", "http://127.0.0.1:8080", "http://localhost:8080"} {
		if _, err := NewClient(central, token, nil, log); err != nil {
			t.Errorf("%q refused: %v", central, err)
		}
	}
	if _, err := NewClient("https://vigie.example", "vg_0a1b2c3d_"+token[12:], nil, log); err == nil {
		t.Error("a person's token accepted as an executor token")
	}
}

// next takes a job at once or fails the test.
func next(t *testing.T, h *Hub, id string) Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	job, ok := h.Next(ctx, id)
	if !ok {
		t.Fatalf("no job for %s", id)
	}
	return job
}

func none(t *testing.T, h *Hub, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if job, ok := h.Next(ctx, id); ok {
		t.Errorf("%s was given a job it should not have: %+v", id, job)
	}
}

// Two executors read the same site at the same time, each once, and a third
// is left alone.
func TestHubHasTwoExecutorsReadASite(t *testing.T) {
	h := NewHub()
	for _, id := range []string{"aaaa0001", "bbbb0002", "cccc0003"} {
		h.touch(id)
	}
	got := make(chan []check.RemoteRead, 1)
	go func() {
		reads, _ := h.Do(context.Background(), "https://shop.example.com/", true)
		got <- reads
	}()
	a := next(t, h, "aaaa0001")
	none(t, h, "aaaa0001")
	b := next(t, h, "bbbb0002")
	none(t, h, "cccc0003")
	if a.ID == b.ID || a.URL != b.URL || !a.Excerpts || !b.Excerpts {
		t.Fatalf("jobs %+v and %+v", a, b)
	}
	// One of them was refused by the shop as well: the other is waited for.
	h.Finish("aaaa0001", a.ID, check.RemoteRead{Report: &check.Report{}})
	h.Finish("bbbb0002", b.ID, check.RemoteRead{Report: &check.Report{Reachable: true}, Pages: map[string]string{"home": "x"}})
	if reads := <-got; len(reads) != 2 || !reads[1].Report.Reachable || reads[1].Pages["home"] != "x" {
		t.Errorf("reads = %+v", reads)
	}
	if len(h.waiting) != 0 || len(h.queue) != 0 {
		t.Errorf("left behind: %d waiting, %d queued", len(h.waiting), len(h.queue))
	}
}

// An executor that left just before the check does not hold the answer of
// the one that is there.
func TestHubDoesNotWaitLongForAnExecutorThatLeft(t *testing.T) {
	h := NewHub()
	h.touch("aaaa0001")
	h.touch("gone0002")
	got := make(chan []check.RemoteRead, 1)
	start := time.Now()
	go func() {
		reads, _ := h.Do(context.Background(), "https://shop.example.com/", false)
		got <- reads
	}()
	job := next(t, h, "aaaa0001")
	h.Finish("aaaa0001", job.ID, check.RemoteRead{Report: &check.Report{Reachable: true}})
	if reads := <-got; len(reads) != 1 || time.Since(start) > grace+3*time.Second {
		t.Errorf("%d reads after %s", len(reads), time.Since(start))
	}
	none(t, h, "bbbb0003") // the job left in the queue is gone
}

func TestHubRefusesMoreThanItsQueueHolds(t *testing.T) {
	h := NewHub()
	h.touch("aaaa0001")
	for range maxWaiting {
		if _, err := h.enqueue("https://shop.example.com/", false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.enqueue("https://shop.example.com/", false); !errors.Is(err, ErrNoExecutor) {
		t.Errorf("err = %v", err)
	}
}
