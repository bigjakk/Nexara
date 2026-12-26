// Package logonce keeps a line that would repeat out of the server log: one a page that is
// left open writes with each poll, or one anybody can cause.
package logonce

import (
	"strings"
	"sync"
	"time"
)

// Limiter says of each key whether its line is due: once an interval, for no more than so many
// keys at a time. Past them a new key waits for one to age out, so that many keys cannot
// grow it without bound.
type Limiter struct {
	every time.Duration
	most  int
	now   func() time.Time

	mu       sync.Mutex
	last     map[string]time.Time // key → when its line was last due
	fullTill time.Time            // while last is full, no key ages out before this
}

// New makes a Limiter that remembers at most so many keys.
func New(every time.Duration, most int) *Limiter {
	return &Limiter{every: every, most: most, now: time.Now, last: map[string]time.Time{}}
}

// Due reports whether key's line may be written now, and remembers it if so.
func (l *Limiter) Due(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if at, ok := l.last[key]; ok && now.Sub(at) < l.every {
		return false
	}
	if len(l.last) >= l.most {
		if now.Before(l.fullTill) {
			return false
		}
		oldest := now
		for k, at := range l.last {
			if now.Sub(at) >= l.every {
				delete(l.last, k)
			} else if at.Before(oldest) {
				oldest = at
			}
		}
		if len(l.last) >= l.most {
			l.fullTill = oldest.Add(l.every)
			return false
		}
	}
	// Cloned: the key may point into a request's buffer, which Fiber reuses.
	l.last[strings.Clone(key)] = now
	return true
}
