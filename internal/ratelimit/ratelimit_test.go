package ratelimit

import (
	"fmt"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	l := New(3, time.Minute)
	t0 := time.Unix(1_800_000_000, 0)
	for i := 0; i < 3; i++ {
		if ok, _ := l.Hit("a", t0); !ok {
			t.Fatalf("hit %d refused", i)
		}
	}
	if blocked, _ := l.Blocked("a", t0); !blocked {
		t.Fatal("a should be blocked")
	}
	ok, retry := l.Hit("a", t0.Add(20*time.Second))
	if ok || retry != 40*time.Second {
		t.Fatalf("ok=%v retry=%v", ok, retry)
	}
	if ok, _ := l.Hit("b", t0); !ok {
		t.Fatal("keys must be independent")
	}
	if blocked, _ := l.Blocked("never-seen", t0); blocked {
		t.Fatal("unknown key blocked")
	}
	if ok, _ := l.Hit("a", t0.Add(time.Minute)); !ok {
		t.Fatal("window did not reset")
	}
}

func TestMemoryIsBounded(t *testing.T) {
	l := New(1, time.Minute)
	t0 := time.Unix(1_800_000_000, 0)
	for i := 0; i < maxKeys+500; i++ {
		l.Hit(fmt.Sprint("k", i), t0)
	}
	if len(l.keys) > maxKeys {
		t.Fatalf("%d keys kept", len(l.keys))
	}
	// Once the windows expire the table is reclaimed.
	l.Hit("fresh", t0.Add(2*time.Minute))
	if len(l.keys) > 1 {
		t.Fatalf("expired keys not swept: %d", len(l.keys))
	}
}
