// Package ratelimit is a small in-memory fixed-window limiter.
package ratelimit

import (
	"sync"
	"time"
)

// maxKeys bounds memory. When the table is full of live windows, new keys
// are not tracked (and therefore not limited): the alternative, refusing
// unknown keys, would let a flood of spoofed keys lock everyone out.
const maxKeys = 20000

type window struct {
	start time.Time
	count int
}

// Limiter allows limit events per window for each key.
type Limiter struct {
	limit  int
	window time.Duration

	mu   sync.Mutex
	keys map[string]*window
}

// New returns a limiter.
func New(limit int, per time.Duration) *Limiter {
	return &Limiter{limit: limit, window: per, keys: map[string]*window{}}
}

// Hit records one event. It reports whether the event is within the limit
// and, if not, how long until the window resets.
func (l *Limiter) Hit(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.live(key, now)
	if w == nil {
		if len(l.keys) >= maxKeys {
			l.sweep(now)
			if len(l.keys) >= maxKeys {
				return true, 0
			}
		}
		w = &window{start: now}
		l.keys[key] = w
	}
	if w.count >= l.limit {
		return false, w.start.Add(l.window).Sub(now)
	}
	w.count++
	return true, 0
}

// Blocked reports whether key has used up its window, without recording.
func (l *Limiter) Blocked(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.live(key, now); w != nil && w.count >= l.limit {
		return true, w.start.Add(l.window).Sub(now)
	}
	return false, 0
}

func (l *Limiter) live(key string, now time.Time) *window {
	w := l.keys[key]
	if w != nil && now.Sub(w.start) >= l.window {
		delete(l.keys, key)
		return nil
	}
	return w
}

func (l *Limiter) sweep(now time.Time) {
	for k, w := range l.keys {
		if now.Sub(w.start) >= l.window {
			delete(l.keys, k)
		}
	}
}
