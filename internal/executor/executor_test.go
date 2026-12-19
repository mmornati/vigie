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
	if _, err := h.Do(context.Background(), "https://shop.example.com/"); !errors.Is(err, ErrNoExecutor) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Error("a hub with no executor must not wait")
	}
}

func TestHubHandsAJobToOneExecutorAndTakesItsAnswerOnly(t *testing.T) {
	h := NewHub()
	h.touch() // an executor polled a moment ago
	got := make(chan *check.Report, 1)
	go func() {
		rep, _ := h.Do(context.Background(), "https://shop.example.com/")
		got <- rep
	}()
	job, ok := h.Next(context.Background(), "aaaa0001")
	if !ok || job.URL != "https://shop.example.com/" || len(job.ID) != 32 {
		t.Fatalf("job = %+v ok=%v", job, ok)
	}
	if h.Finish("bbbb0002", job.ID, &check.Report{Domain: "evil.example"}) {
		t.Error("another executor answered the job")
	}
	if h.Finish("aaaa0001", "0000", &check.Report{}) {
		t.Error("an unknown job was answered")
	}
	if !h.Finish("aaaa0001", job.ID, &check.Report{Domain: "shop.example.com"}) {
		t.Fatal("the executor that took the job could not answer it")
	}
	if rep := <-got; rep == nil || rep.Domain != "shop.example.com" {
		t.Errorf("report = %+v", rep)
	}
	if h.Finish("aaaa0001", job.ID, &check.Report{}) {
		t.Error("a job was answered twice")
	}
}

func TestHubReportsAFailedJobAndForgetsAnAbandonedOne(t *testing.T) {
	h := NewHub()
	h.touch()
	errc := make(chan error, 1)
	go func() {
		_, err := h.Do(context.Background(), "https://shop.example.com/")
		errc <- err
	}()
	job, _ := h.Next(context.Background(), "aaaa0001")
	h.Finish("aaaa0001", job.ID, nil)
	if err := <-errc; !errors.Is(err, ErrFailed) {
		t.Errorf("failed job: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, err := h.Do(ctx, "https://gone.example.com/")
		errc <- err
	}()
	for len(h.queue) == 0 {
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
	h.touch()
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
