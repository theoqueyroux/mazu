package main

import (
	"sync"
	"time"
)

// throttle spaces uploads so that all peers together stay under a rate.
type throttle struct {
	mu   sync.Mutex
	rate int64
	next time.Time
}

// set changes the limit in bytes per second, also for running uploads. Zero removes it.
func (t *throttle) set(rate int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rate = rate
	t.next = time.Time{}
}

func (t *throttle) wait(size int) {
	time.Sleep(time.Until(t.reserve(size)))
}

func (t *throttle) reserve(size int) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.rate <= 0 {
		return time.Time{}
	}
	if now := time.Now(); t.next.Before(now) {
		t.next = now
	}
	t.next = t.next.Add(time.Duration(size) * time.Second / time.Duration(t.rate))
	return t.next
}
